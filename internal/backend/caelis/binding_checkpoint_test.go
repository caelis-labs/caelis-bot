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

// Keep the text fast path and its comparator in sync with api.Item. A
// future field has to survive projection and invalidate the encoded page.
func TestBindingPageTracksEveryWireField(t *testing.T) {
	empty := []api.Item{{}}
	for _, field := range reflect.VisibleFields(reflect.TypeFor[api.Item]()) {
		if !field.IsExported() || field.Tag.Get("json") == "-" {
			continue
		}
		t.Run(field.Name, func(t *testing.T) {
			changed := []api.Item{{}}
			v := reflect.ValueOf(&changed[0]).Elem().FieldByIndex(field.Index)
			switch v.Kind() {
			case reflect.Pointer:
				v.Set(reflect.New(v.Type().Elem()))
			case reflect.Slice:
				v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			case reflect.String:
				v.SetString("changed")
			case reflect.Int64:
				v.SetInt(1)
			default:
				t.Fatalf("add coverage for %v", v.Type())
			}
			if samePageItems(empty, changed) || samePageItems(changed, empty) {
				t.Fatal("changed field kept stale bytes")
			}
			want, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(projectItems(changed))
			if err != nil || !bytes.Equal(want, got) {
				t.Fatal("projected field differs from wire data", err)
			}
		})
	}
	if samePageItems(empty, []api.Item{{Artifacts: []api.Artifact{}}}) {
		t.Fatal("required artifacts field lost empty versus null")
	}
}

func TestBindingPlainPagesFollowEditsAndTruncation(t *testing.T) {
	s := fixtureSession(t, nil)
	v := s.state.Views["main"]
	// Exercise the segmented path even for an empty and a nil item slice.
	for i := range 64 {
		v.Seen[strconv.Itoa(i)] = true
	}
	v.InputScopes = map[string]inputScope{"x": {InstanceID: "instance", SessionID: "main", TurnID: "turn"}}
	check := func() *encodedHistory {
		t.Helper()
		if err := s.saveLocked(); err != nil {
			t.Fatal(err)
		}
		got, err := loadBinding(s.path)
		if err != nil {
			t.Fatal(err)
		}
		wantView, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		gotView, err := json.Marshal(got.Views["main"])
		if err != nil || !bytes.Equal(wantView, gotView) || got.packed {
			t.Fatal("reopened V2 view differs from the live view", err)
		}
		h := s.historyCache["main"]
		if h == nil || len(h.blocks) != max(1, (len(v.Items)+historyPageItems-1)/historyPageItems) {
			t.Fatal("incorrect page count")
		}
		return h
	}
	check()
	v.Items = nil
	check()
	v.Items = make([]api.Item, historyPageItems)
	for i := range v.Items {
		v.Items[i] = api.Item{ID: strconv.Itoa(i), Text: "中文>\n{\"items\":["}
	}
	v.Items[0].Artifacts = []api.Artifact{{ID: "first"}}
	full := check()
	before, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.encodeBindingLocked()
	if err != nil {
		t.Fatal(err)
	}
	v.Items = append(v.Items, api.Item{ID: "new page"})
	v.Seen["another"] = true
	next := check()
	if &next.blocks[0].data[0] != &full.blocks[0].data[0] || &next.scopeField[0] != &full.scopeField[0] {
		t.Fatal("tail append re-encoded settled items or scopes")
	}
	v.Items = append(v.Items, make([]api.Item, historyPageItems)...)
	third := check()
	v.Items[0].Artifacts[0].ID = "updated"
	v.Items[2*historyPageItems].Text = "rewritten"
	edited := check()
	if &edited.blocks[1].data[0] != &third.blocks[1].data[0] {
		t.Fatal("edits invalidated intervening page")
	}
	v.InputScopes = nil
	check()
	v.Items = v.Items[:historyPageItems-1]
	check()
	v.Items = []api.Item{}
	check()
	if !bytes.Equal(bytes.Join(held, nil), bytes.TrimSuffix(before, []byte("\n"))) {
		t.Fatal("page change corrupted an in-flight checkpoint")
	}
}

func TestBindingImageOpenerStaysLocalToOnePage(t *testing.T) {
	s := fixtureSession(t, nil)
	v := s.state.Views["main"]
	calls := 0
	source := &api.ChatImageSource{Name: "original", Open: func() (*os.File, error) { calls++; return nil, os.ErrNotExist }}
	v.Items = make([]api.Item, historyPageItems+1)
	v.Items[0].Links = []api.ChatLink{{Destination: "test", Source: source}}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	before := s.historyCache["main"]
	if before == nil || !before.blocks[0].volatile || before.blocks[0].items != nil || calls != 0 {
		t.Fatal("checkpoint retained or opened a local source")
	}
	published := projectItems(v.Items)[0].Links[0].Source
	if published == nil || published == source || published.Open == nil {
		t.Fatal("missing detached opener")
	}
	published.Name = "new name"
	_, _ = published.Open()
	if calls != 1 || source.Name != "original" {
		t.Fatal("published link changed its live source")
	}
	v.Items[0].Links[0].Destination = "new"
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	after := s.historyCache["main"]
	if after == nil || &after.blocks[1].data[0] != &before.blocks[1].data[0] {
		t.Fatal("opener prevented reuse of adjacent page")
	}
	got, err := loadBinding(s.path)
	if err != nil {
		t.Fatal(err)
	}
	link := got.Views["main"].Items[0].Links[0]
	if link.Source != nil || link.Destination != "new" || calls != 1 {
		t.Fatal("local opener persisted or changed link was lost")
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
