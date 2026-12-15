package codex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestNativeResidentReadState(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX")
	if binary == "" || os.Getenv("CAELIS_BOT_TEST_CODEX_READ_STATE") != "1" {
		t.Skip("set CAELIS_BOT_TEST_CODEX and CAELIS_BOT_TEST_CODEX_READ_STATE=1 for native read state acceptance")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", root)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_API_KEY", "")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		id := fmt.Sprintf("test-%d", calls.Add(1))
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"type":"response.created","response":{"id":%[1]q,"status":"in_progress","output":[]}}

data: {"type":"response.output_item.done","output_index":0,"item":{"id":%[1]q,"type":"message","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"fixture","annotations":[]}]}}

data: {"type":"response.completed","response":{"id":%[1]q,"status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}

`, id)
	}))
	defer model.Close()
	cfg := fmt.Sprintf("model = \"fixture\"\nmodel_provider = \"fixture\"\n[model_providers.fixture]\nname = \"Local fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nsupports_websockets = false\n", model.URL)
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := &api.ToolConnection{
		Command: exe, Args: []string{"-test.run=^TestDreamMCPHelper$"},
		Env: map[string]string{"CAELIS_BOT_MCP_HELPER": "1", "FIXTURE_AUTH": "synthetic-only"},
	}
	open := func(name string, bot bool) *Session {
		opts := SessionOptions{Binary: binary, Directory: root, StateFile: filepath.Join(root, name+".json")}
		if bot {
			opts.BotTools = tools
		}
		s := NewSession(opts)
		t.Cleanup(func() { _ = s.Close(context.Background()) })
		if err := s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}
	send := func(s *Session, id string) string {
		before := s.ConversationState().TurnKey
		if r := sendSynthetic(t, s, id); r.Outcome != "accepted" {
			t.Fatal(r.Outcome)
		}
		awaitState(t, s, func(v api.Snapshot) bool {
			return v.CanSend && v.Phase == "completed" && before != s.ConversationState().TurnKey
		})
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.lastTurn
	}
	// Seed the same type of unread turn on two separate bindings, with
	// automatic acknowledgement disabled to model a pre-upgrade session.
	seed := func(name string) (string, string) {
		s := open(name, false)
		turn := send(s, "synthetic-"+name)
		s.mu.Lock()
		client, thread := s.client, s.binding.ThreadID
		s.mu.Unlock()
		state := readFixtureWorkerReadState(t, ctx, client, thread)
		if state.FirstUnread == nil || state.FirstUnread.TurnID != turn || state.Revision == "" {
			t.Fatal(name, "missing original unread turn")
		}
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}
		return thread, state.Revision
	}
	other, original := seed("ordinary")
	thread, revision := seed("resident")
	s := open("resident", true)
	s.mu.Lock()
	resumed := s.binding.ThreadID
	socket := strings.TrimPrefix(s.client.retainedSocket(), "unix://")
	s.mu.Unlock()
	if thread != resumed || thread == other || socket == "" {
		t.Fatal("missing original resident binding or private observer endpoint")
	}
	observer, err := Start(ctx, Options{Socket: socket, RequiredSocket: true, Experimental: true})
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	checkRead := func(label string) {
		t.Helper()
		state := readFixtureWorkerReadState(t, ctx, observer, thread)
		// A queued read notification may belong to the previous revision.
		for state.FirstUnread != nil || state.Revision == revision {
			waitForFixtureWorkerRead(t, ctx, observer, thread)
			state = readFixtureWorkerReadState(t, ctx, observer, thread)
		}
		listed := readFixtureWorkerListReceipt(t, ctx, observer, thread)
		if state.Revision == "" || listed.Revision != state.Revision || listed.FirstUnread != nil {
			t.Fatal(label, "missing new read revision in thread/read or thread/list")
		}
		revision = state.Revision
		t.Log(label, "original thread, new revision, firstUnread=null")
	}
	checkRead("resume")
	for _, id := range []string{"resident-1", "resident-2"} {
		send(s, id)
		checkRead(id)
	}
	state := readFixtureWorkerReadState(t, ctx, observer, other)
	if state.FirstUnread == nil || state.Revision != original {
		t.Fatal("ordinary thread changed")
	}
	t.Log("ordinary thread retained its original unread revision")
	if calls.Load() != 4 {
		t.Fatal("unexpected model requests", calls.Load())
	}
}
