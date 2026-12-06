package weixin

import (
	"fmt"
	"strconv"
	"strings"
)

// Preserve old batch membership before clearing the superseded progress spool.
// A crash between HTTP and parent bookkeeping must never turn an accepted or
// unknown original intent into apparently unsent individual messages.
func (b *Bridge) migrateDeliveryLocked(kinds map[string]string) map[string]bool {
	results := map[string]bool{}
	if b.state.PendingFinal != "" {
		results[b.state.PendingFinal] = true
	}
	if b.state.Delivery.Initialized {
		return results
	}
	bind := func(ids []string, key string) {
		out := b.state.Outputs[key]
		if out.State == "" {
			return
		}
		for _, id := range ids {
			if _, exists := b.state.Outputs["item:"+id]; !exists {
				b.state.Outputs["item:"+id] = outbound{State: out.State, Reason: "delivery:" + key}
			}
		}
	}
	if len(b.state.ProgressBatch) > 0 {
		bind(b.state.ProgressBatch, "progress:"+textDigest(strings.Join(b.state.ProgressBatch, "\x00")))
	}
	if b.state.FinalProgressFor != "" {
		ids := append(append([]string(nil), b.state.FinalProgressIDs...), b.state.FinalProgressFor)
		bind(ids, "item:"+b.state.FinalProgressFor+":0")
	}
	for _, old := range b.state.Progress {
		if _, exists := b.state.Outputs["item:"+old.ID]; !exists {
			if kinds[old.ID] == "final" || results[old.ID] {
				results[old.ID] = true
			} else {
				b.state.Outputs["item:"+old.ID] = outbound{State: "superseded", Reason: "legacy_progress"}
			}
		}
	}
	return results
}

func (b *Bridge) deliveryPartKeyLocked(key string, index int) string {
	legacy := fmt.Sprintf("%s:part:%d", key, index)
	if _, exists := b.state.Outputs[legacy]; exists {
		return legacy
	}
	return fmt.Sprintf("%s:%d", key, index)
}

// Old async cards used the IM item key. Their replacement must not turn an
// already-attempted original card (even a partially accepted one) into a resend.
func (b *Bridge) bindLegacyQuestionLocked(q queuedDelivery) {
	if _, exists := b.state.Outputs[q.Key]; exists {
		return
	}
	parent := "item:" + q.QuestionID
	old := b.state.Outputs[parent]
	if old.State == "accepted" || old.State == "unknown" || old.State == "rejected" {
		b.state.Outputs[q.Key] = outbound{State: old.State, Reason: "delivery:" + parent}
		return
	}
	state := ""
	for key, part := range b.state.Outputs {
		if !strings.HasPrefix(key, parent+":") {
			continue
		}
		suffix := strings.TrimPrefix(strings.TrimPrefix(key, parent+":"), "part:")
		if n, err := strconv.Atoi(suffix); suffix != "compact" && (err != nil || n < 0) {
			continue
		}
		switch part.State {
		case "unknown":
			state = "unknown"
		case "rejected":
			if state != "unknown" {
				state = "rejected"
			}
		case "accepted":
			if state == "" {
				state = "partial"
			}
		}
	}
	if state != "" {
		b.state.Outputs[q.Key] = outbound{State: state, Reason: "delivery:" + parent}
	}
}

// Previously the queue froze transport copy into business parts and could
// retain standalone desktop notices. Upgrade unsent text while keeping any
// attempted part at its original index, with its original receipt.
func (b *Bridge) migrateDeliveryNotes() {
	d := &b.state.Delivery
	if d.NotePolicy != 0 {
		return
	}
	d.NotePolicy = 1
	const (
		queuePrefix = "部分待发更新超出微信队列容量，完整记录保留在桌面同一 Bot 对话。\n\n"
		replyNotice = "完整回复较长，当前微信额度不足以完整发送。全文已保存在同一 Bot 对话，请在桌面查看，或回复 Bot 指定需要的部分。"
		fileNotice  = "\n\n完整文件可在桌面同一 Bot 对话获取。"
	)
	clean := func(body string, excerpt bool) string {
		body = strings.TrimPrefix(body, queuePrefix)
		if excerpt {
			if body == replyNotice {
				return ""
			}
			body = strings.TrimSuffix(body, "\n\n"+replyNotice)
		}
		if body == strings.TrimPrefix(fileNotice, "\n\n") {
			return ""
		}
		body = strings.ReplaceAll(body, fileNotice+progressDivider, progressDivider)
		return strings.TrimSuffix(body, fileNotice)
	}
	keep := d.Queue[:0]
	for _, q := range d.Queue {
		if q.NoticeFor != "" {
			continue
		}
		if q.Priority <= questionPriority {
			q.DesktopNotified = b.deliveryAttemptedLocked("oversized:" + q.Key)
		} else {
			q.Body = clean(q.Body, q.BodyExcerpt)
			if len(q.Parts) > 0 {
				if !b.deliveryAttemptedLocked(q.Key) {
					q.Parts = chunks(q.Body)
				} else {
					for i, part := range q.Parts {
						if b.state.Outputs[b.deliveryPartKeyLocked(q.Key, i)].State == "" {
							q.Parts[i] = clean(part, q.BodyExcerpt)
						}
					}
				}
			}
		}
		keep = append(keep, q)
	}
	d.Queue = keep
}
