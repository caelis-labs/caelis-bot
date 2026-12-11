package weixin

import (
	"cmp"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type deliveredPrompt struct {
	Generation uint64 `json:"generation"`
	At         int64  `json:"at"`
}

// Use native input provenance to distinguish replies to successive prompts
// (including steers in one Turn) from independent Worker and scheduled output.
func deliveryPrompts(s api.Snapshot) map[string][]api.Item {
	sources := make(map[string]api.InputSource, len(s.InputSources))
	for _, source := range s.InputSources {
		sources[source.RequestID] = source
	}
	independent := make(map[string]bool)
	for _, report := range s.ReportSources {
		independent[report.TurnKey] = true
	}
	for _, schedule := range s.ScheduledSources {
		independent[schedule.TurnKey] = true
	}
	prompts := make(map[string][]api.Item)
	session := replyroute.Session(s)
	for _, item := range s.Items {
		source := sources[item.RequestID]
		if item.Kind != "user" || item.RequestID == "" || item.QuestionReply != nil || item.RemoteCommand != nil && *item.RemoteCommand ||
			item.ChatHistoryOnly || item.SeenAt == 0 || item.TurnKey == "" || source.TurnKey != item.TurnKey ||
			source.ChatOwner == "" && source.RuntimeOwner != s.RuntimeOwner ||
			cmp.Or(source.ChatOwner, session) != cmp.Or(item.ChatOwner, session) || independent[item.TurnKey] {
			continue
		}
		prompts[item.TurnKey] = append(prompts[item.TurnKey], item)
	}
	return prompts
}

func deliveryPromptAt(item api.Item, prompts []api.Item, session string) int64 {
	if item.Kind != "assistant" || item.Task != nil {
		return 0
	}
	var at int64
	for _, prompt := range prompts {
		if cmp.Or(prompt.ChatOwner, session) == cmp.Or(item.ChatOwner, session) && prompt.SeenAt <= item.SeenAt {
			at = max(at, prompt.SeenAt)
		}
	}
	return at
}

func (b *Bridge) recordDeliveredPromptLocked(route replyroute.Token, at int64) {
	if at == 0 {
		return
	}
	d := &b.state.Delivery
	old := d.DeliveredPrompts[route.Session]
	if old.Generation > route.Generation || old.Generation == route.Generation && old.At >= at {
		return
	}
	if d.DeliveredPrompts == nil {
		d.DeliveredPrompts = make(map[string]deliveredPrompt)
	}
	d.DeliveredPrompts[route.Session] = deliveredPrompt{Generation: route.Generation, At: at}
}

func (b *Bridge) retireStaleRepliesLocked() {
	d := &b.state.Delivery
	cutoff := b.now().Add(-windowMaxAge).UnixMicro()
	keep := d.Queue[:0]
	for _, q := range d.Queue {
		if q.Priority < resultPriority || q.Artifact != nil || isControlDelivery(q) {
			keep = append(keep, q)
			continue
		}
		reason := ""
		latest := d.DeliveredPrompts[q.Route.Session]
		published := cmp.Or(q.PublishedAt, q.At*1000)
		if latest.Generation == q.Route.Generation && b.replyBeforePromptLocked(q, latest.At) {
			reason = "newer_reply_delivered"
		} else if q.Priority == resultPriority && published > 0 && published < cutoff {
			reason = "delivery_expired"
		}
		if reason != "" && !b.originalBodyAttemptedLocked(q) {
			b.retireTextLocked(q, reason)
			continue
		}
		keep = append(keep, q)
	}
	d.Queue = keep
}

func (b *Bridge) replyBeforePromptLocked(q queuedDelivery, latest int64) bool {
	if q.PromptAt > 0 {
		return q.PromptAt < latest
	}
	if latest <= 0 || len(q.Members) < 2 || !b.replyCurrentLocked(q) {
		return false
	}
	// Legacy frozen batches may contain multiple prompts. Require evidence
	// for every member while keeping the batch's original delivery identity.
	for _, member := range q.Members {
		seen := b.state.Delivery.Seen[member]
		if !seen.Ready || seen.PromptAt <= 0 || seen.PromptAt >= latest {
			return false
		}
	}
	return true
}

func (b *Bridge) originalBodyAttemptedLocked(q queuedDelivery) bool {
	if deliveryAttempt(b.state.Outputs[q.Key]) || deliveryAttempt(b.state.Outputs[q.Key+":compact"]) {
		return true
	}
	for i := range q.Parts {
		if deliveryAttempt(b.state.Outputs[b.deliveryPartKeyLocked(q.Key, i)]) {
			return true
		}
	}
	return false
}

func (b *Bridge) reconcileQueuedPromptOrderLocked() {
	d := &b.state.Delivery
	for i := range d.Queue {
		q := &d.Queue[i]
		if q.Priority < resultPriority || q.Artifact != nil || !b.replyCurrentLocked(*q) {
			continue
		}
		if q.PromptAt == 0 && len(q.Members) > 1 && !b.originalBodyAttemptedLocked(*q) {
			// Only store a single prompt on the batch when all members share
			// it. Mixed legacy batches are checked per member at retirement.
			prompt := d.Seen[q.Members[0]].PromptAt
			for _, member := range q.Members {
				seen := d.Seen[member]
				if !seen.Ready || seen.PromptAt != prompt {
					prompt = 0
					break
				}
			}
			q.PromptAt = prompt
		}
		if b.state.Outputs[q.Key+":preview"].State == "accepted" {
			b.recordDeliveredPromptLocked(q.Route, q.PromptAt)
		}
	}
}
