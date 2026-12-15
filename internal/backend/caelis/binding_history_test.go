package caelis

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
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
	v.Seen.add("received")
	v.InputScopes = map[string]inputScope{"id": {InstanceID: "before", SessionID: "main", TurnID: "t"}}
	s.state.Views["empty"] = &view{}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	h := s.historyCache["main"]
	if h == nil || len(h.blocks) != 5 {
		t.Fatal("missing packed comparison pages")
	}
	// A new delivery ID changes the seen page, not any transcript page.
	v.Seen.add("added")
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	updated := s.historyCache["main"]
	if &updated.blocks[0].data[0] == &h.blocks[0].data[0] {
		t.Fatal("seen page not replaced")
	}
	for i := 1; i < len(h.blocks); i++ {
		if &updated.blocks[i].data[0] != &h.blocks[i].data[0] {
			t.Fatal("re-encoded unchanged items", i)
		}
	}
	h = updated
	old, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	v.Items[0].Activity.Target = "different"
	v.Items = append(v.Items, api.Item{ID: "tail", Text: "tail"})
	v.Cursor = "new-cursor"
	v.Seen.add("second")
	v.InputScopes["id"] = inputScope{InstanceID: "after", SessionID: "main", TurnID: "t"}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	fresh := s.historyCache["main"]
	if fresh == nil || len(fresh.blocks) != 5 || &fresh.blocks[3].data[0] != &h.blocks[3].data[0] ||
		&fresh.blocks[2].data[0] == &h.blocks[2].data[0] || &fresh.blocks[4].data[0] == &h.blocks[4].data[0] {
		t.Fatal("changed wrong history blocks")
	}
	restart := New(Options{Directory: filepath.Dir(s.path)})
	if restart.loadErr != nil || len(restart.Snapshot().Items) != len(v.Items) {
		t.Fatal("packed binding did not reopen", restart.loadErr)
	}
	reopened := restart.state
	data := reopened.Views["main"]
	if !reopened.packed || data.InputScopes["id"].InstanceID != "after" || data.Cursor != v.Cursor || !reflect.DeepEqual(data.Items, v.Items) || !reflect.DeepEqual(data.Seen.values, v.Seen.values) || reopened.Views["empty"].Items != nil {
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
	p := &packedHistory{IDPages: 1}
	budget := -1
	for _, value := range []any{map[string]bool{"seen": true}, map[string]inputScope{}, make([]api.Item, historyPageItems), []api.Item{item}} {
		b, err := encoder.packPage(value)
		if err != nil {
			t.Fatal(err)
		}
		var page [1][]byte
		if err := json.Unmarshal(b.data, &page); err != nil {
			t.Fatal(err)
		}
		p.Pages = append(p.Pages, page[0])
		budget += b.size
	}
	p.Digest = p.digest()
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingSize) {
		t.Fatalf("expansion limit %v", err)
	}
	p.Pages[2], p.Pages[3] = p.Pages[3], p.Pages[2]
	budget = bindingMemoryLimit
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingHistory) {
		t.Fatalf("reordered pages %v", err)
	}
	p.Digest = p.digest()
	if err := p.restore(&view{}, &budget); !errors.Is(err, errBindingHistory) {
		t.Fatalf("short interior page %v", err)
	}
	p.Pages = [][]byte{p.Pages[0], p.Pages[1], p.Pages[2][:len(p.Pages[2])-2]}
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

// A previously readable V2 binding should move to compressed checkpoints
// through the same write that admits the next input, without a migration
// prompt or a second dispatch. Restart on both sides of that publication.
func TestGrowingBindingUpgradesWithPrompt(t *testing.T) {
	var posts atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/control/v1/sessions/main/prompt" {
			http.NotFound(w, r)
			return
		}
		posts.Add(1)
		writeFixture(w, wire.CommandResult{OperationId: "after", Outcome: "committed", Target: &wire.CommandTarget{TurnId: pointer("next")}})
	})
	seedResidentTurns(s, 1024)
	s.state.Views["main"].Cursor = "original-cursor"
	s.state.Views["main"].Seen.add("earlier")
	if err := privateWrite(s.path, s.state); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(s.path)
	if err != nil || len(old) <= packBindingAfter || len(old) >= 64<<20 {
		t.Fatal("expected a large readable V2 checkpoint", len(old), err)
	}
	restart := func() *Session {
		next := New(Options{Directory: filepath.Dir(s.path)})
		if next.loadErr != nil {
			t.Fatal(next.loadErr)
		}
		next.client, next.connected = s.client, true
		return next
	}
	verify := func(active *Session) {
		t.Helper()
		v := active.state.Views["main"]
		if v == nil || v.Cursor != "original-cursor" || !v.Seen.has("earlier") ||
			!reflect.DeepEqual(v.Items, s.state.Views["main"].Items) || !reflect.DeepEqual(v.InputScopes, s.state.Views["main"].InputScopes) {
			t.Fatal("upgrading or replaying the input changed retained history")
		}
		for id, j := range s.state.Operations {
			if !reflect.DeepEqual(j, active.state.Operations[id]) {
				t.Fatal("lost earlier receipt", id)
			}
		}
	}
	active := restart()
	verify(active)
	unchanged, err := os.ReadFile(s.path)
	if err != nil || !bytes.Equal(old, unchanged) {
		t.Fatal("opening changed the previous checkpoint", err)
	}
	in := api.Submission{ID: "after", Text: "next"}
	for range 2 {
		result, err := active.Submit(t.Context(), in, nil)
		if err != nil || result.Outcome != "accepted" || posts.Load() != 1 {
			t.Fatalf("admission %+v posts=%d err=%v", result, posts.Load(), err)
		}
		active = restart()
		verify(active)
	}
	file, err := os.ReadFile(s.path)
	var header struct{ Version int }
	if err != nil || json.Unmarshal(file, &header) != nil || header.Version != 3 || len(file) >= len(old)/2 {
		t.Fatalf("expected smaller V3 checkpoint: from %d to %d bytes, version=%d, error=%v", len(old), len(file), header.Version, err)
	}
}

func TestPackedCheckpointBoundsLargeTextPages(t *testing.T) {
	s := fixtureSession(t, nil)
	v := s.state.Views["main"]
	// Grow a live V2 binding through the threshold without reopening it.
	if err := s.saveLocked(); err != nil || s.state.packed {
		t.Fatal("small checkpoint", err)
	}
	large := strings.Repeat("x", historyPageText+1)
	for i := 0; i < 5; i++ {
		v.Items = append(v.Items, api.Item{ID: strconv.Itoa(i), Kind: "assistant", Text: large})
	}
	if err := s.saveLocked(); err != nil || !s.state.packed {
		t.Fatal("large checkpoint", err)
	}
	before := s.historyCache["main"]
	if before == nil || len(before.blocks) != 7 {
		t.Fatal("large items did not close their own pages")
	}
	held, err := s.encodeBindingLocked()
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.Join(held, nil)
	v.Seen.add("new")
	v.Items = append(v.Items, api.Item{ID: "new", Kind: "assistant", Text: "next"})
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	after := s.historyCache["main"]
	if after == nil || len(after.blocks) != 8 {
		t.Fatal("new output missing")
	}
	for i := 1; i < len(before.blocks); i++ {
		if &before.blocks[i].data[0] != &after.blocks[i].data[0] {
			t.Fatalf("recompressed old text on page %d", i)
		}
	}
	if !bytes.Equal(original, bytes.Join(held, nil)) {
		t.Fatal("late file writer saw changed bytes")
	}
	b, err := loadBinding(s.path)
	if err != nil || !b.packed || !reflect.DeepEqual(v.Items, b.Views["main"].Items) || !b.Views["main"].Seen.has("new") {
		t.Fatal("reopened checkpoint differs", err)
	}
}

func TestPackedCheckpointNormalizesTextAtPageBoundary(t *testing.T) {
	s := fixtureSession(t, nil)
	s.state.packed = true
	prefix := strings.Repeat("a", historyPageText-2)
	s.state.Views["main"].Items = []api.Item{
		{ID: "first", Text: prefix + "\xff"},
		{ID: "second", Text: "end"},
		{ID: "third", Text: "next"},
	}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	b, err := loadBinding(s.path)
	if err != nil {
		t.Fatal(err)
	}
	got := b.Views["main"].Items
	if len(got) != 3 || got[0].Text != prefix+"\ufffd" || got[1].Text != "end" || got[2].Text != "next" {
		t.Fatal("reopened text differed from the JSON projection")
	}
}
