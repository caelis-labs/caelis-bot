package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type assistantProjectionKey struct{}

type assistantProjection struct {
	expandedCards  bool
	hasFallback    bool
	noRenderedCard bool
}

func (record delivery) wouldDowngradeCard(fallbackHash string) bool {
	// The exact same fallback may still finish an interrupted multipart send.
	return fallbackHash != "" && !record.TextOnlyReply && record.CardFallbackHash != fallbackHash && record.hasConfirmedMessage()
}

func (record delivery) hasConfirmedMessage() bool {
	return slices.ContainsFunc(record.IDs, func(id int) bool { return id > 0 })
}

func (record delivery) confirmsReply(messages []outgoingText) bool {
	if len(record.IDs) != len(messages) || len(record.Hashes) != len(messages) {
		return false
	}
	for i, message := range messages {
		if record.IDs[i] <= 0 || record.Hashes[i] != outgoingDigest(message) {
			return false
		}
	}
	return true
}

// The ledger grows one part at a time. Match every recorded attempt, including
// rejected edits, but keep unsent parts on the same side of the old split.
func (record delivery) attemptedCardReply(messages []outgoingText) bool {
	if len(record.IDs) == 0 || len(record.IDs) > len(messages) {
		return false
	}
	for part, id := range record.IDs {
		if id == -1 { // Unknown creates can have no digest, even after restart.
			continue
		}
		hash := outgoingDigest(messages[part])
		if id != 0 && part < len(record.Hashes) && record.Hashes[part] == hash {
			continue
		}
		if id > 0 && part < len(record.Rejected) && record.Rejected[part] == hash+":" {
			continue // This text edit was rejected on the confirmed original.
		}
		return false
	}
	return true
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
	record := b.state.Messages[key]
	checkLegacy := len(record.IDs) != 0 && !record.CurrentCardBudget
	b.mu.Unlock()
	if previous.digest != digest {
		previous = replyProjection{digest: digest}
	}
	result := b.projectReply(ctx, item, chinese, previous.progress, checkLegacy)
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

func (b *Bridge) projectReply(ctx context.Context, item api.Item, chinese bool, progress textchannel.ProjectionProgress, checkLegacy bool) textchannel.ReplyProjection {
	if checkLegacy {
		legacy, omitted := b.host.Cards.ProjectLegacyReplyContext(ctx, item, b.host.Artifact, chinese, progress)
		if !legacy.Complete || !omitted {
			return legacy
		}
		messages := assistantOutboundMessages(legacy.Body)
		var task []outgoingText
		if item.Task != nil && item.Task.ID != "" {
			task = taskOutboundMessages(legacy.Body, item.Task.Title)
		}
		b.mu.Lock()
		record := b.state.Messages[itemKey(item)]
		if task == nil {
			messages = record.retainAssistantParts(legacy.Body, messages)
		}
		matched := record.attemptedCardReply(messages) || record.attemptedCardReply(task)
		b.mu.Unlock()
		if matched {
			return legacy
		}
		progress = legacy.Progress
	}
	return b.host.Cards.ProjectReplyContext(ctx, item, b.host.Artifact, chinese, progress)
}
