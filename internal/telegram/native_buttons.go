package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

// Use the same immutable options as numbered answers. The opaque payload
// includes the full review and reference generation, never provider text.
func nativeKeyboard(a api.Approval, buttons []textchannel.NativeButton) (*tg.InlineKeyboardMarkup, bool) {
	if len(buttons) == 0 || len(buttons) > 90 {
		return nil, false
	}
	keys := &tg.InlineKeyboardMarkup{}
	compact := len(a.Questions) == 0
	seen := map[string]bool{}
	for _, button := range buttons {
		if utf16Length(button.Label) > 64 || seen[button.Label] {
			compact = false
		}
		seen[button.Label] = true
	}
	fingerprint := approvalFingerprint(a)
	for i, button := range buttons {
		label := button.Label
		if utf16Length(label) > 64 || len(a.Questions) == 0 && !compact {
			if len(a.Questions) != 0 {
				// The full label remains on the numbered form above the keyboard.
				parts := strings.Fields(button.Command)
				if len(parts) != 3 {
					return nil, false
				}
				label = fmt.Sprintf("[%s] 选项 %s", parts[1], parts[2])
			} else {
				label = fmt.Sprintf("选项 %d", i+1)
			}
		}
		data := "p:" + digest(fmt.Sprintf("%s/%d/%s", fingerprint, button.IssuedAt, button.Command))[:40]
		keys.InlineKeyboard = append(keys.InlineKeyboard, []tg.InlineKeyboardButton{{Text: label, CallbackData: data}})
	}
	return keys, compact
}

// A numbered command or reply may refer to a prompt issued by a different
// channel. A suppressed request needs its own confirmed Telegram binding.
func (b *Bridge) controlSnapshot() api.Snapshot {
	s := b.host.Snapshot()
	if b.host.SuppressApproval != nil {
		s.Approvals = slices.DeleteFunc(slices.Clone(s.Approvals), func(a api.Approval) bool {
			return b.host.SuppressApproval(a) && !b.confirmedApproval(a)
		})
	}
	return s
}

func (b *Bridge) FileReviewDelivered(a api.Approval, _ string) bool {
	return b.confirmedApproval(a)
}

// BindCard runs only after every part and the final keyboard are confirmed.
func (b *Bridge) confirmedApproval(a api.Approval) bool {
	b.mu.Lock()
	card := b.state.Messages["approval:"+a.ID]
	chat := b.state.ChatID
	var messageID int
	if !b.closed && !b.updating && !card.Skip && !card.Closed && len(card.IDs) > 0 && card.ApprovalPair == b.endpointLocked().Binding {
		messageID = card.IDs[len(card.IDs)-1]
	}
	b.mu.Unlock()
	return messageID > 0 && b.host.TextControl != nil && b.host.TextControl.ConfirmedCard("telegram", fmt.Sprint(chat), fmt.Sprint(messageID), a)
}

func (b *Bridge) nativeCallback(ctx context.Context, c client, q *tg.CallbackQuery, m *tg.Message, s api.Snapshot) bool {
	control := b.host.TextControl
	for _, a := range s.Approvals {
		buttons := control.NativeButtons(a)
		keys, _ := nativeKeyboard(a, buttons)
		if keys == nil {
			continue
		}
		for index, row := range keys.InlineKeyboard {
			if row[0].CallbackData != q.Data {
				continue
			}
			b.mu.Lock()
			record := b.state.Messages["approval:"+a.ID]
			bound := !b.closed && !b.updating && !record.Skip && !record.Closed && record.Keyboard == keyboardDigest(keys) && len(record.IDs) > 0 && record.IDs[len(record.IDs)-1] == m.MessageID && m.MessageID > 0 && record.ApprovalPair == b.endpointLocked().Binding
			b.mu.Unlock()
			if !bound || !control.ConfirmedCard("telegram", fmt.Sprint(m.Chat.ID), fmt.Sprint(m.MessageID), a) {
				break
			}
			b.answer(ctx, c, q.ID, b.text("Received. Checking the original request.", "已收到，正在核对原请求。"))
			in := textchannel.Inbound{Channel: "telegram", Conversation: fmt.Sprint(m.Chat.ID), ID: "callback:" + q.ID}
			b.recoveryWait.Add(1)
			go func() {
				defer b.recoveryWait.Done()
				work, cancel := context.WithTimeout(ctx, 16*time.Second)
				defer cancel()
				control.HandleNativeButton(work, in, buttons[index], b.host.Snapshot())
				b.mirror(work, c, b.host.Snapshot())
			}()
			return true
		}
	}
	b.answer(ctx, c, q.ID, b.text("This request has changed or expired.", "请求已变化或过期。"))
	return true
}
