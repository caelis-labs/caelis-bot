package telegram

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

type modelMenu struct {
	mu                  sync.Mutex
	picker              textchannel.ModelPicker
	key, pair, keyboard string
	active              map[string]bool
}

func (b *Bridge) openModels(ctx context.Context, c client, chat int64, request, pair string) {
	menu := &b.menu
	menu.mu.Lock()
	defer menu.mu.Unlock()
	menu.key, menu.pair = "model:"+request, pair
	view := menu.picker.Open(ctx, b.host.Resident, pair)
	b.renderModels(ctx, c, chat, view)
}

func (b *Bridge) renderModels(ctx context.Context, c client, chat int64, view textchannel.ModelView) {
	menu := &b.menu
	menu.active = map[string]bool{}
	var keys *tg.InlineKeyboardMarkup
	if len(view.Buttons) != 0 {
		keys = &tg.InlineKeyboardMarkup{}
		for i, btn := range view.Buttons {
			menu.active["m:"+btn.Code] = true
			label := btn.Label
			if utf16Length(label) > 60 {
				label = fmt.Sprintf("选项 %d", i+1)
				view.Text += "\n" + label + " · " + btn.Label
			}
			keys.InlineKeyboard = append(keys.InlineKeyboard, []tg.InlineKeyboardButton{{Text: label, CallbackData: "m:" + btn.Code}})
		}
	}
	b.mu.Lock()
	current := menu.pair == b.endpointLocked().Binding && chat == b.state.ChatID && !b.closed && !b.updating
	b.mu.Unlock()
	if !current {
		return
	}
	menu.keyboard = keyboardDigest(keys)
	b.sendText(ctx, c, menu.key, chat, view.Text, keys)
}

func (b *Bridge) modelCallback(ctx context.Context, c client, q *tg.CallbackQuery, m *tg.Message) bool {
	menu := &b.menu
	if !menu.mu.TryLock() {
		b.answer(ctx, c, q.ID, "正在处理上一次选择。")
		return true
	}
	b.mu.Lock()
	record := b.state.Messages[menu.key]
	current := menu.active[q.Data] && !b.closed && !b.updating && !record.Skip && b.endpointLocked().Binding == menu.pair && len(record.IDs) == 1 && m.MessageID > 0 && record.IDs[0] == m.MessageID && record.Keyboard != "" && record.Keyboard == menu.keyboard
	b.mu.Unlock()
	if !current {
		menu.mu.Unlock()
		b.answer(ctx, c, q.ID, textchannel.StaleModel)
		return true
	}
	b.answer(ctx, c, q.ID, "已收到。")
	// Model saves can wait on the native adapter. Keep the callback
	// lane available for approvals and questions while a save is in flight.
	b.recoveryWait.Add(1)
	go func() {
		defer b.recoveryWait.Done()
		defer menu.mu.Unlock()
		view := menu.picker.Choose(ctx, b.host.Resident, menu.pair, strings.TrimPrefix(q.Data, "m:"))
		b.renderModels(ctx, c, m.Chat.ID, view)
	}()
	return true
}
