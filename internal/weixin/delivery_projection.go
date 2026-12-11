package weixin

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type deliveryBody struct {
	text       string
	projection *deliveryProjection
}

// A held reply can outlive the visible snapshot. Keep the original card
// sources and owned artifact handles until a real send window can use them.
type deliveryProjection struct {
	Item  api.Item `json:"item"`
	Title string   `json:"title,omitempty"`
	Cards []string `json:"cards,omitempty"`
}

func captureDeliveryBody(item api.Item) deliveryBody {
	if item.Text == api.SilentReminder || !textchannel.NeedsCardProjection(item) {
		return deliveryBody{text: item.Text}
	}
	source := api.Item{Kind: item.Kind, Status: item.Status, Text: item.Text, ChatText: item.ChatText}
	for _, link := range item.Links {
		source.Links = append(source.Links, api.ChatLink{Destination: link.Destination, File: link.File})
	}
	for _, file := range item.Artifacts {
		if textchannel.IsCardArtifact(file) {
			source.Artifacts = append(source.Artifacts, file)
		}
	}
	projection := &deliveryProjection{Item: source}
	if item.Task != nil {
		projection.Title = item.Task.Title
	}
	return deliveryBody{projection: projection}
}

// The caller holds the delivery lock and checks quota, priority and age first.
// Only the original, still-current queue entry can receive a projected body.
func (b *Bridge) projectDeferredLocked(ctx context.Context, index int) bool {
	before := slices.Clone(b.state.Delivery.Queue)
	q := before[index]
	projection := *q.Projection
	window, owner, bot := b.state.Window, b.state.OwnerID, b.state.BotID
	b.mu.Unlock()
	body, progress, complete := b.host.Cards.ProjectReplyContext(ctx, projection.Item, b.host.Artifact, true, projection.Cards)
	b.mu.Lock()
	queue := b.state.Delivery.Queue
	if window != b.state.Window || owner != b.state.OwnerID || bot != b.state.BotID ||
		!reflect.DeepEqual(queue, before) || !b.replyCurrentLocked(q) ||
		b.closed || b.updating || b.issue == "storage" || b.issue == "auth_expired" || b.state.PauseUntil > b.now().UnixMilli() {
		return false
	}
	if !complete {
		if len(progress) > len(projection.Cards) {
			projection.Cards = progress
			queue[index].Projection = &projection
			_ = b.saveLocked()
		}
		return false
	}
	if projection.Title != "" && body != projection.Title {
		body = projection.Title + "\n\n" + body
	}
	// Frozen legacy parts retain their original identities. If they contain
	// source our current projection would change, retire the unsafe parts.
	if len(q.Parts) > 0 && q.Body != body {
		b.finishDeliveryLocked(q.Key, "obsolete")
		return false
	}
	if strings.TrimSpace(body) == "" {
		b.state.Delivery.Queue = slices.Delete(queue, index, index+1)
		_ = b.saveLocked()
		return false
	}
	q.Projection = nil
	q.Projected = true
	q.Body = body
	if len(q.Parts) > 0 {
		queue[index] = q
		return true
	}
	total := len(body)
	for i, pending := range queue {
		if i != index {
			total += len(pending.Body)
		}
	}
	if len(body) > 64<<10 || total > 512<<10 {
		q.Body, q.BodyExcerpt = capacityPreview(body), true
	}
	queue[index] = q
	return true
}
