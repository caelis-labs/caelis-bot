package telegram

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

type asyncSendKey struct{}
type asyncSend struct {
	binding string
	field   string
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

func asyncQuestionKey(itemKey string, index int) string {
	return fmt.Sprintf("%s:q:%d", itemKey, index)
}

func (b *Bridge) parseAsyncRecordKey(key string) (itemID string, qIndex int, perQuestion bool) {
	rest := strings.TrimPrefix(key, "item:")
	if b.host.TextControl != nil && len(b.host.TextControl.ChannelQuestions(rest)) > 0 {
		return rest, -1, false
	}
	if idx := strings.LastIndex(rest, ":q:"); idx > 0 {
		if n, err := strconv.Atoi(rest[idx+3:]); err == nil && n >= 0 {
			return rest[:idx], n, true
		}
	}
	return rest, -1, false
}

func asyncButtonCallbacks(keys *tg.InlineKeyboardMarkup) []string {
	if keys == nil {
		return nil
	}
	var out []string
	for _, row := range keys.InlineKeyboard {
		for _, button := range row {
			out = append(out, button.CallbackData)
		}
	}
	return out
}

func legacyCoversAsyncQuestion(legacy delivery, q textchannel.AsyncButtonQuestion, all []textchannel.AsyncButtonQuestion) bool {
	if !legacy.hasConfirmedMessage() {
		return false
	}
	if legacy.AsyncField != "" {
		return legacy.AsyncField == q.ShortID
	}
	if len(legacy.Hashes) == 1 && legacy.Hashes[0] != "" {
		if body, _, ok := asyncQuestionCardMessage(q); ok && legacy.Hashes[0] == outgoingDigest(plainText(body)) {
			return true
		}
		if aggBody, _, ok := asyncQuestionButtons(all); ok && legacy.Hashes[0] == outgoingDigest(plainText(aggBody)) {
			return true
		}
		if legacyBody, _, ok := asyncQuestionButtonsLegacy(all); ok && legacy.Hashes[0] == outgoingDigest(plainText(legacyBody)) {
			return true
		}
	}
	if legacy.AsyncBinding != q.Fingerprint {
		return false
	}
	for i := range q.Options {
		if slices.Contains(legacy.AsyncButtons, asyncQuestionCallbackID(q, i)) {
			return true
		}
	}
	if legacy.Keyboard != "" {
		if _, aggKeys, ok := asyncQuestionButtons(all); ok && aggKeys != nil && legacy.Keyboard == keyboardDigest(aggKeys) {
			return true
		}
		if _, legacyKeys, ok := asyncQuestionButtonsLegacy(all); ok && legacyKeys != nil && legacy.Keyboard == keyboardDigest(legacyKeys) {
			return true
		}
		if _, qKeys, ok := asyncQuestionCardMessage(q); ok && qKeys != nil && legacy.Keyboard == keyboardDigest(qKeys) {
			return true
		}
	}
	matched := 0
	for _, sibling := range all {
		for i := range sibling.Options {
			if slices.Contains(legacy.AsyncButtons, asyncQuestionCallbackID(sibling, i)) {
				matched++
				break
			}
		}
	}
	return matched > 1
}

func legacySingleTarget(record delivery, questions []textchannel.AsyncButtonQuestion) (textchannel.AsyncButtonQuestion, bool) {
	if len(questions) == 1 {
		return questions[0], true
	}
	if record.AsyncField != "" {
		for _, q := range questions {
			if q.ShortID == record.AsyncField {
				return q, true
			}
		}
	}
	if _, aggKeys, ok := asyncQuestionButtonsLegacy(questions); ok && aggKeys != nil && record.Keyboard == keyboardDigest(aggKeys) {
		return textchannel.AsyncButtonQuestion{}, false
	}
	if aggBody, _, ok := asyncQuestionButtons(questions); ok && len(record.Hashes) == 1 && record.Hashes[0] == outgoingDigest(plainText(aggBody)) {
		return textchannel.AsyncButtonQuestion{}, false
	}
	if legacyBody, _, ok := asyncQuestionButtonsLegacy(questions); ok && len(record.Hashes) == 1 && record.Hashes[0] == outgoingDigest(plainText(legacyBody)) {
		return textchannel.AsyncButtonQuestion{}, false
	}
	if len(record.Hashes) == 1 && record.Hashes[0] != "" {
		for _, q := range questions {
			if body, qKeys, ok := asyncQuestionCardMessage(q); ok && qKeys != nil && record.Keyboard == keyboardDigest(qKeys) && record.Hashes[0] == outgoingDigest(plainText(body)) {
				return q, true
			}
		}
	}
	return textchannel.AsyncButtonQuestion{}, false
}

func asyncFieldMatchesTargets(record delivery, targets []textchannel.AsyncButtonQuestion) bool {
	return record.AsyncField == "" || len(targets) == 1 && record.AsyncField == targets[0].ShortID
}

func (b *Bridge) sendAsyncQuestion(ctx context.Context, c client, key string, chat int64, questions []textchannel.AsyncButtonQuestion) bool {
	if len(questions) == 0 {
		return false
	}
	if len(questions) == 1 && !questions[0].WorkerSource {
		q := questions[0]
		// A compacted field has no display text. Keep the confirmed body and
		// let syncAsyncQuestionMarkup retire only the closed buttons.
		if q.Title == "" {
			b.mu.Lock()
			sent := b.state.Messages[key].hasConfirmedMessage()
			b.mu.Unlock()
			return sent
		}
		text, keys, ok := asyncQuestionCardMessage(q)
		if !ok {
			return false
		}
		if keys != nil {
			source := asyncSend{binding: q.Fingerprint, field: q.ShortID, buttons: asyncButtonCallbacks(keys)}
			ctx = context.WithValue(ctx, asyncSendKey{}, source)
		}
		b.sendText(ctx, c, key, chat, text, keys)
		return true
	}
	// Worker questions always use stable per-field keys so incrementally
	// presented siblings never collide on the singleton item key. Already
	// delivered pre-upgrade singleton/legacy messages are preserved per field.
	b.mu.Lock()
	legacy := b.state.Messages[key]
	b.mu.Unlock()
	sentAny := false
	for _, q := range questions {
		qKey := asyncQuestionKey(key, q.Index)
		b.mu.Lock()
		fieldConfirmed := b.state.Messages[qKey].hasConfirmedMessage()
		b.mu.Unlock()
		if fieldConfirmed || legacyCoversAsyncQuestion(legacy, q, questions) {
			sentAny = true
			continue
		}
		if q.Title == "" {
			continue
		}
		text, keys, ok := asyncQuestionCardMessage(q)
		if !ok {
			continue
		}
		qCtx := ctx
		if keys != nil {
			source := asyncSend{binding: q.Fingerprint, field: q.ShortID, buttons: asyncButtonCallbacks(keys)}
			qCtx = context.WithValue(ctx, asyncSendKey{}, source)
		}
		b.sendText(qCtx, c, qKey, chat, text, keys)
		sentAny = true
		b.mu.Lock()
		confirmed := b.state.Messages[qKey].hasConfirmedMessage()
		b.mu.Unlock()
		if b.backingOff() || !confirmed {
			break
		}
	}
	return sentAny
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
	itemID, qIndex, perQuestion := b.parseAsyncRecordKey(edit.key)
	questions := b.host.TextControl.ChannelQuestions(itemID)
	// Terminal control records deliberately discard prose. Only borrow a
	// title from this callback's in-memory copy of the same delivered field.
	// Options and lifecycle always come from the current control record.
	for i, q := range questions {
		if q.Title == "" {
			for _, old := range edit.original {
				if q.Fingerprint == old.Fingerprint && q.ShortID == old.ShortID && old.Title != "" {
					questions[i].Title = old.Title
					break
				}
			}
		}
	}
	var body string
	var keys, legacyKeys *tg.InlineKeyboardMarkup
	var rendered bool
	var targetQuestions []textchannel.AsyncButtonQuestion
	if perQuestion {
		for _, q := range questions {
			if q.Index == qIndex {
				targetQuestions = []textchannel.AsyncButtonQuestion{q}
				body, keys, rendered = asyncQuestionCardMessage(q)
				break
			}
		}
	} else {
		b.mu.Lock()
		record := b.state.Messages[edit.key]
		b.mu.Unlock()
		if single, ok := legacySingleTarget(record, questions); ok {
			targetQuestions = []textchannel.AsyncButtonQuestion{single}
			body, keys, rendered = asyncQuestionCardMessage(single)
		} else {
			targetQuestions = questions
			body, keys, rendered = asyncQuestionButtons(questions)
			_, legacyKeys, _ = asyncQuestionButtonsLegacy(questions)
		}
	}
	if keys != nil && (keyboardDigest(keys) == edit.keyboard || (legacyKeys != nil && keyboardDigest(legacyKeys) == edit.keyboard)) {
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
	if keys != nil && len(targetQuestions) > 0 && record.AsyncBinding == targetQuestions[0].Fingerprint && asyncFieldMatchesTargets(record, targetQuestions) {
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
	updateText := len(edit.original) > 0 && rendered && len(targetQuestions) > 0 && !missingQuestionTitle(targetQuestions) && record.AsyncBinding == targetQuestions[0].Fingerprint && asyncFieldMatchesTargets(record, targetQuestions)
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
