package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// The model endpoint holds the original Worker until its acceptance has been
// checked. The real Host owns the Session, native Turn and receipt.
func TestNativeWorkerFailureRecovery(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_BINARY") == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for native Worker acceptance")
	}
	for _, tc := range []struct {
		name               string
		offline, delivered bool
		notices            int
	}{
		{"saved", false, false, 1},
		{"already read", false, true, 0},
		{"missed lifecycle", true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkNativeWorkerRecovery(t, tc.offline, tc.delivered, tc.notices)
		})
	}
}

func checkNativeWorkerRecovery(t *testing.T, offline, delivered bool, notices int) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	started, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	var executions atomic.Int32
	model := &compactionHTTPModel{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("CASE_FAILURE_527")) {
			if executions.Add(1) == 1 {
				close(started)
			}
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"fixture failure"}}`, 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		model.serve(w, r)
	}))
	defer server.Close()
	defer release()
	h := newConfiguredCompactionProcess(t, ctx, compactionFixtureConfig(server.URL, false))
	selector := compactionModelSelector(t, ctx, h.host, "native-fixture")
	s := h.session(t, ctx, selector)
	s.mu.Lock()
	s.workExecution = api.WorkExecutionSettings{Model: selector}
	s.mu.Unlock()
	open := func() (*tasks.Manager, *bot.Runtime) {
		r, err := bot.NewForRuntime(filepath.Join(h.root, "bot.json"), "caelis", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.BindEngine(s)
		m, err := tasks.Open(filepath.Join(h.root, "tasks.json"), filepath.Join(h.root, "Tasks"), "caelis", s, r, s.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ConfigureTasks(m, m); err != nil {
			t.Fatal(err)
		}
		return m, r
	}
	m, _ := open()
	file := filepath.Join(h.root, "fixture.txt")
	if err := os.WriteFile(file, []byte("fixture only"), 0600); err != nil {
		t.Fatal(err)
	}
	start := api.TaskStart{RequestID: "original-start", Prompt: "CASE_FAILURE_527", Title: "Synthetic failure", Files: []api.InputFile{{Path: file, Name: "fixture.txt"}}}
	call := api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "caelis", CaelisMCP: true, CallID: start.RequestID})
	task, err := m.StartTask(call, start)
	if err != nil || task.Outcome != "accepted" {
		t.Fatal("admission", task.Status, task.Outcome, err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	receipt, err := m.ReconcileTaskRequest(ctx, task.ID, start.RequestID)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal("receipt", receipt.Outcome, err)
	}
	s.mu.Lock()
	w := s.state.Workers[task.ID]
	turn := s.state.Operations[w.PromptID].TurnID
	s.mu.Unlock()
	sid := w.Binding.SessionId
	if turn == "" || sid == "" {
		t.Fatal("missing original native target")
	}
	wait := func(ready func() bool) {
		t.Helper()
		for {
			s.mu.Lock()
			ok, changed := ready(), s.changed
			s.mu.Unlock()
			if ok {
				return
			}
			select {
			case <-changed:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	wait(func() bool { return s.state.Views[sid] != nil && s.state.Views[sid].CommandCaughtUp })
	if offline {
		closeNativeFixture(t, s)
		// A separate reader proves the native failure while Bot is offline.
		// It never supplies this proof to the reopened Bot.
		witnessOfflineFailure(t, ctx, h.host, sid, turn, release)
	} else {
		release()
		wait(func() bool { return s.state.Views[sid].Turns[turn] == "failed" })
		closeNativeFixture(t, s)
	}
	h.stop(t)
	h.start(t, ctx)
	s = h.session(t, ctx, selector)
	wait(func() bool { return s.state.Views[sid] != nil && s.state.Views[sid].CommandCaughtUp })
	m, r := open()
	receipt, err = m.ReconcileTaskRequest(ctx, task.ID, start.RequestID)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal("lost admission after restart", err)
	}
	result := r.CallTool(ctx, "bot_tasks", []byte(fmt.Sprintf(`{"request":{"type":"read","task":%q,"view":"full"}}`, task.ID)))
	data, _ := result.StructuredContent["data"].(map[string]any)
	messages, _ := data["messages"].([]api.TaskConversationMessage)
	states := s.WorkStates()
	if result.IsError || len(messages) != 1 || messages[0].Role != "user" || len(states) != 1 || states[0].ExecutionKey != turn {
		t.Fatalf("after restart: read error=%t messages=%d worker states=%d", result.IsError, len(messages), len(states))
	}
	if offline {
		if data["status"] != "pending" || result.OnDelivery != nil || states[0].Task.Failure != nil {
			t.Fatal("unobserved failure gained authority", data["status"])
		}
		next, err := m.SendTask(call, api.TaskMessage{ID: task.ID, RequestID: "explicit-continuation", Prompt: "Continue."})
		if err == nil || next.Outcome != "rejected" {
			t.Fatal("unresolved turn allowed continuation")
		}
	} else {
		f := states[0].Task.Failure
		if data["status"] != "failed" || f == nil || f.Code != "unknown" || f.Retryable != nil || result.OnDelivery == nil {
			t.Fatalf("saved failure lost: status=%v delivery=%t", data["status"], result.OnDelivery != nil)
		}
		result.OnDelivery(delivered)
	}
	m, r = open()
	if err := m.DeliverTaskReport(ctx); err != nil {
		t.Fatal(err)
	}
	ids := m.HostReportIDs()
	if len(ids) != notices {
		t.Fatalf("report IDs=%d want %d", len(ids), notices)
	}
	if len(ids) > 0 {
		id := ids[0]
		if r.SystemReceipt(id).Outcome != "accepted" || s.SystemReceipt(id).Outcome != "accepted" {
			t.Fatal("original notification receipt unconfirmed")
		}
		wait(func() bool {
			j := s.state.Operations[id]
			v := s.state.Views[s.state.Session.SessionId]
			return j.TurnID != "" && v != nil && v.Turns[j.TurnID] == "completed"
		})
	}
	m, _ = open()
	if err := m.DeliverTaskReport(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("original receipt=%s native=failed read=%s executions=%d resident requests=%d report IDs=%d", receipt.Outcome, data["status"], executions.Load(), len(model.observed()), len(m.HostReportIDs()))
	if executions.Load() != 1 || len(model.observed()) != notices || len(m.HostReportIDs()) != notices {
		t.Fatal("missing or repeated native operation")
	}
}

func witnessOfflineFailure(t *testing.T, ctx context.Context, host *client, sid, turn string, release func()) {
	t.Helper()
	err := host.stream(ctx, "/sessions/"+idPath(sid)+"/reconnect?history_turns=1", "", func(f frame) error {
		if f.event != "caelis.control.delivery" {
			return nil
		}
		var d wire.SessionFeedDelivery
		if err := json.Unmarshal(f.data, &d); err != nil {
			return err
		}
		if d.Kind == "sync" {
			release()
		}
		for _, e := range d.Events {
			if value(e.TurnId) == turn && e.Kind == "caelis/lifecycle" && e.Lifecycle != nil && e.Lifecycle.State == "failed" {
				return io.EOF
			}
		}
		return nil
	})
	if !errors.Is(err, io.EOF) {
		t.Fatal("independent lifecycle read", err)
	}
}
