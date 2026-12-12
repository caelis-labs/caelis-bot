package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestTelegramModelEditsOnlyBoundMenuAndConfirmsOnce(t *testing.T) {
	ctx := t.Context()
	applied := 0
	r := textchannel.ResidentControls{
		Current: func(context.Context) (textchannel.ResidentSelection, error) {
			return textchannel.ResidentSelection{Runtime: "codex", Execution: api.WorkExecutionSettings{Model: "alpha", Effort: "low"}}, nil
		},
		Models: func(context.Context, string) ([]api.ModelOption, error) {
			return []api.ModelOption{{Model: "beta"}}, nil
		},
		Apply: func(_ context.Context, _ textchannel.ResidentSelection, v api.WorkExecutionSettings) error {
			applied++
			if v.Model != "beta" {
				t.Errorf("wrong model %v", v)
			}
			return nil
		},
		Running: func() int { return 3 },
	}
	b, c := testBridge(t, Host{Resident: r, Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready"} }})
	paired(b)
	b.input(ctx, c, message(3, 10, 20, "/model"))
	b.input(ctx, c, message(3, 10, 20, "/model"))
	if len(c.texts) != 1 || c.keyboards[0] == nil {
		t.Fatal(c.texts)
	}
	press := func(id string, msg int, data string) {
		t.Helper()
		b.callback(ctx, c, &tg.CallbackQuery{ID: id, From: tg.User{ID: 20}, Message: &tg.Message{MessageID: msg, Chat: tg.Chat{ID: 10}}, Data: data})
		b.recoveryWait.Wait()
	}
	pick := c.keyboards[0].InlineKeyboard[0][0].CallbackData
	press("foreign", 55, pick)
	press("choose", 1, pick)
	press("replay", 1, pick)
	if applied != 0 || c.edits != 1 || c.keyboards[1] == nil {
		t.Fatal(c.texts, applied)
	}
	confirm := c.keyboards[1].InlineKeyboard[0][0].CallbackData
	press("apply", 1, confirm)
	press("duplicate", 1, confirm)
	if applied != 1 || c.edits != 2 || c.keyboards[2] != nil || c.editIDs[0] != 1 || c.editIDs[1] != 1 {
		t.Fatal(applied, c.texts)
	}
	b.input(ctx, c, message(4, 10, 20, "/model"))
	press("old", 2, confirm)
	press("cancel", 2, c.keyboards[3].InlineKeyboard[1][0].CallbackData)
	if applied != 1 || !strings.Contains(c.texts[4], "取消") {
		t.Fatal(applied, c.texts)
	}
	b.input(ctx, c, message(5, 10, 20, "/status"))
	if !strings.Contains(c.texts[5], "alpha · low") || !strings.Contains(c.texts[5], "Worker · 3") {
		t.Fatal(c.texts)
	}
}
