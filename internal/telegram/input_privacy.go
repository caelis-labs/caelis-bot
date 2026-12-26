package telegram

import (
	"context"
	"fmt"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

// SecretPrompts normally stores a single short ID. This marker cannot be an
// ID (it contains whitespace), and never grants authority to submit an answer.
const rejectedPrivateInput = "rejected private input"

func controlInput(m *tg.Message) textchannel.Inbound {
	in := textchannel.Inbound{Channel: "telegram", Conversation: fmt.Sprint(m.Chat.ID), Text: m.Text}
	if old := m.ReplyToMessage; old != nil {
		in.Reference = &textchannel.Reference{Conversation: in.Conversation, MessageID: fmt.Sprint(old.MessageID)}
	}
	return in
}

// Inspect the full source and the excerpt independently. Telegram may send
// only the value in Quote.Text, omitting the command which made it private.
func (b *Bridge) privateQuoteLocked(m *tg.Message) bool {
	control := b.host.TextControl
	if old := m.ReplyToMessage; old != nil {
		if b.state.SecretMessages[old.MessageID] || control != nil && (control.IsSecretCommand(old.Text) || control.IsSecretCommand(old.Caption)) {
			return true
		}
	}
	return m.Quote != nil && control != nil && control.IsSecretCommand(m.Quote.Text)
}

func (b *Bridge) privatePromptLocked(m *tg.Message, saved string) string {
	control := b.host.TextControl
	if b.privateQuoteLocked(m) || control != nil && control.IsSecretCommand(m.Caption) {
		return rejectedPrivateInput
	}
	prompt := saved
	if prompt == "" && control != nil {
		prompt = control.SecretPrompt(controlInput(m))
	}
	if prompt == "" {
		return ""
	}
	// A caption is never a command. A secret card reference can also make
	// an attachment private even when there is no /answer in its caption.
	// An existing prompt with empty text is an answer lost on restart.
	if m.Text == "" && saved == "" || m.Caption != "" || m.ForwardOrigin != nil || m.IsAutomaticForward ||
		len(m.Photo) != 0 || m.Document != nil || m.Audio != nil || m.Voice != nil || m.Video != nil || m.Sticker != nil || m.Animation != nil {
		return rejectedPrivateInput
	}
	return prompt
}

// Keep only what is needed to authenticate the input after restart. Telegram
// repeats message content in entities, previews, forwarded and quoted data.
func messageIdentity(m *tg.Message) *tg.Message {
	id := &tg.Message{MessageID: m.MessageID, Date: m.Date, Chat: tg.Chat{ID: m.Chat.ID, Type: m.Chat.Type}}
	if m.From != nil {
		id.From = &tg.User{ID: m.From.ID, IsBot: m.From.IsBot}
	}
	return id
}

func (b *Bridge) queuedUpdateLocked(u tg.Update) tg.Update {
	clean := b.redactUpdateLocked(u)
	prompt := b.state.SecretPrompts[u.UpdateID]
	if clean.Message != nil && prompt != "" && prompt != rejectedPrivateInput {
		b.secretIngress[u.UpdateID] = u.Message.Text
	}
	return clean
}

func (b *Bridge) redactUpdateLocked(u tg.Update) tg.Update {
	if callback := u.CallbackQuery; callback != nil {
		if m, ok := callback.Message.(*tg.Message); ok && (m.Text != "" || m.Caption != "" || m.ReplyToMessage != nil || m.Quote != nil) {
			copyCallback := *callback
			copyCallback.Message = messageIdentity(m)
			u.CallbackQuery = &copyCallback
		}
		return u
	}
	m := u.Message
	if m == nil {
		return u
	}
	prompt := b.privatePromptLocked(m, b.state.SecretPrompts[u.UpdateID])
	if prompt == "" {
		return u
	}
	if m.From == nil || m.From.ID != b.state.UserID || m.Chat.ID != b.state.ChatID || m.From.IsBot || m.Chat.Type != "private" {
		return tg.Update{UpdateID: u.UpdateID}
	}
	if b.state.SecretPrompts == nil {
		b.state.SecretPrompts = map[int]string{}
	}
	if b.state.SecretMessages == nil {
		b.state.SecretMessages = map[int]bool{}
	}
	b.state.SecretPrompts[u.UpdateID] = prompt
	b.state.SecretMessages[m.MessageID] = true
	u.Message = messageIdentity(m)
	if old := m.ReplyToMessage; old != nil && prompt != rejectedPrivateInput {
		u.Message.ReplyToMessage = &tg.Message{MessageID: old.MessageID}
	}
	return u
}

// Earlier versions persisted captions and quote excerpts verbatim. Scrub
// pending inputs before any worker or update checkpoint can consume them.
// Never reconstruct a live answer from disk.
func (b *Bridge) restoreIngressPrivacy() {
	changed := false
	for i, u := range b.state.Ingress {
		clean := b.redactUpdateLocked(u)
		if clean.Message != u.Message || clean.CallbackQuery != u.CallbackQuery {
			b.state.Ingress[i] = clean
			changed = true
		}
	}
	if changed {
		_ = b.saveLocked()
	}
}

func (b *Bridge) rejectPrivateInput(ctx context.Context, c client, chat int64, request string) bool {
	b.mu.Lock()
	previous, had := b.state.Inputs[request]
	b.state.Inputs[request] = "rejected"
	if err := b.saveLocked(); err != nil {
		if had {
			b.state.Inputs[request] = previous
		} else {
			delete(b.state.Inputs, request)
		}
		b.mu.Unlock()
		return false
	}
	b.mu.Unlock()
	b.sendInputFeedback(ctx, c, chat, request, b.text(
		"Send your answer as a separate text message without forwarding, quoting or attaching files. This message was not submitted.",
		"请将回答作为独立文字消息发送，不要转发、引用或添加附件。本次消息未提交。"))
	return true
}
