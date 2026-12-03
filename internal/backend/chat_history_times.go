package backend

import (
	"context"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type caelisHistoryTimeSource interface {
	ChatHistoryOwners() []string
	ReadChatHistoryTimes(context.Context, string, map[string]struct{}) (map[string]int64, error)
}

// RepairCaelisChatHistory is background display maintenance. Incomplete
// reads stay eligible on the next connection and never hold up live chat.
func (s *Service) RepairCaelisChatHistory(ctx context.Context, engine api.Engine) {
	source, ok := engine.(caelisHistoryTimeSource)
	if s.chat == nil || !ok {
		return
	}
	for _, owner := range source.ChatHistoryOwners() {
		if ctx.Err() != nil {
			return
		}
		_ = s.chat.RepairCaelisUserTimes(ctx, owner, source.ReadChatHistoryTimes)
	}
}
