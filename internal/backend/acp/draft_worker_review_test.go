package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestACPV2WorkerUnknownForegroundBlocksNewInput(t *testing.T) {
	for _, scenario := range []string{"explicit-unknown", "lost-after-resume"} {
		t.Run(scenario, func(t *testing.T) {
			e, _, service, callTool := draftWorkerHarness(t)
			workspace := t.TempDir()
			first := callTool(t.Context(), "bot_delegate", "start", map[string]string{"prompt": "worker-bridge:start-running", "workspace": workspace})
			if first.IsError {
				t.Fatal(first.StructuredContent)
			}
			id := first.StructuredContent["data"].(map[string]any)["id"].(string)
			if scenario == "explicit-unknown" {
				set := callTool(t.Context(), "bot_delegate", "simulate-unknown", map[string]string{"task": id, "prompt": "worker-bridge:set-unknown"})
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
			if err != nil || view.CanContinue || view.Task.CanPromptWhileActive {
				t.Fatalf("unknown foreground shown as actionable: %+v %v", view, err)
			}
			workbench := service.ContinueWorkerTask(t.Context(), id, "workbench-blocked", "worker-bridge:unexpected-workbench")
			delegate := callTool(t.Context(), "bot_delegate", "blocked", map[string]string{"task": id, "prompt": "worker-bridge:unexpected-delegate"})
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
	first := callTool(t.Context(), "bot_delegate", "start", map[string]string{"prompt": "worker-bridge:start-running", "workspace": workspace})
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
		card = v.Approvals[0]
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
