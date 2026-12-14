package caelis

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestBindingCheckpointMatchesFreshDocument(t *testing.T) {
	s := fixtureSession(t, nil)
	id := "w<\n\"views\":{🐈"
	v := &view{Items: []api.Item{
		{ID: "text", Kind: "assistant", Text: strings.Repeat("\"}\n{<script>测试", 1000)},
		{ID: "rich", Kind: "tool", Activity: &api.Activity{Kind: "command", Target: "one"}, Artifacts: []api.Artifact{{ID: "one", Name: "result"}}},
	}, Seen: map[string]bool{}, State: wire.SessionState{SessionId: id}}
	for i := 0; i < 200; i++ {
		v.Seen[strconv.Itoa(i)] = true
	}
	s.state.Views[id] = v
	s.state.Views["past"] = &view{Items: []api.Item{}, Seen: map[string]bool{}}
	check := func() []byte {
		t.Helper()
		want, err := json.Marshal(s.state)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.saveLocked(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(s.path)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if json.Unmarshal(want, &a) != nil || json.Unmarshal(got, &b) != nil || !reflect.DeepEqual(a, b) {
			t.Fatal("stored checkpoint differs from canonical JSON")
		}
		return got
	}
	stored := check()
	initial := s.historyCache[id]
	if initial == nil {
		t.Fatal("unchanged transcript was not retained")
	}
	old, err := s.encodeBindingLocked()
	if err != nil {
		t.Fatal(err)
	}
	v.Cursor = "fresh"
	v.ApprovalDirty = true
	s.state.Operations["intent"] = journal{Body: json.RawMessage(`{"text":"a"}`), Outcome: "unknown"}
	check()
	if s.historyCache[id] != initial {
		t.Fatal("head update replaced identical history")
	}
	v.Items[1].Activity.Target = "two"
	v.Items[1].Artifacts[0].Name = "updated"
	check()
	if s.historyCache[id] == initial {
		t.Fatal("rich mutation hit stale cache")
	}
	v.InputScopes = map[string]inputScope{"id": {InstanceID: "first", SessionID: id, TurnID: "turn"}}
	check()
	v.InputScopes["id"] = inputScope{InstanceID: "next", SessionID: id, TurnID: "turn"}
	check()
	v.Items[0].Text = "rewritten"
	check()
	delete(v.Seen, "1")
	v.Seen["x"] = true
	check()
	if !bytes.Equal(bytes.Join(old, nil), bytes.TrimSuffix(stored, []byte("\n"))) {
		t.Fatal("older in-flight writer observed later mutation")
	}
	reopened, err := loadBinding(s.path)
	if err != nil || reopened.Views[id].Cursor != "fresh" || !reopened.Views[id].Seen["x"] || reopened.Operations["intent"].Outcome != "unknown" {
		t.Fatal("cannot reopen latest binding", err)
	}
	delete(s.state.Views, id)
	check()
	if len(s.historyCache) != 0 {
		t.Fatal("detached history retained")
	}
}

func TestBindingCheckpointRefusesEncodingFailure(t *testing.T) {
	s := fixtureSession(t, nil)
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	s.state.Operations["intent"] = journal{Body: json.RawMessage("{")}
	if err := s.saveBindingLocked(localstate.SubmissionWriter(t.Context())); err == nil {
		t.Fatal("invalid journal replaced the checkpoint")
	}
	after, err := os.ReadFile(s.path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("last good checkpoint changed", err)
	}
}
