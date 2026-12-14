package caelis

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestPackedCheckpointRoundTrip(t *testing.T) {
	s := fixtureSession(t, nil)
	s.state.packed = true
	s.state.Operations["sent"] = journal{Path: "/sessions/main/prompt", Digest: "original", Outcome: "unknown", Body: json.RawMessage(`{"text":"original"}`)}
	v := s.state.Views["main"]
	for i := 0; i < 2*historyPageItems+7; i++ {
		v.Items = append(v.Items, api.Item{ID: strconv.Itoa(i), Text: "你好 <> &", Status: "completed", Kind: "assistant"})
	}
	v.Items[0].Activity = &api.Activity{Kind: "command", Target: "original"}
	v.Seen["received"] = true
	v.InputScopes = map[string]inputScope{"id": {InstanceID: "before", SessionID: "main", TurnID: "t"}}
	s.state.Views["empty"] = &view{}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	h := s.historyCache["main"]
	if h == nil || len(h.blocks) != 3 {
		t.Fatal("missing packed comparison pages")
	}
	reduced := h.retain(h.cost() - 1)
	if reduced == nil || reduced.body != nil || reduced.cost() >= h.cost() || h.retain(0) != nil {
		t.Fatal("packed history exceeded retention budget")
	}
	s.historyCache["main"] = reduced
	old, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	v.Items[0].Activity.Target = "different"
	v.Items = append(v.Items, api.Item{ID: "tail", Text: "tail"})
	v.Cursor = "new-cursor"
	v.Seen["second"] = true
	v.InputScopes["id"] = inputScope{InstanceID: "after", SessionID: "main", TurnID: "t"}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	fresh := s.historyCache["main"]
	if fresh == nil || len(fresh.blocks) != 3 || &fresh.blocks[1].data[0] != &h.blocks[1].data[0] || &fresh.blocks[0].data[0] == &h.blocks[0].data[0] || &fresh.blocks[2].data[0] == &h.blocks[2].data[0] {
		t.Fatal("changed wrong history blocks")
	}
	restart := New(Options{Directory: filepath.Dir(s.path)})
	if restart.loadErr != nil || len(restart.Snapshot().Items) != len(v.Items) {
		t.Fatal("packed binding did not reopen", restart.loadErr)
	}
	reopened := restart.state
	data := reopened.Views["main"]
	if !reopened.packed || data.InputScopes["id"].InstanceID != "after" || data.Cursor != v.Cursor || !reflect.DeepEqual(data.Items, v.Items) || !reflect.DeepEqual(data.Seen, v.Seen) || reopened.Views["empty"].Items != nil {
		t.Fatal("lost a view, updated history or cursor during restart")
	}
	intent := reopened.Operations["sent"]
	if intent.Digest != "original" || intent.Outcome != "unknown" || !bytes.Equal(intent.Body, s.state.Operations["sent"].Body) {
		t.Fatal("operation receipt changed")
	}
	prior := binding{Views: map[string]*view{}}
	if err := decodeBinding(old, &prior); err != nil || prior.Views["main"].InputScopes["id"].InstanceID != "before" || prior.Views["main"].Items[0].Activity.Target != "original" {
		t.Fatal("earlier checkpoint changed", err)
	}
}

func TestPackedCheckpointIntegrity(t *testing.T) {
	item := api.Item{ID: "one", Text: "message"}
	var encoder historyEncoder
	first, err := encoder.packPage(historyPage{Items: make([]api.Item, historyPageItems)})
	if err != nil {
		t.Fatal(err)
	}
	last, err := encoder.packPage(historyPage{Items: []api.Item{item}})
	if err != nil {
		t.Fatal(err)
	}
	p := &packedHistory{Pages: [][]byte{first.data, last.data}}
	p.Digest = p.digest()
	budget := first.size + last.size - 1
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingSize) {
		t.Fatalf("expansion limit %v", err)
	}
	p.Pages[0], p.Pages[1] = p.Pages[1], p.Pages[0]
	budget = bindingMemoryLimit
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingHistory) {
		t.Fatalf("reordered pages %v", err)
	}
	p.Pages = [][]byte{last.data[:len(last.data)-2]}
	p.Digest = p.digest()
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingHistory) {
		t.Fatalf("truncated stream %v", err)
	}
}

func TestDamagedCheckpointCannotBeExposedOrReplaced(t *testing.T) {
	for _, raw := range []string{
		`{"version":3,"views":{"main":{"packed":{"digest":"invalid","pages":["AA=="]}}},"operations":{"partial":{"outcome":"committed"}},"calls":{}}`,
		`{"version":3,"views":{"missing":null},"operations":{"partial":{}},"calls":{}}`,
		`{"version":2,"views":{"missing":null},"operations":{"partial":{}},"calls":{}}`,
	} {
		s := fixtureSession(t, nil)
		if err := privateWrite(s.path, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(s.path)
		if err != nil {
			t.Fatal(err)
		}
		restart := New(Options{Directory: filepath.Dir(s.path)})
		if restart.loadErr == nil || restart.saveLocked() == nil || len(restart.state.Operations) != 0 || len(restart.Snapshot().Items) != 0 {
			t.Fatal("invalid checkpoint was projected or treated as a usable binding")
		}
		after, err := os.ReadFile(s.path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("damaged checkpoint overwritten", err)
		}
	}
}

func TestInvalidHistoryLeavesPreviousCheckpointUsable(t *testing.T) {
	s := fixtureSession(t, nil)
	s.state.packed = true
	s.state.Views["main"].Cursor = "before"
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	s.state.Views["main"].Cursor = "uncommitted"
	s.state.Views["missing"] = nil
	if err := s.saveLocked(); !errors.Is(err, errBindingHistory) {
		t.Fatal("invalid view saved", err)
	}
	b, err := loadBinding(s.path)
	if err != nil || len(b.Views) != 1 || b.Views["main"].Cursor != "before" {
		t.Fatal("last usable checkpoint lost", err)
	}
}
