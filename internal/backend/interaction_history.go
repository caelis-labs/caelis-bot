package backend

import (
	"cmp"
	"context"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"slices"
	"strings"
	"time"
)

// Recording a request in the transcript never creates a second decision
// target. The persisted row has no arguments, options, URL or field values.
func approvalNotices(approvals []api.Approval) []api.Item {
	items := make([]api.Item, 0, len(approvals))
	for _, approval := range approvals {
		if approval.ID == "" {
			continue
		}
		kind := "approval"
		if len(approval.Questions) > 0 {
			kind = "form"
		}
		items = append(items, api.Item{
			ID: "approval-notice:" + approval.ID, TurnKey: approval.TurnKey, Kind: "approvalNotice",
			SeenAt: approval.SeenAt, Text: kind, Status: approval.Status,
		})
	}
	return items
}

func (s *Service) workerInteractionItems(ctx context.Context, worker string, native []api.Item, approvals []api.Approval, questions []api.QuestionCard) []api.Item {
	log := s.workerInteractionLog
	if log == nil {
		return native
	}
	notices := approvalNotices(approvals)
	for _, question := range questions {
		state := question.State
		if state == "" {
			state = "pending"
		}
		notices = append(notices, api.Item{
			ID:   "question-notice:" + question.Binding + ":" + question.ShortID,
			Kind: "approvalNotice", Text: "question", Status: state,
		})
	}
	for i := range notices {
		notice := &notices[i]
		notice.ID = api.ChatID(worker, notice.ID)
		notice.Task = &api.TaskPresentation{ID: worker}
		for j := len(native) - 1; j >= 0; j-- {
			item := native[j]
			if item.ID == "" || item.Kind != "assistant" && item.Kind != "user" || item.Text == "" && len(item.Artifacts) == 0 {
				continue
			}
			if notice.SeenAt > 0 && item.SeenAt > notice.SeenAt {
				continue
			}
			notice.InteractionAfter = item.HistoryID
			if notice.InteractionAfter == "" {
				notice.InteractionAfter = "observed:" + item.ID
			}
			break
		}
	}
	log.Observe(notices)
	stored, earlier := log.Snapshot()
	byID := make(map[string]api.Item)
	if earlier {
		read, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		prefix := strings.TrimSuffix(api.ChatID(worker, ":"), ":")
		archived, _ := log.WithIDPrefix(read, prefix)
		for _, notice := range archived {
			byID[notice.ID] = notice
		}
	}
	for _, notice := range stored {
		if notice.Task != nil && notice.Task.ID == worker {
			byID[notice.ID] = notice
		}
	}
	ordered := make([]api.Item, 0, len(byID))
	for _, notice := range byID {
		ordered = append(ordered, notice)
	}
	slices.SortFunc(ordered, func(a, b api.Item) int {
		if a.SeenAt != b.SeenAt {
			return cmp.Compare(a.SeenAt, b.SeenAt)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return append(native, ordered...)
}
