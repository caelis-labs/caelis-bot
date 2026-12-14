package caelis

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Limit the aggregate encoded history. Additional views still participate
// in every checkpoint, but their temporary bytes can be collected afterwards.
const encodedHistoryBudget = plainBindingLimit

// Cache only expensive transcript fields. A view can change in place between
// checkpoints. Keep detached comparison data so a partially refreshed view,
// an older page or an updated item with the same ID cannot hit stale bytes.
type encodedHistory struct {
	items    []api.Item
	seen     map[string]bool
	scopes   map[string]inputScope
	body     []byte
	blocks   []historyBlock
	expanded int
}

func (c *encodedHistory) matches(v *view) bool {
	return c != nil && (c.seen == nil) == (v.Seen == nil) && maps.Equal(c.seen, v.Seen) && maps.Equal(c.scopes, v.InputScopes) && reflect.DeepEqual(c.items, v.Items)
}

// Encode application.json in a single atomic publication. Runtime
// identities, approval state, cursors and operation receipts always come
// from this checkpoint. Every fragment is produced by encoding/json.
func (s *Session) encodeBindingLocked() ([][]byte, error) {
	parts, size, expanded, err := s.bindingParts(s.state.packed)
	if err != nil {
		return nil, err
	}
	packed := s.state.packed || size > plainBindingLimit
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
	if packed {
		header.Version = 3
	}
	root, err := json.Marshal(struct {
		binding
		Views any `json:"views,omitempty"`
	}{binding: header})
	if err != nil {
		return nil, 0, 0, err
	}
	var encoder historyEncoder
	parts := [][]byte{root[:len(root)-1]}
	expanded := 0
	// The binding and view headers have required fields. Reopen each
	// JSON object only at its final brace, never by searching its values.
	head := []byte(`,"views":{`)
	next := make(map[string]*encodedHistory)
	remaining := encodedHistoryBudget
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
		if !packed && (len(v.Items)+len(v.Seen) < 64 || remaining == 0) {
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
		h := s.historyCache[id]
		if h == nil || h.body == nil || (len(h.blocks) > 0) != packed || !h.matches(v) {
			h, err = encoder.encode(v, h, packed)
			if err != nil {
				return nil, 0, 0, err
			}
			if saved := h.retain(remaining); saved != nil {
				items := projectItems(v.Items)
				if reflect.DeepEqual(items, v.Items) {
					saved.items, saved.seen, saved.scopes = items, maps.Clone(v.Seen), maps.Clone(v.InputScopes)
					next[id] = saved
				}
			}
		} else if saved := h.retain(remaining); saved != nil {
			next[id] = saved
		}
		if next[id] != nil {
			remaining -= next[id].cost()
		}
		expanded += h.expanded
		head = append(head, header[:len(header)-1]...)
		parts = append(parts, append(head, ','), h.body[1:])
		head = nil
	}
	s.historyCache = next
	parts = append(parts, append(head, '}', '}'))
	size := 1 // localstate appends one newline after the JSON document.
	for _, part := range parts {
		size += len(part)
	}
	return parts, size, expanded, nil
}

// Retain compressed pages in preference to their JSON representation.
// The publication may outlive this checkpoint. Never mutate its segments.
func (h *encodedHistory) retain(limit int) *encodedHistory {
	cost := h.cost()
	if cost <= limit {
		return h
	}
	if len(h.blocks) == 0 || cost-len(h.body) > limit {
		return nil
	}
	saved := *h
	saved.body = nil
	return &saved
}

func (h *encodedHistory) cost() int {
	size := len(h.body)
	for _, block := range h.blocks {
		size += len(block.data)
	}
	return size
}
