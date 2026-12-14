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

// V2 readers cannot open a file over 64 MiB, although V2 writers could
// produce one. Keep the plain format until that boundary. A single V3 file
// holds the same journals, cursors and views with paged transcript fields.
// Bound both the private file and total expansion, including the file itself.
const (
	plainBindingLimit  = 64 << 20
	bindingFileLimit   = 128 << 20
	bindingMemoryLimit = 256 << 20
	historyPageItems   = 256
)

var errBindingSize = errors.New("Caelis 连接记录超过本地保存限制")
var errBindingHistory = errors.New("Caelis 消息记录不完整，请保留原文件")

type historyPage struct {
	Items []api.Item      `json:"items"`
	Seen  map[string]bool `json:"seen"`
}

type packedHistory struct {
	Digest string   `json:"digest"`
	Pages  [][]byte `json:"pages"`
}

type historyBlock struct {
	volatile bool
	items    []api.Item
	data     []byte
	size     int
}

// Reuse compression buffers only within a checkpoint. A disk writer may
// still own any previous block after its caller has timed out.
type historyEncoder struct {
	buffer bytes.Buffer
	writer *gzip.Writer
}

func (e *historyEncoder) packPage(p historyPage) (historyBlock, error) {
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
	return historyBlock{data: bytes.Clone(e.buffer.Bytes()), size: len(plain)}, nil
}

func (p *packedHistory) digest() string {
	sum := sha256.New()
	for _, data := range p.Pages {
		sum.Write(data)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// V2 still contains one JSON item array. Reuse its encoded pages as
// immutable segments, with a comma in place of each subsequent opening
// bracket. Only the last segment contributes its closing bracket.
func (h *encodedHistory) appendTo(parts [][]byte, head []byte) [][]byte {
	if h.packed {
		parts = append(parts, head)
	} else {
		parts = append(parts, append(head, `,"items":`...))
		for i, b := range h.blocks {
			data := b.data
			if i < len(h.blocks)-1 {
				data = data[:len(data)-1]
			}
			parts = append(parts, data)
		}
	}
	if len(h.scopeField) > 0 {
		parts = append(parts, h.scopeField)
	}
	return append(parts, h.body)
}

// The seen set lives in the first packed page and outside the V2 array.
// No other page depends on it.
func (e *historyEncoder) block(items []api.Item, seen map[string]bool, index int, packed bool) (historyBlock, error) {
	var b historyBlock
	var err error
	if packed {
		page := historyPage{Items: items}
		if index == 0 {
			page.Seen = seen
		}
		b, err = e.packPage(page)
	} else {
		b.data, err = json.Marshal(items)
		if err == nil && index > 0 {
			b.data[0] = ','
		}
	}
	if err != nil {
		return historyBlock{}, err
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

// Compare each page with its detached copy just once. An append never
// copies the settled prefix. A mutation to an older item rebuilds its page.
func (e *historyEncoder) encode(v *view, prev *encodedHistory, packed bool) (*encodedHistory, error) {
	if prev != nil && prev.packed != packed {
		prev = nil
	}
	sameSeen := prev != nil && (prev.seen == nil) == (v.Seen == nil) && maps.Equal(prev.seen, v.Seen)
	sameScopes := prev != nil && maps.Equal(prev.scopes, v.InputScopes)
	same := sameSeen && prev.body != nil
	n := max(1, (len(v.Items)+historyPageItems-1)/historyPageItems)
	h := &encodedHistory{packed: packed, blocks: make([]historyBlock, n)}
	for i := range h.blocks {
		start := i * historyPageItems
		items := v.Items[start:min(start+historyPageItems, len(v.Items))]
		reusable := prev != nil && i < len(prev.blocks) && (!packed || i != 0 || sameSeen)
		if reusable && !prev.blocks[i].volatile && samePageItems(prev.blocks[i].items, items) {
			h.blocks[i] = prev.blocks[i]
		} else {
			same = false
			block, err := e.block(items, v.Seen, i, packed)
			if err != nil {
				return nil, err
			}
			h.blocks[i] = block
		}
		h.expanded += h.blocks[i].size
		if h.expanded > bindingMemoryLimit {
			return nil, errBindingSize
		}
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
	if same || (!packed && sameSeen && prev.body != nil) {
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
		var archive packedHistory
		for _, b := range h.blocks {
			archive.Pages = append(archive.Pages, b.data)
		}
		archive.Digest = archive.digest()
		h.body, err = json.Marshal(struct {
			Packed packedHistory `json:"packed"`
		}{archive})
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
	if p == nil || len(p.Pages) == 0 || p.Digest != p.digest() || v.Items != nil || v.Seen != nil {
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
		var page historyPage
		if json.Unmarshal(raw, &page) != nil || len(page.Items) > historyPageItems ||
			(i < len(p.Pages)-1 && len(page.Items) != historyPageItems) ||
			(i > 0 && (page.Seen != nil || len(page.Items) == 0)) {
			return errBindingHistory
		}
		if i == 0 {
			v.Items = page.Items
			v.Seen = page.Seen
		} else {
			v.Items = append(v.Items, page.Items...)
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
		if len(raw) > plainBindingLimit {
			return errBindingSize
		}
		upgraded, _, err := statemigration.Upgrade(raw)
		if err != nil {
			return err
		}
		b.migrationSource = json.RawMessage(raw)
		raw = upgraded
	case 2:
		// Reopen a previously unreadable V2 checkpoint and avoid encoding
		// the oversized plain document again on its first mutation.
		b.packed = len(raw) > plainBindingLimit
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
