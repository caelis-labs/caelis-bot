package codex

import (
	"context"
	"encoding/json"
	"time"
)

type nativeThreadReadState struct {
	Revision    string `json:"revision"`
	FirstUnread *struct {
		Type   string `json:"type"`
		TurnID string `json:"turnId"`
	} `json:"firstUnread"`
}

// Preserve explicit threadStart marks and ignore absent or malformed sidecars.
func unreadTurnState(raw json.RawMessage) (nativeThreadReadState, bool) {
	var state nativeThreadReadState
	ok := json.Unmarshal(raw, &state) == nil && state.Revision != "" &&
		state.FirstUnread != nil && state.FirstUnread.Type == "turn" && state.FirstUnread.TurnID != ""
	return state, ok
}

func (state nativeThreadReadState) markRead(ctx context.Context, c *Client, thread string) error {
	// Never retry a conflict with a newer revision. It may belong to a user mark.
	_, err := c.rpc.call(ctx, "thread/readState/update", map[string]any{
		"threadId": thread, "expectedRevision": state.Revision, "operation": map[string]string{"type": "read"},
	})
	return err
}

// Codex publishes a new revision when a turn becomes unread. Notifications
// are global, but only this Bot's resident binding consumes turns immediately.
// Workers still wait for successful delivery of their full result.
func (s *Session) markResidentReadLocked(thread string, raw json.RawMessage) {
	if s.opts.BotTools == nil || s.workerOnly || s.client == nil || !s.bound || thread == "" || thread != s.binding.ThreadID {
		return
	}
	state, ok := unreadTurnState(raw)
	if !ok {
		return
	}
	c, epoch := s.client, s.epoch
	go func() {
		ctx, cancel := context.WithTimeout(s.life, time.Second)
		defer cancel()
		s.mu.Lock()
		same := !s.closed && !s.closing && s.bound && s.client == c && s.epoch == epoch && s.binding.ThreadID == thread
		s.mu.Unlock()
		if same {
			state.markRead(ctx, c, thread)
		}
	}()
}
