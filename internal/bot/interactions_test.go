package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botpolicy"
)

type workerInteractionFixture struct {
	decision api.Decision
	answer   string
}

func (*workerInteractionFixture) WorkerApprovals() []api.Approval {
	return []api.Approval{{ID: "native-worker", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "once", Scope: "once"}}}}
}
func (f *workerInteractionFixture) DecideWorkerApproval(_ context.Context, d api.Decision) (api.Approval, error) {
	f.decision = d
	return api.Approval{ID: d.ID, Owner: "task", Status: "sent"}, nil
}
func (*workerInteractionFixture) WorkerQuestions() []api.WorkerQuestion {
	return []api.WorkerQuestion{{ID: "Q7", TaskID: "task", Title: "Choose", Options: []string{"甲", "乙"}}}
}
func (f *workerInteractionFixture) AnswerWorkerQuestion(_ context.Context, _, value, requestID string) (api.Receipt, error) {
	f.answer = value
	return api.Receipt{ID: requestID, Outcome: "accepted"}, nil
}

func TestBotWorkerInteractionToolPreservesNativeFields(t *testing.T) {
	r, _, _ := fixture(t)
	f := &workerInteractionFixture{}
	r.ConfigureWorkerInteractions(f)
	listed := invokeCompact(t, r, "bot_interactions", `{"request":{"type":"list"}}`)
	data := listed.StructuredContent["data"].(map[string]any)
	if len(data["approvals"].([]api.Approval)) != 1 || len(data["questions"].([]api.WorkerQuestion)) != 1 {
		t.Fatal("Worker interactions not offered to Bot", data)
	}
	invokeCompact(t, r, "bot_interactions", `{"request":{"type":"decide","approval":"native-worker","choice":"once","answers":{"reason":["read only"]}}}`)
	if f.decision.ID != "native-worker" || f.decision.Choice != "once" || f.decision.Answers["reason"][0] != "read only" {
		t.Fatalf("native Worker decision altered: %+v", f.decision)
	}
	invokeCompact(t, r, "bot_interactions", `{"request":{"type":"answer","question":"Q7","binding":"original-binding","value":"2","requestId":"stable-worker-answer"}}`)
	if f.answer != "2" {
		t.Fatal("Worker answer missing", f.answer)
	}
	approved := false
	for _, name := range botpolicy.ApprovedTools() {
		approved = approved || name == "bot_interactions"
	}
	if !approved {
		t.Fatal("Guardian tool would itself wait for an unrelated Bot tool approval")
	}
}

func (f *workerInteractionFixture) PresentWorkerQuestion(_ context.Context, id string, presentation *api.QuestionPresentation) (api.Receipt, error) {
	if id != "Q7" || presentation != nil {
		return api.Receipt{Outcome: "rejected"}, nil
	}
	return api.Receipt{ID: id, Outcome: "accepted"}, nil
}
func TestPresentOriginalWorkerQuestionDoesNotAnswerOrDecide(t *testing.T) {
	r, _, _ := fixture(t)
	f := &workerInteractionFixture{}
	r.ConfigureWorkerInteractions(f)
	for _, body := range []string{
		`{"type":"present","question":"Q7"}`,
		`{"type":"answer","question":"Q7","present":false}`,
		`{"type":"answer","question":"Q7","present":true,"presentation":{}}`,
		`{"type":"answer","question":"Q7","present":true,"binding":"b","value":"1","requestId":"other"}`,
		`{"type":"decide","approval":"native-worker","present":true,"choice":"once"}`,
		`{"type":"decide","approval":"native-worker","present":true,"answers":{}}`,
	} {
		if out := r.CallTool(t.Context(), "bot_interactions", json.RawMessage(`{"request":`+body+`}`)); !out.IsError {
			t.Fatal("conflicting presentation accepted", body)
		}
	}
	result := invokeCompact(t, r, "bot_interactions", `{"request":{"type":"answer","question":"Q7","present":true}}`)
	if result.StructuredContent["outcome"] != "presented" || f.answer != "" || f.decision.ID != "" {
		t.Fatal(result, f)
	}
	invokeCompact(t, r, "bot_interactions", `{"request":{"type":"answer","question":"Q7","binding":"original-binding","value":"2","requestId":"stable-worker-answer"}}`)
	if f.answer != "2" {
		t.Fatal("lost answer after presentation")
	}
}

type decisionReceiptFixture struct {
	workerInteractionFixture
	status string
	err    error
}

func (f *decisionReceiptFixture) DecideWorkerApproval(_ context.Context, d api.Decision) (api.Approval, error) {
	f.decision = d
	return api.Approval{ID: d.ID, Owner: "task", Status: f.status}, f.err
}

func TestDecisionReceiptsSeparateDeliveryFromExecution(t *testing.T) {
	r, _, _ := fixture(t)
	for _, status := range []string{"sent", "resolved", "unknown", "sending", "dispatching", ""} {
		f := &decisionReceiptFixture{status: status}
		if status == "" {
			f.err = context.DeadlineExceeded
		}
		r.ConfigureWorkerInteractions(f)
		out := r.CallTool(t.Context(), "bot_interactions", encoded(map[string]any{"request": map[string]string{"type": "decide", "approval": "native-worker", "choice": "once"}}))
		v := out.StructuredContent
		if f.decision.Choice != "once" || f.decision.ID != "native-worker" || str(v, "guidance") == "" {
			t.Errorf("missing receipt guidance for %q", status)
		}
		if status == "sent" || status == "resolved" {
			if out.IsError || v["outcome"] != status || v["next"] != nil || !strings.Contains(str(v, "guidance"), "execution") {
				t.Errorf("unexpected follow-up for %s", status)
			}
			continue
		}
		next, _ := v["next"].(map[string]any)
		request, _ := next["request"].(map[string]any)
		if !out.IsError || v["ok"] != false || next["tool"] != "bot_interactions" || request["type"] != "read" || request["kind"] != "approval" || request["id"] != "native-worker" {
			t.Errorf("no exact reconciliation for %q", status)
		}
		if (status == "" || status == "unknown") && v["outcome"] != "unknown" {
			t.Error("lost unknown outcome")
		}
	}
	denied := api.Approval{ID: "original", Status: "resolved", HistoryOnly: true,
		Resolution: &api.ApprovalResolution{ChoiceID: "native-reject", Outcome: "declined"}}
	out := decisionResult(denied.ID, denied, nil)
	if out.IsError || string(encoded(out.StructuredContent["data"])) != string(encoded(denied)) || out.StructuredContent["next"] != nil {
		t.Fatal("historical resolution changed")
	}
}

func TestDecisionValidationIsDistinctFromUncertainDelivery(t *testing.T) {
	const id = "original"
	card := api.Approval{ID: id, Owner: "task", Status: "pending"}
	validation := api.DecisionValidationError{Message: "Enter a valid answer for each required field."}
	for _, err := range []error{validation, &validation, fmt.Errorf("private: %w", validation), fmt.Errorf("private: %w", &validation), api.DecisionValidationError{Message: "private answer"}} {
		out := decisionResult(id, card, err)
		v := out.StructuredContent
		if !out.IsError || v["outcome"] != "rejected" || v["ok"] != false || !strings.Contains(out.Content[0]["text"], "decision_not_dispatched") ||
			strings.Contains(out.Content[0]["text"], "private") || !strings.Contains(str(v, "guidance"), "pending") || string(encoded(v["next"])) != string(encoded(approvalRead(id))) {
			t.Errorf("no safe correction for %T: %v", err, v["error"])
		}
	}
	for _, err := range []error{context.DeadlineExceeded, fmt.Errorf("%s", validation.Message)} {
		out := decisionResult(id, card, err)
		if !out.IsError || out.StructuredContent["outcome"] != "unknown" || !strings.Contains(str(out.StructuredContent, "guidance"), "Do not send") {
			t.Error("uncertain delivery allowed a correction")
		}
	}
}

func TestLargeDecisionRetainsOriginalDeclineOrExactRead(t *testing.T) {
	card := api.Approval{ID: "original", Owner: "task", Status: "resolved", HistoryOnly: true, Description: strings.Repeat("x", 32<<10),
		Resolution: &api.ApprovalResolution{ChoiceID: "reject", Outcome: "declined", Scope: "once"}}
	for _, huge := range []bool{false, true} {
		if huge {
			card.Resolution.ChoiceID = strings.Repeat("<", 32<<10)
		}
		out := decisionResult(card.ID, card, nil)
		v := out.StructuredContent
		var got api.Approval
		if len(encoded(v)) > modelOutputBudget || out.Content[0]["text"] != string(encoded(v)) || json.Unmarshal(encoded(v["data"]), &got) != nil ||
			got.ID != card.ID || v["outcome"] != "resolved" || !strings.Contains(str(v, "guidance"), "execution") {
			t.Fatal("lost the original receipt or exceeded budget")
		}
		if huge {
			if got.Resolution != nil || string(encoded(v["next"])) != string(encoded(approvalRead(card.ID))) || !strings.Contains(str(v, "guidance"), "read") {
				t.Error("oversized resolution lacks original read")
			}
		} else if got.Resolution == nil || *got.Resolution != *card.Resolution {
			t.Error("lost the recorded decline")
		}
	}
}
