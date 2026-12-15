package caelis

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"testing"
)

func TestPackedDeliveryPagesKeepOlderObservations(t *testing.T) {
	s := fixtureSession(t, nil)
	s.state.packed = true
	v := s.state.Views["main"]
	add := func(first, limit int) {
		for i := first; i < limit; i++ {
			v.Seen.add(strconv.Itoa(i))
		}
	}
	save := func() *encodedHistory {
		t.Helper()
		if err := s.saveLocked(); err != nil {
			t.Fatal(err)
		}
		disk, err := loadBinding(s.path)
		if err != nil {
			t.Fatal(err)
		}
		ids := disk.Views["main"].Seen
		if !maps.Equal(ids.values, v.Seen.values) {
			t.Fatal("restored different delivery identities")
		}
		return s.historyCache["main"]
	}
	add(0, deliveryPageSize)
	first := save()
	v.Seen.add("1")
	if save() != first {
		t.Fatal("a duplicate changed history")
	}
	add(deliveryPageSize, deliveryPageSize+1)
	second := save()
	if second.idPages != 2 || &second.blocks[0].data[0] != &first.blocks[0].data[0] ||
		&second.blocks[2].data[0] != &first.blocks[1].data[0] || &second.blocks[3].data[0] != &first.blocks[2].data[0] {
		t.Fatal("a new ID invalidated a sealed page, scope or item")
	}
	parts, err := s.encodeBindingLocked()
	if err != nil {
		t.Fatal(err)
	}
	before := bytes.Join(parts, nil)
	add(deliveryPageSize+1, 2*deliveryPageSize)
	full := save()
	add(2*deliveryPageSize, 2*deliveryPageSize+1)
	third := save()
	if third.idPages != 3 || &full.blocks[1].data[0] != &third.blocks[1].data[0] ||
		!bytes.Equal(before, bytes.Join(parts, nil)) {
		t.Fatal("a later event changed an older publication")
	}
	var doc struct {
		Views map[string]struct{ Packed *packedHistory }
	}
	if err := json.Unmarshal(before, &doc); err != nil {
		t.Fatal(err)
	}
	p := doc.Views["main"].Packed
	p.Pages[1] = p.Pages[0]
	p.Digest = p.digest()
	budget := bindingMemoryLimit
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingHistory) {
		t.Fatalf("duplicate identity across pages: %v", err)
	}
	v.Seen = deliveryIDs{values: maps.Clone(v.Seen.values)}
	delete(v.Seen.values, "0")
	v.Seen.values["new"] = false
	save()
	v.Seen.add("new")
	if save().idPages != 1 || v.Seen.has("0") || !v.Seen.has("new") {
		t.Fatal("replacement or explicit false retained old evidence")
	}
}

// Replays must consult both the sealed IDs and the unfinished page after
// restart. Projection IDs and user-visible text must describe one prefix.
func TestPackedDeliveryReplayAfterRestart(t *testing.T) {
	s := fixtureSession(t, nil)
	s.state.packed = true
	v := s.state.Views["main"]
	apply := func(v *view, id int) { applyEnvelope(v, proseDelivery(id).Events[0]) }
	apply(v, 1)
	for i := 0; i < deliveryPageSize; i++ {
		v.Seen.add("older-" + strconv.Itoa(i))
	}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	apply(v, 2)
	v.Cursor = "second"
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reopened, err := loadBinding(s.path)
	if err != nil {
		t.Fatal(err)
	}
	r := reopened.Views["main"]
	for _, i := range []int{1, 2, 3, 3} {
		apply(r, i)
	}
	if r.Cursor != "second" || len(r.Items) != 1 || r.Items[0].Text != "aaa" {
		t.Fatal("lost or duplicated a replayed chunk")
	}
}
