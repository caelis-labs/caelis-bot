package caelis

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/statemigration"
)

// Pack the transcript before repeated full-file publications dominate
// foreground input. This is a write threshold, independent of the older
// reader's limit. V2 writers could exceed even their own 64 MiB limit.
const (
	packBindingAfter   = 4 << 20
	legacyV1Limit      = 64 << 20
	bindingFileLimit   = 128 << 20
	bindingMemoryLimit = 256 << 20
	historyPageItems   = 256
	historyPageText    = 1 << 20
)

var errBindingSize = errors.New("Caelis 连接记录超过本地保存限制")
var errBindingHistory = errors.New("Caelis 消息记录不完整，请保留原文件")

// Page zero owns the deduplication set. The remaining pages contain
// transcript items in order. A new event cannot invalidate older items
// just because its delivery ID is new.
type packedHistory struct {
	Digest string   `json:"digest"`
	Pages  [][]byte `json:"pages"`
}

type historyBlock struct {
	volatile bool
	items    []api.Item
	data     []byte
	size     int
	sum      [sha256.Size]byte
}

// Reuse compression buffers only within a checkpoint. A disk writer may
// still own any previous block after its caller has timed out.
type historyEncoder struct {
	buffer bytes.Buffer
	writer *gzip.Writer
}

func (e *historyEncoder) packPage(p any) (historyBlock, error) {
	plain, err := json.Marshal(p)
	if err != nil {
		return historyBlock{}, err
	}
	e.buffer.Reset()
	if e.writer == nil {
		e.writer, err = gzip.NewWriterLevel(&e.buffer, gzip.BestSpeed)
		if err != nil {
			return historyBlock{}, err
		}
	} else {
		e.writer.Reset(&e.buffer)
	}
	if _, err = e.writer.Write(plain); err != nil {
		return historyBlock{}, err
	}
	if err = e.writer.Close(); err != nil {
		return historyBlock{}, err
	}
	// Store the final JSON bytes once. Like a V2 item array, a one-element
	// array can be joined to its neighbors without re-encoding their data.
	payload := e.buffer.Bytes()
	data, err := json.Marshal([1][]byte{payload})
	if err != nil {
		return historyBlock{}, err
	}
	return historyBlock{data: data, size: len(plain), sum: sha256.Sum256(payload)}, nil
}

// Bind the content and order of all pages using fixed-length digests.
// A save can reuse unchanged segments without hashing the entire transcript.
func historyDigest(n int, page func(int) [sha256.Size]byte) string {
	sum := sha256.New()
	for i := range n {
		digest := page(i)
		sum.Write(digest[:])
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (p *packedHistory) digest() string {
	return historyDigest(len(p.Pages), func(i int) [sha256.Size]byte { return sha256.Sum256(p.Pages[i]) })
}

// V2 joins arrays of items, V3 joins arrays of compressed pages. Only
// the last segment contributes its closing bracket. Separators belong to
// the immutable segment that follows them.
func (h *encodedHistory) appendTo(parts [][]byte, head []byte) [][]byte {
	if len(h.scopeField) > 0 {
		parts = append(parts, head, h.scopeField)
		head = nil
	}
	if h.packed {
		head = append(head, `,"packed":{"pages":`...)
	} else {
		head = append(head, `,"items":`...)
	}
	parts = append(parts, head)
	for i, b := range h.blocks {
		data := b.data
		if i < len(h.blocks)-1 {
			data = data[:len(data)-1]
		}
		parts = append(parts, data)
	}
	return append(parts, h.body)
}

func (e *historyEncoder) block(items []api.Item, index int, packed bool) (historyBlock, error) {
	var b historyBlock
	var err error
	if packed {
		b, err = e.packPage(items)
	} else {
		b.data, err = json.Marshal(items)
	}
	if err != nil {
		return historyBlock{}, err
	}
	if index > 0 {
		b.data[0] = ','
	}
	b.items = projectItems(items)
	if !reflect.DeepEqual(b.items, items) {
		// A host-only opener cannot be compared as a value. Skip this
		// page on the next pass without retaining its closure.
		b.volatile = true
		b.items = nil
	}
	return b, nil
}

// Keep the common text comparison allocation free. Omitted host fields
// never contribute to the document. Rich items use detached deep equality.
func samePageItems(a, b []api.Item) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if !plainItem(x) || !plainItem(y) {
			if !reflect.DeepEqual(x, y) {
				return false
			}
			continue
		}
		if x.ID != y.ID || x.Text != y.Text || x.Kind != y.Kind || x.Status != y.Status ||
			x.Details != y.Details || x.ChatText != y.ChatText || x.HistoryID != y.HistoryID ||
			x.WorkerPhase != y.WorkerPhase || x.RequestID != y.RequestID || x.SeenAt != y.SeenAt ||
			x.TurnKey != y.TurnKey || x.InteractionAfter != y.InteractionAfter || x.BeforeItem != y.BeforeItem ||
			(x.Artifacts == nil) != (y.Artifacts == nil) || !slices.Equal(x.Artifacts, y.Artifacts) {
			return false
		}
	}
	return true
}

// A small append must not compress megabytes of earlier file or tool
// output. Seal a page after roughly one MiB of text, without cutting an
// item in two. Entries with little text still have a fixed item bound.
func packedPageLength(items []api.Item) (int, bool) {
	size := 0
	for i := range items {
		item := &items[i]
		size += len(item.Text) + len(item.ChatText) + len(item.Details)
		if size >= historyPageText || i+1 == historyPageItems {
			return i + 1, true
		}
	}
	return len(items), false
}

// Compare each page with its detached copy just once. An append never
// copies the settled prefix. A mutation to an older item rebuilds its page.
func (e *historyEncoder) encode(v *view, prev *encodedHistory, packed bool) (*encodedHistory, error) {
	if prev != nil && prev.packed != packed {
		prev = nil
	}
	sameSeen := prev != nil && (prev.seen == nil) == (v.Seen == nil) && maps.Equal(prev.seen, v.Seen)
	sameScopes := prev != nil && maps.Equal(prev.scopes, v.InputScopes)
	count := max(1, (len(v.Items)+historyPageItems-1)/historyPageItems)
	same := sameSeen
	h := &encodedHistory{packed: packed, blocks: make([]historyBlock, 0, count+1)}
	if packed {
		if sameSeen {
			h.blocks = append(h.blocks, prev.blocks[0])
		} else {
			seen, err := e.packPage(v.Seen)
			if err != nil {
				return nil, err
			}
			h.blocks = append(h.blocks, seen)
		}
		h.expanded = h.blocks[0].size
	}
	for start := 0; ; {
		end := min(start+historyPageItems, len(v.Items))
		if packed {
			length, _ := packedPageLength(v.Items[start:end])
			end = start + length
		}
		items := v.Items[start:end]
		i := len(h.blocks)
		if prev != nil && i < len(prev.blocks) && !prev.blocks[i].volatile && samePageItems(prev.blocks[i].items, items) {
			h.blocks = append(h.blocks, prev.blocks[i])
		} else {
			same = false
			block, err := e.block(items, i, packed)
			if err != nil {
				return nil, err
			}
			h.blocks = append(h.blocks, block)
		}
		h.expanded += h.blocks[i].size
		if h.expanded > bindingMemoryLimit {
			return nil, errBindingSize
		}
		if end == len(v.Items) {
			break
		}
		start = end
	}
	same = same && len(prev.blocks) == len(h.blocks)
	if same && sameScopes {
		return prev, nil
	}
	if sameSeen {
		h.seen = prev.seen
	} else {
		h.seen = maps.Clone(v.Seen)
	}
	// Seen identities change on almost every event. Preserve the separately
	// validated input evidence when only the output or deduplication set grew.
	if sameScopes {
		h.scopes, h.scopeField = prev.scopes, prev.scopeField
	} else if len(v.InputScopes) != 0 {
		if err := h.encodeScopes(v.InputScopes); err != nil {
			return nil, err
		}
	}
	if same || (!packed && sameSeen) {
		h.body = prev.body
		return h, nil
	}
	return h, h.encodeBody()
}

func (h *encodedHistory) encodeScopes(scopes map[string]inputScope) error {
	field, err := json.Marshal(struct {
		InputScopes map[string]inputScope `json:"inputScopes"`
	}{scopes})
	if err != nil {
		return err
	}
	h.scopes = maps.Clone(scopes)
	field[0] = ','
	h.scopeField = field[:len(field)-1]
	return nil
}

func (h *encodedHistory) encodeBody() error {
	var err error
	if h.packed {
		digest := historyDigest(len(h.blocks), func(i int) [sha256.Size]byte { return h.blocks[i].sum })
		h.body, err = json.Marshal(struct {
			Digest string `json:"digest"`
		}{digest})
		h.body = append(h.body, '}')
	} else {
		h.body, err = json.Marshal(struct {
			Seen map[string]bool `json:"seen"`
		}{h.seen})
	}
	if err != nil {
		return err
	}
	h.body[0] = ','
	return nil
}

func (p *packedHistory) restore(v *view, budget *int) error {
	if p == nil || len(p.Pages) < 2 || p.Digest != p.digest() || v.Items != nil || v.Seen != nil {
		return errBindingHistory
	}
	for i, data := range p.Pages {
		reader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return errBindingHistory
		}
		raw, err := io.ReadAll(io.LimitReader(reader, int64(*budget)+1))
		closeErr := reader.Close()
		*budget -= len(raw)
		if *budget < 0 {
			return errBindingSize
		}
		if err != nil || closeErr != nil {
			return errBindingHistory
		}
		if i == 0 {
			if json.Unmarshal(raw, &v.Seen) != nil {
				return errBindingHistory
			}
			continue
		}
		var items []api.Item
		if json.Unmarshal(raw, &items) != nil || len(items) > historyPageItems ||
			len(p.Pages) > 2 && len(items) == 0 {
			return errBindingHistory
		}
		// JSON can expand invalid UTF-8 into replacement characters.
		// The byte count guides packing, not the exact position of a cut
		// after decoding. Interior pages still need a complete group.
		if i < len(p.Pages)-1 {
			if _, full := packedPageLength(items); !full {
				return errBindingHistory
			}
		}
		if i == 1 {
			v.Items = items
		} else {
			v.Items = append(v.Items, items...)
		}
	}
	return nil
}

func decodeBinding(raw []byte, b *binding) error {
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		return errBindingHistory
	}
	switch header.Version {
	case 1:
		if len(raw) > legacyV1Limit {
			return errBindingSize
		}
		upgraded, _, err := statemigration.Upgrade(raw)
		if err != nil {
			return err
		}
		b.migrationSource = json.RawMessage(raw)
		raw = upgraded
	case 2:
		// Loading does not write. On the next checkpoint avoid encoding
		// the large plain document a second time before packing it.
		b.packed = len(raw) > packBindingAfter
	case 3:
		type diskView struct {
			view
			Packed *packedHistory `json:"packed"`
		}
		doc := struct {
			*binding
			Views map[string]*diskView `json:"views"`
		}{binding: b}
		if err := json.Unmarshal(raw, &doc); err != nil || doc.Views == nil {
			return errBindingHistory
		}
		b.Views = make(map[string]*view, len(doc.Views))
		budget := bindingMemoryLimit - len(raw)
		for id, disk := range doc.Views {
			if disk == nil {
				return errBindingHistory
			}
			if err := disk.Packed.restore(&disk.view, &budget); err != nil {
				return err
			}
			v := disk.view
			b.Views[id] = &v
		}
		b.Version = 2
		b.packed = true
		return nil
	default:
		return errors.New("unsupported Bot state version")
	}
	if err := json.Unmarshal(raw, b); err != nil {
		return errBindingHistory
	}
	return nil
}
