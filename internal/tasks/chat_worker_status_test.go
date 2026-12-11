package tasks

import (
	"context"
	"maps"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type delayedChatWorkerExecution struct{ *fixtureRuntime }

func (r delayedChatWorkerExecution) SendWork(_ context.Context, in api.TaskMessage) (api.Task, error) {
	task := r.states[in.ID].Task
	task.Outcome = "accepted"
	return task, nil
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
