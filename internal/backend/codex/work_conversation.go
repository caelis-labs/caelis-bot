package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type nativeThreadReadState struct {
	Revision    string `json:"revision"`
	FirstUnread *struct {
		Type   string `json:"type"`
		TurnID string `json:"turnId"`
	} `json:"firstUnread"`
}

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
	seen := map[string]bool{}
	turns := map[string]bool{}
	cursors := map[string]bool{}
	cursor := ""
	read := api.WorkerResultReadFromContext(ctx)
	var covered []api.TaskConversationMessage
	inUnreadRange := false
	for pageNumber := 0; pageNumber < 1000; pageNumber++ {
		params := map[string]any{"threadId": thread, "limit": 20, "sortDirection": "asc", "itemsView": "full"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page turnPage
		if err := callDecode(ctx, c, "thread/turns/list", params, &page); err != nil {
			return nil, err
		}
		s.mu.Lock()
		same := s.client == c && s.epoch == epoch && !s.closed && s.state.Connection == "ready" &&
			s.binding.Tasks[id] == t && t.Thread == thread && t.Run == retainedRun && s.binding.LostOwnerTasks[id] == archived
		s.mu.Unlock()
		if !same {
			return nil, errors.New("original native Worker changed during history read")
		}
		if page.Data == nil || len(page.Data) > 20 || len(page.Data) == 0 && page.NextCursor != "" {
			return nil, ErrProtocol
		}
		for _, turn := range page.Data {
			if turn.ID == "" {
				return nil, ErrProtocol
			}
			turns[turn.ID] = true
			firstUnread := read != nil && turn.ID == read.FirstUnreadTurn
			inUnreadRange = inUnreadRange || firstUnread
			var result api.TaskConversationMessage
			for index, item := range turn.Items {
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
				// Native agentMessage has no status field. A later native item
				// (except a steering user message) proves the earlier output
				// finished. A terminal turn proves its final item finished.
				// The live item/completed receipt also covers a completed
				// progress message while the turn is still running.
				completedInHistory := index+1 < len(turn.Items) && turn.Items[index+1].Type != "userMessage" ||
					turn.Status == "completed" && index == len(turn.Items)-1
				if role == "assistant" && !completed[opaque(turn.ID, item.ID)] && !completedInHistory {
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
				artifacts, _ := workArtifacts(t.View.Workspace, text)
				message := api.TaskConversationMessage{Artifacts: artifacts, ID: "msg-" + opaque(thread, turn.ID, item.ID), Role: role, Text: text}
				messages = append(messages, message)
				if inUnreadRange && role == "assistant" && (item.Phase == "" || item.Phase == "final_answer") && item.Delivery != "async" {
					result = message
				}
			}
			if inUnreadRange && (turn.Status != "inProgress" || firstUnread) {
				if turn.Status != "completed" || strings.TrimSpace(result.Text) == "" {
					// An unread terminal turn whose result we cannot identify
					// makes it unsafe to clear the whole unread range.
					read = nil
					inUnreadRange = false
					covered = nil
				} else {
					covered = append(covered, result)
				}
			}
		}
		if page.NextCursor == "" {
			if archived && (len(messages) == 0 || retainedRun != "" && !turns[retainedRun]) {
				return nil, errors.New("original archived Worker messages are unavailable; retain the task and its receipts")
			}
			if read != nil && !archived {
				read.Results = covered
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

// Called with s.mu held after the original state read. Capture the revision
// before loading the transcript so a later native result or mark conflicts
// even if it arrives before the last history page is returned.
func (s *Session) captureWorkerReadState(ctx context.Context, id string, task *taskRecord, client *Client, epoch uint64, raw json.RawMessage) {
	read := api.WorkerResultReadFromContext(ctx)
	if read == nil || len(raw) == 0 {
		return
	}
	var state nativeThreadReadState
	if json.Unmarshal(raw, &state) != nil || state.Revision == "" || state.FirstUnread == nil || state.FirstUnread.Type != "turn" || state.FirstUnread.TurnID == "" {
		return // Includes explicit user marks at threadStart.
	}
	thread := task.Thread
	read.FirstUnreadTurn = state.FirstUnread.TurnID
	read.MarkRead = func() {
		go func() {
			ctx, cancel := s.operation(context.Background(), time.Second)
			defer cancel()
			s.mu.Lock()
			same := s.client == client && s.epoch == epoch && !s.closed && s.state.Connection == "ready" &&
				s.binding.Tasks[id] == task && task.Thread == thread && !s.binding.LostOwnerTasks[id]
			s.mu.Unlock()
			if same {
				_, _ = client.rpc.call(ctx, "thread/readState/update", map[string]any{
					"threadId": thread, "expectedRevision": state.Revision, "operation": map[string]string{"type": "read"},
				})
			}
		}()
	}
}

var _ api.WorkConversationReader = (*Session)(nil)
