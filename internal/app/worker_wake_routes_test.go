package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestWorkerWakeRoutesUseOriginalReceipts(t *testing.T) {
	e := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, e, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	manager, err := tasks.Open(filepath.Join(root, "task-notices.json"), filepath.Join(root, "Tasks"), "codex", pool, a.companion, a.Backend.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = manager
	work, err := manager.StartTask(t.Context(), api.TaskStart{RequestID: "wake-route-original", Title: "Original Worker", Prompt: "Observe a fixture", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[work.ID]
	state.AsyncQuestions = []api.Item{{
		ID: "worker-question:original", TurnKey: state.ExecutionKey, Kind: "assistant", Status: "completed", AsyncCallID: "original-call",
		AsyncQuestions: []api.AsyncQuestion{{Title: "Which version?", Options: []string{"First", "Second"}}},
	}}
	owner.states[work.ID] = state
	e.snapshot.Approvals = []api.Approval{{
		ID: "native-approval", NativeID: "original-approval", TaskID: work.ID, Owner: "task", Status: "pending",
		Choices: []api.Choice{{ID: "allow", Scope: "once"}},
	}}
	for range 3 {
		a.observeWorkerQuestions(t.Context())
	}
	questions := a.WorkerQuestions()
	if len(questions) != 1 || len(e.reports) != 2 ||
		e.reports[0].ID != api.WorkerInteractionMessageID("approval", "native-approval") ||
		e.reports[0].SystemSource != api.SystemWorkerApproval || e.reports[1].SystemSource != api.SystemWorkerQuestion ||
		!strings.Contains(e.reports[1].Text, questions[0].ID) {
		t.Fatal("original approval/question notice was lost or repeated", e.reports)
	}
	if receipt, err := a.PresentWorkerQuestion(t.Context(), questions[0].ID, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	state.AsyncQuestions = nil
	state.Task.Status = "completed"
	state.Activity = "idle"
	owner.states[work.ID] = state
	e.snapshot.Approvals = nil
	for range 3 {
		if err := manager.DeliverTaskReport(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.reports) != 3 || e.reports[2].SystemSource != api.SystemWorkerResult || !strings.Contains(e.reports[2].Text, work.ID) {
		t.Fatal("Worker completion was misrouted or repeated", e.reports)
	}
	t.Log("3 interaction passes and 3 completion passes, 0 Shell calls, one wake of each original kind")
}

func TestWorkerInteractionsStayWithDelegatingResident(t *testing.T) {
	current := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, current, Host{})
	startNoticeResident(t, a)
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": owner})
	wireTestWorkers(t, a, pool)
	manager, err := tasks.Open(filepath.Join(root, "task-notices.json"), filepath.Join(root, "Tasks"), "codex", pool, owner, current.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = manager
	task, err := manager.StartTask(t.Context(), api.TaskStart{RequestID: "worker-sibling-route", Title: "Original", Prompt: "Choose", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	state := owner.states[task.ID]
	item := api.Item{ID: "worker-question:shared", TurnKey: state.ExecutionKey, Kind: "assistant", AsyncCallID: "original-call", AsyncQuestions: []api.AsyncQuestion{
		{Title: "Version?", Options: []string{"2", "3"}}, {Title: "Variant?", Options: []string{"A", "B"}},
	}}
	state.AsyncQuestions = []api.Item{item}
	owner.states[task.ID] = state
	current.snapshot.Approvals = []api.Approval{{ID: "approval", Owner: "task", TaskID: task.ID, Status: "pending", Action: "read", Target: "fixture", Choices: []api.Choice{{ID: "allow", Scope: "once"}}}}
	original := a.companion.ForProvider("codex")
	defer original.Stop()
	retained := &workerApprovalEngine{testEngine: newTestEngine()}
	original.BindEngine(retained)
	active := residentInteractions{a, a.companion}
	source := residentInteractions{a, original}
	a.residents["fixture"] = &residentRuntime{bot: a.companion, engine: current}
	a.observeWorkerQuestions(t.Context()) // waiting for the original resident
	a.residents["codex"] = &residentRuntime{bot: original, engine: retained}
	defer clear(a.residents)
	a.observeWorkerQuestions(t.Context()) // original still busy
	if len(current.reports) != 0 || len(retained.reports) != 0 || len(active.WorkerApprovals())+len(active.WorkerQuestions()) != 0 {
		t.Fatal("another resident inherited the request")
	}
	if _, err := active.DecideWorkerApproval(t.Context(), api.Decision{ID: "approval", Choice: "allow"}); err == nil || len(current.decisions) != 0 {
		t.Fatal("foreign decision dispatched")
	}
	retained.snapshot.CanSend = true
	for range 2 {
		a.observeWorkerQuestions(t.Context())
	}
	questions := source.WorkerQuestions()
	if len(source.WorkerApprovals()) != 1 || len(questions) != 2 || len(retained.reports) != 2 || !strings.Contains(retained.reports[1].Text, "Q1, Q2") || len(current.reports) != 0 {
		t.Fatal("original owner did not receive both handles once", retained.reports)
	}
	q := questions[0]
	if r, _ := active.AnswerWorkerQuestion(t.Context(), q.ID+"@"+q.Binding, "2", "wrong-resident"); r.Outcome != "rejected" {
		t.Fatal("foreign answer dispatched")
	}
	if r, _ := source.AnswerWorkerQuestion(t.Context(), q.ID+"@"+q.Binding, "2", "original-resident"); r.Outcome != "accepted" || owner.sends != 1 || !strings.Contains(owner.lastPrompt, `"answer":"2"`) {
		t.Fatal("numeric option changed", r, owner.lastPrompt)
	}
	a.observeWorkerQuestions(t.Context())
	if len(retained.reports) != 2 {
		t.Fatal("answered sibling woke the resident again")
	}
	item.AsyncQuestions[1].Title = "Changed"
	owner.states[task.ID] = state
	q = questions[1]
	if r, _ := source.AnswerWorkerQuestion(t.Context(), q.ID+"@"+q.Binding, "B", "stale-resident"); r.Outcome != "rejected" || owner.sends != 1 {
		t.Fatal("stale field dispatched after native generation changed")
	}
}
