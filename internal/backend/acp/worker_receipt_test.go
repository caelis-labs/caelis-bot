package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func waitWorkerInput(t *testing.T, e *Engine, m *tasks.Manager, id, request, outcome string) {
	t.Helper()
	waitFor(t, e, func(api.Snapshot) bool {
		op, err := m.ReconcileTaskRequest(t.Context(), id, request)
		if err != nil || op.TaskID != id || op.RequestID != request {
			t.Fatalf("original receipt lost: %+v %v", op, err)
		}
		return !op.Pending && op.Outcome == outcome
	})
	assertNativeReceipt(t, e, id, request, outcome)
}

func TestACPWorkerInputReceiptThroughBot(t *testing.T) {
	for _, tc := range []struct {
		name, release, outcome string
	}{
		{"slow first event", "stream", "accepted"},
		{"native refusal", "reject", "rejected"},
		{"disconnect without evidence", "disconnect", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, m, root := receiptFixture(t)
			r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), Antigravity, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.Stop)
			if err := r.ConfigureTasks(m, nil); err != nil {
				t.Fatal(err)
			}
			workspace := t.TempDir()
			started := make(chan api.Task, 1)
			m.ObserveStarts(func(task api.Task) { started <- task })
			call := func() api.ToolResult {
				ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: Antigravity, Session: "resident", Turn: "turn", CallID: "original-start"})
				args, _ := json.Marshal(map[string]string{"prompt": "fixture-input-receipt:start", "workspace": workspace})
				return r.CallTool(ctx, "delegate", args)
			}
			result := make(chan api.ToolResult, 1)
			go func() { result <- call() }()
			waitReceiptMarker(t, filepath.Join(workspace, "start.entered"))
			out := waitReceiptResult(t, result)
			data, _ := out.StructuredContent["data"].(map[string]any)
			id, _ := data["id"].(string)
			request, _ := data["requestId"].(string)
			if id == "" || request == "" || out.IsError || out.StructuredContent["outcome"] != "sent" || data["outcome"] != "sent" {
				t.Fatalf("live start receipt: %v", out.StructuredContent)
			}
			if card := waitReceiptResult(t, started); card.ID != id || card.Outcome != "sent" || card.InputPending {
				t.Fatalf("start presentation: %+v", card)
			}
			releaseReceipt(t, workspace, "start", tc.release)
			if tc.release == "stream" {
				waitFor(t, e, func(api.Snapshot) bool {
					v, _ := e.ObserveWork(t.Context(), id)
					return slices.ContainsFunc(v.Items, func(row api.Item) bool { return row.Kind == "assistant" })
				})
				v, _ := e.ObserveWork(t.Context(), id)
				if v.State.Task.Status != "running" || !v.State.Task.CanPromptWhileActive || v.State.InputReceipt.Pending || v.State.InputReceipt.Outcome != "sent" {
					t.Fatalf("v1 output changed receipt or lost live steerability: %+v", v.State)
				}
				releaseReceipt(t, workspace, "start.finish", "complete")
			}
			waitWorkerInput(t, e, m, id, request, tc.outcome)
			repeat := call()
			if data, _ := repeat.StructuredContent["data"].(map[string]any); data["id"] != id || data["requestId"] != request ||
				data["outcome"] != tc.outcome || repeat.IsError != (tc.outcome != "accepted") {
				t.Fatalf("same invocation changed identity or outcome: %v", repeat.StructuredContent)
			}
			if tc.outcome == "rejected" && repeat.StructuredContent["error"].(map[string]string)["code"] != "submission_rejected" {
				t.Fatalf("definite refusal presented as uncertainty: %v", repeat.StructuredContent)
			}
			if _, err := os.Stat(filepath.Join(workspace, "start.replayed")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("original input replayed or marker unreadable: %v", err)
			}
		})
	}
}

func TestACPV1LateSessionUpdateCannotConfirmContinuation(t *testing.T) {
	for _, tc := range []struct{ release, outcome string }{{"reject", "rejected"}, {"cancel", "unknown"}, {"accept", "accepted"}} {
		t.Run(tc.release, func(t *testing.T) {
			e, m, _ := receiptFixture(t)
			first, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "first-prompt", Prompt: "complete first turn"})
			if err != nil || first.Outcome != "accepted" && first.Outcome != "sent" && !first.InputPending {
				t.Fatalf("first receipt: %+v %v", first, err)
			}
			waitFor(t, e, func(api.Snapshot) bool {
				task, _ := e.ReadWork(t.Context(), first.ID)
				return task.Status == "completed"
			})
			e.mu.Lock()
			original := e.workers[first.ID].connection
			e.mu.Unlock()
			service := backend.NewService(e, nil, nil, nil, nil)
			service.ConfigureWorkerTaskView(m)
			id := "continuation-prompt"
			result := make(chan api.Receipt, 1)
			go func() { result <- service.ContinueWorkerTask(t.Context(), first.ID, id, "fixture-input-receipt:next") }()
			waitReceiptMarker(t, filepath.Join(first.Workspace, "next.entered"))
			e.mu.Lock()
			sameOwner := e.workers[first.ID].connection == original
			e.mu.Unlock()
			if !sameOwner || original.usingV2() {
				t.Fatal("expected the original warm v1 session")
			}
			// A v1 session/update carries the session ID and no prompt RPC ID.
			update := wire.UpdateAgentMessageText("late output belonging to the first prompt")
			if err := original.SessionUpdate(t.Context(), wire.SessionNotification{SessionId: original.id, Update: update}); err != nil {
				t.Fatal(err)
			}
			before := service.WorkerTaskReceipt(t.Context(), first.ID, id)
			view, err := service.WorkerTaskObservation(t.Context(), first.ID)
			if err != nil || !view.Task.CanPromptWhileActive || !view.CanContinue || view.SteerToken == "" || view.StopToken == "" {
				t.Fatal(view, err)
			}
			if before.ID != id || before.Outcome != "sent" || before.Pending {
				t.Fatalf("late frame from the first turn settled B: %+v", before)
			}
			assertNativeReceipt(t, e, first.ID, id, "unknown")
			if got := waitReceiptResult(t, result); got.ID != id || got.Outcome != "sent" || got.Pending {
				t.Fatalf("original sent receipt: %+v", got)
			}
			releaseReceipt(t, first.Workspace, "next", tc.release)
			waitWorkerInput(t, e, m, first.ID, id, tc.outcome)
		})
	}
}

func TestInterruptedACPFollowupAgesWithoutDeliveryProof(t *testing.T) {
	options := fixtureOptions(t, "receipt")
	root := options.Directory
	open := func() (*Engine, *tasks.Manager) {
		e := fixtureEngine(t, options, true)
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, e, e, e.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return e, m
	}
	e, m := open()
	first, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "first-prompt", Prompt: "Complete the first turn."})
	if err != nil || first.Outcome != "accepted" && first.Outcome != "sent" && !first.InputPending {
		t.Fatal(first, err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		task, _ := e.ReadWork(t.Context(), first.ID)
		return task.Status == "completed"
	})
	const request = "resident-followup"
	done := make(chan api.Task, 1)
	go func() {
		result, _ := m.SendTask(t.Context(), api.TaskMessage{ID: first.ID, RequestID: request, Prompt: "fixture-input-receipt:next"})
		done <- result
	}()
	waitReceiptMarker(t, filepath.Join(first.Workspace, "next.entered"))
	releaseReceipt(t, first.Workspace, "next", "cancel")
	if got := waitReceiptResult(t, done); got.Outcome != "sent" && got.Outcome != "unknown" {
		t.Fatal(got)
	}
	waitWorkerInput(t, e, m, first.ID, request, "unknown")
	// Age only the synthetic owner's activity, then restart both components.
	e.mu.Lock()
	worker := e.workers[first.ID]
	worker.LastActivityAt = time.Now().Add(-2 * tasks.CompletedRetention).UnixMilli()
	err = worker.save()
	e.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e, m = open()
	service := backend.NewService(e, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	for range 2 {
		state := e.WorkStates()[0]
		if state.Activity != "idle" || state.StopPending || state.InputReceipt == nil || state.InputReceipt.Pending || state.InputReceipt.RequestID != request {
			t.Fatal("unexpected owner state", state)
		}
		list := service.WorkerTasks()
		if len(m.TaskPreviews()) != 0 || len(list) != 1 || list[0].Status != "interrupted" || list[0].Outcome != "unknown" || list[0].StatusCurrent || list[0].AwaitingInput {
			t.Fatal("stopped task still active or history changed", list, m.TaskPreviews())
		}
		if receipt := service.WorkerTaskReceipt(t.Context(), first.ID, request); receipt != (api.Receipt{ID: request, Outcome: "unknown"}) {
			t.Fatal(receipt)
		}
		history, err := service.WorkerTaskHistory(t.Context(), first.ID, "")
		if err != nil || history.History == nil || history.History.TurnStatuses[state.TurnKey] != "interrupted" {
			t.Fatal("missing stopped turn", err)
		}
		requireContinuationRows(t, history.History.Items, request, state.TurnKey, "unknown", false)
	}
	if _, err := os.Stat(filepath.Join(first.Workspace, "next.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("follow-up dispatched again", err)
	}
}

func TestACPBotDelegateReplayReadsOriginalCancelledStart(t *testing.T) {
	e, m, root := receiptFixture(t)
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), Antigravity, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	if err := r.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	call := func(id string, args map[string]string) api.ToolResult {
		invocation := api.ToolInvocation{Provider: Antigravity, Session: "resident", Turn: "turn", CallID: id}
		data, _ := json.Marshal(args)
		return r.CallTool(api.WithToolInvocation(t.Context(), invocation), "delegate", data)
	}
	args := map[string]string{"prompt": "fixture-input-receipt:first", "workspace": workspace}
	result := make(chan api.ToolResult, 1)
	go func() { result <- call("start-A", args) }()
	waitReceiptMarker(t, filepath.Join(workspace, "first.entered"))
	initial := waitReceiptResult(t, result)
	data := initial.StructuredContent["data"].(map[string]any)
	id, request := data["id"].(string), data["requestId"].(string)
	if initial.IsError || initial.StructuredContent["outcome"] != "sent" || data["outcome"] != "sent" {
		t.Fatalf("live start: %v", initial.StructuredContent)
	}
	releaseReceipt(t, workspace, "first", "cancel")
	waitWorkerInput(t, e, m, id, request, "unknown")
	continued := call("continue-B", map[string]string{"task": id, "prompt": "successful continuation"})
	if got := continued.StructuredContent["data"].(map[string]any); continued.IsError || got["outcome"] != "accepted" && got["outcome"] != "sent" && got["outcome"] != "pending" {
		t.Fatalf("continuation: %v", continued.StructuredContent)
	}
	waitWorkerInput(t, e, m, id, continued.StructuredContent["data"].(map[string]any)["requestId"].(string), "accepted")
	read, err := m.ReconcileTaskRequest(t.Context(), id, request)
	if err != nil || read.Outcome != "unknown" {
		t.Fatalf("original native receipt: %+v %v", read, err)
	}
	lookup, err := m.ReadTaskRequest(t.Context(), request)
	if err != nil || lookup.ID != id || lookup.Outcome != "unknown" {
		t.Errorf("request lookup borrowed the latest task outcome: %+v %v", lookup, err)
	}
	replayed := call("start-A", args)
	if got := replayed.StructuredContent["data"].(map[string]any); !replayed.IsError || got["id"] != id || got["requestId"] != request || got["outcome"] != read.Outcome {
		t.Errorf("same invocation disagrees with its receipt: %v", replayed.StructuredContent)
	}
	if _, err := os.Stat(filepath.Join(workspace, "first.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("original start was issued again", err)
	}
	assertNativeReceipt(t, e, id, request, "unknown")
}

func TestACPWorkerFollowupLateReceipt(t *testing.T) {
	e, m, root := receiptFixture(t)
	service := backend.NewService(e, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	in := api.TaskStart{RequestID: "initial-request", Prompt: "complete the fixture"}
	task, err := m.StartTask(t.Context(), in)
	if err != nil || task.Outcome != "accepted" && task.Outcome != "sent" && !task.InputPending {
		t.Fatalf("initial receipt=%+v, %v", task, err)
	}
	waitWorkerInput(t, e, m, task.ID, in.RequestID, "accepted")
	for _, name := range []string{"followup", "late-followup"} {
		deadline := time.Now().Add(3 * time.Second)
		for {
			view, err := service.WorkerTaskObservation(t.Context(), task.ID)
			if err == nil && view.CanContinue {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("original session did not become ready: %+v, %v", view, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := make(chan api.Receipt, 1)
		request := name + "-request"
		since := time.Now()
		go func() { result <- service.ContinueWorkerTask(ctx, task.ID, request, "fixture-input-receipt:"+name) }()
		waitReceiptMarker(t, filepath.Join(task.Workspace, name+".entered"))
		if name == "late-followup" {
			cancel() // Caller leaves after the prompt reaches the original owner.
			if got := waitReceiptResult(t, result); got.ID != request || got.Outcome != "sent" || got.Pending {
				t.Fatalf("sent continuation: %+v", got)
			}
			if got := m.WorkerPendingFollowup(task.ID); got != request {
				t.Fatalf("pending followup=%q, want original %q", got, request)
			}
			view, err := service.WorkerTaskObservation(t.Context(), task.ID)
			if err != nil || view.PendingFollowup != request || view.FollowupReceipt == nil ||
				view.FollowupReceipt.ID != request || view.FollowupReceipt.Outcome != "sent" || view.FollowupReceipt.Pending {
				t.Fatalf("workbench live original receipt: %+v, %v", view.FollowupReceipt, err)
			}
			if got := service.WorkerTaskReceipt(t.Context(), task.ID, request); got.ID != request || got.Outcome != "sent" || got.Pending {
				t.Fatalf("explicit read lost live sent receipt: %+v", got)
			}
		}
		if name == "followup" {
			if got := waitReceiptResult(t, result); got.ID != request || got.Outcome != "sent" || got.Pending {
				t.Fatalf("continuation receipt: %+v", got)
			}
		}
		releaseReceipt(t, task.Workspace, name, "accept")
		limit := time.Now().Add(3 * time.Second)
		for {
			view, err := service.WorkerTaskObservation(t.Context(), task.ID)
			if err == nil && view.PendingFollowup == "" && view.FollowupReceipt != nil && view.FollowupReceipt.ID == request && view.FollowupReceipt.Outcome == "accepted" {
				break
			}
			if time.Now().After(limit) {
				t.Fatalf("workbench never presented the original receipt: %+v, %v", view, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("%s confirmed in workbench at %s", name, time.Since(since))
		assertNativeReceipt(t, e, task.ID, request, "accepted")
		if _, err := os.Stat(filepath.Join(task.Workspace, name+".replayed")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("original input replayed or marker unreadable: %v", err)
		}
		// Reopen without a live owner read and use the persisted product receipt.
		reopened, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, invisibleReceiptOwner{e}, e, e.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if got := reopened.WorkerFollowupReceipt(task.ID); got == nil || got.ID != request || got.Outcome != "accepted" {
			t.Fatalf("reopened followup receipt: %+v", got)
		}
	}
}

type invisibleReceiptOwner struct{ api.WorkRuntime }

func (invisibleReceiptOwner) WorkStates() []api.WorkState { return nil }

func receiptFixture(t *testing.T) (*Engine, *tasks.Manager, string) {
	t.Helper()
	options := fixtureOptions(t, "receipt")
	e := fixtureEngine(t, options, true)
	root := options.Directory
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, e, e, e.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return e, m, root
}

// The peer can read as soon as the final name exists. Publish a closed file
// in one rename, including when a later load replaces a previous session ID.
func publishReceiptMarker(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func releaseReceipt(t *testing.T, workspace, gate, action string) {
	t.Helper()
	if err := publishReceiptMarker(filepath.Join(workspace, gate+".release"), []byte(action)); err != nil {
		t.Fatal(err)
	}
}

func waitReceiptMarker(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
			t.Fatalf("never reached ACP prompt: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitReceiptResult[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("original receipt did not return")
		var zero T
		return zero
	}
}

func assertNativeReceipt(t *testing.T, e *Engine, id, request, outcome string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.options.Directory, "acp-workers", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var native savedSession
	if err := json.Unmarshal(b, &native); err != nil {
		t.Fatal(err)
	}
	if got := native.Operations[request].Outcome; got != outcome {
		t.Fatalf("persisted native outcome=%q, want %q", got, outcome)
	}
	count := 0
	for _, item := range native.Items {
		if item.Kind == "user" && item.RequestID == request && item.Status == "completed" {
			count++
		}
	}
	if (outcome == "accepted" && count != 1) || (outcome != "accepted" && count != 0) {
		t.Fatalf("persisted user-message count=%d for %s", count, outcome)
	}
}

func TestACPUnconfirmedInputCheckpointSurvivesSettlementWriteFailure(t *testing.T) {
	for _, stop := range []struct {
		name   string
		reason wire.StopReason
		err    error
	}{
		{name: "accepted response", reason: wire.StopReasonEndTurn},
		{name: "native rejection", err: wire.NewInvalidParams(nil)},
	} {
		t.Run(stop.name, func(t *testing.T) {
			e := fixtureEngine(t, fixtureOptions(t, ""), true)
			root := t.TempDir()
			path := filepath.Join(root, "worker.json")
			tr := &turn{id: "new-turn", request: "original-request", done: make(chan struct{})}
			tr.user = api.Item{ID: tr.request, RequestID: tr.request, Kind: "user", Text: "Synthetic follow-up"}
			outgoing := tr.user
			outgoing.TurnKey, outgoing.Status = tr.id, "pending"
			s := &session{path: path, active: tr, savedSession: savedSession{
				Version: 1, Task: api.Task{ID: "fixture-task", Status: "running", Outcome: "unknown"},
				Phase: "working", Turn: tr.id, LastReceipt: api.Receipt{ID: tr.request, Outcome: "unknown"},
				Operations: map[string]operation{tr.request: {Kind: "send", Outcome: "unknown", Turn: tr.id}},
				Items: []api.Item{
					{ID: "earlier-input", Kind: "user", TurnKey: "older-turn", Status: "completed"},
					outgoing,
					{ID: "tentative-tool", Kind: "tool", TurnKey: tr.id, Status: "running"},
				},
			}}
			if err := s.save(); err != nil {
				t.Fatal(err)
			}
			priorItems := s.Items
			priorValues := slices.Clone(priorItems)
			// A file in the parent position deterministically prevents the
			// next checkpoint write, independent of filesystem permissions.
			blocker := filepath.Join(root, "not-a-directory")
			if err := os.WriteFile(blocker, nil, 0600); err != nil {
				t.Fatal(err)
			}
			s.path = filepath.Join(blocker, "worker.json")
			e.settle(s, tr, stop.reason, stop.err, false)
			if !reflect.DeepEqual(priorItems, priorValues) {
				t.Fatalf("failed settlement mutated the prior item slice: %+v", priorItems)
			}
			reopened, err := readSession(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range []*session{s, reopened} {
				items := projectWorkerItems(state.Items, false)
				if len(items) != 2 || items[0].ID != "earlier-input" || state.Operations[tr.request].Outcome != "unknown" || state.Phase != "unknown" {
					t.Fatalf("uncertain checkpoint did not preserve its original binding: %+v", items)
				}
				requireContinuationRows(t, items, tr.request, tr.id, "unknown", false)
			}
		})
	}
}

func TestACPBotContinuationTimelineAndOriginalReceipt(t *testing.T) {
	for _, result := range []struct{ action, outcome string }{
		{"accept", "accepted"}, {"reject", "rejected"}, {"disconnect", "unknown"},
	} {
		t.Run(result.action, func(t *testing.T) {
			options := fixtureOptions(t, "continuation")
			e := fixtureEngine(t, options, true)
			root := options.Directory
			owner := &interruptedReceiptRead{Engine: e}
			m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, owner, e, e.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			b, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), Antigravity, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(b.Stop)
			if err := b.ConfigureTasks(m, nil); err != nil {
				t.Fatal(err)
			}
			service := backend.NewService(e, nil, nil, nil, nil)
			service.ConfigureWorkerTaskView(m)
			first, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "fixture-initial", Prompt: "Inspect the synthetic fixture."})
			if err != nil || first.Outcome != "accepted" && first.Outcome != "sent" && !first.InputPending {
				t.Fatalf("initial input: %+v %v", first, err)
			}
			waitFor(t, e, func(api.Snapshot) bool {
				state, _ := e.ReadWork(t.Context(), first.ID)
				return state.Status == "completed"
			})
			e.mu.Lock()
			original := e.workers[first.ID].connection
			e.mu.Unlock()
			if result.action == "accept" {
				// Fill more than one native page so refresh and pagination can use
				// the same production history API as the desktop and Web.
				for i := range workerread.PageSize {
					seed := fmt.Sprintf("Synthetic history input %d.", i+1)
					done, err := m.SendTask(t.Context(), api.TaskMessage{ID: first.ID, RequestID: fmt.Sprintf("history-input-%d", i+1), Prompt: seed})
					if err != nil || done.Outcome != "accepted" && done.Outcome != "sent" && !done.InputPending {
						t.Fatalf("seed history %d: %+v %v", i, done, err)
					}
					waitWorkerInput(t, e, m, first.ID, fmt.Sprintf("history-input-%d", i+1), "accepted")
				}
			}
			const prompt = "fixture-input-receipt:followup"
			send := func(ctx context.Context, call string) api.ToolResult {
				ctx = api.WithToolInvocation(ctx, api.ToolInvocation{Provider: Antigravity, Session: "fixture-resident", Turn: "fixture-turn", CallID: call})
				args, _ := json.Marshal(map[string]string{"task": first.ID, "prompt": prompt})
				return b.CallTool(ctx, "delegate", args)
			}
			reconcile := func(request string) api.WorkOperation {
				args, _ := json.Marshal(map[string]any{"request": map[string]string{"type": "read", "task": first.ID, "requestId": request}})
				out := b.CallTool(t.Context(), "tasks", args)
				if out.IsError {
					t.Fatalf("Bot reconcile: %v", out.StructuredContent)
				}
				return out.StructuredContent["data"].(api.WorkOperation)
			}
			type frame struct {
				Observation  api.WorkerTaskObservation `json:"observation"`
				Tasks        []api.Task                `json:"tasks"`
				Conversation api.TaskConversation      `json:"conversation"`
				Earlier      api.TaskConversation      `json:"earlier"`
			}
			frames := make(map[string]frame)
			capture := func(name string) frame {
				t.Helper()
				obs, err := service.WorkerTaskObservation(t.Context(), first.ID)
				if err != nil {
					t.Fatal(err)
				}
				head, err := service.WorkerTaskHistory(t.Context(), first.ID, "")
				if err != nil {
					t.Fatal(err)
				}
				f := frame{Observation: obs, Conversation: head}
				if result.action == "accept" {
					f.Tasks = service.WorkerTasks()
					if len(f.Tasks) != 1 || f.Tasks[0].ID != first.ID || f.Tasks[0].Status != obs.Task.Status || f.Tasks[0].Outcome != obs.Task.Outcome {
						t.Fatalf("%s: workbench catalog lost or changed the original task: %+v", name, f.Tasks)
					}
				}
				if before := head.History.Before; before != "" {
					f.Earlier, err = service.WorkerTaskHistory(t.Context(), first.ID, before)
					if err != nil {
						t.Fatal(err)
					}
				}
				frames[name] = f
				return f
			}
			before := capture("before")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			owner.fail.Store(true)
			returned := make(chan api.ToolResult, 1)
			go func() { returned <- send(ctx, "fixture-send") }()
			waitReceiptMarker(t, filepath.Join(first.Workspace, "followup.entered"))
			waitFor(t, e, func(api.Snapshot) bool {
				obs, _ := e.ObserveWork(t.Context(), first.ID)
				return slices.ContainsFunc(obs.Items, func(item api.Item) bool { return item.TurnKey == obs.State.TurnKey && item.WorkerTool != nil })
			})
			e.mu.Lock()
			current := e.workers[first.ID]
			sameOwner := current.connection == original && !original.usingV2()
			request, turnID := current.active.request, current.active.id
			e.mu.Unlock()
			if !sameOwner {
				t.Fatal("continuation changed its original ACP session")
			}
			// Even a late, identical echo has no link to the active RPC.
			echo := wire.SessionUpdate{UserMessageChunk: &wire.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk", Content: wire.TextBlock(prompt),
			}}
			if err := original.SessionUpdate(t.Context(), wire.SessionNotification{SessionId: original.id, Update: echo}); err != nil {
				t.Fatal(err)
			}
			reply := waitReceiptResult(t, returned)
			data := reply.StructuredContent["data"].(map[string]any)
			if reply.StructuredContent["outcome"] != "sent" || data["outcome"] != "sent" || data["requestId"] != request || !owner.fail.Load() {
				t.Fatalf("dispatch waited for or polled the original receipt: %v", reply.StructuredContent)
			}
			cancel()
			if _, err := m.ReconcileTaskRequest(t.Context(), first.ID, request); err == nil {
				t.Fatal("expected transient lookup failure")
			}
			if got, err := m.ReconcileTaskRequest(t.Context(), first.ID, request); err != nil || got.Outcome != "sent" || got.Pending {
				t.Fatalf("activity or same-text echo confirmed input: %+v %v", got, err)
			}
			live := capture("running")
			requireContinuationRows(t, live.Observation.Items, request, turnID, "sent", true)
			requireContinuationRows(t, live.Conversation.History.Items, request, turnID, "sent", true)
			assertNativeReceipt(t, e, first.ID, request, "unknown")
			if result.action == "accept" {
				listed := live.Tasks[0]
				if listed.Status != "running" || listed.Outcome != "sent" || listed.AwaitingInput || live.Observation.ActiveTurnKey != turnID ||
					listed.CreatedAt != before.Tasks[0].CreatedAt || listed.LastActivityAt == "" {
					t.Fatalf("original active turn and unresolved input must coexist in the workbench: %+v", listed)
				}
				out := b.CallTool(t.Context(), "tasks", json.RawMessage(`{"request":{"type":"list","limit":1}}`))
				if out.IsError {
					t.Fatalf("Bot list: %v", out.StructuredContent)
				}
				entries := out.StructuredContent["data"].(map[string]any)["tasks"].([]api.TaskHistoryEntry)
				if len(entries) != 1 || entries[0].ID != listed.ID || entries[0].Status != listed.Status {
					t.Fatalf("Bot history disagrees with workbench: %+v", entries)
				}
				t.Logf("%s: list=%s/%s receipt=sent activity=%s", listed.ID, listed.Status, listed.Outcome, listed.LastActivityAt)
			}
			releaseReceipt(t, first.Workspace, "followup", result.action)
			waitFor(t, e, func(api.Snapshot) bool {
				obs, _ := e.ObserveWork(t.Context(), first.ID)
				return obs.State.Activity != "active" && !obs.State.InputReceipt.Pending
			})
			if got := reconcile(request); got.RequestID != request || got.Outcome != result.outcome || got.Pending {
				t.Fatalf("original reconcile after settlement: %v", got)
			}
			status := result.outcome
			if status == "accepted" {
				status = "completed"
			}
			final := capture("settled")
			if result.action == "accept" && (final.Tasks[0].Status != "completed" || final.Tasks[0].Outcome != "accepted" || final.Observation.ActiveTurnKey != "") {
				t.Fatalf("settlement did not return the original workbench row to completed: %+v", final.Tasks[0])
			}
			requireContinuationRows(t, final.Conversation.History.Items, request, turnID, status, result.outcome == "accepted")
			assertNativeReceipt(t, e, first.ID, request, result.outcome)
			reopened := fixtureEngine(t, options, true)
			read := workerread.WithPage(t.Context(), "")
			if _, err := reopened.ReadWorkConversation(read, first.ID); err != nil {
				t.Fatal(err)
			}
			requireContinuationRows(t, workerread.History(read).Items, request, turnID, status, result.outcome == "accepted")
			if same := send(t.Context(), "fixture-send").StructuredContent["data"].(map[string]any); same["requestId"] != request || same["outcome"] != result.outcome {
				t.Fatalf("existing invocation changed original receipt: %v", same)
			}
			if _, err := os.Stat(filepath.Join(first.Workspace, "followup.replayed")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("original prompt was dispatched again", err)
			}
			if result.action != "accept" {
				return
			}
			if err := os.Remove(filepath.Join(first.Workspace, "followup.entered")); err != nil {
				t.Fatal(err)
			}
			second, _ := send(t.Context(), "fixture-same-text").StructuredContent["data"].(map[string]any)
			nextRequest, _ := second["requestId"].(string)
			if nextRequest == "" || nextRequest == request || second["outcome"] != "accepted" && second["outcome"] != "sent" && second["outcome"] != "pending" {
				t.Fatalf("same text with new request did not run independently: %v", second)
			}
			waitWorkerInput(t, e, m, first.ID, nextRequest, "accepted")
			next := capture("same-text")
			if f := os.Getenv("BOT_WORKER_CONTINUATION_REPLAY"); f != "" {
				output, err := json.Marshal(frames)
				if err == nil {
					err = os.WriteFile(f, output, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			count := 0
			for _, row := range next.Conversation.History.Items {
				if row.Kind == "user" && row.Text == prompt {
					count++
				}
			}
			if count != 2 {
				t.Fatalf("same-text rows = %d, want two distinct original requests", count)
			}
		})
	}
}

type interruptedReceiptRead struct {
	*Engine
	fail atomic.Bool
}

func (e *interruptedReceiptRead) ReadWorkOperation(ctx context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	if e.fail.Swap(false) {
		return api.WorkOperation{}, errors.New("synthetic observation unavailable")
	}
	return e.Engine.ReadWorkOperation(ctx, q)
}

func requireContinuationRows(t *testing.T, rows []api.Item, request, turn, status string, tools bool) {
	t.Helper()
	count, first := 0, -1
	for i, row := range rows {
		if row.TurnKey != turn {
			continue
		}
		if first == -1 {
			first = i
		}
		if row.RequestID == request && row.Kind == "user" {
			count++
			if i != first || row.ID != request || row.HistoryID != request || row.Status != status {
				t.Fatalf("continuation row %s was reordered or has wrong status %s", row.ID, row.Status)
			}
		}
	}
	if count != 1 || tools != slices.ContainsFunc(rows, func(row api.Item) bool { return row.TurnKey == turn && row.WorkerTool != nil }) {
		t.Fatalf("expected one original input and tools=%t, got inputs=%d", tools, count)
	}
}

func TestACPWorkerDeliverableUsesOriginalPhaseAndTurn(t *testing.T) {
	s := &session{}
	s.Items = []api.Item{
		{ID: "a", TurnKey: "old", Kind: "assistant", Status: "completed", WorkerPhase: "final_answer", Text: "old result"},
		{ID: "b", TurnKey: "turn", Kind: "assistant", Status: "completed", Text: "progress"},
		{ID: "c", TurnKey: "turn", Kind: "assistant", Status: "completed", WorkerPhase: "final_answer", Text: "verified"},
	}
	e := &Engine{workers: map[string]*session{"task": s}}
	state := api.WorkState{ExecutionKey: "turn", TurnKey: "turn", Task: api.Task{Status: "completed"}}
	for _, confirmed := range []bool{true, false} {
		if !confirmed {
			s.Items[2].WorkerPhase = ""
		}
		ctx := workerread.WithHistory(t.Context())
		messages, err := e.ReadWorkConversation(ctx, "task")
		got := workerread.Deliverable(state, workerread.History(ctx), messages)
		if err != nil || len(messages) != 3 || confirmed && (len(got) != 1 || got[0].Text != "verified") || !confirmed && len(got) != 0 {
			t.Fatal(got, err)
		}
	}
}

func TestACPV1WorkerDisconnectBetweenSettlementAndObserver(t *testing.T) {
	e := fixtureEngine(t, fixtureOptions(t, "continuation"), true)
	workspace, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id, request = "original-worker", "original-send"
	tr := &turn{id: "second-turn", request: request, done: make(chan struct{})}
	s := &session{path: filepath.Join(workspace, "worker.json"), active: tr, savedSession: savedSession{
		Version: 1, Workspace: workspace, Phase: "working", Turn: tr.id,
		Task: api.Task{ID: id, Status: "running"}, LastReceipt: api.Receipt{ID: request, Outcome: "unknown"},
		Operations: map[string]operation{request: {Kind: "send", Turn: tr.id, Outcome: "unknown", Fingerprint: "digest"}},
	}}
	// Drive the two callbacks in the order where the SDK waiter wins.
	c, err := e.launch(t.Context(), s, workspace, "", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.close() })
	e.mu.Lock()
	s.Session, s.connection = string(c.id), c
	e.workers[id] = s
	e.mu.Unlock()
	_ = c.close()
	e.settle(s, tr, "", wire.ErrConnectionClosed, false)
	q := api.WorkOperationQuery{TaskID: id, RequestID: request, Kind: "send", Fingerprint: "digest"}
	check := func(pending bool) {
		t.Helper()
		op, err := e.ReadWorkOperation(t.Context(), q)
		if err != nil || op.WorkOperationQuery != q || op.Pending != pending || op.Outcome != "unknown" {
			t.Fatalf("want original unconfirmed input pending=%t, got %+v %v", pending, op, err)
		}
	}
	check(true)
	e.observeConnection(s, c, false)
	check(false)
}
