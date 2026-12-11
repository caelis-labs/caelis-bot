package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type assistantCardFallbackKey struct{}

func (record delivery) wouldDowngradeCard(fallbackHash string) bool {
	// The exact same fallback may still finish an interrupted multipart send.
	return fallbackHash != "" && record.CardFallbackHash != fallbackHash &&
		slices.ContainsFunc(record.IDs, func(id int) bool { return id > 0 })
}

type replyProjection struct {
	digest   [32]byte
	progress textchannel.ProjectionProgress
}

// An observation that runs out of time leaves the original snapshot available
// for the next poll. Keep finished card blocks until that reply can be built.
func (b *Bridge) readableReply(ctx context.Context, item api.Item) textchannel.ReplyProjection {
	if !textchannel.NeedsCardProjection(item) {
		return textchannel.ReplyProjection{Body: item.Text, Complete: true}
	}
	if ctx.Err() != nil {
		return textchannel.ReplyProjection{}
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
	result := b.host.Cards.ProjectReplyContext(ctx, item, b.host.Artifact, chinese, previous.progress)
	b.mu.Lock()
	defer b.mu.Unlock()
	if result.Complete {
		if b.cardProjections[key].digest == digest {
			delete(b.cardProjections, key)
		}
	} else if len(result.Progress.Cards) > len(previous.progress.Cards) {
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
		b.cardProjections[key] = replyProjection{digest: digest, progress: result.Progress}
	}
	return result
}
