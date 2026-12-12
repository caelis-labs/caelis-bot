package bot

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (r *Runtime) callCompactInteractions(ctx context.Context, q map[string]any) api.ToolResult {
	r.mu.Lock()
	port := r.interactions
	r.mu.Unlock()
	if port == nil {
		return compactError("unavailable", errors.New("Worker interactions unavailable"))
	}
	switch str(q, "type") {
	case "list":
		return interactionPage(port, q)
	case "read":
		return readInteraction(port, q)
	case "decide":
		decision := api.Decision{ID: str(q, "approval"), Choice: str(q, "choice")}
		if raw, ok := q["answers"]; ok {
			fields, ok := raw.(map[string]any)
			if !ok {
				return compactError("invalid_arguments", errors.New("answers must map question IDs to string arrays"))
			}
			decision.Answers = make(map[string][]string, len(fields))
			for id, rawValues := range fields {
				values, ok := rawValues.([]any)
				if !ok {
					return compactError("invalid_arguments", errors.New("answers must map question IDs to string arrays"))
				}
				for _, rawValue := range values {
					value, ok := rawValue.(string)
					if !ok {
						return compactError("invalid_arguments", errors.New("answer values must be strings"))
					}
					decision.Answers[id] = append(decision.Answers[id], value)
				}
			}
		}
		approval, err := port.DecideWorkerApproval(ctx, decision)
		return decisionResult(decision.ID, approval, err)
	case "present":
		presenter, ok := port.(api.WorkerQuestionPresenter)
		if !ok {
			return compactError("unavailable", errors.New("original Worker question presentation unavailable"))
		}
		var presentation *api.QuestionPresentation
		if raw, ok := q["presentation"]; ok {
			encoded, err := json.Marshal(raw)
			if err != nil {
				return compactError("invalid_arguments", err)
			}
			presentation = &api.QuestionPresentation{}
			if err := json.Unmarshal(encoded, presentation); err != nil {
				return compactError("invalid_arguments", err)
			}
		}
		receipt, err := presenter.PresentWorkerQuestion(ctx, str(q, "question"), presentation)
		if err != nil {
			return compactError("question_presentation", err)
		}
		return compactValue(map[string]any{"ok": receipt.Outcome == "accepted", "outcome": receipt.Outcome, "data": receipt}, receipt.Outcome != "accepted")
	case "answer":
		receipt, err := port.AnswerWorkerQuestion(ctx, str(q, "question")+"@"+str(q, "binding"), str(q, "value"), str(q, "requestId"))
		if err != nil {
			return compactValue(map[string]any{"ok": false, "outcome": "unknown", "data": receipt, "error": map[string]string{"code": "worker_answer", "message": err.Error()}}, true)
		}
		return compactValue(map[string]any{"ok": receipt.Outcome == "accepted", "outcome": receipt.Outcome, "data": receipt}, receipt.Outcome != "accepted")
	}
	return compactError("invalid_arguments", errors.New("unknown Worker interaction action"))
}

// A returned approval can be a previously settled record. Only the native
// resolution can identify the chosen response, never the attempted choice.
func decisionResult(id string, approval api.Approval, err error) api.ToolResult {
	status := approval.Status
	if err != nil || status == "" {
		status = "unknown"
	}
	confirmed := status == "sent" || status == "resolved"
	value := map[string]any{"ok": confirmed, "outcome": status, "data": approval}
	if confirmed {
		value["guidance"] = approvalGuidance(approval)
	} else {
		value["guidance"] = "Decision unconfirmed. Do not send it again. Check only the original approval receipt."
		value["next"] = approvalRead(id)
		value["error"] = map[string]string{"code": "native_decision", "message": "Worker decision unconfirmed."}
	}
	return compactValue(value, !confirmed)
}

func approvalRead(id string) map[string]any {
	return map[string]any{"tool": "bot_interactions", "request": map[string]any{"type": "read", "kind": "approval", "id": id}}
}

func approvalGuidance(a api.Approval) string {
	switch a.Status {
	case "sent":
		return "Decision sent. Delivery alone confirms neither approval nor execution. Wait for the Worker result."
	case "resolved":
		if a.Resolution == nil {
			return "Approval request closed without a known decision. Do not infer approval or execution."
		}
		return "Approval request closed. Use the recorded resolution. Verify execution separately from the Worker result."
	case "pending":
		for _, choice := range a.Choices {
			switch choice.Scope {
			case "session", "conversation", "allow_session":
				return "A session or conversation grant can cover later matching requests in this Worker session. Prefer a one-time choice when offered. Use broader scope only when explicitly authorized."
			}
		}
	case "unknown", "sending", "dispatching":
		return "Decision unconfirmed. Keep the original receipt and do not repeat the decision."
	}
	return ""
}
