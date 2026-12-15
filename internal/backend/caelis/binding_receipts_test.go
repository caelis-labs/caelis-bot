package caelis

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestBindingReceiptKeyCoversEveryJournalField(t *testing.T) {
	original := journal{Path: "/prompt", Outcome: "committed"}
	key, ok := original.receiptKey()
	if !ok {
		t.Fatal("simple receipt not retained")
	}
	var check func(journal, []int)
	check = func(j journal, path []int) {
		value := reflect.ValueOf(&j).Elem()
		if len(path) > 0 {
			value = value.FieldByIndex(path)
		}
		for i := 0; i < value.NumField(); i++ {
			changed := j
			index := append(path, i)
			field := reflect.ValueOf(&changed).Elem().FieldByIndex(index)
			switch field.Kind() {
			case reflect.Struct:
				check(changed, index)
				continue
			case reflect.Bool:
				field.SetBool(!field.Bool())
			case reflect.String:
				field.SetString(field.String() + "changed")
			case reflect.Pointer:
				field.Set(reflect.New(field.Type().Elem()))
			case reflect.Slice:
				field.Set(reflect.MakeSlice(field.Type(), 1, 1))
			default:
				t.Fatalf("specify a mutation for %v", value.Type().Field(i).Name)
			}
			if got, ok := changed.receiptKey(); ok && got == key {
				t.Fatalf("%v missing from receipt comparison", value.Type().Field(i).Name)
			}
		}
	}
	check(original, nil)
}

func TestBindingReceiptCheckpointTracksSettlementAndReplacement(t *testing.T) {
	s := fixtureSession(t, nil)
	live := s.state.Operations
	fill := func(prefix string) {
		for i := range receiptBatch {
			id := fmt.Sprintf("%s-%d", prefix, i)
			live[id] = journal{Path: "/prompt", Outcome: "committed", TurnID: id}
		}
	}
	fill("base")
	pending := &pendingInput{VisibleIDs: []string{"old"}}
	live["intent"] = journal{Outcome: "unknown", PendingInput: pending, Body: json.RawMessage(`{"message":"x"}`)}
	check := func() [][]byte {
		t.Helper()
		want, err := json.Marshal(s.state)
		if err != nil {
			t.Fatal(err)
		}
		parts, err := s.encodeBindingLocked()
		if err != nil {
			t.Fatal(err)
		}
		var expected, actual any
		if json.Unmarshal(want, &expected) != nil || json.Unmarshal(bytes.Join(parts, nil), &actual) != nil || !reflect.DeepEqual(expected, actual) {
			t.Fatal("checkpoint differs from live state")
		}
		return parts
	}
	held := check()
	stored := bytes.Join(held, nil)
	base := s.receiptCache.blocks[0].data
	if len(base) == 0 {
		t.Fatal("receipt batch missing")
	}
	pending.VisibleIDs[0] = "new"
	live["new"] = journal{Outcome: "accepted", TurnID: "ok"}
	check()
	if &s.receiptCache.blocks[0].data[0] != &base[0] {
		t.Fatal("adding a receipt discarded the unchanged batch")
	}
	live["base-9"] = journal{Outcome: "accepted", TurnID: "changed"}
	check()
	delete(live, "base-8")
	live["replacement"] = journal{Outcome: "committed", Path: "renamed"}
	check()
	live["intent"] = journal{Outcome: "accepted", TurnID: "resolved"}
	fill("batch")
	check()
	if len(s.receiptCache.settled) != len(live) {
		t.Fatal("newly settled batch not retained")
	}
	live["base-2"] = journal{Outcome: "unknown", Body: json.RawMessage("{")}
	if _, err := s.encodeBindingLocked(); err == nil {
		t.Fatal("damaged operation was replaced by a cached success")
	}
	delete(live, "base-2")
	check()
	if !bytes.Equal(stored, bytes.Join(held, nil)) {
		t.Fatal("a later checkpoint changed previously published bytes")
	}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reopened, err := loadBinding(s.path)
	if err != nil || !reflect.DeepEqual(reopened.Operations, live) {
		t.Fatalf("reopened receipts differ: %v", err)
	}
}

func TestPackedReceiptGroupsAreDisjointAndComplete(t *testing.T) {
	s := fixtureSession(t, nil)
	seedResidentTurns(s, receiptBatch)
	s.state.packed = true
	live := s.state.Operations
	live["unknown"] = journal{Path: "/sessions/main/prompt", Outcome: "unknown", PendingInput: &pendingInput{VisibleIDs: []string{"one"}}}
	check := func() []byte {
		t.Helper()
		parts, err := s.encodeBindingLocked()
		if err != nil {
			t.Fatal(err)
		}
		raw := bytes.Join(parts, nil)
		var got binding
		if err := decodeBinding(raw, &got); err != nil || !reflect.DeepEqual(got.Operations, live) {
			t.Fatalf("operation round trip: %v", err)
		}
		return raw
	}
	raw := check()
	var disk struct {
		Operations     map[string]journal
		Settled        [][]byte
		OperationCount int
	}
	if json.Unmarshal(raw, &disk) != nil || len(disk.Settled) == 0 || len(disk.Operations) != 1 || disk.Operations["unknown"].PendingInput == nil {
		t.Fatal("lost live or settled receipts")
	}
	first := s.receiptCache.version
	live["unknown"].PendingInput.VisibleIDs[0] = "two"
	check()
	if next := s.receiptCache.version; next.batch != first.batch || next.live == first.live {
		t.Fatal("live update changed immutable batch or reused stale correlation")
	}
	for i := range receiptBatch {
		id := fmt.Sprintf("more-%d", i)
		live[id] = journal{Path: "/sessions/main/prompt", TurnID: id, Outcome: "committed"}
	}
	check()
	if len(s.receiptCache.blocks) != 2 || &s.receiptCache.blocks[0].data[0] != first.batch {
		t.Fatal("a new group rewrote an earlier receipt page")
	}
	first = s.receiptCache.version
	delete(live, "original-0")
	live["another"] = journal{Path: "/sessions/main/prompt", TurnID: "replacement", Outcome: "accepted"}
	check()
	if s.receiptCache.version.batch == first.batch {
		t.Fatal("same-sized replacement retained the old receipt group")
	}
	live["original-1"] = journal{Outcome: "unknown", Body: json.RawMessage("{")}
	if _, err := s.encodeBindingLocked(); err == nil {
		t.Fatal("changed receipt hidden by old group")
	}
	reject := func(count *int, sealed [][]byte, budget int, cause error) {
		t.Helper()
		b := binding{Operations: map[string]journal{"unknown": disk.Operations["unknown"]}}
		if err := restoreReceipts(&b, count, sealed, &budget); !errors.Is(err, cause) {
			t.Fatalf("want %v, got %v", cause, err)
		}
	}
	reject(nil, disk.Settled, bindingMemoryLimit, errBindingHistory)
	reject(&disk.OperationCount, nil, bindingMemoryLimit, errBindingHistory)
	reject(&disk.OperationCount, [][]byte{disk.Settled[0][:len(disk.Settled[0])-1]}, bindingMemoryLimit, errBindingHistory)
	reject(&disk.OperationCount, disk.Settled, 1, errBindingSize)
	// A matching count cannot authorize a duplicate or a pending receipt
	// masquerading as part of the settled group.
	var encoder historyEncoder
	for id, j := range map[string]journal{"unknown": {Outcome: "committed"}, "unsent": {Outcome: "unknown"}} {
		block, err := encoder.packPage(map[string]journal{id: j})
		if err != nil {
			t.Fatal(err)
		}
		var group [1][]byte
		if err := json.Unmarshal(block.data, &group); err != nil {
			t.Fatal(err)
		}
		reject(pointer(2), group[:], bindingMemoryLimit, errBindingHistory)
	}
}

// Use adjacent batch sizes and small entries to measure
// the journal independently of item history and the operating system.
func BenchmarkSettledReceiptCheckpoint(b *testing.B) {
	for _, n := range []int{8192, 32768, 32769, 65536} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := fixtureSession(b, nil)
			s.state.packed = true
			for i := range n {
				id := fmt.Sprint("prompt-", i)
				s.state.Operations[id] = journal{Path: "/sessions/main/prompt", Outcome: "committed", TurnID: id, Digest: digest([]byte(id))}
			}
			if _, err := s.encodeBindingLocked(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				s.state.Views["main"].Cursor = fmt.Sprint(i)
				if _, err := s.encodeBindingLocked(); err != nil {
					b.Fatal(err)
				}
				if len(s.receiptCache.settled) != n {
					b.Fatal("discarded settled receipts")
				}
			}
		})
	}
}
