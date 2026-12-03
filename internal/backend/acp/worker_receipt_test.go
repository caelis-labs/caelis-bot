package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestACPWorkerInputReceiptThroughBot(t *testing.T) {
	for _, tc := range []struct {
		name, release, outcome string
		delay                  time.Duration
	}{
		{"slow first event", "accept", "accepted", 5500 * time.Millisecond},
		{"native refusal", "reject", "rejected", 0},
		{"disconnect without evidence", "disconnect", "unknown", 0},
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
				return r.CallTool(ctx, "bot_delegate", args)
			}
			result := make(chan api.ToolResult, 1)
			start := time.Now()
			go func() { result <- call() }()
			waitReceiptMarker(t, filepath.Join(workspace, "start.entered"))
			before := time.Now()
			select {
			case early := <-result:
				t.Fatalf("session opened and prompt was written, but no acceptance evidence exists: %v", early.StructuredContent)
			case <-time.After(tc.delay):
			}
			releaseReceipt(t, workspace, "start", tc.release)
			out := waitReceiptResult(t, result)
			t.Logf("prompt entered=%s; held=%s; Bot reply=%s", before.Sub(start), tc.delay, time.Since(start))
			data, _ := out.StructuredContent["data"].(map[string]any)
			if out.IsError != (tc.outcome != "accepted") || data["outcome"] != tc.outcome {
				t.Fatalf("Bot receipt: %v", out.StructuredContent)
			}
			if tc.outcome == "rejected" && out.StructuredContent["error"].(map[string]string)["code"] != "submission_rejected" {
				t.Fatalf("definite refusal presented as uncertainty: %v", out.StructuredContent)
			}
			id, _ := data["id"].(string)
			request, _ := data["requestId"].(string)
			if id == "" || request == "" {
				t.Fatal("no original receipt identity")
			}
			op, err := m.ReconcileTaskRequest(t.Context(), id, request)
			if err != nil || op.Outcome != tc.outcome || op.Pending {
				t.Fatalf("original outcome=%q pending=%t error=%v", op.Outcome, op.Pending, err)
			}
			if tc.outcome != "rejected" {
				if card := waitReceiptResult(t, started); card.ID != id || card.Outcome != tc.outcome {
					t.Fatalf("start presentation: %+v", card)
				}
			} else if len(started) != 0 {
				t.Fatal("native rejection emitted a start card")
			}
			repeat := call()
			if data, _ := repeat.StructuredContent["data"].(map[string]any); data["id"] != id || data["requestId"] != request {
				t.Fatalf("same invocation changed identity: %v", repeat.StructuredContent)
			}
			if _, err := os.Stat(filepath.Join(workspace, "start.replayed")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("original input replayed or marker unreadable: %v", err)
			}
			assertNativeReceipt(t, e, id, request, tc.outcome)
		})
	}
}

func TestACPWorkerFollowupLateReceipt(t *testing.T) {
	e, m, root := receiptFixture(t)
	service := backend.NewService(e, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	in := api.TaskStart{RequestID: "initial-request", Prompt: "complete the fixture"}
	task, err := m.StartTask(t.Context(), in)
	if err != nil || task.Outcome != "accepted" {
		t.Fatalf("initial receipt=%+v, %v", task, err)
	}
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
			if got := waitReceiptResult(t, result); got.ID != request || got.Outcome != "unknown" {
				t.Fatalf("unconfirmed continuation: %+v", got)
			}
			if got := m.WorkerPendingFollowup(task.ID); got != request {
				t.Fatalf("pending followup=%q, want original %q", got, request)
			}
		}
		releaseReceipt(t, task.Workspace, name, "accept")
		if name == "followup" {
			if got := waitReceiptResult(t, result); got.ID != request || got.Outcome != "accepted" {
				t.Fatalf("continuation receipt: %+v", got)
			}
		}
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

func releaseReceipt(t *testing.T, workspace, gate, action string) {
	t.Helper()
	path := filepath.Join(workspace, gate+".release")
	if err := os.WriteFile(path+".tmp", []byte(action), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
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
		if item.Kind == "user" && item.RequestID == request {
			count++
		}
	}
	if (outcome == "accepted" && count != 1) || (outcome != "accepted" && count != 0) {
		t.Fatalf("persisted user-message count=%d for %s", count, outcome)
	}
}
