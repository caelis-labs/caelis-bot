package caelis

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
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

// A packed view contains IDPages deduplication pages, one input scope
// page, then item pages in order. Appending a delivery identity never
// requires recoding the earlier items or changing input attribution.
type packedHistory struct {
	IDPages int      `json:"idPages"`
	Digest  string   `json:"digest"`
	Pages   [][]byte `json:"pages"`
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
func historyDigest(ids, n int, page func(int) [sha256.Size]byte) string {
	sum := sha256.New()
	sum.Write(binary.BigEndian.AppendUint64(nil, uint64(ids)))
	for i := range n {
		digest := page(i)
		sum.Write(digest[:])
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (p *packedHistory) digest() string {
	return historyDigest(p.IDPages, len(p.Pages), func(i int) [sha256.Size]byte { return sha256.Sum256(p.Pages[i]) })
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
	return append(appendBlocks(parts, h.blocks), h.body)
}

func appendBlocks(parts [][]byte, blocks []historyBlock) [][]byte {
	for i, b := range blocks {
		data := b.data
		if i < len(blocks)-1 {
			data = data[:len(data)-1]
		}
		parts = append(parts, data)
	}
	return parts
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
	sameScopes := prev != nil && maps.Equal(prev.scopes, v.InputScopes)
	count := max(1, (len(v.Items)+historyPageItems-1)/historyPageItems)
	h := &encodedHistory{packed: packed, blocks: make([]historyBlock, 0, count+len(v.Seen.sealed)+2)}
	sameSeen, err := e.encodeIndexes(h, v, prev, sameScopes)
	if err != nil {
		return nil, err
	}
	sameItems, err := e.encodeItems(h, v.Items, prev)
	if err != nil {
		return nil, err
	}
	if sameScopes && sameItems {
		if sameSeen {
			return prev, nil
		}
		h.projected = prev.projected
	}
	if packed {
		return h, h.encodeBody()
	}
	if sameSeen {
		h.body = prev.body
		return h, nil
	}
	return h, h.encodeBody()
}

// Input scopes and delivery identities change independently. V2 emits
// them as JSON fields. V3 places them before the transcript pages.
func (e *historyEncoder) encodeIndexes(h *encodedHistory, v *view, prev *encodedHistory, sameScopes bool) (bool, error) {
	if !h.packed {
		sameSeen := prev != nil && (prev.seen == nil) == (v.Seen.values == nil) && maps.Equal(prev.seen, v.Seen.values)
		if sameSeen {
			h.seen = prev.seen
		} else {
			h.seen = maps.Clone(v.Seen.values)
		}
		if sameScopes {
			h.scopes, h.scopeField = prev.scopes, prev.scopeField
		} else if len(v.InputScopes) != 0 {
			if err := h.encodeScopes(v.InputScopes); err != nil {
				return false, err
			}
		}
		return sameSeen, nil
	}
	var err error
	h.blocks, err = v.Seen.appendPages(h.blocks, e)
	if err != nil {
		return false, err
	}
	h.idPages = len(h.blocks)
	if sameScopes {
		h.blocks = append(h.blocks, prev.blocks[prev.idPages])
		h.scopes = prev.scopes
	} else {
		block, err := e.packPage(v.InputScopes)
		if err != nil {
			return false, err
		}
		block.data[0] = ','
		h.blocks = append(h.blocks, block)
		h.scopes = maps.Clone(v.InputScopes)
	}
	for i := range h.blocks {
		h.expanded += h.blocks[i].size
	}
	// Only an append can change an existing set. A replacement
	// always builds new segments, even at the same cardinality.
	last := h.idPages - 1
	return prev != nil && prev.idPages == h.idPages && &prev.blocks[last].data[0] == &h.blocks[last].data[0], nil
}

// Compare item pages independently of the number of preceding ID pages.
func (e *historyEncoder) encodeItems(h *encodedHistory, items []api.Item, prev *encodedHistory) (bool, error) {
	var old []historyBlock
	if prev != nil {
		old = prev.blocks
		if prev.packed {
			old = old[prev.idPages+1:]
		}
	}
	same := true
	for page := 0; ; page++ {
		n := min(historyPageItems, len(items))
		if h.packed {
			n, _ = packedPageLength(items[:n])
		}
		var block historyBlock
		if page < len(old) && !old[page].volatile && samePageItems(old[page].items, items[:n]) {
			block = old[page]
		} else {
			same = false
			var err error
			block, err = e.block(items[:n], len(h.blocks), h.packed)
			if err != nil {
				return false, err
			}
		}
		h.blocks = append(h.blocks, block)
		h.expanded += block.size
		if h.expanded > bindingMemoryLimit {
			return false, errBindingSize
		}
		if n == len(items) {
			return same && page+1 == len(old), nil
		}
		items = items[n:]
	}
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
		digest := historyDigest(h.idPages, len(h.blocks), func(i int) [sha256.Size]byte { return h.blocks[i].sum })
		h.body, err = json.Marshal(struct {
			Digest  string `json:"digest"`
			IDPages int    `json:"idPages"`
		}{digest, h.idPages})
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
	if p == nil || p.IDPages < 1 || len(p.Pages)-1 <= p.IDPages || v.InputScopes != nil || p.Digest != p.digest() || v.Items != nil || v.Seen.values != nil {
		return errBindingHistory
	}
	for i, data := range p.Pages {
		raw, err := expandPage(data, budget)
		if err != nil {
			return err
		}
		if i < p.IDPages {
			if v.Seen.restorePage(raw, i == 0) != nil {
				return errBindingHistory
			}
			continue
		}
		if i == p.IDPages {
			if json.Unmarshal(raw, &v.InputScopes) != nil {
				return errBindingHistory
			}
			continue
		}
		var items []api.Item
		if json.Unmarshal(raw, &items) != nil || len(items) > historyPageItems ||
			len(p.Pages) > p.IDPages+2 && len(items) == 0 {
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
		if i == p.IDPages+1 {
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
			OperationCount *int                 `json:"operationCount"`
			Settled        [][]byte             `json:"settled"`
			Views          map[string]*diskView `json:"views"`
		}{binding: b}
		if err := json.Unmarshal(raw, &doc); err != nil || doc.Views == nil {
			return errBindingHistory
		}
		b.Views = make(map[string]*view, len(doc.Views))
		budget := bindingMemoryLimit - len(raw)
		if err := restoreReceipts(b, doc.OperationCount, doc.Settled, &budget); err != nil {
			return err
		}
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

func expandPage(data []byte, budget *int) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errBindingHistory
	}
	raw, err := io.ReadAll(io.LimitReader(reader, int64(*budget)+1))
	closeErr := reader.Close()
	*budget -= len(raw)
	if *budget < 0 {
		return nil, errBindingSize
	}
	if err != nil || closeErr != nil {
		return nil, errBindingHistory
	}
	return raw, nil
}
