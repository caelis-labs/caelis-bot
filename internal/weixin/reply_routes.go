package weixin

import (
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

func (b *Bridge) endpointLocked() replyroute.Endpoint {
	binding := b.state.Binding
	if binding == "" {
		binding = "legacy:" + textDigest(b.state.BotID+"\x00"+b.state.OwnerID)
	}
	return replyroute.Endpoint{Channel: "weixin", Binding: binding}
}

// Keep original ingress stable across a repeat pairing of the same recipient.
func (b *Bridge) inputIDLocked(id wireID) string {
	account := textDigest(b.state.BotID + "\x00" + b.state.OwnerID)[:32]
	return "weixin:" + account + ":" + string(id)
}

func (b *Bridge) replyTokenLocked(owner string, seenAt int64) (replyroute.Token, bool) {
	if b.host.ReplyRoutes == nil {
		return replyroute.Token{}, true
	}
	token, ok := b.host.ReplyRoutes.Current(owner, b.endpointLocked())
	return token, ok && token.Includes(seenAt)
}

func itemReplyOwner(s api.Snapshot, item api.Item) string {
	if item.ChatOwner == "" && item.TurnKey != "" && item.TurnKey == s.CurrentTurn {
		return replyroute.Session(s)
	}
	return item.ChatOwner
}

func isControlDelivery(q queuedDelivery) bool {
	return strings.HasPrefix(q.Key, "notice:") || strings.HasPrefix(q.Key, "local:")
}

func (b *Bridge) replyCurrentLocked(q queuedDelivery) bool {
	return b.host.ReplyRoutes == nil || isControlDelivery(q) ||
		q.Route.Generation != 0 && q.Route.Endpoint == b.endpointLocked() && b.host.ReplyRoutes.Matches(q.Route)
}

func (b *Bridge) retireSwitchedDeliveriesLocked() {
	if b.host.ReplyRoutes == nil {
		return
	}
	d := &b.state.Delivery
	keep := d.Queue[:0]
	for _, q := range d.Queue {
		if !isControlDelivery(q) && (q.Route.Generation == 0 || q.Route.Endpoint != b.endpointLocked() || b.host.ReplyRoutes.Obsolete(q.Route)) {
			b.retireTextLocked(q, "destination_changed")
			delete(b.preparedFiles, q.Key)
			continue
		}
		keep = append(keep, q)
	}
	d.Queue = keep
}

func interactionPublication(q queuedDelivery, s api.Snapshot) (int64, string) {
	for _, a := range s.Approvals {
		if a.ID == q.ApprovalID {
			return a.SeenAt, replyroute.Session(s)
		}
	}
	for _, item := range s.Items {
		if item.ID == q.QuestionID {
			return item.SeenAt, itemReplyOwner(s, item)
		}
	}
	return 0, ""
}
