package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const fixtureAuthRejection = "worker_auth_required"

type reviewReceiptRuntime struct {
	*messageReceiptRuntime
	rejectStart bool
	native      api.WorkOperation
	reads       int
}

func (f *reviewReceiptRuntime) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	task, err := f.fixtureRuntime.StartWork(ctx, in)
	if f.rejectStart {
		task.Status, task.Outcome = "failed", "rejected"
		delete(f.states, task.ID)
		return task, &api.WorkMessageRejection{Code: fixtureAuthRejection, Cause: errors.New("fixture refusal")}
	}
	return task, err
}

func (f *reviewReceiptRuntime) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	f.reads++
	if f.native.RequestID == "" {
		return api.WorkOperation{}, errors.New("no native readback for this fixture")
	}
	return f.native, nil
}

func TestOriginalWorkerRejectionSurvivesSynchronousPathAndRestart(t *testing.T) {
	for _, kind := range []string{"start", "send", "duplicate-read"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			f := &reviewReceiptRuntime{
				messageReceiptRuntime: &messageReceiptRuntime{fixtureRuntime: newRuntime()},
				rejectStart:           kind == "start",
			}
			open := func() *Manager {
				m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open()
			start := api.TaskStart{RequestID: "review-first-request", Prompt: "Synthetic first input"}
			task, err := m.StartTask(t.Context(), start)
			id, request := task.ID, start.RequestID
			if kind != "start" {
				if err != nil || task.Outcome != "accepted" {
					t.Fatalf("could not create original task: %+v %v", task, err)
				}
				request = "review-followup-request"
				in := api.TaskMessage{ID: id, RequestID: request, Prompt: "Synthetic follow-up"}
				ctx := api.WithWorkerUserMessage(t.Context(), in)
				if kind == "send" {
					for key, state := range f.states {
						state.Task.Status, state.Activity = "completed", "idle"
						f.states[key] = state
					}
					f.result = api.Task{ID: id, Status: "completed", Outcome: "rejected"}
					f.err = &api.WorkMessageRejection{Code: fixtureAuthRejection, Cause: errors.New("fixture refusal")}
					task, err = m.SendTask(ctx, in)
				} else {
					f.err = errors.New("lost the original response")
					task, err = m.SendTask(t.Context(), in)
					if task.Outcome != "unknown" || err == nil || f.calls != 1 {
						t.Fatalf("lost response got a definite receipt: %+v %v", task, err)
					}
					query := m.state.Records[id].Operations[request]
					wrong := query
					wrong.Fingerprint = "unrelated"
					f.native = api.WorkOperation{WorkOperationQuery: wrong, Outcome: "rejected", Rejection: "unrelated"}
					if wrongTask, wrongErr := m.SendTask(t.Context(), in); wrongTask.Outcome != "unknown" || wrongErr == nil {
						t.Fatalf("duplicate attached unrelated receipt: %+v %v", wrongTask, wrongErr)
					}
					f.native = api.WorkOperation{WorkOperationQuery: query, Outcome: "rejected", Rejection: fixtureAuthRejection}
					task, err = m.SendTask(t.Context(), in)
				}
			}
			if task.Outcome != "rejected" || (inputRejectionCode(err) != fixtureAuthRejection && task.InputRejection != fixtureAuthRejection) {
				t.Fatalf("missing rejection category: %+v %v", task, err)
			}
			reads := f.reads
			m = open()
			if kind == "start" {
				task, err = m.StartTask(t.Context(), start)
			} else {
				task, err = m.SendTask(t.Context(), api.TaskMessage{ID: id, RequestID: request, Prompt: "Synthetic follow-up"})
			}
			if err != nil || task.Outcome != "rejected" || task.InputRejection != fixtureAuthRejection {
				t.Fatalf("duplicate lost rejection category: %+v %v", task, err)
			}
			op, err := m.ReconcileTaskRequest(t.Context(), id, request)
			if err != nil || op.Outcome != "rejected" || op.Rejection != fixtureAuthRejection || f.reads != reads || f.starts != 1 || (kind != "start" && f.calls != 1) {
				t.Fatalf("incorrect original receipt or extra native operation: %+v %v reads %d/%d starts %d sends %d", op, err, reads, f.reads, f.starts, f.calls)
			}
			if kind == "send" {
				view := m.WorkerFollowupReceipt(id)
				if view == nil || view.Rejection != fixtureAuthRejection || view.ID != request {
					t.Fatalf("workbench repeat lost rejection category: %+v", view)
				}
			}
		})
	}
}

func TestWorkerStartOutcomeOnlyReadsExactStartAndFallsBackToLedger(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	f.unknownStart = true
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	in := api.TaskStart{RequestID: "exact-start-request", Prompt: "Synthetic first input"}
	task, _ := m.StartTask(t.Context(), in)
	if got := m.WorkerStartOutcome(task.ID); got != "unknown" {
		t.Fatalf("missing owner receipt should expose ledger uncertainty, got %q", got)
	}
	r := m.state.Records[task.ID]
	q := r.Operations[in.RequestID]
	state := f.states[task.ID]
	state.Runtime = "codex"
	state.StartReceipt = &api.WorkOperation{WorkOperationQuery: q, Pending: true, Outcome: "unknown"}
	f.states[task.ID] = state
	if got := m.WorkerStartOutcome(task.ID); got != "pending" {
		t.Fatalf("live original receipt should keep the card sending, got %q", got)
	}
	delete(f.states, task.ID)
	if got := m.WorkerStartOutcome(task.ID); got != "unknown" {
		t.Fatalf("card remained pending after its owner projection vanished, got %q", got)
	}
	q.Kind = "send"
	r.Operations[in.RequestID] = q
	r.RequestOutcomes[in.RequestID] = "accepted"
	if got := m.WorkerStartOutcome(task.ID); got != "" {
		t.Fatalf("treated a continuation as a first submission, got %q", got)
	}
}
