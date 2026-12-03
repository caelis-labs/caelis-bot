package codex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type subscriptionReceiptRouter struct {
	taggedCodexRouter
	refused           string
	restoreRefusalTry int
	startCalls        int
}

func (r *subscriptionReceiptRouter) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	r.startCalls++
	return r.taggedCodexRouter.StartWork(ctx, in)
}

func (r *subscriptionReceiptRouter) BindWork(ctx context.Context, in api.TaskStart, id, runtime string) (string, error) {
	if id == r.refused && runtime != "" {
		r.restoreRefusalTry++
		return "", errors.New("no Worker binding to restore")
	}
	return r.taggedCodexRouter.BindWork(ctx, in, id, runtime)
}

func (r *subscriptionReceiptRouter) WorkStates() []api.WorkState {
	states := r.taggedCodexRouter.WorkStates()
	if r.refused != "" {
		// A route can project an unknown placeholder for a missing native owner.
		states = append(states, api.WorkState{Task: api.Task{ID: r.refused, Status: "unknown"}, Runtime: "codex"})
	}
	return states
}

func TestManagerSettlesCodexSubscriptionRefusalWithoutDispatch(t *testing.T) {
	s, f, native, _ := taskPair(t)
	s.workerIdleDelay = 5 * time.Millisecond
	f.mu.Lock()
	handle := f.handle
	f.handle = func(msg wireMessage) (any, bool) {
		if msg.Method == "thread/unsubscribe" {
			return map[string]string{"status": "unsubscribed"}, true
		}
		return handle(msg)
	}
	f.mu.Unlock()
	sendSynthetic(t, s, "subscription-capacity-parent")

	path := filepath.Join(t.TempDir(), "tasks.json")
	router := &subscriptionReceiptRouter{taggedCodexRouter: taggedCodexRouter{s}}
	open := func() *tasks.Manager {
		t.Helper()
		m, err := tasks.Open(path, s.workRoot(), "codex", router, s, s.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	active := make([]api.Task, workerSubscriptionLimit)
	for i := range active {
		active[i] = newTask(t, m, fmt.Sprintf("subscription-worker-%d", i))
	}
	assertDispatches := func(want int) {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		if native.starts != want || native.sends != want {
			t.Fatalf("want %d thread/start and turn/start calls, got %d and %d", want, native.starts, native.sends)
		}
	}
	ctx := testContext(t)
	in := api.TaskStart{RequestID: "subscription-overflow", Title: "Synthetic", Prompt: "Exercise the original creation receipt."}
	assertRejected := func(task api.Task, err error) {
		t.Helper()
		var refusal *api.WorkMessageRejection
		if task.ID == "" || task.Status != "failed" || task.Outcome != "rejected" ||
			!errors.As(err, &refusal) || refusal.Code != "capacity_full" {
			t.Fatalf("native subscription refusal did not settle: %+v, %v", task, err)
		}
	}

	const calls = 4
	start := make(chan struct{})
	done := make(chan managerResult, calls)
	for range calls {
		go func() {
			<-start
			task, err := m.StartTask(ctx, in)
			done <- managerResult{task, err}
		}()
	}
	close(start)
	rejected := awaitManagerResult(t, "first capacity refusal", done)
	assertRejected(rejected.task, rejected.err)
	for range calls - 1 {
		replay := awaitManagerResult(t, "concurrent duplicate", done)
		assertRejected(replay.task, replay.err)
		if replay.task.ID != rejected.task.ID {
			t.Fatal("duplicate acquired a new task handle", replay.task.ID)
		}
	}
	assertDispatches(workerSubscriptionLimit)

	s.mu.Lock()
	binding := s.binding.Tasks[rejected.task.ID]
	thread := s.binding.Tasks[active[0].ID].Thread
	s.mu.Unlock()
	if binding != nil {
		t.Fatal("refusal unexpectedly allocated a native binding")
	}
	assertReceipt := func(m *tasks.Manager) {
		t.Helper()
		got, err := m.ReadTaskRequest(ctx, in.RequestID)
		if err != nil || got.ID != rejected.task.ID || got.Outcome != "rejected" || got.Status != "failed" {
			t.Fatalf("could not read the original rejected receipt: %+v, %v", got, err)
		}
		operation, err := m.ReconcileTaskRequest(ctx, got.ID, in.RequestID)
		if err != nil || operation.TaskID != got.ID || operation.RequestID != in.RequestID ||
			operation.Kind != "start" || operation.Fingerprint == "" || operation.Outcome != "rejected" {
			t.Fatalf("could not reconcile the exact rejected start: %+v, %v", operation, err)
		}
		wrongIntent := operation.WorkOperationQuery
		wrongIntent.Fingerprint = api.WorkFingerprint("different intent")
		if replay, err := m.ReconcileTaskOperation(ctx, wrongIntent); err == nil || replay.Outcome == "rejected" {
			t.Fatalf("changed digest matched a settled start: %+v, %v", replay, err)
		}
	}
	assertReceipt(m)

	finishTask(s, f, active[0].ID, "completed")
	waitWorkerRetired(t, s, thread)
	router.refused = rejected.task.ID
	m = open()
	assertReceipt(m)
	if router.restoreRefusalTry != 0 {
		t.Fatal("reopen attempted to restore a native binding for a pre-dispatch refusal")
	}
	replay, err := m.StartTask(ctx, in)
	assertRejected(replay, err)
	if replay.ID != rejected.task.ID {
		t.Fatal("capacity release changed the original receipt", replay.ID)
	}
	changed := in
	changed.Prompt = "Different intent"
	if _, err := m.StartTask(ctx, changed); err == nil {
		t.Fatal("same request ID accepted changed intent")
	}
	assertDispatches(workerSubscriptionLimit)
	if router.startCalls != workerSubscriptionLimit+1 {
		t.Fatal("duplicate called the adapter again", router.startCalls)
	}
	in.RequestID = "subscription-next-request"
	newWorker, err := m.StartTask(ctx, in)
	if err != nil || newWorker.ID == rejected.task.ID || newWorker.Outcome != "accepted" {
		t.Fatalf("new request could not use released capacity: %+v, %v", newWorker, err)
	}
	assertDispatches(workerSubscriptionLimit + 1)
	t.Logf("%d active subscriptions, one settled refusal, a new request accepted after unsubscribe", workerSubscriptionLimit)
}
