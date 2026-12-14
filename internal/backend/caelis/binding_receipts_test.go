package caelis

import (
	"bytes"
	"encoding/json"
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
	base := s.receiptCache.body
	if len(base) == 0 {
		t.Fatal("receipt batch missing")
	}
	pending.VisibleIDs[0] = "new"
	live["new"] = journal{Outcome: "accepted", TurnID: "ok"}
	check()
	if &s.receiptCache.body[0] != &base[0] {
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
