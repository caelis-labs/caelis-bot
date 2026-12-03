package caelis

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func (s *Session) ChatHistoryOwners() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var owners []string
	for _, sid := range append(slices.Clone(s.state.PastSessions), s.state.Session.SessionId) {
		if owner := s.chatOwner(sid); owner != "" {
			owners = append(owners, owner)
		}
	}
	return owners
}

// ReadChatHistoryTimes reads evidence for existing IM rows through a separate
// finite history feed. Only timestamps leave this reader. The live cursor,
// projected history, and operation journal are untouched.
func (s *Session) ReadChatHistoryTimes(ctx context.Context, owner string, targets map[string]struct{}) (map[string]int64, error) {
	s.mu.Lock()
	c, generation, instance := s.client, s.generation, s.state.InstanceID
	sid := ""
	for _, candidate := range append(slices.Clone(s.state.PastSessions), s.state.Session.SessionId) {
		if s.chatOwner(candidate) == owner {
			sid = candidate
			break
		}
	}
	available := sid != "" && c != nil && s.connected && !s.closed
	s.mu.Unlock()
	if !available {
		return nil, errors.New("Caelis chat history is unavailable")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	times := make(map[string]int64)
	seen := map[string]bool{}
	for before := ""; ; {
		next, err := readHistoryPage(ctx, c, sid, before, func(event wire.Envelope) {
			id, at := nativeUserMessageTime(sid, event)
			if _, wanted := targets[id]; wanted && at > 0 && (times[id] == 0 || at < times[id]) {
				times[id] = at
			}
		})
		if err != nil {
			return nil, err
		}
		if next == "" || len(times) == len(targets) {
			break
		}
		if seen[next] {
			return nil, errors.New("Caelis chat history cursor repeated")
		}
		seen[next], before = true, next
	}
	s.mu.Lock()
	same := s.client == c && s.connected && !s.closed && s.generation == generation &&
		s.state.InstanceID == instance && s.chatOwner(sid) == owner &&
		(s.state.Session.SessionId == sid || slices.Contains(s.state.PastSessions, sid))
	s.mu.Unlock()
	if !same {
		return nil, errors.New("Caelis chat history owner changed during read")
	}
	return times, nil
}
