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
	data []byte
	size int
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

// Both formats keep authenticated input scopes beside the items. Never
// synthesize a missing scope when reading an older projection.
type historyFields struct {
	*historyPage
	Packed      *packedHistory        `json:"packed,omitempty"`
	InputScopes map[string]inputScope `json:"inputScopes,omitempty"`
}

// Each block has a detached comparison slice. Appending to a long
// conversation only reencodes the changed tail and the first block if
// the delivery deduplication set changed.
func (e *historyEncoder) encode(v *view, prev *encodedHistory, packed bool) (*encodedHistory, error) {
	h := &encodedHistory{}
	if !packed {
		body, err := json.Marshal(historyFields{historyPage: &historyPage{Items: v.Items, Seen: v.Seen}, InputScopes: v.InputScopes})
		h.body = body
		return h, err
	}
	var archive packedHistory
	for i := 0; i == 0 || i*historyPageItems < len(v.Items); i++ {
		start := i * historyPageItems
		end := min(start+historyPageItems, len(v.Items))
		page := historyPage{Items: v.Items[start:end]}
		if i == 0 {
			page.Seen = v.Seen
		}
		var block historyBlock
		if prev != nil && i < len(prev.blocks) && len(prev.items) >= end &&
			(i != 0 || ((prev.seen == nil) == (v.Seen == nil) && maps.Equal(prev.seen, v.Seen))) &&
			min(start+historyPageItems, len(prev.items)) == end && reflect.DeepEqual(prev.items[start:end], page.Items) {
			block = prev.blocks[i]
		} else {
			var err error
			block, err = e.packPage(page)
			if err != nil {
				return nil, err
			}
		}
		h.expanded += block.size
		if h.expanded > bindingMemoryLimit {
			return nil, errBindingSize
		}
		h.blocks = append(h.blocks, block)
		archive.Pages = append(archive.Pages, block.data)
	}
	archive.Digest = archive.digest()
	var err error
	h.body, err = json.Marshal(historyFields{Packed: &archive, InputScopes: v.InputScopes})
	return h, err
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
