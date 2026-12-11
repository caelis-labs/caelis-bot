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
	textchannel.ProjectionProgress
}

func captureDeliveryBody(item api.Item) deliveryBody {
	if item.Text == api.SilentReminder || !textchannel.NeedsCardProjection(item) {
		return deliveryBody{text: item.Text}
	}
	projection := &deliveryProjection{Item: textchannel.CardProjectionSource(item)}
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
	result := b.host.Cards.ProjectReplyContext(ctx, projection.Item, b.host.Artifact, true, projection.ProjectionProgress)
	b.mu.Lock()
	queue := b.state.Delivery.Queue
	if window != b.state.Window || owner != b.state.OwnerID || bot != b.state.BotID ||
		!reflect.DeepEqual(queue, before) || !b.replyCurrentLocked(q) ||
		b.closed || b.updating || b.issue == "storage" || b.issue == "auth_expired" || b.state.PauseUntil > b.now().UnixMilli() {
		return false
	}
	if !result.Complete {
		if len(result.Progress.Cards) > len(projection.Cards) {
			projection.ProjectionProgress = result.Progress
			queue[index].Projection = &projection
			_ = b.saveLocked()
		}
		return false
	}
	body := result.Body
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
	queue[index] = q
	return true
}
