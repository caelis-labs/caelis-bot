package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type replyProjection struct {
	digest [32]byte
	cards  []string
}

// An observation that runs out of time leaves the original snapshot available
// for the next poll. Keep finished card blocks until that reply can be built.
func (b *Bridge) readableReply(ctx context.Context, item api.Item) (string, bool) {
	if !textchannel.NeedsCardProjection(item) {
		return item.Text, true
	}
	if ctx.Err() != nil {
		return "", false
	}
	chinese := b.host.Chinese != nil && b.host.Chinese()
	key := itemKey(item)
	source, _ := json.Marshal(struct {
		Kind, Status, Text, ChatText string
		Links                        []api.ChatLink
		Artifacts                    []api.Artifact
		Chinese                      bool
	}{item.Kind, item.Status, item.Text, item.ChatText, item.Links, item.Artifacts, chinese})
	digest := sha256.Sum256(source)
	b.mu.Lock()
	previous := b.cardProjections[key]
	b.mu.Unlock()
	if previous.digest != digest {
		previous = replyProjection{digest: digest}
	}
	body, cards, complete := b.host.Cards.ProjectReplyContext(ctx, item, b.host.Artifact, chinese, previous.cards)
	b.mu.Lock()
	defer b.mu.Unlock()
	if complete {
		if b.cardProjections[key].digest == digest {
			delete(b.cardProjections, key)
		}
	} else if len(cards) > len(previous.cards) {
		if b.cardProjections == nil {
			b.cardProjections = make(map[string]replyProjection)
		}
		if len(b.cardProjections) >= 32 {
			delete(b.cardProjections, key)
			for old := range b.cardProjections {
				if len(b.cardProjections) >= 32 {
					delete(b.cardProjections, old)
				}
				break
			}
		}
		b.cardProjections[key] = replyProjection{digest: digest, cards: cards}
	}
	return body, complete
}
