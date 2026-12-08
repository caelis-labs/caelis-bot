package telegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

func (b *Bridge) endpointLocked() replyroute.Endpoint {
	binding := b.state.Binding
	if binding == "" {
		binding = fmt.Sprintf("legacy:%d:%d:%d", b.state.BotID, b.state.ChatID, b.state.UserID)
	}
	return replyroute.Endpoint{Channel: "telegram", Binding: binding}
}

// Telegram message IDs are scoped to a chat. Preserve the legacy spelling
// on existing pairings. New pairings bind native deduplication to the chat,
// so pairing the same chat again still identifies the original input.
func (b *Bridge) inputIDLocked(messageID int) string {
	if b.state.Binding == "" {
		return fmt.Sprintf("telegram:%d:%d", b.state.BotID, messageID)
	}
	return fmt.Sprintf("telegram:%d:%d:%d", b.state.BotID, b.state.ChatID, messageID)
}

type routeKey struct{}
type sendRoute struct {
	bridge *Bridge
	token  replyroute.Token
}

var errDestinationChanged = errors.New("reply destination changed")

func (b *Bridge) replyContext(ctx context.Context, owner string) (context.Context, replyroute.Token, bool) {
	if b.host.ReplyRoutes == nil {
		return ctx, replyroute.Token{}, true
	}
	b.mu.Lock()
	endpoint := b.endpointLocked()
	b.mu.Unlock()
	token, ok := b.host.ReplyRoutes.Current(owner, endpoint)
	return context.WithValue(ctx, routeKey{}, sendRoute{b, token}), token, ok
}

func (b *Bridge) replyCurrentLocked(ctx context.Context) bool {
	scope, routed := ctx.Value(routeKey{}).(sendRoute)
	return !routed || b.state.Enabled && !b.closed && !b.updating &&
		scope.token.Endpoint == b.endpointLocked() && b.host.ReplyRoutes.Matches(scope.token)
}

func (b *Bridge) itemReplyContext(ctx context.Context, item api.Item) (context.Context, bool) {
	ctx, token, ok := b.replyContext(ctx, item.ChatOwner)
	return ctx, ok && (token.Generation == 0 || !item.ChatHistoryOnly && b.host.ReplyRoutes.Includes(token, item.ID, item.SeenAt))
}

// The client can send multiple HTTP requests for one display attempt when a
// format is explicitly rejected. Each fallback needs fresh admission.
func checkReplyDestination(ctx context.Context) error {
	if edit, ok := ctx.Value(asyncEditKey{}).(asyncEdit); ok {
		edit.bridge.mu.Lock()
		defer edit.bridge.mu.Unlock()
		if !edit.currentLocked() {
			return errDestinationChanged
		}
		return nil
	}
	scope, routed := ctx.Value(routeKey{}).(sendRoute)
	if !routed {
		return nil
	}
	b := scope.bridge
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.replyCurrentLocked(ctx) {
		return errDestinationChanged
	}
	return nil
}
