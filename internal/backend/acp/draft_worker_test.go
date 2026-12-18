package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func (a *draftFixture) sendBridgeState(id v2.SessionId, state string) error {
	var update v2.SessionUpdate
	fields := `{"sessionUpdate":"state_update","state":"` + state + `"}`
	if state == "idle" {
		fields = `{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn"}`
	}
	if err := json.Unmarshal([]byte(fields), &update); err != nil {
		return err
	}
	return a.rpc().SessionUpdate(context.Background(), v2.UpdateSessionNotification{SessionId: id, Update: update})
}

func (a *draftFixture) bridgePrompt(ctx context.Context, in v2.PromptRequest, name string) (v2.PromptResponse, error) {
	if in.IdempotencyKey == nil {
		return v2.PromptResponse{}, wire.NewInvalidParams(nil)
	}
	// The claim stays present for duplicate detection. Publish the request
	// marker atomically so the controller can never read a partial record.
	claim, err := os.OpenFile(name+".claim", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		_ = os.WriteFile(name+".replayed", nil, 0600)
		return v2.PromptResponse{}, wire.NewInvalidParams(nil)
	}
	if err = claim.Close(); err != nil {
		return v2.PromptResponse{}, err
	}
	marker := []byte(string(in.SessionId) + "|" + string(*in.IdempotencyKey))
	if err = os.WriteFile(name+".tmp", marker, 0600); err != nil {
		return v2.PromptResponse{}, err
	}
	if err = os.Rename(name+".tmp", name+".entered"); err != nil {
		return v2.PromptResponse{}, err
	}
	wait := func(gate string) error {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Stat(gate + ".release"); err == nil {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
			}
		}
	}
	switch name {
	case "held-until-stop":
		select {
		case <-ctx.Done():
			return v2.PromptResponse{}, ctx.Err()
		case <-a.cancelled:
		}
		if err := os.WriteFile("stop.entered", nil, 0600); err != nil {
			return v2.PromptResponse{}, err
		}
		if err := wait("stop"); err != nil {
			return v2.PromptResponse{}, err
		}
		end := v2.IdleStateUpdate{Cancelled: &v2.IdleStateUpdateCancelled{StopReason: "cancelled"}}
		state := v2.StateUpdate{Idle: &v2.StateUpdateIdle{State: "idle", IdleStateUpdate: end}}
		update := v2.SessionUpdate{StateUpdate: &v2.SessionStateUpdate{SessionUpdate: "state_update", StateUpdate: state}}
		if err := a.rpc().SessionUpdate(ctx, v2.UpdateSessionNotification{SessionId: in.SessionId, Update: update}); err != nil {
			return v2.PromptResponse{}, err
		}
		return v2.PromptResponse{}, wire.NewRequestCancelled(nil)
	case "slow-start":
		if err := wait(name); err != nil {
			return v2.PromptResponse{}, err
		}
	case "held":
		if err := wait("idle-gap"); err != nil {
			return v2.PromptResponse{}, err
		}
		if err := a.sendBridgeState(in.SessionId, "idle"); err != nil {
			return v2.PromptResponse{}, err
		}
		if err := wait(name); err != nil {
			return v2.PromptResponse{}, err
		}
	case "reject", "reject-workbench":
		return v2.PromptResponse{}, wire.NewAuthRequired(nil)
	case "disconnect":
		_ = os.WriteFile("resume.expected", nil, 0600)
		os.Exit(0)
	}
	switch name {
	case "start-blocked":
		if err := a.sendBridgeState(in.SessionId, "requires_action"); err != nil {
			return v2.PromptResponse{}, err
		}
	case "set-unknown":
		if err := a.sendBridgeState(in.SessionId, "unknown"); err != nil {
			return v2.PromptResponse{}, err
		}
	case "start-running", "slow-start", "held":
		if err := a.sendBridgeState(in.SessionId, "running"); err != nil {
			return v2.PromptResponse{}, err
		}
	}
	result := v2.PromptResponse{MessageId: v2.MessageId("echo-" + name)}
	if name == "accepted-before-state" {
		// Resume with running after the caller closes the first transport.
		return result, os.WriteFile("resume.expected", nil, 0600)
	}
	echo := func() error {
		return a.rpc().SessionUpdate(context.Background(), v2.UpdateSessionNotification{SessionId: in.SessionId,
			Update: v2.SessionUpdate{UserMessage: &v2.SessionUpdateUserMessage{SessionUpdate: "user_message", MessageId: result.MessageId}}})
	}
	if name == "immediate" {
		// Exercise response-before-echo separately from the held fixture.
		err := wire.OnResponseWrite(ctx, func() {}, func(ok bool) {
			if ok {
				_ = echo()
			}
		})
		return result, err
	}
	if err := echo(); err != nil {
		return v2.PromptResponse{}, err
	}
	if name == "start-blocked" {
		go func() {
			_, _ = a.rpc().RequestPermission(context.Background(), v2.RequestPermissionRequest{
				SessionId: in.SessionId, Title: "Original fixture decision",
				Options: []v2.PermissionOption{{OptionId: "original-only", Name: "Allow once", Kind: "allow_once"}},
			})
		}()
	}
	return result, nil
}

func (a *draftFixture) requestResumedPermission(id v2.SessionId) {
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Stat("resume-state.release"); err == nil {
				_ = a.sendBridgeState(id, "requires_action")
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	res, err := a.rpc().RequestPermission(ctx, v2.RequestPermissionRequest{
		SessionId: id, Title: "Resumed fixture permission",
		Options: []v2.PermissionOption{{OptionId: "resumed-deny", Name: "Deny once", Kind: "reject_once"}},
	})
	if err == nil && res.Outcome.Selected != nil && res.Outcome.Selected.OptionId == "resumed-deny" {
		_ = os.WriteFile("resumed.permission.selected", nil, 0600)
	}
}

func draftWorkerHarness(t *testing.T) (*Engine, *tasks.Manager, *backend.Service, func(context.Context, string, string, map[string]string) api.ToolResult) {
	t.Helper()
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, options, true)
	root := options.Directory
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, e, e, e.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	service := backend.NewService(e, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	t.Cleanup(func() {
		if err := service.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), Antigravity, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	if err := r.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	return e, m, service, func(ctx context.Context, tool, call string, args map[string]string) api.ToolResult {
		invocation := api.ToolInvocation{Provider: Antigravity, Session: "resident", Turn: "turn", CallID: call}
		var input any = args
		if tool == "tasks" {
			input = map[string]any{"request": args}
		}
		data, _ := json.Marshal(input)
		return r.CallTool(api.WithToolInvocation(ctx, invocation), tool, data)
	}
}

func TestACPV2WorkerContinuesOriginalRunningOrBlockedSession(t *testing.T) {
	for _, entrance := range []string{"workbench", "delegate"} {
		for _, mode := range []string{"immediate", "held"} {
			t.Run(entrance+"/"+mode, func(t *testing.T) {
				e, m, service, callTool := draftWorkerHarness(t)
				workspace := t.TempDir()
				start := "start-running"
				wantStatus := "running"
				if mode == "held" {
					start, wantStatus = "start-blocked", "awaiting_approval"
				}
				first := callTool(t.Context(), "delegate", "first", map[string]string{"prompt": "worker-bridge:" + start, "workspace": workspace})
				if first.IsError {
					t.Fatalf("start rejected: %v", first.StructuredContent)
				}
				data := first.StructuredContent["data"].(map[string]any)
				id := data["id"].(string)
				var initial api.WorkerTaskObservation
				waitFor(t, e, func(api.Snapshot) bool {
					initial, _ = service.WorkerTaskObservation(t.Context(), id)
					return initial.Task.Status == wantStatus && initial.CanContinue && initial.StopToken != "" &&
						(mode != "held" || len(initial.Approvals) == 1)
				})
				result := make(chan api.Receipt, 1)
				go func() {
					text := "worker-bridge:" + mode
					if entrance == "workbench" {
						result <- service.ContinueWorkerTask(t.Context(), id, "workbench-followup", text)
						return
					}
					out := callTool(t.Context(), "delegate", "second", map[string]string{"task": id, "prompt": text})
					data, _ := out.StructuredContent["data"].(map[string]any)
					request, _ := data["requestId"].(string)
					outcome, _ := data["outcome"].(string)
					result <- api.Receipt{ID: request, Outcome: outcome}
				}()
				waitReceiptMarker(t, filepath.Join(workspace, mode+".entered"))
				firstSession, _ := bridgeMarker(t, workspace, start)
				secondSession, request := bridgeMarker(t, workspace, mode)
				if firstSession == "" || secondSession != firstSession || request == "" {
					t.Fatalf("second prompt changed session or lacked identity: %q %q", firstSession, secondSession)
				}
				got := waitReceiptResult(t, result)
				pending := got.Outcome == "unknown" && got.Pending && entrance == "workbench" || got.Outcome == "pending" && entrance == "delegate"
				if got.ID != request || !pending && (got.Outcome != "accepted" || mode == "held") {
					t.Fatalf("wrong submission result: %+v", got)
				}
				if mode == "held" {
					during, _ := service.WorkerTaskObservation(t.Context(), id)
					if during.Task.Status != wantStatus || during.StopToken != initial.StopToken ||
						len(during.Approvals) != 1 || during.Approvals[0].ID != initial.Approvals[0].ID {
						t.Fatalf("held input changed existing work or approval: %+v", during)
					}
					old, err := m.ReconcileTaskRequest(t.Context(), id, request)
					if err != nil || old.Outcome != "unknown" || !old.Pending ||
						!slices.ContainsFunc(during.Items, func(row api.Item) bool { return row.RequestID == request && row.Status == "pending" }) {
						t.Fatalf("held prompt lost live receipt: %+v %v", old, err)
					}
					releaseReceipt(t, workspace, "idle-gap", "finish previous")
					waitFor(t, e, func(api.Snapshot) bool {
						view, _ := service.WorkerTaskObservation(t.Context(), id)
						return view.Task.Status == "sending" && view.StopToken == ""
					})
					old, err = m.ReconcileTaskRequest(t.Context(), id, request)
					if err != nil || !old.Pending || old.Outcome != "unknown" {
						t.Fatalf("prior idle settled the held prompt: %+v %v", old, err)
					}
					releaseReceipt(t, workspace, mode, "insert now")
				}
				waitWorkerInput(t, e, m, id, request, "accepted")
				current, _ := service.WorkerTaskObservation(t.Context(), id)
				if (current.StopToken == initial.StopToken) != (mode == "immediate") || current.StopToken == "" {
					t.Fatalf("wrong foreground cancel target: %q -> %q", initial.StopToken, current.StopToken)
				}
				if _, err := os.Stat(filepath.Join(workspace, mode+".replayed")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("prompt was attempted again: %v", err)
				}
			})
		}
	}
}

func bridgeMarker(t *testing.T, workspace, name string) (string, string) {
	t.Helper()
	path := filepath.Join(workspace, name+".entered")
	waitReceiptMarker(t, path)
	raw, err := os.ReadFile(path)
	session, request, ok := strings.Cut(string(raw), "|")
	if err != nil || !ok {
		t.Fatalf("missing peer receipt: %q %v", raw, err)
	}
	return session, request
}

func TestACPV2WorkerDelayedStartAndDisconnectReconcileWithoutReplay(t *testing.T) {
	e, m, service, callTool := draftWorkerHarness(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	workspace := t.TempDir()
	result := make(chan api.ToolResult, 1)
	started := make(chan api.Task, 1)
	m.ObserveStarts(func(task api.Task) {
		service.ObserveChat(api.Snapshot{Items: []api.Item{{ID: "task-start:" + task.ID, Kind: "assistant", Status: "completed", Text: task.Title,
			Task: &api.TaskPresentation{ID: task.ID, Title: task.Title, Status: task.Status}}}})
		started <- task
	})
	go func() {
		result <- callTool(ctx, "delegate", "slow-first", map[string]string{"prompt": "worker-bridge:slow-start", "workspace": workspace})
	}()
	session, original := bridgeMarker(t, workspace, "slow-start")
	pending := waitReceiptResult(t, result)
	cancel() // A caller leaving after dispatch must not end the native prompt.
	data := pending.StructuredContent["data"].(map[string]any)
	if pending.IsError || data["outcome"] != "pending" || data["requestId"] != original {
		t.Fatalf("delayed first event treated as failure or acceptance: %v", pending.StructuredContent)
	}
	id := data["id"].(string)
	if card := waitReceiptResult(t, started); card.ID != id || card.Status != "sending" || !card.InputPending {
		t.Fatalf("main Bot card received an uncertainty state: %+v", card)
	}
	cardStatus := func() string {
		for _, item := range service.ChatSnapshot(0, "", "").Snapshot.Items {
			if item.Task != nil && item.Task.ID == id {
				return item.Task.Status
			}
		}
		return ""
	}
	if got := cardStatus(); got != "sending" {
		t.Fatalf("main Bot did not show the pending card: %q", got)
	}
	reconcile := callTool(t.Context(), "tasks", "check-slow-start", map[string]string{"type": "read", "task": id, "requestId": original})
	if reconcile.IsError || reconcile.StructuredContent["outcome"] != "pending" {
		t.Fatalf("reconciling a live submission surfaced uncertainty: %v", reconcile.StructuredContent)
	}
	releaseReceipt(t, workspace, "slow-start", "insert")
	waitFor(t, e, func(api.Snapshot) bool {
		op, _ := m.ReconcileTaskRequest(t.Context(), id, original)
		return op.Outcome == "accepted" && cardStatus() == "running"
	})
	rejectArgs := map[string]string{"task": id, "prompt": "worker-bridge:reject"}
	firstRefusal := callTool(t.Context(), "delegate", "reject", rejectArgs)
	_, refusedRequest := bridgeMarker(t, workspace, "reject")
	waitWorkerInput(t, e, m, id, refusedRequest, "rejected")
	if firstRefusal.IsError {
		if firstRefusal.StructuredContent["error"].(map[string]string)["reason"] != "worker_auth_required" {
			t.Fatal(firstRefusal.StructuredContent)
		}
	} else if firstRefusal.StructuredContent["data"].(map[string]any)["outcome"] != "pending" {
		t.Fatal(firstRefusal.StructuredContent)
	}
	for range 2 {
		refused := callTool(t.Context(), "delegate", "reject", rejectArgs)
		if !refused.IsError || refused.StructuredContent["error"].(map[string]string)["reason"] != "worker_auth_required" {
			t.Fatalf("missing actual authentication refusal on original or repeated call: %v", refused.StructuredContent)
		}
	}
	if _, err := os.Stat(filepath.Join(workspace, "reject.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rechecking a refusal sent its prompt again: %v", err)
	}
	reconcile = callTool(t.Context(), "tasks", "check-rejection", map[string]string{"type": "read", "task": id, "requestId": refusedRequest})
	guidance, _ := reconcile.StructuredContent["guidance"].(string)
	if reconcile.IsError || reconcile.StructuredContent["outcome"] != "rejected" || !strings.Contains(guidance, "Sign in") {
		t.Fatalf("reconciling a refusal did not preserve its guidance: %v", reconcile.StructuredContent)
	}
	workbench := service.ContinueWorkerTask(t.Context(), id, "workbench-auth", "worker-bridge:reject-workbench")
	if workbench.ID != "workbench-auth" || workbench.Outcome == "accepted" {
		t.Fatalf("workbench accepted the refused input: %+v", workbench)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		got := service.WorkerTaskReceipt(t.Context(), id, workbench.ID)
		return got.Outcome == "rejected" && got.Rejection == "worker_auth_required"
	})
	repeatRefusal := service.ContinueWorkerTask(t.Context(), id, workbench.ID, "worker-bridge:reject-workbench")
	if repeatRefusal.Outcome != "rejected" || repeatRefusal.Rejection != "worker_auth_required" {
		t.Fatalf("workbench retry lost the original refusal: %+v", repeatRefusal)
	}
	if _, err := os.Stat(filepath.Join(workspace, "reject-workbench.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workbench repeated a refused prompt: %v", err)
	}
	before, _ := service.WorkerTaskObservation(t.Context(), id)
	if before.Task.Status != "running" || before.StopToken == "" {
		t.Fatalf("refusal changed original foreground: %+v", before)
	}
	if out := service.ContinueWorkerTask(t.Context(), id, "lost-followup", "worker-bridge:disconnect"); out.Outcome == "accepted" {
		t.Fatalf("disconnect invented acceptance: %+v", out)
	}
	waitReceiptMarker(t, filepath.Join(workspace, "resumed"))
	if native, err := os.ReadFile(filepath.Join(workspace, "resumed")); err != nil || string(native) != session {
		t.Fatalf("recovery reopened another session: %q %v", native, err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		view, _ := service.WorkerTaskObservation(t.Context(), id)
		op := service.WorkerTaskReceipt(t.Context(), id, "lost-followup")
		return view.StopToken != "" && view.StopToken != before.StopToken && view.Task.Status == "running" && op.Outcome == "unknown" && !op.Pending
	})
	if got := service.StopWorkerTask(t.Context(), id, before.StopToken); got != "rejected" {
		t.Fatalf("pre-disconnect stop still targets resumed work: %q", got)
	}
	repeated := service.ContinueWorkerTask(t.Context(), id, "lost-followup", "worker-bridge:disconnect")
	if repeated.Outcome != "unknown" || repeated.Pending {
		t.Fatalf("repeated call changed the lost original result: %+v", repeated)
	}
	if _, err := os.Stat(filepath.Join(workspace, "disconnect.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery sent the original prompt again: %v", err)
	}
	fresh := callTool(t.Context(), "delegate", "fresh-after-resume", map[string]string{"task": id, "prompt": "worker-bridge:immediate"})
	if fresh.IsError {
		t.Fatalf("the now-known active Session could not receive a fresh input: %v", fresh.StructuredContent)
	}
	resumedSession, _ := bridgeMarker(t, workspace, "immediate")
	if resumedSession != session {
		t.Fatalf("fresh input moved from Session %q to %q", session, resumedSession)
	}
	assertNativeReceipt(t, e, id, original, "accepted")
	assertNativeReceipt(t, e, id, "lost-followup", "unknown")
}

func TestACPV2WorkerRecoversAfterReceiptBeforeFirstState(t *testing.T) {
	e, _, service, callTool := draftWorkerHarness(t)
	workspace := t.TempDir()
	const prompt = "accepted-before-state"
	start := callTool(t.Context(), "delegate", "start", map[string]string{"prompt": "worker-bridge:" + prompt, "workspace": workspace})
	if start.IsError {
		t.Fatalf("start rejected: %v", start.StructuredContent)
	}
	session, request := bridgeMarker(t, workspace, prompt)
	id := start.StructuredContent["data"].(map[string]any)["id"].(string)
	var first *connection
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		s := e.workers[id]
		first = s.connection
		return first != nil && s.Task.Status == "sending" && s.active == nil && len(s.draftPrompts) == 0
	})
	assertNativeReceipt(t, e, id, request, "accepted")
	_ = first.close()
	waitReceiptMarker(t, filepath.Join(workspace, "resumed"))
	if native, err := os.ReadFile(filepath.Join(workspace, "resumed")); err != nil || string(native) != session {
		t.Fatalf("recovery reopened another session: %q %v", native, err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		view, _ := service.WorkerTaskObservation(t.Context(), id)
		return view.Task.Status == "running" && view.StopToken != ""
	})
	assertNativeReceipt(t, e, id, request, "accepted")
	if _, err := os.Stat(filepath.Join(workspace, prompt+".replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery sent the accepted prompt again: %v", err)
	}
}

func TestACPV2WorkerPromptAcrossCancellation(t *testing.T) {
	for _, entrance := range []string{"workbench", "delegate"} {
		t.Run(entrance, func(t *testing.T) {
			e, m, service, call := draftWorkerHarness(t)
			workspace := t.TempDir()
			first, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "original-start", Prompt: "worker-bridge:start-running", Workspace: workspace})
			if err != nil {
				t.Fatal(err)
			}
			id := first.ID
			waitWorkerInput(t, e, m, id, "original-start", "accepted")
			before, err := service.WorkerTaskObservation(t.Context(), id)
			if err != nil || before.StopToken == "" {
				t.Fatal(before, err)
			}
			held := service.ContinueWorkerTask(t.Context(), id, "before-cancel", "worker-bridge:held-until-stop")
			if !held.Pending || held.Outcome != "unknown" {
				t.Fatal(held)
			}
			session, _ := bridgeMarker(t, workspace, "held-until-stop")
			if entrance == "workbench" {
				if outcome := service.StopWorkerTask(t.Context(), id, before.StopToken); outcome != "requested" {
					t.Fatal("inherited input acceptance", outcome)
				}
			} else {
				out := call(t.Context(), "tasks", "stop", map[string]string{"type": "stop", "task": id})
				if out.IsError || out.StructuredContent["data"].(map[string]any)["outcome"] != "unknown" {
					t.Fatal("inherited input acceptance", out.StructuredContent)
				}
			}
			waitReceiptMarker(t, filepath.Join(workspace, "stop.entered"))
			during, err := service.WorkerTaskObservation(t.Context(), id)
			if err != nil || during.StopToken != "" || !during.CanContinue || !during.Task.CanPromptWhileActive {
				t.Fatal(during, err)
			}
			status := call(t.Context(), "tasks", "status-after-cancel", map[string]string{"type": "read", "task": id, "view": "status"})
			if status.IsError || status.StructuredContent["data"].(map[string]any)["canPromptWhileActive"] != true {
				t.Fatal("missing negotiated Session capability", status.StructuredContent)
			}
			if outcome := service.StopWorkerTask(t.Context(), id, before.StopToken); outcome != "rejected" {
				t.Fatal("reused stop", outcome)
			}
			if entrance == "workbench" {
				got := service.ContinueWorkerTask(t.Context(), id, "after-cancel", "worker-bridge:slow-start")
				if !got.Pending || got.Outcome != "unknown" {
					t.Fatal(got)
				}
			} else {
				out := call(t.Context(), "delegate", "after", map[string]string{"task": id, "prompt": "worker-bridge:slow-start"})
				if out.IsError || out.StructuredContent["outcome"] != "pending" {
					t.Fatal(out.StructuredContent)
				}
			}
			after, req := bridgeMarker(t, workspace, "slow-start")
			if session != after || req == held.ID {
				t.Fatal(session, after, req)
			}
			releaseReceipt(t, workspace, "stop", "complete")
			waitFor(t, e, func(api.Snapshot) bool {
				state := e.WorkStates()[0]
				return state.StopAcknowledged && slices.ContainsFunc(state.InputReceipts, func(op api.WorkOperation) bool {
					return op.RequestID == held.ID && op.Outcome == "rejected" && op.Rejection == "worker_send_cancelled"
				})
			})
			if receipt := service.WorkerTaskReceipt(t.Context(), id, req); !receipt.Pending || receipt.Outcome != "unknown" {
				t.Fatal(receipt)
			}
			releaseReceipt(t, workspace, "slow-start", "insert")
			waitWorkerInput(t, e, m, id, req, "accepted")
			waitWorkerInput(t, e, m, id, held.ID, "rejected")
			next, err := service.WorkerTaskObservation(t.Context(), id)
			if err != nil || next.StopToken == "" || next.StopToken == before.StopToken || next.ActiveTurnKey == before.ActiveTurnKey {
				t.Fatal(next, err)
			}
		})
	}
}
