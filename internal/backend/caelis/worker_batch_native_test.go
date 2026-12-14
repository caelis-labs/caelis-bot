package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type countedWorkerReports struct {
	*bot.Runtime
	messages []api.SystemMessage
}

func (r *countedWorkerReports) SubmitSystem(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	r.messages = append(r.messages, message)
	return r.Runtime.SubmitSystem(ctx, message)
}

// Use native Worker and resident Turns. Only the model replies and the
// delegation inputs are synthetic. Drive Tick at known lifecycle edges.
func TestNativeWorkerCompletionBatch(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_BINARY") == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for native Worker acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	started, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	signalStarted := sync.OnceFunc(func() { close(started) })
	main, workers := &compactionHTTPModel{}, &compactionHTTPModel{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		switch {
		case bytes.Contains(raw, []byte("BATCH_WORKER_1")):
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"synthetic failure"}}`, 400)
		case bytes.Contains(raw, []byte("BATCH_WORKER_")):
			workers.serve(w, r)
		case bytes.Contains(raw, []byte("Bot system event: worker_result")):
			main.serve(w, r)
		default:
			signalStarted()
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
			main.serve(w, r)
		}
	}))
	defer server.Close()
	defer release()
	h := newConfiguredCompactionProcess(t, ctx, compactionFixtureConfig(server.URL, false))
	selector := compactionModelSelector(t, ctx, h.host, "native-fixture")
	s := h.session(t, ctx, selector)
	s.mu.Lock()
	s.workExecution = api.WorkExecutionSettings{Model: selector}
	sid := s.state.Session.SessionId
	s.mu.Unlock()
	r, err := bot.NewForRuntime(filepath.Join(h.root, "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.BindEngine(s)
	reports := &countedWorkerReports{Runtime: r}
	m, err := tasks.Open(filepath.Join(h.root, "tasks.json"), filepath.Join(h.root, "Tasks"), "caelis", s, reports, s.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureTasks(m, m); err != nil {
		t.Fatal(err)
	}
	tick := func() {
		t.Helper()
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(id string, ready func() bool) {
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
				t.Fatalf("waiting for %s: %v", id, ctx.Err())
			}
		}
	}
	const user = "synthetic-user"
	if got, err := r.SubmitUser(ctx, api.Submission{ID: user, Text: "Wait for the synthetic tasks."}, nil); err != nil || got.Outcome != "accepted" {
		t.Fatal(got.Outcome, err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	want := map[string]string{}
	for i, status := range []string{"completed", "failed", "completed"} {
		request := fmt.Sprintf("batch-start-%d", i)
		call := api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "caelis", CaelisMCP: true, CallID: request})
		task, err := m.StartTask(call, api.TaskStart{RequestID: request, Title: "Synthetic assignment", Prompt: fmt.Sprintf("BATCH_WORKER_%d", i)})
		if err != nil || task.Outcome != "accepted" {
			t.Fatal(task.Status, task.Outcome, err)
		}
		wait(request, func() bool {
			w := s.state.Workers[task.ID]
			v := s.state.Views[w.Binding.SessionId]
			return v != nil && v.Turns[s.state.Operations[w.PromptID].TurnID] == status && s.workerViewLocked(w).Status == status
		})
		want[task.ID] = status
		tick()
		if len(reports.messages) != 0 {
			t.Fatal("busy resident received a report")
		}
	}
	release()
	ready := func(id string) bool {
		v := s.state.Views[sid]
		return v != nil && v.Turns[s.state.Operations[id].TurnID] == "completed" && s.snapshotLocked().CanSend
	}
	wait(user, func() bool { return ready(user) })
	for range len(want) {
		before := len(reports.messages)
		tick()
		if len(reports.messages) == before {
			break
		}
		id := reports.messages[before].ID
		wait(id, func() bool { return ready(id) })
		if r.SystemReceipt(id).Outcome != "accepted" || s.SystemReceipt(id).Outcome != "accepted" {
			t.Fatal("missing original receipt")
		}
	}
	s.mu.Lock()
	turns := 0
	for id, status := range s.state.Views[sid].Turns {
		if id != s.state.Operations[user].TurnID && status == "completed" {
			turns++
		}
	}
	s.mu.Unlock()
	calls := main.observed()
	t.Logf("native workers=%d busy submits=0 idle SubmitSystem=%d completed resident Turns=%d resident model requests=%d (excluding initial user)", len(want), len(reports.messages), turns, len(calls)-1)
	if len(reports.messages) != 1 || turns != 1 || len(calls) != 2 {
		t.Fatal("expected one system input and one actual resident Turn")
	}
	body, err := json.Marshal(calls[1].Body)
	if err != nil {
		t.Fatal(err)
	}
	var ledger struct {
		Records map[string]struct{ Execution, ReportID, ReportBatchID, ReportState string }
	}
	raw, err := os.ReadFile(filepath.Join(h.root, "tasks.json"))
	if err != nil || json.Unmarshal(raw, &ledger) != nil {
		t.Fatal("cannot read task receipts", err)
	}
	for id, status := range want {
		item := ledger.Records[id]
		s.mu.Lock()
		turn := s.state.Operations[s.state.Workers[id].PromptID].TurnID
		s.mu.Unlock()
		if item.ReportBatchID != reports.messages[0].ID || item.ReportState != "delivered" ||
			item.Execution != turn || m.TaskForReportID(item.ReportID) != id ||
			!bytes.Contains(body, []byte(turn)) || !bytes.Contains(body, []byte(item.ReportID)) ||
			strings.Count(string(body), "Task "+id+" is "+status+".") != 1 {
			t.Errorf("missing or duplicate task %s (%s)", id, status)
		}
	}
	if pending, _ := m.ReportWork(); pending {
		t.Fatal("unsettled report")
	}
}
