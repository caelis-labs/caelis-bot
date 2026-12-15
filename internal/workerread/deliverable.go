package workerread

import (
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Deliverable joins the owner's typed turn and presentation facts to the
// lossless transcript from the same read. Neither a task preview nor message
// position establishes a result. Older peers can supply history without this
// evidence. In that case the caller must leave delivery unconfirmed.
func Deliverable(state api.WorkState, history *api.WorkerHistory, messages []api.TaskConversationMessage) []api.TaskConversationMessage {
	if state.Task.Status != "completed" || state.TurnKey == "" || state.ExecutionKey == "" || history == nil || history.Paged {
		return nil
	}
	if status := history.TurnStatuses[state.TurnKey]; status != "" && status != "completed" {
		return nil
	}
	byID := make(map[string]*api.TaskConversationMessage, len(messages))
	for i := range messages {
		m := &messages[i]
		if m.ID == "" || byID[m.ID] != nil {
			return nil
		}
		byID[m.ID] = m
	}
	var result []api.TaskConversationMessage
	for _, item := range history.Items {
		if item.TurnKey != state.TurnKey || item.Kind != "assistant" && item.Kind != "tool" {
			continue
		}
		final := item.Kind == "assistant" && item.WorkerPhase == "final_answer" && item.AsyncCallID == ""
		m := byID[item.HistoryID]
		if item.HistoryID != "" && item.AsyncCallID == "" && len(item.Artifacts) > 0 && (final || item.Text == "" && item.Kind == "assistant") && (m == nil || !slices.Equal(m.Artifacts, item.Artifacts)) {
			return nil
		}
		if !final && (m == nil || len(m.Artifacts) == 0 || m.Text != "" || item.AsyncCallID != "") {
			continue
		}
		if item.Status != "completed" || m == nil || m.Role != "assistant" || final && item.Text != m.Text {
			return nil
		}
		if strings.TrimSpace(m.Text) != "" || len(m.Artifacts) > 0 {
			result = append(result, *m)
		}
		delete(byID, m.ID)
	}
	return result
}
