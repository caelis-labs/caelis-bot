package codex

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

// ReadWorkConversation pages the original native thread in FIFO order. The
// resident chat projection and completion notification are not consumed.
func (s *Session) ReadWorkConversation(ctx context.Context, id string) ([]api.TaskConversationMessage, error) {
	ctx, cancel := s.operation(ctx, 30*time.Second)
	defer cancel()
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return nil, err
	}
	defer s.op.Unlock()
	s.mu.Lock()
	t := s.binding.Tasks[id]
	c := s.client
	ready := s.state.Connection == "ready"
	epoch := s.epoch
	archived := s.binding.LostOwnerTasks[id]
	thread := ""
	retainedRun := ""
	completed := map[string]bool{}
	if t != nil {
		thread = t.Thread
		retainedRun = t.Run
		for id := range t.CompletedMessages {
			completed[id] = true
		}
	}
	s.mu.Unlock()
	if t == nil {
		return nil, errors.New("only Bot-created tasks can be read")
	}
	if thread == "" || c == nil || !ready {
		return nil, errors.New("original native Worker transcript is not readable; retain the task handle and retry after reconnect")
	}
	var messages []api.TaskConversationMessage
	var timeline []api.Item
	history := workerread.History(ctx)
	historyItems := []api.Item{}
	elapsed := map[string]int64{}
	turnStatuses := map[string]string{}
	turnRefusals := map[string]string{}
	seen := map[string]bool{}
	turns := map[string]bool{}
	cursors := map[string]bool{}
	cursor, paged := workerread.Page(ctx)
	limit, direction := historyPageSize, "asc"
	if paged {
		limit, direction = workerread.PageSize, "desc"
	}
	read := workerread.FromContext(ctx)
	if read == nil {
		ctx = context.WithValue(ctx, workerCommandResultKey{}, true)
	}
	var observation workerReadObservation
	if read != nil && !archived {
		observation, _ = read.Snapshot.(workerReadObservation)
		if observation.task != t || observation.client != c || observation.epoch != epoch || observation.thread != thread || observation.run != retainedRun {
			observation = workerReadObservation{}
		}
	}
	var covered []api.TaskConversationMessage
	var coveredRun string
	var earlier int
	inUnreadRange := false
	for pageNumber := 0; pageNumber < 1000; pageNumber++ {
		params := map[string]any{"threadId": thread, "limit": limit, "sortDirection": direction, "itemsView": "full"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page turnPage
		for {
			err := callDecode(ctx, c, "thread/turns/list", params, &page)
			if err == nil {
				break
			}
			if !errors.Is(err, ErrFrameTooLarge) || c.Err() != nil {
				return nil, err
			}
			if limit == 1 {
				return nil, errors.Join(workerread.ErrTurnTooLarge, err)
			}
			// The wire reader drains oversized replies. A smaller native page
			// preserves complete messages and uses the same original cursor.
			limit = max(1, limit/2)
			params["limit"] = limit
		}
		s.mu.Lock()
		same := s.client == c && s.epoch == epoch && !s.closed && s.state.Connection == "ready" &&
			s.binding.Tasks[id] == t && t.Thread == thread && t.Run == retainedRun && s.binding.LostOwnerTasks[id] == archived
		s.mu.Unlock()
		if !same {
			return nil, errors.New("original native Worker changed during history read")
		}
		if page.Data == nil || len(page.Data) > limit || len(page.Data) == 0 && page.NextCursor != "" {
			return nil, ErrProtocol
		}
		if paged {
			if cursor != "" && page.NextCursor == cursor {
				return nil, ErrProtocol
			}
			slices.Reverse(page.Data)
		}
		for _, turn := range page.Data {
			if turn.ID == "" {
				return nil, ErrProtocol
			}
			turns[turn.ID] = true
			if history != nil {
				turnKey := opaque(thread, turn.ID)
				if terminal(turn.Status) {
					turnStatuses[turnKey] = turn.Status
				}
				if ms, ok := workerTurnElapsed(turn); ok {
					elapsed[turnKey] = ms
				}
			}
			firstUnread := turn.ID == observation.firstUnread
			inUnreadRange = inUnreadRange || firstUnread
			var result api.TaskConversationMessage
			var finals []api.TaskConversationMessage
			for index, item := range turn.Items {
				// Native agentMessage has no status field. A following item
				// other than steering input proves that the earlier output
				// ended. A completed turn proves its final item ended.
				completedInHistory := index+1 < len(turn.Items) && turn.Items[index+1].Type != "userMessage" ||
					turn.Status == "completed" && index == len(turn.Items)-1
				done := completed[opaque(turn.ID, item.ID)] || completedInHistory
				ended := terminal(turn.Status)
				hydrate := read == nil && !paged && ended
				if item.ID != "" && (history != nil || hydrate) {
					row := projectWorkerHistoryItem(t, turn.ID, item, ended || done || item.Type == "userMessage", history != nil)
					if row.WorkerPhase == "final_answer" && (turn.Status != "completed" || item.Delivery == "async") {
						row.WorkerPhase = ""
					}
					if row.ID != "" {
						if item.Type == "imageView" {
							row.Artifacts = s.registeredWorkerImage(t, item.Path)
						}
						if history != nil {
							if row.Kind == "user" || row.Kind == "assistant" {
								row.Artifacts, row.Links, _ = workCitations(t.View.Workspace, row.Text)
							}
							if (row.Kind == "activity" || row.Kind == "tool") && (row.Status == "declined" || row.Status == "rejected") && row.TurnKey != "" && turnRefusals[row.TurnKey] == "" {
								turnRefusals[row.TurnKey] = "action_declined"
							}
							historyItems = append(historyItems, row)
						}
						// Rehydrate the separate, bounded observation after reconnect.
						if hydrate {
							timeline = append(timeline, row)
						}
					}
				}
				if paged {
					continue
				}
				role := ""
				switch item.Type {
				case "userMessage":
					role = "user"
				case "agentMessage":
					role = "assistant"
				default:
					continue
				}
				if item.ID == "" {
					return nil, ErrProtocol
				}
				if role == "assistant" && !done {
					// A steering input can leave an explicit final block
					// without completion evidence. Omission from history is
					// not proof that the remaining block is the whole result.
					if inUnreadRange && item.Phase == "final_answer" && item.Delivery != "async" {
						observation = workerReadObservation{}
					}
					continue
				}
				text := item.Text
				if role == "user" {
					parts := make([]string, 0, len(item.Content))
					for _, content := range item.Content {
						if content.Type == "text" && content.Text != "" {
							parts = append(parts, content.Text)
						}
					}
					text = strings.Join(parts, "\n")
				}
				key := turn.ID + "\x00" + item.ID
				if seen[key] {
					continue
				}
				seen[key] = true
				artifacts, links, _ := workCitations(t.View.Workspace, text)
				message := api.TaskConversationMessage{Artifacts: artifacts, Links: links, ID: "msg-" + opaque(thread, turn.ID, item.ID), Role: role, Text: text}
				messages = append(messages, message)
				if inUnreadRange && role == "assistant" && (item.Phase == "" || item.Phase == "final_answer") && item.Delivery != "async" {
					if item.Phase == "final_answer" && strings.TrimSpace(message.Text) != "" {
						finals = append(finals, message)
					}
					result = message
				}
			}
			if inUnreadRange && (turn.Status != "inProgress" || firstUnread) {
				// Legacy histories may omit phase. Prefer explicit final
				// blocks and require each of them when present.
				if len(finals) == 0 && strings.TrimSpace(result.Text) != "" {
					finals = append(finals, result)
				}
				if turn.Status != "completed" || len(finals) == 0 || len(covered)+len(finals) > workerread.ResultLimit {
					// An unread terminal turn whose result we cannot identify
					// makes it unsafe to clear the whole unread range.
					observation = workerReadObservation{}
					inUnreadRange = false
					covered = nil
				} else {
					earlier = len(covered)
					covered = append(covered, finals...)
					coveredRun = turn.ID
				}
			}
		}
		if len(timeline) > workerTimelineLimit {
			timeline = slices.Clone(timeline[len(timeline)-workerTimelineLimit:])
		}
		if paged || page.NextCursor == "" {
			if len(timeline) > 0 {
				s.mu.Lock()
				if s.client == c && s.epoch == epoch && !s.closed && s.binding.Tasks[id] == t && t.Thread == thread {
					s.hydrateWorkerTimelineLocked(id, timeline)
				}
				s.mu.Unlock()
			}
			if archived && (paged && cursor == "" && len(historyItems) == 0 || !paged && (len(messages) == 0 || retainedRun != "" && !turns[retainedRun])) {
				return nil, errors.New("original archived Worker messages are unavailable; retain the task and its receipts")
			}
			if observation.task != nil && len(covered) > 0 && coveredRun == retainedRun {
				proof := workerread.Delivered(covered)
				required := maps.Clone(proof)
				// A continuation returns only its own answer. Reuse complete
				// earlier deliveries only after matching the current transcript.
				for _, msg := range covered[:earlier] {
					if observation.previous[msg.ID] == proof[msg.ID] {
						delete(required, msg.ID)
					}
				}
				read.Collection = (workerread.Collection{Key: observation.key, Required: proof}).BoundTo()
				read.Collection.Required = required
				read.Confirm = func(delivered workerread.Proof) {
					if required.CoveredBy(delivered) {
						s.confirmWorkerRead(observation, proof)
					}
				}
			}
			if history != nil {
				if len(turnRefusals) == 0 {
					turnRefusals = nil
				}
				*history = api.WorkerHistory{Items: historyItems, ElapsedMS: elapsed, TurnStatuses: turnStatuses, TurnRefusals: turnRefusals, Paged: paged, Before: page.NextCursor}
			}
			if messages == nil {
				return []api.TaskConversationMessage{}, nil
			}
			return messages, nil
		}
		if page.NextCursor == cursor || cursors[page.NextCursor] {
			return nil, ErrProtocol
		}
		cursors[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, errors.New("native Worker transcript exceeds the bounded page traversal")
}

// Timing comes from this persisted turn, including a measured zero.
func workerTurnElapsed(turn nativeTurn) (int64, bool) {
	if !terminal(turn.Status) {
		return 0, false
	}
	if turn.DurationMS != nil && *turn.DurationMS >= 0 {
		return *turn.DurationMS, true
	}
	if turn.StartedAt != nil && turn.CompletedAt != nil && *turn.StartedAt > 0 &&
		*turn.CompletedAt >= *turn.StartedAt && *turn.CompletedAt <= math.MaxInt64/1000 {
		return (*turn.CompletedAt - *turn.StartedAt) * 1000, true
	}
	return 0, false
}

var _ api.WorkConversationReader = (*Session)(nil)
