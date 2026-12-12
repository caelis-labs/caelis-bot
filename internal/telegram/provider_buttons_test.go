package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestTelegramAsyncOptionsUseButtonsAndExactSharedAnswer(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "agent-item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "native-call", AsyncQuestions: []api.AsyncQuestion{{Title: "请选择", Options: []string{"甲", "乙", "丙"}}}}
	card, err := control.AsyncCard(item, "owner")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	var modelInput string
	calls := 0
	control.SetAsyncAnswerer(func(_ context.Context, _ textchannel.Inbound, input string) (api.Receipt, error) {
		calls++
		modelInput = input
		return api.Receipt{Outcome: "accepted"}, nil
	})
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	record := b.state.Messages[itemKey(card)]
	if client.sends != 1 || record.Keyboard == "" || len(record.IDs) != 1 || len(client.keyboards) != 1 || client.keyboards[0] == nil || len(client.keyboards[0].InlineKeyboard) != 3 {
		t.Fatalf("button card missing: %#v %#v", record, client.keyboards)
	}
	if client.texts[0] != "[Q1] 请选择" || strings.Contains(client.texts[0], "/answer") || strings.Contains(client.texts[0], "[1] 甲") {
		t.Fatalf("duplicated text choices: %q", client.texts[0])
	}
	button := client.keyboards[0].InlineKeyboard[1][0]
	if button.Text != "乙" {
		t.Fatal(button)
	}
	// The Runtime may compact this completed item from its current snapshot;
	// the confirmed Telegram message and shared question record still bind it.
	snapshot.Items = nil
	query := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: record.IDs[0], Chat: tg.Chat{ID: 10}}, Data: button.CallbackData}
	if !b.callback(t.Context(), client, query) {
		t.Fatal("callback not handled")
	}
	b.recoveryWait.Wait()
	if calls != 1 || !strings.Contains(modelInput, `"answer":"乙"`) || !strings.Contains(modelInput, `"questionItemId":"[\"request_user_input_async\",\"native-call\",0]"`) {
		t.Fatalf("wrong native question answer: calls=%d input=%q", calls, modelInput)
	}
	if got := b.state.Messages[itemKey(card)]; got.Keyboard != "" || client.edits != 1 || client.texts[len(client.texts)-1] != "[Q1] 请选择\n回答已提交。" || client.editIDs[0] != record.IDs[0] {
		t.Fatalf("question button remained active: %#v texts=%#v", got, client.texts)
	}
	query.ID = "stale"
	b.callback(t.Context(), client, query)
	if calls != 1 {
		t.Fatal("stale button replayed answer")
	}
}

func TestTelegramFreeAsyncQuestionKeepsCopyableText(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	item := api.Item{ID: "free-item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "请说明"}}}
	card, _ := control.AsyncCard(item, "owner")
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 1 || !strings.Contains(client.texts[0], "/answer Q1") || client.keyboards[0] != nil {
		t.Fatalf("free text fallback changed: %#v %#v", client.texts, client.keyboards)
	}
}

func TestTelegramMixedAsyncQuestionsKeepFreeCommandAndFixedButtons(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	item := api.Item{ID: "mixed", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "选择", Options: []string{"甲", "乙"}}, {Title: "说明"}}}
	card, _ := control.AsyncCard(item, "owner")
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 1 || client.keyboards[0] == nil || len(client.keyboards[0].InlineKeyboard) != 2 {
		t.Fatalf("fixed question lost buttons: %#v", client.keyboards)
	}
	if !strings.Contains(client.texts[0], "提示：发送 /answer Q2 + 完整回答") || strings.Contains(client.texts[0], "[1] 甲") || client.keyboards[0].InlineKeyboard[1][0].Text != "[Q1] 乙" {
		t.Fatalf("mixed questions duplicated fixed choices or lost free instruction: %q %#v", client.texts[0], client.keyboards[0])
	}
}

func TestTelegramApprovalButtonsOmitDuplicateChoiceList(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	a := api.Approval{ID: "native", Owner: "owner", Status: "pending", Title: "cua_repl", Target: "Obsidian", Description: "Allow Computer Use to use Obsidian?", Choices: []api.Choice{{ID: "once", Label: "允许这一次", Scope: "once"}, {ID: "deny", Label: "拒绝", Scope: "deny"}}}
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Approvals: []api.Approval{a}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 1 || client.keyboards[0] == nil || len(client.keyboards[0].InlineKeyboard) != 2 {
		t.Fatalf("approval buttons missing: %#v", client.keyboards)
	}
	if !strings.Contains(client.texts[0], "目标：Obsidian") || strings.Contains(client.texts[0], "[1]") || strings.Contains(client.texts[0], "/approve") {
		t.Fatalf("approval body duplicated choices or lost context: %q", client.texts[0])
	}
	if _, short, err := control.Card(a); err != nil || short != "A1" {
		t.Fatalf("shared command lost: %q %v", short, err)
	}
}

func TestTelegramAsyncRetiresOnlyAnsweredButtonsWithoutLosingSiblingTitles(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "two", Kind: "assistant", TurnKey: "turn", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{
		{Title: "选择颜色", Options: []string{"蓝色", "绿色"}}, {Title: "选择大小", Options: []string{"大", "小"}},
	}}
	card, err := control.AsyncCard(item, "owner")
	if err != nil {
		t.Fatal(err)
	}
	s := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	calls := 0
	control.SetAsyncAnswerer(func(context.Context, textchannel.Inbound, string) (api.Receipt, error) {
		calls++
		return api.Receipt{Outcome: "accepted"}, nil
	})
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	record := b.state.Messages[itemKey(card)]
	if len(record.IDs) != 1 || len(record.AsyncButtons) != 4 {
		t.Fatal("missing original keyboard")
	}
	press := func(id string, index int) {
		b.callback(t.Context(), c, &tg.CallbackQuery{ID: id, From: tg.User{ID: 20}, Message: &tg.Message{MessageID: record.IDs[0], Chat: tg.Chat{ID: 10}}, Data: record.AsyncButtons[index]})
		b.recoveryWait.Wait()
		b.mirror(t.Context(), c, s)
	}
	press("first", 1)
	press("duplicate", 0)
	if calls != 1 || len(b.state.Messages[itemKey(card)].AsyncButtons) != 2 {
		t.Fatal("sibling keyboard or claim changed", calls)
	}
	press("second", 3)
	if calls != 2 || b.state.Messages[itemKey(card)].Keyboard != "" || c.sends != 1 {
		t.Fatal("stale buttons or repeated answer", calls)
	}
	for _, body := range c.texts {
		if !strings.Contains(body, "[Q1] 选择颜色") || !strings.Contains(body, "[Q2] 选择大小") {
			t.Fatal("lost title", body)
		}
	}
}
