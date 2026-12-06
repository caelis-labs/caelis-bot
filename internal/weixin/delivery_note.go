package weixin

import (
	"slices"
	"strings"
)

const deliveryNoteDivider = "-----\n"

type deliveryNote struct {
	business bool
	excerpt  bool
}

func (q queuedDelivery) note(excerpt bool) deliveryNote {
	// Native operation cards and direct command feedback already carry their
	// own instructions. Use only a shared business reply for a channel note.
	business := q.Priority >= resultPriority && (strings.HasPrefix(q.Key, "item:") || strings.HasPrefix(q.Key, "batch:")) && q.Body != desktopReplyHint
	return deliveryNote{business: business, excerpt: excerpt}
}

// Called after selecting a wire part, before saving its intent. Optional text
// cannot change the business parts or reserve its own send.
func (b *Bridge) appendDeliveryNoteLocked(body string, note deliveryNote) (string, func()) {
	if !note.business {
		return body, nil
	}
	candidate := &b.state.Delivery.Queue[b.nextDeliveryLocked()]
	files := candidate.DesktopFiles
	var actions []string
	if note.excerpt {
		actions = append(actions, "查看全文")
	}
	if len(files) > 0 {
		var names []string
		for _, name := range files {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		actions = append(actions, "获取文件（"+strings.Join(names, "、")+"）")
	}
	var cards []int
	for i, q := range b.state.Delivery.Queue {
		if q.Priority <= questionPriority && q.Held && len(q.Parts) > windowSendLimit && !q.DesktopNotified {
			cards = append(cards, i)
		}
	}
	if len(cards) > 0 {
		actions = append(actions, "处理待办审批或问题")
	}
	if len(actions) == 0 {
		return body, nil
	}
	gap := "\n\n"
	switch {
	case strings.HasSuffix(body, "\n\n"):
		gap = ""
	case strings.HasSuffix(body, "\n"):
		gap = "\n"
	}
	decorated := body + gap + deliveryNoteDivider + "请在桌面 Caelis Bot " + strings.Join(actions, "、") + "。"
	if !fitsText(decorated) {
		return body, nil
	}
	candidate.DesktopFiles = nil
	for _, i := range cards {
		b.state.Delivery.Queue[i].DesktopNotified = true
	}
	return decorated, func() {
		candidate.DesktopFiles = files
		for _, i := range cards {
			b.state.Delivery.Queue[i].DesktopNotified = false
		}
	}
}
