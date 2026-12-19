package acp

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestACPMissingWorkerWorkspace(t *testing.T) {
	opts := fixtureOptions(t, "release-cwd")
	e := fixtureEngine(t, opts, true)
	workspace := filepath.Join(opts.Directory, "workspace")
	work := api.WorkStart{ID: "worker", Workspace: workspace, TaskStart: api.TaskStart{RequestID: "start", Prompt: "first"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), work.ID); return v.Status == "completed" })
	if err := os.Rename(workspace, workspace+"-moved"); err != nil {
		t.Fatal(err)
	}
	verify := func(e *Engine) {
		t.Helper()
		in := api.TaskMessage{ID: work.ID, RequestID: "followup", Prompt: "again"}
		task, err := e.SendWork(t.Context(), in)
		_, statErr := os.Stat(workspace)
		if !errors.Is(err, api.ErrTaskWorkspaceUnavailable) || task.Outcome != "rejected" || !errors.Is(statErr, os.ErrNotExist) || e.WorkMessageRecorded(in) {
			t.Fatalf("missing workspace: outcome=%s, error=%v, stat=%v", task.Outcome, err, statErr)
		}
	}
	verify(e)
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	verify(fixtureEngine(t, opts, true))
}

func TestACPDecisionReceipt(t *testing.T) {
	opts := fixtureOptions(t, "")
	e := fixtureEngine(t, opts, true)
	work := api.WorkStart{ID: "worker", Workspace: filepath.Join(opts.Directory, "workspace"), TaskStart: api.TaskStart{RequestID: "start", Prompt: "needs-answer"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	v := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
	d := api.WorkDecision{TaskID: work.ID, RequestID: "original-answer", Decision: api.Decision{ID: v.Approvals[0].ID, Choice: "accept", Answers: map[string][]string{"value": {"one"}}}}
	if err := e.DecideWork(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), work.ID); return v.Status == "completed" })
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e = fixtureEngine(t, opts, true)
	if err := e.DecideWork(t.Context(), d); err != nil {
		t.Fatal("duplicate decision after restart", err)
	}
	other := d
	other.Decision.Choice = "decline"
	if err := e.DecideWork(t.Context(), other); err == nil {
		t.Fatal("accepted conflicting decision payload")
	}
	op, err := e.ReadWorkOperation(t.Context(), api.WorkOperationQuery{TaskID: work.ID, RequestID: d.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(d)})
	if err != nil || op.Outcome != "accepted" {
		t.Fatalf("completed Worker with confirmed answer write, readback=%s err=%v", op.Outcome, err)
	}
}

func TestACPDraftUnknownStop(t *testing.T) {
	opts := fixtureOptions(t, "")
	opts.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{"custom-stop", "unspecified-stop"} {
		if _, err := e.Submit(t.Context(), api.Submission{ID: prompt, Text: prompt}, nil); err != nil {
			t.Fatal(err)
		}
		v := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "unknown" && v.CanSend && v.LastReceipt.ID == prompt })
		if v.LastReceipt.Outcome != "accepted" {
			t.Fatalf("insertion receipt changed after idle: %+v", v.LastReceipt)
		}
	}
}

func TestACPV1MessageBoundaries(t *testing.T) {
	opts := fixtureOptions(t, "")
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Submit(t.Context(), api.Submission{ID: "req", Text: "hold-unconfirmed"}, nil); err != nil {
		t.Fatal(err)
	}
	c := e.resident.connection
	for _, s := range []wire.MessageId{"one", "two"} {
		update := wire.UpdateAgentMessageText(string(s))
		update.AgentMessageChunk.MessageId = &s
		if err := c.SessionUpdate(t.Context(), wire.SessionNotification{SessionId: c.id, Update: update}); err != nil {
			t.Fatal(err)
		}
	}
	var rows []string
	for _, i := range e.Snapshot().Items {
		if i.Kind == "assistant" {
			rows = append(rows, i.Text)
		}
	}
	if err := e.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(s api.Snapshot) bool { return s.Phase == "interrupted" })
	if !slices.Equal(rows, []string{"one", "two"}) {
		t.Errorf("two native message IDs yielded %d rows: %q", len(rows), rows)
	}
}

func TestACPScreenshotCapability(t *testing.T) {
	opts := fixtureOptions(t, "")
	opts.Agent.Args = []string{"--acp-draft-fixture"}
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := backend.NewService(e, nil, nil, nil, nil)
	img, err := base64.StdEncoding.DecodeString(pngFixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(opts.Directory, "screen.png")
	if err := os.WriteFile(path, img, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := backend.SubmitScreen(t.Context(), service, api.Submission{ID: "screen", Text: "ask"}, []api.InputFile{{Name: "screen.png", Path: path}})
	if err != nil || r.Outcome == "rejected" {
		t.Fatalf("screen submission = %+v, %v", r, err)
	}
	v := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
	if !slices.ContainsFunc(v.Items, func(i api.Item) bool { return i.Kind == "assistant" && len(i.Artifacts) == 1 }) {
		t.Fatal("Agent did not echo the submitted screenshot")
	}
}

func TestACPV1BusyWorkerAcceptsSecondPromptAfterCleanWrite(t *testing.T) {
	opts := fixtureOptions(t, "receipt")
	e := fixtureEngine(t, opts, true)
	work := api.WorkStart{ID: "worker", Workspace: filepath.Join(opts.Directory, "workspace"),
		TaskStart: api.TaskStart{RequestID: "start", Prompt: "fixture-input-receipt:busy"}}
	startTask, err := e.StartWork(t.Context(), work)
	if err != nil {
		t.Fatal(err)
	}
	if startTask.Outcome != "sent" || startTask.InputPending || startTask.Status != "running" {
		t.Fatalf("v1 start after clean write = %+v, want running/sent non-pending", startTask)
	}
	waitReceiptMarker(t, filepath.Join(work.Workspace, "busy.entered"))
	e.mu.Lock()
	done := e.workers[work.ID].active.done
	e.mu.Unlock()
	t.Cleanup(func() {
		// The original turn can still be saving when process cleanup returns.
		_ = publishReceiptMarker(filepath.Join(work.Workspace, "busy.release"), []byte("complete"))
		_ = publishReceiptMarker(filepath.Join(work.Workspace, "second.release"), []byte("complete"))
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("original ACP fixture turn did not settle before cleanup")
		}
	})
	in := api.TaskMessage{ID: work.ID, RequestID: "later", Prompt: "fixture-input-receipt:second"}
	task, err := e.SendWork(t.Context(), in)
	if err != nil || task.Outcome != "sent" || task.InputPending || !e.WorkMessageRecorded(in) {
		t.Fatalf("v1 busy Worker second prompt outcome=%s pending=%t recorded=%t error=%v", task.Outcome, task.InputPending, e.WorkMessageRecorded(in), err)
	}
	waitReceiptMarker(t, filepath.Join(work.Workspace, "second.entered"))
	if err := publishReceiptMarker(filepath.Join(work.Workspace, "busy.release"), []byte("complete")); err != nil {
		t.Fatal(err)
	}
	if err := publishReceiptMarker(filepath.Join(work.Workspace, "second.release"), []byte("complete")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), work.ID); return v.Status == "completed" })
}

func TestACPFinishedWorkerProcesses(t *testing.T) {
	for _, mode := range []string{"load", "no-load"} {
		t.Run(mode, func(t *testing.T) {
			opts := fixtureOptions(t, mode)
			e := fixtureEngine(t, opts, true)
			var first *connection
			ids := []string{"one", "two", "three"}
			for _, id := range ids {
				work := api.WorkStart{ID: id, Workspace: filepath.Join(opts.Directory, id), TaskStart: api.TaskStart{RequestID: id, Prompt: "first"}}
				if _, err := e.StartWork(t.Context(), work); err != nil {
					t.Fatal(err)
				}
				waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), id); return v.Status == "completed" })
				if id == "one" {
					e.mu.Lock()
					first = e.workers[id].connection
					e.mu.Unlock()
				}
			}
			waitFor(t, e, func(api.Snapshot) bool {
				e.mu.Lock()
				defer e.mu.Unlock()
				return e.workers["one"].connection == nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := first.process.Wait(ctx); err != nil {
				t.Fatal(err)
			}
			in := api.TaskMessage{ID: "one", RequestID: "followup", Prompt: "again"}
			task, err := e.SendWork(t.Context(), in)
			if mode == "no-load" {
				if !errors.Is(err, errSessionNotRestorable) || task.Outcome != "rejected" || e.WorkMessageRecorded(in) {
					t.Fatalf("non-resumable session = %+v, %v", task, err)
				}
				history, err := e.ReadWorkConversation(t.Context(), "one")
				if err != nil || len(history) != 2 {
					t.Fatalf("retired session history rows=%d, error=%v", len(history), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), "one"); return v.Status == "completed" })
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.workers["one"].connection == first || e.workers["one"].Session != string(first.id) {
				t.Fatal("evicted Worker did not reopen its original session")
			}
		})
	}
}
