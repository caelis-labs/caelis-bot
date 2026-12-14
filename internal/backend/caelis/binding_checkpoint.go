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
const encodedHistoryBudget = 32 << 20

// Cache only expensive transcript fields. A view can change in place between
// checkpoints. Keep detached comparison data so a partially refreshed view,
// an older page or an updated item with the same ID cannot hit stale bytes.
type encodedHistory struct {
	items []api.Item
	seen  map[string]bool
	body  []byte
}

func (c *encodedHistory) matches(v *view) bool {
	return c != nil && (c.seen == nil) == (v.Seen == nil) && maps.Equal(c.seen, v.Seen) && reflect.DeepEqual(c.items, v.Items)
}

// Encode the same application.json in a single atomic publication. Runtime
// identities, approval state, cursors and operation receipts always come
// from this checkpoint. Every fragment is produced by encoding/json.
func (s *Session) encodeBindingLocked() ([][]byte, error) {
	if s.state.Views == nil {
		raw, err := json.Marshal(s.state)
		return [][]byte{raw}, err
	}
	root, err := json.Marshal(struct {
		binding
		Views any `json:"views,omitempty"`
	}{binding: s.state})
	if err != nil {
		return nil, err
	}
	var parts [][]byte
	// The binding and view headers have required fields. Reopen each
	// JSON object only at its final brace, never by searching its values.
	head := append(root[:len(root)-1], `,"views":{`...)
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
		if v == nil || len(v.Items)+len(v.Seen) < 64 || remaining == 0 {
			small, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			head = append(head, small...)
			continue
		}
		header, err := json.Marshal(struct {
			*view
			Items any `json:"items,omitempty"`
			Seen  any `json:"seen,omitempty"`
		}{view: v})
		if err != nil {
			return nil, err
		}
		h := s.historyCache[id]
		if !h.matches(v) {
			body, err := json.Marshal(struct {
				Items []api.Item      `json:"items"`
				Seen  map[string]bool `json:"seen"`
			}{v.Items, v.Seen})
			if err != nil {
				return nil, err
			}
			h = &encodedHistory{body: body}
			// Only reuse a lossless detached copy. Host-only fields and
			// non-nil empty slices may differ from the public projection.
			if len(body) <= remaining {
				items := projectItems(v.Items)
				if reflect.DeepEqual(items, v.Items) {
					h.items, h.seen = items, maps.Clone(v.Seen)
					next[id] = h
				}
			}
		} else if len(h.body) <= remaining {
			next[id] = h
		}
		if next[id] != nil {
			remaining -= len(h.body)
		}
		head = append(head, header[:len(header)-1]...)
		parts = append(parts, append(head, ','), h.body[1:])
		head = nil
	}
	s.historyCache = next
	return append(parts, append(head, '}', '}')), nil
}
