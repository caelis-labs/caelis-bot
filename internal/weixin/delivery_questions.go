package weixin

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type questionField struct {
	id, body, legacy string
}

type questionDeliveryView struct {
	binding string
	pending []questionField
	closed  bool
}

func (b *Bridge) questionView(itemID string) questionDeliveryView {
	// The ledger owns lifecycle. The caller still requires publication in the
	// current shared snapshot before sending any of these original options.
	questions := b.host.TextControl.ChannelQuestions(itemID)
	view := questionDeliveryView{closed: len(questions) > 0}
	now := b.now().Unix()
	for _, q := range questions {
		view.binding = q.Fingerprint
		if q.ExpiresAt > 0 && now >= q.ExpiresAt {
			continue
		}
		switch q.State {
		case "dispatching", "unknown":
			if q.Reason == "" {
				view.closed = false
			}
			continue
		case "":
			view.closed = false
		default:
			continue
		}
		var body strings.Builder
		title := fmt.Sprintf("[%s] %s", q.ShortID, q.Title)
		for i, option := range q.Options {
			fmt.Fprintf(&body, "[%d] %s\n", i+1, option)
		}
		suffix := " + 完整回答"
		if len(q.Options) > 0 {
			suffix = " + 选项标号"
		}
		hint := fmt.Sprintf("提示：发送 /answer %s%s", q.ShortID, suffix)
		view.pending = append(view.pending, questionField{id: q.ShortID, body: title + "\n" + body.String() + hint,
			legacy: "**" + title + "**\n" + body.String() + "**" + hint + "**"})
	}
	return view
}

func (view questionDeliveryView) matches(q queuedDelivery) ([]string, bool) {
	var ids, bodies []string
	for _, field := range view.pending {
		if len(q.QuestionFields) == 0 || slices.Contains(q.QuestionFields, field.id) {
			ids = append(ids, field.id)
			bodies = append(bodies, field.body)
		}
	}
	if len(q.QuestionFields) > 0 && !slices.Equal(ids, q.QuestionFields) {
		return ids, false
	}
	return ids, len(ids) > 0 && strings.Join(bodies, "\n\n") == q.Body
}

func (b *Bridge) reconcileQuestionDeliveryLocked(q queuedDelivery, view questionDeliveryView, visible bool) (queuedDelivery, bool) {
	replaced := q.QuestionBinding != "" && view.binding != "" && q.QuestionBinding != view.binding
	if view.closed || replaced {
		b.deliveryDispositionLocked(q.Key, "obsolete", "question_closed_or_replaced")
		return q, false
	}
	fields, matches := view.matches(q)
	for _, id := range fields {
		if attempt := b.questionAttemptLocked(view.binding, id); attempt != "" && attempt != "delivery:"+q.Key {
			matches = false
			break
		}
	}
	attempted := b.deliveryAttemptedLocked(q.Key)
	if visible && !attempted && (!matches || len(q.QuestionFields) == 0 && len(fields) > 1 && !fitsText(q.Body)) {
		// The original questions still belong to the ledger. Rebuild the
		// unattempted projection from the fields that can accept an answer now.
		return q, false
	}
	q.WaitForQuestion = !visible || !matches
	if !q.WaitForQuestion {
		q.QuestionBinding = view.binding
		q.QuestionFields = fields
		if attempted {
			b.recordQuestionAttemptLocked(q.Key, view.binding, fields)
		}
	}
	return q, true
}

func (b *Bridge) enqueueQuestionFieldsLocked(item api.Item, view questionDeliveryView, queued map[string]bool) {
	token, ok := b.replyTokenLocked(item.ChatOwner, item.ID, item.SeenAt)
	if !ok || len(view.pending) == 0 {
		return
	}
	// Main froze the whole card before splitting it. Its original body
	// describes coverage even if only a numbered part acquired a receipt.
	prefix := "question:" + item.ID + ":"
	var bodies, legacy, ids []string
	for _, field := range view.pending {
		bodies = append(bodies, field.body)
		legacy = append(legacy, field.legacy)
		ids = append(ids, field.id)
	}
	key := prefix + textDigest(strings.Join(bodies, "\n\n"))
	// Pre-plain-text ledgers keyed the same fields by their Markdown body.
	if prior := prefix + textDigest(strings.Join(legacy, "\n\n")); b.deliveryAttemptedLocked(prior) {
		key = prior
	}
	if b.deliveryAttemptedLocked(key) {
		b.recordQuestionAttemptLocked(key, view.binding, ids)
		return
	}
	if b.hasUnmappedQuestionAttemptLocked(prefix) {
		return
	}
	var body string
	var fields []string
	enqueue := func() {
		if body == "" {
			return
		}
		q := queuedDelivery{
			Route: token, Key: prefix + textDigest(body), Body: body, Priority: questionPriority,
			QuestionID: item.ID, QuestionBinding: view.binding, QuestionFields: fields,
		}
		// Older builds could retire a still-pending card during a snapshot gap.
		// Recover its exact publication only if it has no send attempt.
		if out := b.state.Outputs[q.Key]; out.State == "obsolete" && out.Reason == "interaction_changed" && !b.deliveryAttemptedLocked(q.Key) {
			delete(b.state.Outputs, q.Key)
		}
		b.bindLegacyQuestionLocked(q)
		if b.deliveryAttemptedLocked(q.Key) {
			b.recordQuestionAttemptLocked(q.Key, view.binding, fields)
		}
		b.enqueueDeliveryLocked(q)
		body, fields = "", nil
	}
	for _, field := range view.pending {
		if queued[field.id] || b.questionAttemptLocked(view.binding, field.id) != "" {
			continue
		}
		if body != "" && !fitsText(body+"\n\n"+field.body) {
			enqueue()
		}
		if body != "" {
			body += "\n\n"
		}
		body += field.body
		fields = append(fields, field.id)
	}
	enqueue()
}

// A legacy digest needs a durable field claim to identify its coverage.
// The claim still identifies the old delivery after a native replacement.
func (b *Bridge) hasUnmappedQuestionAttemptLocked(prefix string) bool {
	mapped := make(map[string]bool)
	var attempted []string
	for receipt, out := range b.state.Outputs {
		if strings.HasPrefix(receipt, questionAttemptKey("")) && out.State == "attempted" && out.QuestionBinding != "" {
			if key, ok := strings.CutPrefix(out.Reason, "delivery:"); ok && strings.HasPrefix(key, prefix) {
				mapped[key] = true
			}
			continue
		}
		tail, ok := strings.CutPrefix(receipt, prefix)
		if !ok || !deliveryAttempt(out) {
			continue
		}
		digest, suffix, part := strings.Cut(tail, ":")
		if len(digest) != 2*sha256.Size || part && !deliveryReceiptSuffix(suffix) {
			continue
		}
		key := prefix + digest
		if out.QuestionBinding != "" {
			mapped[key] = true
		}
		attempted = append(attempted, key)
	}
	return slices.ContainsFunc(attempted, func(key string) bool { return !mapped[key] })
}

func questionAttemptKey(id string) string { return "question-field:" + id }

func (b *Bridge) questionAttemptLocked(binding, id string) string {
	attempt := b.state.Outputs[questionAttemptKey(id)]
	if attempt.QuestionBinding == binding {
		return attempt.Reason
	}
	return ""
}

// An attempt claims only the fields actually included in that delivery.
// A multipart delivery with field claims contains one complete question across
// its original chunks. Short groups fit together in one transport part.
func (b *Bridge) recordQuestionAttemptLocked(deliveryKey, binding string, fields []string) func() {
	if binding == "" || len(fields) == 0 {
		return nil
	}
	// Short IDs are recycled by the controller. Retain at most one claim per
	// slot, scoped to its native binding. Original HTTP receipts keep their keys.
	previous := make(map[string]outbound)
	for _, id := range fields {
		key := questionAttemptKey(id)
		old := b.state.Outputs[key]
		if old.QuestionBinding != binding {
			previous[key] = old
			b.state.Outputs[key] = outbound{State: "attempted", Reason: "delivery:" + deliveryKey, QuestionBinding: binding}
		}
	}
	return func() {
		for key, old := range previous {
			if old.State == "" {
				delete(b.state.Outputs, key)
			} else {
				b.state.Outputs[key] = old
			}
		}
	}
}
