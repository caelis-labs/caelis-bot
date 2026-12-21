package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func stripQuestionPrefix(label string) string {
	if !strings.HasPrefix(label, "[Q") {
		return label
	}
	number, rest, ok := strings.Cut(strings.TrimPrefix(label, "[Q"), "] ")
	if !ok || number == "" || rest == "" {
		return label
	}
	for _, r := range number {
		if r < '0' || r > '9' && (r < 'A' || r > 'Z') {
			return label
		}
	}
	return rest
}

func truncateUTF16(s string, maxUnits int) string {
	if utf16Length(s) <= maxUnits || maxUnits <= 1 {
		return s
	}
	units := 0
	for pos, r := range s {
		width := utf16.RuneLen(r)
		if units+width > maxUnits-1 {
			return strings.TrimSpace(s[:pos]) + "…"
		}
		units += width
	}
	return s
}

func truncateUTF16Middle(s string, maxUnits int) string {
	if utf16Length(s) <= maxUnits || maxUnits <= 3 {
		return truncateUTF16(s, maxUnits)
	}
	headBudget := (maxUnits - 1) / 2
	tailBudget := maxUnits - 1 - headBudget
	runes := []rune(s)
	headEnd, units := 0, 0
	for i, r := range runes {
		w := utf16.RuneLen(r)
		if units+w > headBudget {
			break
		}
		units += w
		headEnd = i + 1
	}
	tailStart, units := len(runes), 0
	for i := len(runes) - 1; i >= headEnd; i-- {
		w := utf16.RuneLen(runes[i])
		if units+w > tailBudget {
			break
		}
		units += w
		tailStart = i
	}
	return strings.TrimSpace(string(runes[:headEnd])) + "…" + strings.TrimSpace(string(runes[tailStart:]))
}

func cleanButtonLabels(raw []string) ([]string, []string) {
	labels := make([]string, len(raw))
	var overflow []string
	counts := make(map[string]int, len(raw))
	for i, text := range raw {
		if utf16Length(text) <= 64 {
			labels[i] = text
		} else {
			labels[i] = truncateUTF16(text, 64)
			overflow = append(overflow, text)
		}
		counts[labels[i]]++
	}
	for i, text := range raw {
		if utf16Length(text) > 64 && counts[labels[i]] > 1 {
			labels[i] = truncateUTF16Middle(text, 64)
		}
	}
	return labels, overflow
}

func nativeButtonCallbackData(fingerprint string, button textchannel.NativeButton) string {
	return "p:" + digest(fmt.Sprintf("%s/%d/%s", fingerprint, button.IssuedAt, button.Command))[:40]
}

// Use the same immutable options as numbered answers. The opaque payload
// includes the full review and reference generation, never provider text.
func nativeKeyboard(a api.Approval, buttons []textchannel.NativeButton) (*tg.InlineKeyboardMarkup, bool) {
	keys, _, compact := nativeKeyboardWithOverflow(a, buttons)
	return keys, compact
}

func nativeKeyboardWithOverflow(a api.Approval, buttons []textchannel.NativeButton) (*tg.InlineKeyboardMarkup, []string, bool) {
	if len(buttons) == 0 || len(buttons) > 90 {
		return nil, nil, false
	}
	raw := make([]string, len(buttons))
	seen := map[string]bool{}
	unique := true
	for i, button := range buttons {
		label := stripQuestionPrefix(button.Label)
		raw[i] = label
		if seen[label] {
			unique = false
		}
		seen[label] = true
	}
	labels, overflow := cleanButtonLabels(raw)
	fingerprint := approvalFingerprint(a)
	keys := &tg.InlineKeyboardMarkup{}
	for i, button := range buttons {
		keys.InlineKeyboard = append(keys.InlineKeyboard, []tg.InlineKeyboardButton{{Text: labels[i], CallbackData: nativeButtonCallbackData(fingerprint, button)}})
	}
	return keys, overflow, len(a.Questions) == 0 && len(overflow) == 0 && unique
}

func nativeQuestionKeyboard(a api.Approval, buttons []textchannel.NativeButton, questionID string) (*tg.InlineKeyboardMarkup, []string, bool) {
	var selected []textchannel.NativeButton
	for _, button := range buttons {
		if button.QuestionID == questionID {
			selected = append(selected, button)
		}
	}
	if len(selected) == 0 || len(selected) > 90 {
		return nil, nil, false
	}
	raw := make([]string, len(selected))
	for i, button := range selected {
		raw[i] = stripQuestionPrefix(button.Label)
	}
	labels, overflow := cleanButtonLabels(raw)
	fingerprint := approvalFingerprint(a)
	keys := &tg.InlineKeyboardMarkup{}
	for i, button := range selected {
		keys.InlineKeyboard = append(keys.InlineKeyboard, []tg.InlineKeyboardButton{{Text: labels[i], CallbackData: nativeButtonCallbackData(fingerprint, button)}})
	}
	return keys, overflow, true
}

// nativeKeyboardLegacy matches keyboards emitted before [Qxxx] prefixes and
// internal option numbers were hidden from Telegram buttons so already-sent
// cards remain clickable after upgrade.
func nativeKeyboardLegacy(a api.Approval, buttons []textchannel.NativeButton) *tg.InlineKeyboardMarkup {
	if len(buttons) == 0 || len(buttons) > 90 {
		return nil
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
				parts := strings.Fields(button.Command)
				if len(parts) != 3 {
					return nil
				}
				label = fmt.Sprintf("[%s] 选项 %s", parts[1], parts[2])
			} else {
				label = fmt.Sprintf("选项 %d", i+1)
			}
		}
		keys.InlineKeyboard = append(keys.InlineKeyboard, []tg.InlineKeyboardButton{{Text: label, CallbackData: nativeButtonCallbackData(fingerprint, button)}})
	}
	return keys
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

func (b *Bridge) findApprovalMessageRecordLocked(approvalID string, messageID int) (string, delivery, bool) {
	if messageID <= 0 {
		return "", delivery{}, false
	}
	mainKey := "approval:" + approvalID
	main := b.state.Messages[mainKey]
	if len(main.IDs) > 0 && main.IDs[len(main.IDs)-1] == messageID {
		return mainKey, main, true
	}
	prefix := "approval-q:" + approvalID + ":"
	for key, record := range b.state.Messages {
		if strings.HasPrefix(key, prefix) && len(record.IDs) > 0 && record.IDs[len(record.IDs)-1] == messageID {
			return key, record, true
		}
	}
	return "", delivery{}, false
}

func (b *Bridge) nativeCallback(ctx context.Context, c client, q *tg.CallbackQuery, m *tg.Message, s api.Snapshot) bool {
	control := b.host.TextControl
	for _, a := range s.Approvals {
		buttons := control.NativeButtons(a)
		if len(buttons) == 0 {
			continue
		}
		fingerprint := approvalFingerprint(a)
		for index, button := range buttons {
			if nativeButtonCallbackData(fingerprint, button) != q.Data {
				continue
			}
			qKeys, _, _ := nativeQuestionKeyboard(a, buttons, button.QuestionID)
			b.mu.Lock()
			recordKey, record, found := b.findApprovalMessageRecordLocked(a.ID, m.MessageID)
			pair := b.endpointLocked().Binding
			b.mu.Unlock()
			var legacyDigests []string
			if found && recordKey == "approval:"+a.ID {
				if aggKeys, _ := nativeKeyboard(a, buttons); aggKeys != nil {
					legacyDigests = append(legacyDigests, keyboardDigest(aggKeys))
				}
				if legacyKeys := nativeKeyboardLegacy(a, buttons); legacyKeys != nil {
					legacyDigests = append(legacyDigests, keyboardDigest(legacyKeys))
				}
			}
			matchesQuestion := qKeys != nil && record.Keyboard == keyboardDigest(qKeys)
			matchesLegacy := slices.Contains(legacyDigests, record.Keyboard)
			bound := found && !b.closed && !b.updating && !record.Skip && !record.Closed && record.ApprovalPair == pair && (matchesQuestion || matchesLegacy)
			if !bound {
				break
			}
			if matchesLegacy && recordKey == "approval:"+a.ID {
				if !control.ConfirmedCard("telegram", fmt.Sprint(m.Chat.ID), fmt.Sprint(m.MessageID), a) {
					break
				}
			} else if !control.ConfirmedCardQuestion("telegram", fmt.Sprint(m.Chat.ID), fmt.Sprint(m.MessageID), a, button.QuestionID) {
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
