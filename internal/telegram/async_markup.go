package telegram

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

type asyncSendKey struct{}
type asyncSend struct {
	binding string
	buttons []string
}
type asyncEditKey struct{}
type asyncEdit struct {
	bridge    *Bridge
	pair, key string
	chat      int64
	message   int
	keyboard  string
	original  []textchannel.AsyncButtonQuestion
}

func (b *Bridge) sendAsyncQuestion(ctx context.Context, c client, key string, chat int64, questions []textchannel.AsyncButtonQuestion) bool {
	// A compacted field has no display text. Keep the confirmed body and
	// let syncAsyncQuestionMarkup retire only the closed buttons.
	if missingQuestionTitle(questions) {
		b.mu.Lock()
		sent := b.state.Messages[key].hasConfirmedMessage()
		b.mu.Unlock()
		return sent
	}
	text, keys, ok := asyncQuestionButtons(questions)
	if !ok {
		return false
	}
	if keys != nil {
		source := asyncSend{binding: questions[0].Fingerprint}
		for _, row := range keys.InlineKeyboard {
			for _, button := range row {
				source.buttons = append(source.buttons, button.CallbackData)
			}
		}
		ctx = context.WithValue(ctx, asyncSendKey{}, source)
	}
	b.sendText(ctx, c, key, chat, text, keys)
	return true
}

// Only confirmed original Telegram message IDs may be edited independently
// of the push destination. This path cannot create a message or dispatch an
// answer. A re-pair gets a fresh ledger and invalidates outstanding edits.
func (b *Bridge) syncAsyncQuestionMarkup(ctx context.Context, c client) {
	if b.host.TextControl == nil || b.backingOff() {
		return
	}
	b.mu.Lock()
	chat, pair := b.state.ChatID, b.endpointLocked().Binding
	var edits []asyncEdit
	for key, record := range b.state.Messages {
		if strings.HasPrefix(key, "item:") && record.Keyboard != "" && (record.AsyncPair == "" || record.AsyncPair == pair) && !record.AsyncEditRejected && !record.Skip && len(record.IDs) == 1 && record.IDs[0] > 0 {
			edits = append(edits, asyncEdit{bridge: b, pair: pair, key: key, chat: chat, message: record.IDs[0], keyboard: record.Keyboard})
		}
	}
	b.mu.Unlock()
	for _, edit := range edits {
		if ctx.Err() != nil || b.backingOff() {
			return
		}
		b.syncOriginalAsyncMarkup(ctx, c, edit)
	}
}

func (e asyncEdit) currentLocked() bool {
	b := e.bridge
	record := b.state.Messages[e.key]
	return b.state.Enabled && !b.closed && !b.updating && e.chat != 0 && b.state.ChatID == e.chat &&
		b.endpointLocked().Binding == e.pair && record.Keyboard == e.keyboard && (record.AsyncPair == "" || record.AsyncPair == e.pair) && !record.AsyncEditRejected && !record.Skip &&
		len(record.IDs) == 1 && record.IDs[0] == e.message
}

func missingQuestionTitle(questions []textchannel.AsyncButtonQuestion) bool {
	return slices.ContainsFunc(questions, func(q textchannel.AsyncButtonQuestion) bool { return q.Title == "" })
}

func (b *Bridge) syncOriginalAsyncMarkup(ctx context.Context, c client, edit asyncEdit) {
	questions := b.host.TextControl.ChannelQuestions(strings.TrimPrefix(edit.key, "item:"))
	// Terminal control records deliberately discard prose. Only borrow a
	// title from this callback's in-memory copy of the same delivered field.
	// Options and lifecycle always come from the current control record.
	for i, q := range questions {
		if q.Title == "" && i < len(edit.original) {
			old := edit.original[i]
			if q.Fingerprint == old.Fingerprint && q.ShortID == old.ShortID {
				questions[i].Title = old.Title
			}
		}
	}
	body, keys, rendered := asyncQuestionButtons(questions)
	if keys != nil && keyboardDigest(keys) == edit.keyboard {
		return
	}
	b.mu.Lock()
	record := b.state.Messages[edit.key]
	if !edit.currentLocked() || b.asyncEdits[edit.key] {
		b.mu.Unlock()
		return
	}
	if b.asyncEdits == nil {
		b.asyncEdits = make(map[string]bool)
	}
	b.asyncEdits[edit.key] = true
	b.mu.Unlock()

	// A changed catalog, or a pre-upgrade record with no saved catalog, can
	// only have its original buttons removed. Keep still-pending buttons
	// from the same catalog when their callback IDs were actually delivered.
	var retained []string
	markup := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{}}
	if keys != nil && len(questions) > 0 && record.AsyncBinding == questions[0].Fingerprint {
		for _, row := range keys.InlineKeyboard {
			var buttons []tg.InlineKeyboardButton
			for _, button := range row {
				if slices.Contains(record.AsyncButtons, button.CallbackData) {
					buttons = append(buttons, button)
					retained = append(retained, button.CallbackData)
				}
			}
			if len(buttons) > 0 {
				markup.InlineKeyboard = append(markup.InlineKeyboard, buttons)
			}
		}
	}
	editCtx := context.WithValue(ctx, asyncEditKey{}, edit)
	trace := withDeliveryTrace(editCtx, b.host.Diagnostics, edit.key, 0)
	var err error
	updateText := len(edit.original) > 0 && rendered && !missingQuestionTitle(questions) && record.AsyncBinding == questions[0].Fingerprint
	if updateText {
		err = c.Edit(trace, edit.chat, edit.message, plainText(body), markup)
	} else {
		err = c.EditMarkup(trace, edit.chat, edit.message, markup)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.asyncEdits, edit.key)
	if !edit.currentLocked() {
		return
	}
	if err != nil {
		var result *transportError
		if errors.Is(err, errDestinationChanged) || b.outputRateLimitedLocked(err) {
			return
		}
		if !updateText && errors.As(err, &result) && definiteBotRejection(result.code) {
			record.AsyncEditRejected = true
			b.state.Messages[edit.key] = record
			_ = b.saveLocked()
		} else {
			// An uncertain edit is safe to retry against this same message.
			b.retryUntil = time.Now().Add(2 * time.Second)
		}
		return
	}
	if updateText {
		record.Hashes = []string{outgoingDigest(plainText(body))}
	}
	record.Keyboard = ""
	if len(retained) > 0 {
		record.Keyboard = keyboardDigest(markup)
	}
	record.AsyncButtons = retained
	b.state.Messages[edit.key] = record
	_ = b.saveLocked()
}
