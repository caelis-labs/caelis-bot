package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// Match localWorkers: the router tags both reads and sends admitted human
// messages through the owner's existing session.
type workbenchRouter struct{ taggedCodexRouter }

func (r workbenchRouter) WorkStates() []api.WorkState {
	states := r.Session.WorkStates()
	for i := range states {
		states[i].Runtime = "codex"
	}
	return states
}

func (r workbenchRouter) ObserveWork(ctx context.Context, id string) (api.WorkObservation, error) {
	v, err := r.Session.ObserveWork(ctx, id)
	v.State.Runtime = "codex"
	return v, err
}

func (r workbenchRouter) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	if api.IsWorkerUserMessage(ctx, in) {
		return r.WorkerExecutionOwner().SendWork(ctx, in)
	}
	return r.Session.SendWork(ctx, in)
}

func workbenchPair(t *testing.T) (*Session, *sessionFixture, *taskFixture, *tasks.Manager) {
	t.Helper()
	s, f, d, _ := taskPair(t)
	router := workbenchRouter{taggedCodexRouter{s}}
	m, err := tasks.Open(filepath.Join(t.TempDir(), "workbench.json"), s.workRoot(), "codex", router, s, s.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return s, f, d, m
}

func TestWorkbenchSteerTargetsOriginalCodexTurn(t *testing.T) {
	s, f, d, m := workbenchPair(t)
	sendSynthetic(t, s, "synthetic-parent")
	task := newTask(t, m, "synthetic-worker")
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	view, err := service.WorkerTaskObservation(t.Context(), task.ID)
	if err != nil || !view.CanContinue || view.SteerToken == "" || view.SteerToken != s.WorkStates()[0].CurrentSteerToken() || view.Task.CanPromptWhileActive || view.StopToken == "" {
		t.Fatalf("status=%s current=%t active=%t stop=%t steer=%t concurrent=%t canContinue=%t err=%v", view.Task.Status, view.Task.StatusCurrent, view.ActiveTurnKey != "", view.StopToken != "", view.SteerToken != "", view.Task.CanPromptWhileActive, view.CanContinue, err)
	}
	const request = "synthetic-followup"
	send := func() api.Receipt {
		return service.SteerWorkerTask(t.Context(), task.ID, request, "Append this note", view.SteerToken)
	}
	if got := service.ContinueWorkerTask(t.Context(), task.ID, "untargeted-input", "Append this note"); got.Outcome != "rejected" {
		t.Fatal("untargeted busy prompt", got)
	}
	if got := send(); got.ID != request || got.Outcome != "accepted" || send() != got || service.WorkerTaskReceipt(t.Context(), task.ID, request) != got {
		t.Fatal("original receipt", got)
	}
	finishTask(s, f, task.ID, "completed")
	if _, err := m.ReadTask(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if got := send(); got.Outcome != "accepted" {
		t.Fatal("lost original receipt", got)
	}
	stale := api.TaskMessage{ID: task.ID, RequestID: "late-append", Prompt: "Keep this draft", SteerToken: view.SteerToken}
	if got, err := s.WorkerExecutionOwner().SendWork(api.WithWorkerUserMessage(t.Context(), stale), stale); err == nil || got.Outcome == "accepted" {
		t.Fatal("stale steer started another turn")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if d.starts != 1 || d.sends != 2 || d.resumed != nil || d.turnParams["threadId"] != "owned-worker-1" || d.turnParams["expectedTurnId"] != "owned-run-1" || d.turnParams["clientUserMessageId"] != request {
		t.Fatal("expected exactly one targeted steer, no resume or new turn", d.starts, d.sends, d.turnParams)
	}
}

func TestWorkbenchCodexSteerRechecksBeforeDispatch(t *testing.T) {
	for _, name := range []string{"other-turn", "owner", "missing-run", "pending", "unknown", "stop-pending", "stop-accepted", "stop-unknown", "offline"} {
		t.Run(name, func(t *testing.T) {
			s, f, d, m := workbenchPair(t)
			sendSynthetic(t, s, "synthetic-parent")
			task := newTask(t, m, "synthetic-worker")
			token := s.WorkStates()[0].CurrentSteerToken()
			if token == "" {
				t.Fatal("missing original steer target")
			}
			s.mu.Lock()
			w := s.binding.Tasks[task.ID]
			switch name {
			case "other-turn":
				w.Run = "later"
				s.childRuns[w.Thread] = w.Run
			case "owner":
				w.Owner = "other-owner"
			case "missing-run":
				delete(s.childRuns, w.Thread)
			case "pending":
				w.Pending = "pending-send"
			case "unknown":
				w.Requests["unconfirmed"] = taskReceipt{Kind: "send", Outcome: "unknown"}
			case "stop-pending":
				w.StopPendingRequest = "interruption"
			case "stop-accepted", "stop-unknown":
				w.Requests["stop"] = taskReceipt{Kind: "stop", ExecutionKey: s.workExecutionKeyLocked(w), Outcome: name[len("stop-"):]}
			case "offline":
				s.state.Connection = "reconnecting"
			}
			s.mu.Unlock()
			current := s.WorkStates()[0].CurrentSteerToken()
			if current == token || current != "" && name != "other-turn" {
				t.Fatal("unsafe steer target exposed")
			}
			in := api.TaskMessage{ID: task.ID, RequestID: "synthetic-draft", Prompt: "Keep this draft", SteerToken: token}
			// Simulate invalidation between the manager check and the native write.
			if _, err := s.WorkerExecutionOwner().SendWork(api.WithWorkerUserMessage(t.Context(), in), in); err == nil || s.WorkMessageRecorded(in) {
				t.Fatal("stale steer admitted")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if d.starts != 1 || d.sends != 1 || d.resumed != nil {
				t.Fatal("issued an extra native operation")
			}
		})
	}
}

func TestWorkbenchCodexSteerUnknownReceiptIsNeverReplayed(t *testing.T) {
	s, f, _, m := workbenchPair(t)
	sendSynthetic(t, s, "synthetic-parent")
	task := newTask(t, m, "synthetic-worker")
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	token := s.WorkStates()[0].CurrentSteerToken()
	var writes atomic.Int32
	f.mu.Lock()
	original := f.handle
	f.handle = func(msg wireMessage) (any, bool) {
		switch msg.Method {
		case "turn/steer", "turn/start":
			writes.Add(1)
			return map[string]any{}, true // No native Turn or echo confirming this request.
		}
		return original(msg)
	}
	f.mu.Unlock()
	const request = "unconfirmed-steer"
	for range 2 {
		got := service.SteerWorkerTask(t.Context(), task.ID, request, "Keep this draft", token)
		if got.ID != request || got.Outcome != "unknown" {
			t.Fatal("lost uncertain steer", got)
		}
	}
	v, err := service.WorkerTaskObservation(t.Context(), task.ID)
	if err != nil || v.CanContinue || v.SteerToken != "" || v.PendingFollowup != request || v.FollowupReceipt == nil || v.FollowupReceipt.ID != request || v.FollowupReceipt.Outcome != "unknown" {
		t.Fatal("unconfirmed steer was not held for reconciliation", err, v.PendingFollowup, v.FollowupReceipt)
	}
	if got := service.SteerWorkerTask(t.Context(), task.ID, "another-request", "Keep this draft", token); got.Outcome != "rejected" || writes.Load() != 1 {
		t.Fatal("unexpected native send", writes.Load(), got)
	}
}

func TestWorkbenchAttachmentsReachCodexTurn(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(map[bool]string{true: "steer", false: "continue-files-only"}[active], func(t *testing.T) {
			s, f, d, m := workbenchPair(t)
			sendSynthetic(t, s, "synthetic-parent")
			task := newTask(t, m, "synthetic-worker")
			if !active {
				finishTask(s, f, task.ID, "completed")
				if _, err := m.ReadTask(t.Context(), task.ID); err != nil {
					t.Fatal(err)
				}
			}
			service := backend.NewService(s, nil, nil, nil, nil)
			service.ConfigureWorkerTaskView(m)
			root := t.TempDir()
			files := []api.InputFile{{Name: "screen.png", Path: filepath.Join(root, "image")}, {Name: "notes.txt", Path: filepath.Join(root, "file")}}
			writeValidationPNG(t, files[0].Path)
			if err := os.WriteFile(files[1].Path, []byte("test payload"), 0600); err != nil {
				t.Fatal(err)
			}
			backend.ConfigureWorkerDrafts(service, func(id string, ids []string) ([]api.InputFile, error) {
				if id != task.ID || strings.Join(ids, ",") != "image,file" {
					t.Fatal("wrong selection")
				}
				return files, nil
			})
			view, err := service.WorkerTaskObservation(t.Context(), task.ID)
			if err != nil || !view.CanContinue || (view.SteerToken != "") != active {
				t.Fatal(err, view.CanContinue)
			}
			caption := ""
			if active {
				caption = "Read both"
			}
			send := func() api.Receipt {
				return service.SendWorkerAttachments(t.Context(), task.ID, "with-files", caption, view.SteerToken, []string{"image", "file"})
			}
			if got := send(); got.Outcome != "accepted" || send() != got {
				t.Fatal(got)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			params := d.turnParams
			if d.sends != 2 || params["threadId"] != "owned-worker-1" || params["clientUserMessageId"] != "with-files" || active && params["expectedTurnId"] != "owned-run-1" {
				t.Fatal("incorrect dispatch")
			}
			var inputs []struct{ Type, Path, Text string }
			if json.Unmarshal(raw(params["input"]), &inputs) != nil || len(inputs) != 3 || active && inputs[0].Text != caption || inputs[1].Type != "localImage" || !strings.Contains(inputs[2].Text, "notes.txt") {
				t.Fatal("missing caption, image or file")
			}
			for i, path := range []string{inputs[1].Path, filepath.Join(filepath.Dir(inputs[1].Path), "1-notes.txt")} {
				want, _ := os.ReadFile(files[i].Path)
				if got, err := os.ReadFile(path); err != nil || string(got) != string(want) || path == files[i].Path {
					t.Fatal("incorrect attachment copy", i)
				}
			}
		})
	}
}

func TestWorkbenchTextOnlyWorkerRejectsWholeImageMessage(t *testing.T) {
	s, f, d, m := workbenchPair(t)
	sendSynthetic(t, s, "synthetic-parent")
	task := newTask(t, m, "synthetic-worker")
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	path := filepath.Join(t.TempDir(), "screen.png")
	writeValidationPNG(t, path)
	backend.ConfigureWorkerDrafts(service, func(string, []string) ([]api.InputFile, error) {
		return []api.InputFile{{Name: "screen.png", Path: path}}, nil
	})
	view, err := service.WorkerTaskObservation(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.modelPages = map[string]any{"": map[string]any{"data": []any{map[string]any{"model": view.Task.Execution.Model, "inputModalities": []string{"text"}}}}}
	f.mu.Unlock()
	got := service.SendWorkerAttachments(t.Context(), task.ID, "unsupported", "caption", view.SteerToken, []string{"image"})
	f.mu.Lock()
	defer f.mu.Unlock()
	if got.Outcome != "rejected" || d.sends != 1 {
		t.Fatal("unsupported attachment was dispatched", got, d.sends)
	}
}

func TestWorkbenchSettledActivityNeedsOriginalOwnerAndConfirmedRead(t *testing.T) {
	s, f, _, m := workbenchPair(t)
	s.workerIdleDelay = time.Millisecond
	sendSynthetic(t, s, "parent-observe")
	task := newTask(t, m, "worker-observe")
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	s.mu.Lock()
	thread := s.binding.Tasks[task.ID].Thread
	s.mu.Unlock()
	var reads atomic.Int32
	var mismatch atomic.Bool
	f.mu.Lock()
	previous := f.handle
	f.handle = func(msg wireMessage) (any, bool) {
		if msg.Method == "thread/unsubscribe" {
			return map[string]string{"status": "unsubscribed"}, true
		}
		if mismatch.Load() && msg.Method == "thread/read" && strings.Contains(string(msg.Params), thread) {
			reads.Add(1)
			return map[string]any{"thread": map[string]any{"id": "different-thread", "status": map[string]string{"type": "idle"}}}, true
		}
		return previous(msg)
	}
	f.mu.Unlock()
	finishTask(s, f, task.ID, "completed")
	waitWorkerRetired(t, s, thread)
	mismatch.Store(true)

	checkBlocked := func() {
		t.Helper()
		v, err := service.WorkerTaskObservation(t.Context(), task.ID)
		if err != nil || v.CanContinue || v.SteerToken != "" {
			t.Fatal("expected unavailable input", err, v.CanContinue)
		}
	}
	s.mu.Lock()
	r := s.binding.Tasks[task.ID]
	r.Activity = ""
	s.binding.LostOwnerTasks = map[string]bool{task.ID: true}
	s.mu.Unlock()
	checkBlocked()
	s.mu.Lock()
	delete(s.binding.LostOwnerTasks, task.ID)
	watching := s.childWatching[thread]
	s.mu.Unlock()
	if watching || reads.Load() != 0 {
		t.Fatal("observed lost owner")
	}
	checkBlocked()
	waitWorkerRetired(t, s, thread)
	checkBlocked()
	s.mu.Lock()
	failed := s.childObservationFailed[thread] && !s.childWatching[thread]
	s.mu.Unlock()
	if !failed || reads.Load() != 1 {
		t.Fatal("mismatched read was not fenced", reads.Load())
	}
}
