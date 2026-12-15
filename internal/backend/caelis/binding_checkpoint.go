package caelis

import (
	"encoding/json"
	"maps"
	"slices"
)

// Cache only expensive transcript fields. A view can change in place between
// checkpoints. Keep detached comparison data so a partially refreshed view,
// an older page or an updated item with the same ID cannot hit stale bytes.
type encodedHistory struct {
	projected  *projectedTranscript
	seen       map[string]bool
	idPages    int
	scopes     map[string]inputScope
	scopeField []byte
	body       []byte
	blocks     []historyBlock
	expanded   int
	packed     bool
}

// Encode application.json in a single atomic publication. Runtime
// identities, approval state, cursors and operation receipts always come
// from this checkpoint. Every fragment is produced by encoding/json.
func (s *Session) encodeBindingLocked() ([][]byte, error) {
	parts, size, expanded, err := s.bindingParts(s.state.packed)
	if err != nil {
		return nil, err
	}
	packed := s.state.packed || size > packBindingAfter
	if !s.state.packed && packed {
		parts, size, expanded, err = s.bindingParts(true)
		if err != nil {
			return nil, err
		}
	}
	if size > bindingFileLimit || size+expanded > bindingMemoryLimit {
		return nil, errBindingSize
	}
	s.state.packed = packed
	return parts, nil
}

func (s *Session) bindingParts(packed bool) ([][]byte, int, int, error) {
	header := s.state
	var encoder historyEncoder
	var packer *historyEncoder
	var count *int
	if packed {
		header.Version = 3
		packer = &encoder
		count = pointer(len(header.Operations))
	}
	root, err := json.Marshal(struct {
		OperationCount *int `json:"operationCount,omitempty"`
		binding
		Views      any `json:"views,omitempty"`
		Operations any `json:"operations,omitempty"`
	}{binding: header, OperationCount: count})
	if err != nil {
		return nil, 0, 0, err
	}
	parts, err := s.receiptCache.appendTo([][]byte{append(root[:len(root)-1], `,"operations":`...)}, header.Operations, packer)
	if err != nil {
		return nil, 0, 0, err
	}
	expanded := s.receiptCache.expanded
	// The binding and view headers have required fields. Reopen each
	// JSON object only at its final brace, never by searching its values.
	head := []byte(`,"views":{`)
	next := make(map[string]*encodedHistory)
	for i, id := range slices.Sorted(maps.Keys(s.state.Views)) {
		if i > 0 {
			head = append(head, ',')
		}
		key, _ := json.Marshal(id)
		head = append(head, key...)
		head = append(head, ':')
		v := s.state.Views[id]
		// Avoid caching small views where copying is cheaper than comparing.
		if v == nil {
			return nil, 0, 0, errBindingHistory
		}
		if !packed && len(v.Items)+len(v.Seen.values) < 64 {
			small, err := json.Marshal(v)
			if err != nil {
				return nil, 0, 0, err
			}
			head = append(head, small...)
			continue
		}
		header, err := json.Marshal(struct {
			*view
			Items       any `json:"items,omitempty"`
			Seen        any `json:"seen,omitempty"`
			InputScopes any `json:"inputScopes,omitempty"`
		}{view: v})
		if err != nil {
			return nil, 0, 0, err
		}
		h, err := encoder.encode(v, s.historyCache[id], packed)
		if err != nil {
			return nil, 0, 0, err
		}
		next[id] = h
		expanded += h.expanded
		head = append(head, header[:len(header)-1]...)
		parts = h.appendTo(parts, head)
		head = nil
	}
	parts = append(parts, append(head, '}', '}'))
	size := 1 // localstate appends one newline after the JSON document.
	for _, part := range parts {
		size += len(part)
	}
	// Retain only segments from a bounded document. Each encoded block
	// points at the bytes sent to the writer, never a second copy of them.
	if size <= bindingFileLimit && size+expanded <= bindingMemoryLimit {
		s.historyCache = next
	} else {
		s.receiptCache = encodedReceipts{}
	}
	return parts, size, expanded, nil
}
