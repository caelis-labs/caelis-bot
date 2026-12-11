package tasks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestChatWorkerStatusesPublishOnlyAfterReceiptWrite(t *testing.T) {
	runtime := &messageReceiptRuntime{fixtureRuntime: newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", runtime, runtime, runtime.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	id := start(t, m, "original-start").ID
	state := runtime.states[id]
	state.Task.Status, state.Activity, state.TurnKey = "completed", "idle", "original-turn"
	runtime.states[id] = state
	m.ObserveChatWorkers(nil, nil)

	input := api.TaskMessage{ID: id, RequestID: "original-followup", Prompt: "Continue."}
	runtime.result = api.Task{ID: id, Outcome: "unknown"}
	if result, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), input), input); err != nil || result.Outcome != "unknown" {
		t.Fatalf("send = %+v, %v", result, err)
	}
	m.ObserveChatWorkers(nil, nil)
	before, revision := m.WorkerChatStatuses()

	state.InputReceipt = &api.WorkOperation{
		WorkOperationQuery: api.WorkOperationQuery{TaskID: id, RequestID: input.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(input)},
		Outcome:            "accepted",
	}
	runtime.states[id] = state
	writeError := errors.New("synthetic ledger write failure")
	write := m.write
	writing, release := make(chan struct{}), make(chan struct{})
	m.write = func() error {
		close(writing)
		<-release
		return writeError
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.refreshTasks(nil, &chatWorkerInputs{}, false)
		done <- err
	}()
	<-writing
	during := make(chan chatWorkerSnapshot, 1)
	go func() {
		statuses, rev := m.WorkerChatStatuses()
		during <- chatWorkerSnapshot{statuses: statuses, revision: rev}
	}()
	var inFlight chatWorkerSnapshot
	select {
	case inFlight = <-during:
	case <-time.After(time.Second):
		close(release)
		<-done
		t.Fatal("chat snapshot read waited for the ledger write")
	}
	close(release)
	if err := <-done; !errors.Is(err, writeError) {
		t.Fatalf("write = %v, want injected failure", err)
	}
	if !maps.Equal(inFlight.statuses, before) || inFlight.revision != revision {
		t.Fatalf("snapshot during write = %+v, want %v at revision %d", inFlight, before, revision)
	}
	afterFailure, failedRevision := m.WorkerChatStatuses()
	if !maps.Equal(afterFailure, before) || failedRevision != revision {
		t.Fatalf("snapshot after rollback = %v at revision %d, want %v at revision %d", afterFailure, failedRevision, before, revision)
	}
	if outcome := m.state.Records[id].RequestOutcomes[input.RequestID]; outcome == "accepted" {
		t.Fatal("failed write retained the accepted receipt")
	}
	m.write = write
	m.ObserveChatWorkers(nil, nil)
	statuses, committed := m.WorkerChatStatuses()
	if statuses[id] != "sending" || committed != revision+1 || m.state.Records[id].RequestOutcomes[input.RequestID] != "accepted" {
		t.Fatalf("committed retry = %v at revision %d", statuses, committed)
	}
	m.ObserveChatWorkers(nil, nil)
	if _, repeat := m.WorkerChatStatuses(); repeat != committed {
		t.Fatalf("unchanged retry advanced chat revision to %d", repeat)
	}
}

func TestChatWorkerStatusesKeepCurrentTurnWhenFirstChatSampleIsRetired(t *testing.T) {
	for _, tc := range []struct {
		name, status, activity, turn, want string
		currentApproval                    bool
	}{
		{"matching approval", "working", "active", "new-turn", "approval", true},
		{"retired approval only", "working", "active", "new-turn", "working", false},
		{"native approval wait", "waiting_approval", "active", "new-turn", "waiting_approval", false},
		{"native idle", "idle", "idle", "new-turn", "idle", false},
		{"native input wait", "pending", "active", "new-turn", "sending", false},
		{"no turn evidence", "working", "active", "", "working", true},
		{"owner unavailable", "unknown", "owner_unavailable", "new-turn", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := newRuntime()
			root := t.TempDir()
			m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", runtime, runtime, runtime.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			id := start(t, m, "first-request").ID
			old := runtime.states[id]
			old.Task.Status, old.Activity, old.TurnKey = "completed", "idle", "retired-turn"
			runtime.states[id] = old
			m.ObserveChatWorkers(nil, nil)

			current := old
			current.ExecutionKey, current.TurnKey, current.Activity = "new-execution", tc.turn, tc.activity
			current.Task.Status = tc.status
			runtime.states[id] = current
			if err := m.refresh(); err != nil {
				t.Fatal(err)
			}
			runtime.states[id] = old
			approvals := []api.Approval{{TaskID: id, TurnKey: old.TurnKey, Status: "pending"}}
			if tc.currentApproval {
				approvals = append(approvals, api.Approval{TaskID: id, TurnKey: "new-turn", Status: "pending"})
			}
			m.ObserveChatWorkers(approvals, nil)
			statuses, revision := m.WorkerChatStatuses()
			if statuses[id] != tc.want {
				t.Fatalf("retired sample projected %q, want %q", statuses[id], tc.want)
			}
			runtime.states[id] = current
			m.ObserveChatWorkers(approvals, nil)
			if statuses, currentRevision := m.WorkerChatStatuses(); statuses[id] != tc.want || currentRevision != revision {
				t.Fatalf("direct observation changed fallback status or revision: %v at %d, want %q at %d", statuses, currentRevision, tc.want, revision)
			}
		})
	}
}

type delayedChatWorkerExecution struct{ *fixtureRuntime }

func (r delayedChatWorkerExecution) SendWork(_ context.Context, in api.TaskMessage) (api.Task, error) {
	task := r.states[in.ID].Task
	task.Outcome = "accepted"
	return task, nil
}

func TestChatWorkerStatusesRejectOldSamplesAfterDisconnect(t *testing.T) {
	runtime := delayedChatWorkerExecution{newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", runtime, runtime, runtime.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	id := start(t, m, "first-request").ID
	old := runtime.states[id]
	old.Task.Status, old.Activity, old.TurnKey, old.LastActivityAt = "working", "active", "original-turn", 100
	done := old
	done.Task.Status, done.Activity, done.LastActivityAt = "completed", "idle", 200
	offline := done
	offline.Task.Status, offline.Activity = "unknown", api.WorkActivityOwnerUnavailable
	observe := func(state api.WorkState) string {
		t.Helper()
		runtime.states[id] = state
		m.ObserveChatWorkers(nil, nil)
		statuses, _ := m.WorkerChatStatuses()
		return statuses[id]
	}
	if got := observe(done); got != "completed" {
		t.Fatalf("terminal sample = %q", got)
	}
	if got := observe(offline); got != "" {
		t.Fatalf("offline sample = %q", got)
	}
	if got := observe(old); got == "working" || m.state.Records[id].View.Status == "working" {
		t.Fatalf("retired sample restored running after outage: %q; ledger %q", got, m.state.Records[id].View.Status)
	}
	observe(done)
	request := api.TaskMessage{ID: id, RequestID: "original-followup", Prompt: "Continue."}
	if result, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), request), request); err != nil || result.Outcome != "accepted" {
		t.Fatalf("send = %+v, %v", result, err)
	}
	if got := observe(done); got != "sending" {
		t.Fatalf("confirmed waiting with a fresh sample = %q", got)
	}
	if got := observe(old); got != "" {
		t.Errorf("late active sample implied current follow-up activity: %q", got)
	}
	for _, activity := range []string{api.WorkActivityOwnerUnavailable, ""} {
		observe(done)
		offline.Activity = activity
		if got := observe(offline); got != "" {
			t.Errorf("unverified sample (%q) implied current follow-up activity: %q", activity, got)
		}
	}
	observe(done)
	delete(runtime.states, id)
	m.ObserveChatWorkers(nil, nil)
	statuses, _ := m.WorkerChatStatuses()
	if got := statuses[id]; got != "" || m.state.Records[id].RequestOutcomes[request.RequestID] != "accepted" {
		t.Fatalf("missing sample = %q, accepted receipt was not kept independently", got)
	}
}

func settledChatWorkerFixture(t testing.TB, count int) (*Manager, *fixtureRuntime) {
	t.Helper()
	runtime := newRuntime()
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", runtime, runtime, runtime.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	for i := range count {
		id := fmt.Sprintf("settled-%d", i)
		task := api.Task{ID: id, Status: "completed", Outcome: "accepted", Result: strings.Repeat("test result ", 340)}
		runtime.states[id] = api.WorkState{Task: task, Activity: "idle", ExecutionKey: id, LastActivityAt: now.UnixMilli()}
		m.state.Records[id] = &record{View: task, Provider: "codex", Execution: id, ReportID: id, ReportState: "delivered",
			LastActivityAt: now.UnixMilli()}
	}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	m.ObserveChatWorkers(nil, nil)
	return m, runtime
}

func TestObserveChatWorkersWritesOnlyChangedLedger(t *testing.T) {
	m, runtime := settledChatWorkerFixture(t, 1000)
	write := m.write
	writes := 0
	m.write = func() error {
		writes++
		return write()
	}
	m.ObserveChatWorkers(nil, map[string]bool{"settled-0": true})
	if err := m.RefreshWatchlist(); err != nil {
		t.Fatal(err)
	}
	if notices, err := m.ClaimUnknownNotices(); err != nil || len(notices) != 0 {
		t.Fatalf("settled tasks produced uncertainty notices: %v, %v", notices, err)
	}
	if statuses, _ := m.WorkerChatStatuses(); statuses["settled-0"] != "attention" || writes != 0 {
		t.Errorf("presentation-only change: %q, %d ledger writes", statuses["settled-0"], writes)
	}
	sample := runtime.states["settled-0"]
	sample.Task.Title = "Changed title"
	runtime.states[sample.Task.ID] = sample
	m.ObserveChatWorkers(nil, nil)
	m.ObserveChatWorkers(nil, nil)
	if writes != 1 || m.state.Records[sample.Task.ID].View.Title != sample.Task.Title {
		t.Fatalf("one task change caused %d writes", writes)
	}

	writeErr := errors.New("synthetic write failure")
	m.write = func() error { return writeErr }
	sample.Task.Title = "Retry this change"
	runtime.states[sample.Task.ID] = sample
	if err := m.RefreshWatchlist(); !errors.Is(err, writeErr) {
		t.Fatalf("changed ledger write = %v", err)
	}
	m.write = func() error {
		writes++
		return write()
	}
	m.ObserveChatWorkers(nil, nil)
	m.ObserveChatWorkers(nil, nil)
	if writes != 2 || !strings.Contains(m.persisted, sample.Task.Title) {
		t.Fatalf("passive refresh did not retry the same change exactly once: %d writes", writes)
	}
}

func BenchmarkObserveChatWorkersSettled(b *testing.B) {
	m, _ := settledChatWorkerFixture(b, 1000)
	write := m.write
	writes := 0
	m.write = func() error {
		writes++
		return write()
	}
	b.ResetTimer()
	for b.Loop() {
		m.ObserveChatWorkers(nil, nil)
	}
	b.ReportMetric(float64(writes)/float64(b.N), "ledger-writes/op")
}

func TestChatWorkerStatusesFollowEachCurrentExecution(t *testing.T) {
	runtime := delayedChatWorkerExecution{newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", runtime, runtime, runtime.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a := start(t, m, "worker-request-a").ID
	b := start(t, m, "worker-request-b").ID
	c := start(t, m, "worker-request-c").ID
	for _, id := range []string{a, b, c} {
		state := runtime.states[id]
		state.Activity, state.TurnKey, state.LastActivityAt = "active", "first-turn", 100
		runtime.states[id] = state
	}
	assertStatuses := func(want map[string]string) uint64 {
		t.Helper()
		m.ObserveChatWorkers(nil, nil)
		got, revision := m.WorkerChatStatuses()
		if !maps.Equal(got, want) {
			t.Fatalf("chat status = %v, want %v", got, want)
		}
		return revision
	}
	running := map[string]string{a: "working", b: "working", c: "working"}
	initial := assertStatuses(running)
	if revision := assertStatuses(running); revision != initial {
		t.Fatalf("unchanged statuses advanced chat revision: %d -> %d", initial, revision)
	}

	first := runtime.states[a]
	first.Task.Status, first.Activity, first.LastActivityAt = "completed", "idle", 200
	runtime.states[a] = first
	failed := runtime.states[b]
	failed.Task.Status, failed.Activity = "failed", "idle"
	runtime.states[b] = failed
	assertStatuses(map[string]string{a: "completed", b: "failed", c: "working"})

	request := api.TaskMessage{ID: a, RequestID: "fixture-followup", Prompt: "Continue the original task."}
	if result, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), request), request); err != nil || result.Outcome != "accepted" {
		t.Fatalf("continued = %+v, %v", result, err)
	}
	second := first
	second.ExecutionKey, second.Task.Status = "native-turn-2", "working"
	second.Activity, second.TurnKey, second.LastActivityAt = "active", "second-turn", 300
	runtime.states[a] = first // The receipt arrived before the new native execution.
	assertStatuses(map[string]string{a: "sending", b: "failed", c: "working"})
	runtime.states[a] = second
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	runtime.states[a] = first // Delayed terminal state from the first run.
	resumed := assertStatuses(map[string]string{a: "working", b: "failed", c: "working"})
	runtime.states[a] = second
	assertStatuses(map[string]string{a: "working", b: "failed", c: "working"})
	runtime.states[a] = first
	if revision := assertStatuses(map[string]string{a: "working", b: "failed", c: "working"}); revision != resumed {
		t.Fatalf("retired execution changed the chat snapshot: %d -> %d", resumed, revision)
	}

	completed := second
	completed.Task.Status, completed.Activity, completed.LastActivityAt = "completed", "idle", 400
	runtime.states[a] = completed
	assertStatuses(map[string]string{a: "completed", b: "failed", c: "working"})
	runtime.states[a] = second // A stale active sample from the now-completed run.
	assertStatuses(map[string]string{a: "completed", b: "failed", c: "working"})
	unavailable := runtime.states[c]
	unavailable.Activity, unavailable.Task.Status = "owner_unavailable", "unknown"
	runtime.states[c] = unavailable
	assertStatuses(map[string]string{a: "completed", b: "failed"})
}
