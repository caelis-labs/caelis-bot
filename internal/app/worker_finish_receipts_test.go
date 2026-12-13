package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type finishFixture struct {
	*Application
	owner     *summaryOwner
	id        string
	call      func(map[string]any) api.ToolResult
	fp, token string
}

func newFinishFixture(t *testing.T, questions bool) *finishFixture {
	t.Helper()
	a, owner, id, call := newSummaryWorker(t)
	f := &finishFixture{Application: a, owner: owner, id: id, call: call}
	if questions {
		state := owner.states[id]
		state.AsyncQuestions = []api.Item{{ID: "question", Kind: "assistant", TurnKey: state.ExecutionKey, AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{
			{Title: "First?", Options: []string{"Yes", "No"}}, {Title: "Second?"},
		}}}
		owner.states[id] = state
		if !a.reconcileWorkerQuestions(a.workerStates()) {
			t.Fatal("question registration failed")
		}
	}
	f.fp, f.token = f.verified(t)
	return f
}

func (f *finishFixture) summary(fp string) map[string]any {
	return f.call(map[string]any{"type": "observe", "view": "summary", "resultFingerprint": fp}).StructuredContent["data"].(map[string]any)
}

func (f *finishFixture) verified(t *testing.T) (string, string) {
	t.Helper()
	out := f.call(map[string]any{"type": "read", "view": "full"})
	fp, _ := out.StructuredContent["resultFingerprint"].(string)
	token, _ := f.summary(fp)["finishToken"].(string)
	legacy := f.call(map[string]any{"type": "observe"})
	if out.IsError || fp == "" || token == "" || legacy.StructuredContent["data"].(map[string]any)["finishToken"] != token {
		t.Fatal("expected matching summary and full tokens")
	}
	return fp, token
}

func (f *finishFixture) assertBlocked(t *testing.T, staleResult bool) {
	t.Helper()
	data := f.summary(f.fp)
	if data["finishToken"] != "" || staleResult && data["task"].(map[string]any)["statusCurrent"] != false {
		t.Error("unconfirmed operation authorized summary completion")
	}
	full := f.call(map[string]any{"type": "observe", "view": "full"})
	if full.IsError || full.StructuredContent["data"].(map[string]any)["finishToken"] != "" {
		t.Error("full observation unavailable or issued a new token")
	}
	read := f.call(map[string]any{"type": "read", "view": "full"})
	if read.IsError || len(read.StructuredContent["data"].(map[string]any)["messages"].([]api.TaskConversationMessage)) != 2 || staleResult && read.StructuredContent["resultFingerprint"] != nil {
		t.Error("lost original messages or certified stale execution")
	}
	if !f.call(map[string]any{"type": "finish", "token": f.token}).IsError || f.workerStates()[0].TaskEnded {
		t.Fatal("old token ended task while original operation was unconfirmed")
	}
}

func (f *finishFixture) finishCurrent(t *testing.T) {
	t.Helper()
	_, token := f.verified(t)
	if f.call(map[string]any{"type": "finish", "token": token}).IsError || !f.workerStates()[0].TaskEnded {
		t.Fatal("confirmed idle task could not finish")
	}
}

func TestWorkerFinishWaitsForOriginalAnswer(t *testing.T) {
	f := newFinishFixture(t, true)
	f.owner.outcome, f.owner.err = "unknown", errors.New("synthetic response lost")
	q := f.textControl.AsyncButtonQuestions("question")[0]
	in := textchannel.Inbound{Channel: "telegram", Conversation: "fixture", ID: "answer-request", Text: "/answer " + q.ShortID + " 1"}
	f.textControl.Handle(t.Context(), in, api.Snapshot{})
	request := textchannel.WorkerAnswerRequestID(in, f.id, "question")
	f.assertBlocked(t, true)
	cards := f.textControl.AsyncButtonQuestions("question")
	if cards[0].State != "unknown" || cards[0].Reason != "" || cards[1].State != "" || f.summary(f.fp)["unconfirmedAnswers"] != 1 {
		t.Fatal("answer receipt or sibling question changed")
	}
	f.owner.receipt = "rejected"
	receipt, err := f.tasks.ReconcileTaskRequest(t.Context(), f.id, request)
	if err != nil || receipt.RequestID != request || receipt.Outcome != "rejected" || !f.reconcileWorkerQuestions(f.workerStates()) {
		t.Fatal("original receipt not settled", err)
	}
	if f.textControl.ReadQuestionReceipt(q.ShortID, q.Fingerprint, "") != "rejected" || f.summary(f.fp)["pendingQuestions"] != 2 || len(f.owner.requestIDs) != 1 || f.owner.requestIDs[0] != request {
		t.Fatal("rejection lost original attempt, failed to reopen, or replayed native input")
	}
	f.finishCurrent(t)
}

func TestWorkerFinishDuringAnswerDispatch(t *testing.T) {
	f := newFinishFixture(t, true)
	entered, release := make(chan struct{}), make(chan struct{})
	f.textControl.SetAsyncWorkAnswerer(func(_ context.Context, in textchannel.Inbound, _, _, _, _ string) (api.Receipt, error) {
		close(entered)
		<-release
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.textControl.Handle(t.Context(), textchannel.Inbound{Channel: "telegram", Conversation: "fixture", ID: "claim-request", Text: "/answer Q1 1"}, api.Snapshot{})
	}()
	<-entered
	func() {
		defer func() { close(release); <-done }()
		f.assertBlocked(t, false)
	}()
	if f.summary(f.fp)["pendingQuestions"] != 2 || len(f.owner.requestIDs) != 0 {
		t.Fatal("rejected claim was not restored")
	}
	f.finishCurrent(t)
}

func TestWorkerFinishAfterContinuation(t *testing.T) {
	for _, mode := range []string{"delegate-unknown-rejected", "delegate-unknown-accepted", "delegate-accepted", "workbench-accepted"} {
		t.Run(mode, func(t *testing.T) {
			f := newFinishFixture(t, false)
			f.owner.outcome = "accepted"
			switch mode {
			case "workbench-accepted":
				f.Backend.ConfigureWorkerTaskView(f.tasks)
				f.Backend.ConfigureWorkerQuestions(f.textControl.WorkerQuestionCards, f.textControl.WorkerPendingInputTasks)
				if got := f.Backend.ContinueWorkerTask(t.Context(), f.id, "workbench-input", "continue"); got.Outcome != "accepted" {
					t.Fatal(got)
				}
				f.tasks.ObserveChatWorkers(nil, nil)
				if statuses, _ := f.tasks.WorkerChatStatuses(); statuses[f.id] != "sending" {
					t.Fatal("missing waiting state")
				}
			default:
				unknown := mode != "delegate-accepted"
				if unknown {
					f.owner.outcome, f.owner.err = "unknown", errors.New("synthetic timeout")
				}
				ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "delegate"})
				args, _ := json.Marshal(map[string]string{"task": f.id, "prompt": "continue"})
				out := f.owner.resident.CallTool(ctx, "bot_delegate", args)
				request := out.StructuredContent["data"].(map[string]any)["requestId"].(string)
				if out.IsError != unknown || len(f.owner.requestIDs) != 1 || request != f.owner.requestIDs[0] || f.tasks.WorkerPendingFollowup(f.id) != "" {
					t.Fatal("wrong delegation receipt or user follow-up identity")
				}
				if unknown {
					f.assertBlocked(t, true)
					f.owner.receipt = "accepted"
					if mode == "delegate-unknown-rejected" {
						f.owner.receipt = "rejected"
					}
					receipt, err := f.tasks.ReconcileTaskRequest(t.Context(), f.id, request)
					if err != nil || receipt.Outcome != f.owner.receipt || receipt.RequestID != request || len(f.owner.requestIDs) != 1 {
						t.Fatal("lost original request or replayed submission", err)
					}
					if f.owner.receipt == "rejected" {
						f.finishCurrent(t)
						return
					}
				}
			}
			f.assertBlocked(t, true)
			state := f.owner.states[f.id]
			state.ExecutionKey = "new-execution"
			f.owner.states[f.id] = state
			if !f.call(map[string]any{"type": "finish", "token": f.token}).IsError {
				t.Fatal("prior token crossed executions")
			}
			f.finishCurrent(t)
		})
	}
}

func TestWorkerFinishDistinguishesLiveSteeringFromIdleContinuation(t *testing.T) {
	for _, activity := range []string{"idle", "active"} {
		t.Run(activity, func(t *testing.T) {
			f := newFinishFixture(t, false)
			terminal := f.owner.states[f.id]
			state := terminal
			// The session capability is also present while idle.
			state.Task.CanPromptWhileActive = true
			if activity == "active" {
				state.Activity, state.Task.Status = "active", "working"
			}
			f.owner.states[f.id] = state
			f.owner.outcome = "accepted"
			in := api.TaskMessage{ID: f.id, RequestID: "steering-request", Prompt: "further input"}
			if got, err := f.tasks.SendTask(t.Context(), in); err != nil || got.Outcome != "accepted" {
				t.Fatal(got, err)
			}
			f.owner.states[f.id] = terminal
			if activity == "idle" {
				f.assertBlocked(t, true)
				terminal.ExecutionKey = "next-execution"
				f.owner.states[f.id] = terminal
			}
			f.finishCurrent(t)
		})
	}
}

func TestWorkerFinishChecksLiveOwnerApproval(t *testing.T) {
	f := newFinishFixture(t, false)
	f.owner.approvals = []api.Approval{{ID: "decision", TaskID: f.id, Status: "unknown"}}
	if _, err := f.tasks.FinishTask(t.Context(), f.id, f.token); err == nil {
		t.Fatal("old token bypassed original owner approval")
	}
	f.assertBlocked(t, false)
	f.owner.approvals[0].Status = "resolved"
	f.finishCurrent(t)
}
