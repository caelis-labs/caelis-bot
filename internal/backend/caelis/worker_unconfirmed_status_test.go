package caelis

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestWorkerUnconfirmedStatusLifecycleAndRecovery(t *testing.T) {
	t.Run("normal completion", func(t *testing.T) {
		var active atomic.Bool
		active.Store(true)
		s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /api/control/v1/sessions/work/state":
				status := "completed"
				if active.Load() {
					status = "working"
				}
				writeFixture(w, wire.SessionState{
					SessionId: "work",
					Run:       wire.RunState{TurnId: pointer("turn-1"), Status: &status, Active: pointer(active.Load())},
				})
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			}
		})
		addServiceWorker(s, "task", "work", nativeWorkHead("turn-1"))
		root := t.TempDir()
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.ReadTask(t.Context(), "task"); err != nil {
			t.Fatal(err)
		}
		if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 || page.Reserved != 0 {
			t.Fatalf("running worker miscounted: page=%+v err=%v", page, err)
		}
		active.Store(false)
		got, err := m.ReadTask(t.Context(), "task")
		if err != nil || got.Status != "completed" {
			t.Fatalf("completed worker = %+v, %v", got, err)
		}
		if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 0 || page.Reserved != 0 {
			t.Fatalf("completed worker still active: page=%+v err=%v", page, err)
		}
		m.ObserveChatWorkers(nil, nil)
		statuses, _ := m.WorkerChatStatuses()
		if statuses["task"] != "completed" {
			t.Fatalf("chat worker status = %q, want completed", statuses["task"])
		}
	})

	t.Run("disconnect and process exit stop pretending running without losing receipts", func(t *testing.T) {
		var failReads atomic.Bool
		var active atomic.Bool
		active.Store(true)
		var stateReads, posts atomic.Int32
		s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				posts.Add(1)
				t.Errorf("unexpected mutation %s %s", r.Method, r.URL.Path)
				http.Error(w, "unexpected mutation", http.StatusInternalServerError)
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/api/control/v1/sessions/work/state" {
				stateReads.Add(1)
				if failReads.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				status := "working"
				if !active.Load() {
					status = "completed"
				}
				writeFixture(w, wire.SessionState{
					SessionId: "work",
					Run:       wire.RunState{TurnId: pointer("turn-1"), HandleId: pointer("h"), RunId: pointer("r-1"), Status: &status, Active: pointer(active.Load())},
				})
				return
			}
			http.NotFound(w, r)
		})
		ws := canonicalWorkspace(t)
		addServiceWorker(s, "task", "work", nativeWorkHead("turn-1"))
		s.mu.Lock()
		w := s.state.Workers["task"]
		w.PromptID = "original-prompt"
		w.Task.Workspace = ws
		w.Activity = "active"
		s.state.Workers["task"] = w
		s.state.Operations["original-prompt"] = journal{Path: "/sessions/work/prompt", Outcome: "accepted", TurnID: "turn-1"}
		s.mu.Unlock()

		root := t.TempDir()
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 || page.Reserved != 0 {
			t.Fatalf("precondition running = %+v err=%v", page, err)
		}

		// Simulate stream drop / host exit while the original owner is unreachable.
		failReads.Store(true)
		s.mu.Lock()
		s.observeWorkerActivityLocked("work", wire.SessionState{})
		s.mu.Unlock()

		if ws := s.WorkStates(); len(ws) != 1 || ws[0].Task.Status != "unknown" || ws[0].Task.Outcome != "accepted" || ws[0].Activity != "" {
			t.Fatalf("stream loss kept stale running state: %+v", ws)
		}
		if err := m.RefreshWatchlist(); err != nil {
			t.Fatal(err)
		}
		if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 0 || page.Reserved != 1 {
			t.Fatalf("unconfirmed worker still counted as running: page=%+v err=%v", page, err)
		}
		if previews := m.TaskPreviews(); len(previews) != 1 || previews[0].Status != "unknown" {
			t.Fatalf("task preview kept running status: %+v", previews)
		}
		m.ObserveChatWorkers(nil, nil)
		if statuses, _ := m.WorkerChatStatuses(); statuses["task"] != "" {
			t.Fatalf("chat worker status kept active after disconnect: %v", statuses)
		}

		// Unknown status must block replaying or issuing a new mutation.
		if _, err := s.SendWork(authorizedWorkerCall(t.Context(), s), api.TaskMessage{ID: "task", RequestID: "new-input", Prompt: "retry"}); err == nil || posts.Load() != 0 {
			t.Fatalf("unconfirmed worker accepted new write: err=%v posts=%d", err, posts.Load())
		}

		// Explicit owner read failure keeps unknown status and preserves receipts.
		if got, err := s.ReadWork(t.Context(), "task"); err == nil || got.Status != "unknown" || got.Outcome != "accepted" {
			t.Fatalf("failed ReadWork misclassified state: task=%+v err=%v", got, err)
		}
		if op := s.state.Operations["original-prompt"]; op.Outcome != "accepted" || op.TurnID != "turn-1" {
			t.Fatalf("original receipt lost: %+v", op)
		}

		// When the original owner is reachable again and still active, restore working
		// without misclassifying a genuinely running task as failed.
		failReads.Store(false)
		if got, err := s.ReadWork(t.Context(), "task"); err != nil || got.Status != "working" || s.WorkStates()[0].Activity != "active" {
			t.Fatalf("live active owner did not recover to working: task=%+v err=%v states=%+v", got, err, s.WorkStates())
		}

		// Simulate connection drop (s.connected = false) without clearing cached Run.Active.
		s.mu.Lock()
		s.connected = false
		s.mu.Unlock()
		if got := s.WorkStates()[0]; got.Task.Status != "unknown" || got.Activity != "" || got.Task.Outcome != "accepted" {
			t.Fatalf("disconnected session still projected working: %+v", got)
		}

		// Reconnect and allow clearing the unconfirmed preview card while preserving history.
		s.mu.Lock()
		s.connected = true
		s.observeWorkerActivityLocked("work", wire.SessionState{})
		s.mu.Unlock()
		if err := m.RefreshWatchlist(); err != nil {
			t.Fatal(err)
		}
		if err := m.ClearTasks(); err != nil {
			t.Fatal(err)
		}
		if len(m.TaskPreviews()) != 0 {
			t.Fatalf("clear did not dismiss unconfirmed preview card: %+v", m.TaskPreviews())
		}
		if len(m.ListTasks()) != 1 || m.ListTasks()[0].Status != "unknown" {
			t.Fatalf("clear erased original task history: %+v", m.ListTasks())
		}

		// Original owner finishes cleanly; explicit read settles completed.
		active.Store(false)
		if got, err := m.ReadTask(t.Context(), "task"); err != nil || got.Status != "completed" {
			t.Fatalf("recovered task did not settle completed: task=%+v err=%v", got, err)
		}
		if stateReads.Load() < 3 || posts.Load() != 0 {
			t.Fatalf("unexpected traffic: reads=%d posts=%d", stateReads.Load(), posts.Load())
		}
	})

	t.Run("refreshWorker failure marks active worker unconfirmed", func(t *testing.T) {
		var calls atomic.Int32
		s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/control/v1/sessions/work/state" {
				calls.Add(1)
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			http.NotFound(w, r)
		})
		addServiceWorker(s, "task", "work", nativeWorkHead("turn-1"))
		s.mu.Lock()
		w := s.state.Workers["task"]
		w.Activity = "active"
		s.state.Workers["task"] = w
		s.mu.Unlock()

		if err := s.refreshWorker(t.Context(), s.client, "task"); err == nil {
			t.Fatal("expected refreshWorker error")
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 read, got %d", calls.Load())
		}
		if got := s.WorkStates()[0]; got.Task.Status != "unknown" || got.Activity != "" || got.Task.Outcome != "accepted" {
			t.Fatalf("refresh failure kept worker running: %+v", got)
		}
	})
}

func TestWorkerAttachmentAndA2UIDeliveryWithUnknownReceipt(t *testing.T) {
	ws, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inputFile := filepath.Join(t.TempDir(), "notes.csv")
	inputBytes := []byte("name,value\na,1\n")
	if err := os.WriteFile(inputFile, inputBytes, 0600); err != nil {
		t.Fatal(err)
	}
	reportBytes := []byte("delivery ok")
	cardBytes := []byte(`root = Text("Local delivery")`)
	if err := os.WriteFile(filepath.Join(ws, "report.txt"), reportBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "result.a2ui"), cardBytes, 0600); err != nil {
		t.Fatal(err)
	}

	var posts atomic.Int32
	var created atomic.Int32
	var promptBody atomic.Value
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/control/v1/sessions":
			created.Add(1)
			writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "committed", SessionId: pointer("work")})
		case r.Method == http.MethodGet && r.URL.Path == "/api/control/v1/sessions/work/state":
			writeFixture(w, wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), Active: pointer(false), TurnId: pointer("turn-1")}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/control/v1/sessions/work/configuration":
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/control/v1/sessions/work/prompt":
			var req wire.PromptRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			promptBody.Store(req)
			if posts.Add(1) == 1 {
				drop(w) // Simulate connection drop / unknown outcome after dispatch.
				return
			}
			writeFixture(w, wire.CommandResult{OperationId: r.Header.Get("Idempotency-Key"), Outcome: "accepted"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/control/v1/operations/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/api/control/v1/sessions/work/reconnect":
			reply := "Delivered [report](report.txt) and [card](result.a2ui)"
			workerHistoryFrames(w, []wire.Envelope{
				workerHistoryMessage("u1", "turn-1", "user_message_chunk", "attach", true),
				workerHistoryMessage("a1", "turn-1", "agent_message_chunk", reply, true),
				workerHistoryMessage("p1", "turn-2", "agent_message_chunk", "[pending](report.txt)", false),
			}, "")
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})

	start := api.WorkStart{
		ID:        "task-attach",
		Workspace: ws,
		TaskStart: api.TaskStart{
			RequestID: "attach-start-1",
			Title:     "本地附件和 A2UI 路径交付",
			Prompt:    "Verify local attachment and A2UI delivery.",
			Files:     []api.InputFile{{Name: "notes.csv", Path: inputFile}},
		},
	}
	root := t.TempDir()
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.StartWork(authorizedWorkerCall(t.Context(), s), start)
	if err == nil || task.Status != "unknown" || task.Outcome != "unknown" {
		t.Fatalf("lost prompt response should remain unknown: task=%+v err=%v", task, err)
	}
	if created.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("expected 1 create and 1 prompt, got creates=%d posts=%d", created.Load(), posts.Load())
	}
	if err := m.RefreshWatchlist(); err != nil {
		t.Fatal(err)
	}
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 0 || page.Reserved != 1 {
		t.Fatalf("unknown attachment start miscounted: page=%+v err=%v", page, err)
	}
	if previews := m.TaskPreviews(); len(previews) != 1 || previews[0].Status != "unknown" {
		t.Fatalf("unknown attachment start preview = %+v", previews)
	}

	// Retrying StartWork with the same request must not replay create/prompt.
	if _, err := s.StartWork(authorizedWorkerCall(t.Context(), s), start); err != nil {
		t.Fatal(err)
	}
	if created.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("StartWork replayed unknown write: creates=%d posts=%d", created.Load(), posts.Load())
	}

	// Verify completed assistant citations deliver both report.txt and result.a2ui
	// while pending assistant output cannot authorize file reads.
	messages, err := s.ReadWorkConversation(t.Context(), "task-attach")
	if err != nil || len(messages) != 2 {
		t.Fatalf("ReadWorkConversation = %+v err=%v", messages, err)
	}
	delivered := messages[1]
	if len(delivered.Artifacts) != 2 {
		t.Fatalf("expected 2 delivered artifacts (report.txt and result.a2ui), got %+v", delivered.Artifacts)
	}
	wantByName := map[string][]byte{"report.txt": reportBytes, "result.a2ui": cardBytes}
	for _, artifact := range delivered.Artifacts {
		want, ok := wantByName[artifact.Name]
		if !ok {
			t.Fatalf("unexpected artifact %+v", artifact)
		}
		got, err := s.ReadWorkFile(t.Context(), "task-attach", artifact.ID)
		if err != nil || !bytes.Equal(got.Data, want) {
			t.Fatalf("ReadWorkFile(%s) = %q err=%v", artifact.Name, got.Data, err)
		}
	}
	req := promptBody.Load().(wire.PromptRequest)
	foundNote := false
	for _, part := range req.ContentParts {
		if part.Type == "text" && strings.Contains(value(part.Text), "notes.csv") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatalf("staged CSV attachment reference missing from prompt parts: %+v", req.ContentParts)
	}
}
