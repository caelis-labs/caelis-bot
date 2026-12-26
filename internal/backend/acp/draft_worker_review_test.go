package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type delayedWorkerSample struct {
	*Engine
	next []api.WorkState
}

func (d *delayedWorkerSample) WorkStates() []api.WorkState {
	if d.next == nil {
		return d.Engine.WorkStates()
	}
	states := d.next
	d.next = nil
	return states
}

func TestACPWorkerLateSampleSettlesOriginalInputWithoutReopeningTurn(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, true)
	owner := &delayedWorkerSample{Engine: e}
	ledger := filepath.Join(options.Directory, "tasks.json")
	workspace := t.TempDir()
	open := func() *tasks.Manager {
		t.Helper()
		m, err := tasks.Open(ledger, filepath.Join(options.Directory, "Tasks"), Antigravity, owner, owner, e.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	task, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "original-start", Prompt: "worker-bridge:start-running", Workspace: workspace})
	if err != nil || task.Outcome != "accepted" && !task.InputPending {
		t.Fatalf("start: %+v, %v", task, err)
	}
	waitWorkerInput(t, e, m, task.ID, "original-start", "accepted")
	var initial api.WorkState
	waitFor(t, e, func(api.Snapshot) bool {
		initial = e.WorkStates()[0]
		return initial.Activity == "active" && initial.Task.CanPromptWhileActive
	})
	request := api.TaskMessage{ID: task.ID, RequestID: "original-followup", Prompt: "worker-bridge:slow-start"}
	if got, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), request), request); err != nil || got.Outcome != "unknown" || !got.InputPending {
		t.Fatalf("initial follow-up: %+v, %v", got, err)
	}
	_, sent := bridgeMarker(t, workspace, "slow-start")
	if sent != request.RequestID {
		t.Fatalf("native request = %q, want %q", sent, request.RequestID)
	}
	releaseReceipt(t, workspace, "slow-start", "accept")
	var running api.WorkState
	waitFor(t, e, func(api.Snapshot) bool {
		running = e.WorkStates()[0]
		op := running.InputReceipt
		e.mu.Lock()
		dispatchSettled := len(e.workers[task.ID].draftPrompts) == 0
		e.mu.Unlock()
		return dispatchSettled && running.Activity == "active" && op != nil && op.Outcome == "accepted" && op.RequestID == request.RequestID
	})
	expected := api.WorkOperationQuery{TaskID: task.ID, RequestID: request.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(request)}
	if running.ExecutionKey == "" || running.ExecutionKey != initial.ExecutionKey || running.InputReceipt.WorkOperationQuery != expected {
		t.Fatalf("native observation lacks the original execution or receipt: %+v", running)
	}
	e.mu.Lock()
	connection := e.workers[task.ID].connection
	e.mu.Unlock()
	state := v2.StateUpdate{Idle: &v2.StateUpdateIdle{State: "idle", IdleStateUpdate: v2.IdleStateUpdate{
		EndTurn: &v2.IdleStateUpdateEndTurn{StopReason: "end_turn"},
	}}}
	idle := v2.SessionUpdate{StateUpdate: &v2.SessionStateUpdate{SessionUpdate: "state_update", StateUpdate: state}}
	if err := (draftClient{connection}).SessionUpdate(t.Context(), v2.UpdateSessionNotification{SessionId: v2.SessionId(connection.id), Update: idle}); err != nil {
		t.Fatal(err)
	}
	complete := e.WorkStates()[0]
	if complete.ExecutionKey != running.ExecutionKey || complete.Task.Status != "completed" ||
		complete.InputReceipt == nil || complete.InputReceipt.WorkOperationQuery != expected {
		t.Fatalf("native terminal sample changed execution or receipt: %+v", complete)
	}

	// The terminal sample advances the in-memory execution fence. Fail its
	// ledger replacement so the accepted receipt still needs to be committed.
	previous := ledger + ".previous"
	if err := os.Rename(ledger, previous); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	writeErr := m.RefreshWatchlist()
	if err := os.Remove(ledger); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(previous, ledger); err != nil {
		t.Fatal(err)
	}
	var diskError *localstate.WriteError
	if !errors.As(writeErr, &diskError) || diskError.Stage != "rename" || m.WorkerPendingFollowup(task.ID) != request.RequestID {
		t.Fatalf("terminal refresh did not fail at the original receipt write: %v", writeErr)
	}

	owner.next = []api.WorkState{running} // Deliver the captured native sample late.
	if states := m.ObserveChatWorkers(nil, nil); len(states) != 0 {
		t.Fatalf("superseded activity reached interaction reconciliation: %+v", states)
	}
	if statuses, _ := m.WorkerChatStatuses(); statuses[task.ID] != "completed" {
		t.Errorf("late sample regressed or hid the completed execution: %v", statuses)
	}
	receipt := m.WorkerFollowupReceipt(task.ID)
	if receipt == nil || receipt.ID != request.RequestID || receipt.Outcome != "accepted" {
		t.Fatalf("matching ACP receipt was dropped with the late activity: %+v", receipt)
	}
	// Hide the owner sample during reopen to verify the committed receipt.
	owner.next = []api.WorkState{}
	if receipt := open().WorkerFollowupReceipt(task.ID); receipt == nil || receipt.ID != request.RequestID || receipt.Outcome != "accepted" {
		t.Fatalf("original ACP receipt was not durable: %+v", receipt)
	}
}

func TestACPV2WorkerUnknownForegroundAndMissingResumeSnapshot(t *testing.T) {
	for _, scenario := range []string{"explicit-unknown", "lost-after-resume"} {
		t.Run(scenario, func(t *testing.T) {
			e, m, service, callTool := draftWorkerHarness(t)
			workspace := t.TempDir()
			first := callTool(t.Context(), "delegate", "start", map[string]string{"prompt": "worker-bridge:start-running", "workspace": workspace})
			if first.IsError {
				t.Fatal(first.StructuredContent)
			}
			id := first.StructuredContent["data"].(map[string]any)["id"].(string)
			session, request := bridgeMarker(t, workspace, "start-running")
			waitWorkerInput(t, e, m, id, request, "accepted")
			if scenario == "explicit-unknown" {
				set := callTool(t.Context(), "delegate", "simulate-unknown", map[string]string{"task": id, "prompt": "worker-bridge:set-unknown"})
				if set.IsError {
					t.Fatal(set.StructuredContent)
				}
			} else {
				for _, name := range []string{"resume.expected", "resume.without-state"} {
					if err := os.WriteFile(filepath.Join(workspace, name), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				e.mu.Lock()
				c := e.workers[id].connection
				e.mu.Unlock()
				_ = c.close()
				waitReceiptMarker(t, filepath.Join(workspace, "resumed"))
			}
			waitFor(t, e, func(api.Snapshot) bool {
				e.mu.Lock()
				defer e.mu.Unlock()
				s := e.workers[id]
				return s.connection != nil && s.Task.Status == "unknown" && !s.recovering
			})
			view, err := service.WorkerTaskObservation(t.Context(), id)
			if err != nil || view.StopToken != "" || view.Task.StatusCurrent {
				t.Fatalf("invented foreground: %+v %v", view, err)
			}
			if scenario == "explicit-unknown" {
				if !view.CanContinue || !view.Task.CanPromptWhileActive {
					t.Fatal("healthy v2 connection blocked prompts in an unknown foreground")
				}
				got := service.ContinueWorkerTask(t.Context(), id, "custom-state", "worker-bridge:immediate")
				if got.Outcome != "accepted" && !got.Pending {
					t.Fatal(got)
				}
				if next, req := bridgeMarker(t, workspace, "immediate"); next != session || req != "custom-state" {
					t.Fatal(next, req)
				}
				waitWorkerInput(t, e, m, id, "custom-state", "accepted")
				return
			}
			if view.CanContinue || view.Task.CanPromptWhileActive {
				t.Fatalf("unknown foreground shown as actionable: %+v %v", view, err)
			}
			workbench := service.ContinueWorkerTask(t.Context(), id, "workbench-blocked", "worker-bridge:unexpected-workbench")
			delegate := callTool(t.Context(), "delegate", "blocked", map[string]string{"task": id, "prompt": "worker-bridge:unexpected-delegate"})
			native, _ := e.SendWork(t.Context(), api.TaskMessage{ID: id, RequestID: "adapter-blocked", Prompt: "worker-bridge:unexpected-adapter"})
			if workbench.Outcome != "rejected" || !delegate.IsError || native.Outcome != "rejected" {
				t.Fatalf("an entry point admitted an unknown foreground: %+v %v %+v", workbench, delegate.StructuredContent, native)
			}
			for _, req := range []string{"unexpected-workbench", "unexpected-delegate", "unexpected-adapter"} {
				if _, err := os.Stat(filepath.Join(workspace, req+".entered")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected prompt reached ACP peer: %s %v", req, err)
				}
			}
		})
	}
}

func TestACPV2WorkerSettledWaiterBeforeDisconnectStillRecovers(t *testing.T) {
	e, _, _, _ := draftWorkerHarness(t)
	workspace, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id, request = "completed-worker", "unanswered-input"
	s := &session{path: filepath.Join(workspace, "worker.json"), savedSession: savedSession{
		Version: 1, Workspace: workspace, Phase: "completed",
		Task:       api.Task{ID: id, Status: "completed"},
		Operations: map[string]operation{request: {Kind: "send", Fingerprint: "original", Outcome: "unknown"}},
	}}
	// Use a real stdio connection but invoke the disconnect observer manually
	// so waiter settlement happens first regardless of goroutine scheduling.
	c, err := e.launch(t.Context(), s, workspace, "", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.close() })
	originalSession := string(c.id)
	p := &draftWorkerPrompt{connection: c}
	e.mu.Lock()
	s.Session, s.connection = originalSession, c
	s.draftPrompts = map[string]*draftWorkerPrompt{request: p}
	e.workers[id] = s
	e.mu.Unlock()
	if err := os.WriteFile(filepath.Join(workspace, "resume.expected"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	_ = c.close()
	e.finishDraftWorkerPrompt(s, request, p, false)
	q := api.WorkOperationQuery{TaskID: id, RequestID: request, Kind: "send", Fingerprint: "original"}
	if op, err := e.ReadWorkOperation(t.Context(), q); err != nil || !op.Pending {
		t.Fatalf("no original handoff to recovery: %+v %v", op, err)
	}

	e.observeConnection(s, c, false)
	want, err := os.ReadFile(filepath.Join(workspace, "resumed"))
	op, readErr := e.ReadWorkOperation(t.Context(), q)
	if err != nil || string(want) != originalSession || readErr != nil || op.Pending || op.Outcome != "unknown" {
		t.Fatalf("original receipt stuck or changed after recovery: Session %q %v receipt %+v %v", want, err, op, readErr)
	}
}

func TestACPV2WorkerRetainsPermissionSentBeforeResumeState(t *testing.T) {
	e, _, service, callTool := draftWorkerHarness(t)
	workspace := t.TempDir()
	first := callTool(t.Context(), "delegate", "start", map[string]string{"prompt": "worker-bridge:start-running", "workspace": workspace})
	if first.IsError {
		t.Fatal(first.StructuredContent)
	}
	id := first.StructuredContent["data"].(map[string]any)["id"].(string)
	for _, name := range []string{"resume.expected", "resume.permission"} {
		if err := os.WriteFile(filepath.Join(workspace, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	e.mu.Lock()
	c := e.workers[id].connection
	e.mu.Unlock()
	_ = c.close()
	waitReceiptMarker(t, filepath.Join(workspace, "resume.permission.sent"))
	var resumed *connection
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		resumed = e.workers[id].connection
		return resumed != nil && resumed != c && resumed.workerResume
	})
	// Freeze the peer's state and instrument a second call only until it
	// enters the foreground wait. The wire permission above stays pending.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	probe := foregroundWaitProbe{Context: ctx, reached: make(chan bool, 1)}
	result := make(chan bool, 1)
	go func() {
		_, ok := resumed.waitDecision(probe, resumed.id, &interaction{})
		result <- ok
	}()
	select {
	case <-probe.reached:
	case <-result:
		t.Fatal("permission returned without waiting for the resumed foreground")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	if waitReceiptResult(t, result) {
		t.Fatal("permission without a foreground was admitted")
	}
	releaseReceipt(t, workspace, "resume-state", "requires_action")
	var card api.Approval
	waitFor(t, e, func(api.Snapshot) bool {
		v, _ := service.WorkerTaskObservation(t.Context(), id)
		if v.Task.Status != "awaiting_approval" || len(v.Approvals) != 1 || v.Approvals[0].Status != "pending" {
			return false
		}
		// The workbench sees the wait. Only the owner supplies the choices.
		native, err := e.ObserveWork(t.Context(), id)
		if err != nil || len(native.Approvals) != 1 || native.Approvals[0].ID != v.Approvals[0].ID {
			return false
		}
		card = native.Approvals[0]
		return true
	})
	if card.TaskID != id || len(card.Choices) != 1 || card.Choices[0].ID != "resumed-deny" {
		t.Fatalf("resumed permission changed its original scope: %+v", card)
	}
	if err := e.DecideWork(t.Context(), api.WorkDecision{TaskID: id, RequestID: "decision-after-resume",
		Decision: api.Decision{ID: card.ID, Choice: "resumed-deny"}}); err != nil {
		t.Fatal(err)
	}
	waitReceiptMarker(t, filepath.Join(workspace, "resumed.permission.selected"))
}

// WithTimeout queries the parent deadline only after waitDecision elects to
// wait for a foreground. A closed readiness gate alone cannot signal this.
type foregroundWaitProbe struct {
	context.Context
	reached chan bool
}

func (p foregroundWaitProbe) Deadline() (time.Time, bool) {
	select {
	case p.reached <- true:
	default:
	}
	return p.Context.Deadline()
}
