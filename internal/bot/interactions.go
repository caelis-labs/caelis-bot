package bot

import (
	"context"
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
	if q["present"] == true {
		var receipt api.Receipt
		var err error
		switch str(q, "type") {
		case "answer":
			presenter, ok := port.(api.WorkerQuestionPresenter)
			if !ok {
				return compactError("unavailable", errors.New("original Worker question presentation unavailable"))
			}
			receipt, err = presenter.PresentWorkerQuestion(ctx, str(q, "question"), nil)
		case "decide":
			presenter, ok := port.(api.WorkerApprovalPresenter)
			if !ok {
				return compactError("unavailable", errors.New("original Worker approval presentation unavailable"))
			}
			receipt, err = presenter.PresentWorkerApproval(ctx, str(q, "approval"))
		}
		if err != nil || receipt.Outcome != "accepted" {
			return compactError("presentation_unavailable", errors.New("Read the original request to check its current state."))
		}
		return compactValue(map[string]any{"ok": true, "outcome": "presented", "data": receipt, "guidance": "Original card requested. No answer or decision was sent. Check that it remains pending before responding within the original authority."}, false)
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
				decision.Answers[id] = make([]string, 0, len(values))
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
	if reason := decisionValidationReason(err); reason != "" {
		return compactValue(map[string]any{
			"ok": false, "outcome": "rejected", "data": map[string]string{"id": id},
			"error":    map[string]string{"code": "decision_not_dispatched", "message": reason},
			"guidance": "Nothing was sent. Read the same approval. Correct the input only if it is still pending, available to you and authorized. Leave user-only requests on the original card.",
			"next":     approvalRead(id),
		}, true)
	}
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
	// A long original description must not displace the recorded decision.
	if len(encoded(value)) > modelOutputBudget {
		receipt := map[string]any{"id": id, "status": approval.Status, "historyOnly": approval.HistoryOnly}
		value["data"] = receipt
		if confirmed && approval.Resolution != nil {
			receipt["resolution"] = approval.Resolution
			if len(encoded(value)) > modelOutputBudget {
				delete(receipt, "resolution")
				value["next"] = approvalRead(id)
				value["guidance"] = "Use read on the original approval ID and collect every chunk for the recorded decision. Do not resend or infer approval or execution."
			}
		}
	}
	return compactValue(value, !confirmed)
}

// Only a typed pre-dispatch rejection permits correction. Expose known field
// errors without copying arbitrary peer messages, submitted values or wrappers.
func decisionValidationReason(err error) string {
	var invalid api.DecisionValidationError
	var ptr *api.DecisionValidationError
	if errors.As(err, &ptr) && ptr != nil {
		invalid = *ptr
	} else if !errors.As(err, &invalid) {
		return ""
	}
	switch invalid.Message {
	case "This ACP choice does not take answers.", "This choice does not take answers.":
		return "This choice does not take answers. Omit answers."
	case "choice is not offered by the original request", "Choose an option from the original ACP request.", "请选择当前请求提供的选项", "此审批选项不可用":
		return "The choice is not offered by the original request."
	case "The original ACP form does not contain that field.", "Enter a valid answer for each required field.":
		return invalid.Message
	case "original Worker approval is unavailable", "The original ACP request is no longer pending.", "original pending Worker request unavailable", "这项请求已失效或已处理", "此审批已失效，请重新核对":
		return "The original approval is unavailable to you."
	default:
		return "The original request failed validation before dispatch. Check the offered choice and required answers."
	}
}

func approvalRead(id string) map[string]any {
	return map[string]any{"tool": "interactions", "request": map[string]any{"type": "read", "kind": "approval", "id": id}}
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
		if a.UserOnlyReason != "" {
			return "User-only. No decision or answer is permitted. Check the task for a safe alternative or clarification. If needed, use decide with only approval and present=true for the original card."
		}
		if a.Command != nil && a.Command.BypassSandbox == nil {
			return "Sandbox setting unspecified. Do not assume confinement. Use only an original choice authorized even under that uncertainty."
		}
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
