package caelis

import "encoding/json"

// deliveryIDs owns the complete deduplication index. Native events only
// insert IDs. Replacing a view also replaces the index and its packed pages.
// A page in an outstanding file write is never modified.
type deliveryIDs struct {
	values map[string]bool
	sealed []historyBlock
	recent map[string]bool
	tail   *historyBlock
}

func (d *deliveryIDs) has(id string) bool {
	return d.values[id]
}

func (d *deliveryIDs) add(id string) {
	if prior, exists := d.values[id]; exists {
		if prior {
			return
		}
		// V2 can contain an explicit false. A change to a sealed entry
		// must be encoded in its place, never shadowed by a second page.
		d.sealed, d.recent = nil, nil
	}
	if d.values == nil {
		d.values = make(map[string]bool)
	}
	d.values[id] = true
	d.tail = nil
	if len(d.sealed) != 0 {
		if d.recent == nil {
			d.recent = make(map[string]bool)
		}
		d.recent[id] = true
	}
}

// V2 uses a single JSON object, including when read by a newer build.
func (d deliveryIDs) MarshalJSON() ([]byte, error) { return json.Marshal(d.values) }
func (d *deliveryIDs) UnmarshalJSON(raw []byte) error {
	var values map[string]bool
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	*d = deliveryIDs{values: values}
	return nil
}

const deliveryPageSize = 512

// The first packed save folds all existing IDs into one page. Subsequent
// saves seal each batch once. Only the incomplete batch can change.
func (d *deliveryIDs) appendPages(dst []historyBlock, e *historyEncoder) ([]historyBlock, error) {
	pending := d.recent
	if len(d.sealed) == 0 {
		pending = d.values
	}
	if d.tail == nil && (len(d.sealed) == 0 || len(pending) != 0) {
		block, err := e.packPage(pending)
		if err != nil {
			return nil, err
		}
		if len(d.sealed) != 0 {
			block.data[0] = ','
		}
		if len(pending) >= deliveryPageSize {
			d.sealed = append(d.sealed, block)
			d.recent = nil
		} else {
			d.tail = &block
		}
	}
	dst = append(dst, d.sealed...)
	if d.tail != nil {
		dst = append(dst, *d.tail)
	}
	return dst, nil
}

func (d *deliveryIDs) restorePage(raw []byte, first bool) error {
	if first {
		return d.UnmarshalJSON(raw)
	}
	var extra map[string]bool
	if json.Unmarshal(raw, &extra) != nil || len(extra) == 0 || d.values == nil {
		return errBindingHistory
	}
	for id, value := range extra {
		if _, exists := d.values[id]; exists {
			return errBindingHistory
		}
		d.values[id] = value
	}
	return nil
}
