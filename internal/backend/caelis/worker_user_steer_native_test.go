package caelis

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestNativeWorkerUserSteer(t *testing.T) {
	ctx, s, _, model := nativeResidentFixture(t, nil)
	service, m := workerWorkbench(t, s)
	const key = "CASE_WORKBENCH_RUNNING"
	const text = "Keep the synthetic answer short."
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	model.set(key, modelStep{Block: gate, Entered: entered, Reply: "initial synthetic result"}, modelStep{Reply: "updated synthetic result"}, modelStep{Reply: "idle continuation result"})
	task, err := m.StartTask(authorizedWorkerCall(ctx, s), api.TaskStart{RequestID: "fixture-worker-start", Title: "Synthetic task", Prompt: key})
	if err != nil || task.Outcome != "accepted" {
		t.Fatal("start", task.Status, task.Outcome, err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Worker did not reach model")
	}
	view, err := service.WorkerTaskObservation(ctx, task.ID)
	if err != nil || view.Task.Status != "working" || view.ActiveTurnKey == "" || view.StopToken == "" || view.SteerToken == "" || !view.CanContinue || view.Task.CanPromptWhileActive || len(view.Approvals) > 0 || len(view.Questions) > 0 || view.PendingFollowup != "" {
		t.Fatal("working observation", view.Task.Status, err)
	}
	t.Logf("working=%t active=%t stop=%t canPromptWhileActive=%t canContinue=%t", view.Task.Status == "working", view.ActiveTurnKey != "", view.StopToken != "", view.Task.CanPromptWhileActive, view.CanContinue)
	const request = "fixture-append"
	send := func() api.Receipt { return service.SteerWorkerTask(ctx, task.ID, request, text, view.SteerToken) }
	receipt := send()
	if receipt.Outcome != "accepted" {
		t.Fatal("worker rejected the active follow-up", receipt.Outcome)
	}
	if receipt.ID != request || service.WorkerTaskReceipt(ctx, task.ID, request).Outcome != "accepted" || send() != receipt {
		t.Fatal("receipt mismatch")
	}
	release()
	waitAcceptance(t, ctx, func() bool { return len(model.seen(key)) >= 2 })
	body, _ := json.Marshal(model.seen(key)[1]["input"])
	if strings.Count(string(body), text) != 1 {
		t.Fatal("missing or duplicated Worker input")
	}
	waitAcceptance(t, ctx, func() bool { return s.WorkStates()[0].Task.Status == "completed" })
	s.mu.Lock()
	w := s.state.Workers[task.ID]
	j := s.state.Operations[w.operationID("send", request)]
	var posts, stops int
	for _, op := range s.state.Operations {
		if op.Work != nil && op.Work.TaskID == task.ID {
			if op.Work.Kind == "send" {
				posts++
			}
			if op.Work.Kind == "stop" {
				stops++
			}
		}
	}
	s.mu.Unlock()
	var steer wire.SteerRequest
	if posts != 1 || stops != 0 || len(m.ListTasks()) != 1 || !succeeded(wire.Outcome(j.Outcome)) || !strings.HasSuffix(j.Path, "/steer") || json.Unmarshal(j.Body, &steer) != nil || value(steer.SessionId) != w.Binding.SessionId || steer.Target.TurnId != view.ActiveTurnKey || value(steer.Input) != text {
		t.Fatal("bad steer", posts, stops, j.Outcome)
	}
	t.Logf("native receipt=%s, original Turn matched, input count=1, send=%d stop=%d", j.Outcome, posts, stops)

	idle, err := service.WorkerTaskObservation(ctx, task.ID)
	if err != nil || !idle.CanContinue || idle.SteerToken != "" || idle.ActiveTurnKey != "" || send() != receipt {
		t.Fatal("lost original receipt or idle continuation", idle.Task.Status, err)
	}
	if got := service.SteerWorkerTask(ctx, task.ID, "late-append", text, view.SteerToken); got.Outcome != "rejected" {
		t.Fatal("stale steer became a new prompt")
	}
	const next = "explicit-continuation"
	if got := service.ContinueWorkerTask(ctx, task.ID, next, "Continue the synthetic task."); got.Outcome != "accepted" {
		t.Fatal("idle continuation", got.Outcome)
	}
	s.mu.Lock()
	continued := s.state.Workers[task.ID]
	p := s.state.Operations[continued.operationID("send", next)]
	s.mu.Unlock()
	if continued.Binding.SessionId != w.Binding.SessionId || !strings.HasSuffix(p.Path, "/prompt") || !succeeded(wire.Outcome(p.Outcome)) || p.TurnID == "" || p.TurnID == view.ActiveTurnKey || len(m.ListTasks()) != 1 {
		t.Fatal("idle continuation did not start a distinct Turn on the same Worker", p.Outcome)
	}
	t.Logf("stale steer refused, explicit idle prompt=%s on same Session and new Turn", p.Outcome)
}
