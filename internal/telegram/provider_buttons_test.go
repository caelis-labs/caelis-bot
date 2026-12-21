package telegram

import (
	"context"
	"fmt"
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
	if client.texts[0] != "请选择" || strings.Contains(client.texts[0], "[Q1]") || strings.Contains(client.texts[0], "/answer") || strings.Contains(client.texts[0], "[1] 甲") {
		t.Fatalf("duplicated text choices or internal prefix: %q", client.texts[0])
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
	if got := b.state.Messages[itemKey(card)]; got.Keyboard != "" || client.edits != 1 || client.texts[len(client.texts)-1] != "请选择\n回答已提交。" || client.editIDs[0] != record.IDs[0] {
		t.Fatalf("question button remained active: %#v texts=%#v", got, client.texts)
	}
	query.ID = "stale"
	b.callback(t.Context(), client, query)
	if calls != 1 {
		t.Fatal("stale button replayed answer")
	}
}

func TestTelegramFreeAsyncQuestionUsesNaturalReplyHint(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	item := api.Item{ID: "free-item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "请说明"}}}
	card, _ := control.AsyncCard(item, "owner")
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 1 || !strings.Contains(client.texts[0], "请说明") || !strings.Contains(client.texts[0], "回复") || strings.Contains(client.texts[0], "/answer") || strings.Contains(client.texts[0], "[Q1]") || client.keyboards[0] != nil {
		t.Fatalf("free text prompt exposed internal format: %#v %#v", client.texts, client.keyboards)
	}
}

func TestTelegramMixedAsyncQuestionsSendCleanOrderedMessages(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	item := api.Item{ID: "mixed", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "选择", Options: []string{"甲", "乙"}}, {Title: "说明"}}}
	card, _ := control.AsyncCard(item, "owner")
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 2 || client.keyboards[0] == nil || len(client.keyboards[0].InlineKeyboard) != 2 || client.keyboards[1] != nil {
		t.Fatalf("mixed questions did not split cleanly: sends=%d texts=%#v keyboards=%#v", client.sends, client.texts, client.keyboards)
	}
	if client.texts[0] != "选择" || client.keyboards[0].InlineKeyboard[0][0].Text != "甲" || client.keyboards[0].InlineKeyboard[1][0].Text != "乙" {
		t.Fatalf("first question formatting wrong: %q %#v", client.texts[0], client.keyboards[0])
	}
	if !strings.Contains(client.texts[1], "说明") || !strings.Contains(client.texts[1], "回复") || strings.Contains(client.texts[1], "/answer") || strings.Contains(client.texts[1], "[Q") {
		t.Fatalf("second question exposed internal format: %q", client.texts[1])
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
	if !strings.Contains(client.texts[0], "目标：Obsidian") || strings.Contains(client.texts[0], "[A1]") || strings.Contains(client.texts[0], "[1]") || strings.Contains(client.texts[0], "/approve") {
		t.Fatalf("approval body duplicated choices or exposed internal IDs: %q", client.texts[0])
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
	first := b.state.Messages[asyncQuestionKey(itemKey(card), 0)]
	second := b.state.Messages[asyncQuestionKey(itemKey(card), 1)]
	if c.sends != 2 || len(first.IDs) != 1 || len(first.AsyncButtons) != 2 || len(second.IDs) != 1 || len(second.AsyncButtons) != 2 {
		t.Fatalf("expected two ordered question cards: sends=%d first=%#v second=%#v", c.sends, first, second)
	}
	if c.texts[0] != "选择颜色" || c.texts[1] != "选择大小" {
		t.Fatalf("unexpected question text: %#v", c.texts)
	}
	if c.keyboards[0].InlineKeyboard[0][0].Text != "蓝色" || c.keyboards[1].InlineKeyboard[1][0].Text != "小" {
		t.Fatalf("unexpected button labels: %#v %#v", c.keyboards[0], c.keyboards[1])
	}
	press := func(id string, messageID int, data string) {
		b.callback(t.Context(), c, &tg.CallbackQuery{ID: id, From: tg.User{ID: 20}, Message: &tg.Message{MessageID: messageID, Chat: tg.Chat{ID: 10}}, Data: data})
		b.recoveryWait.Wait()
		b.mirror(t.Context(), c, s)
	}
	press("first", first.IDs[0], first.AsyncButtons[1])
	press("duplicate", first.IDs[0], first.AsyncButtons[0])
	if calls != 1 || b.state.Messages[asyncQuestionKey(itemKey(card), 0)].Keyboard != "" || len(b.state.Messages[asyncQuestionKey(itemKey(card), 1)].AsyncButtons) != 2 {
		t.Fatalf("sibling keyboard or claim changed: calls=%d", calls)
	}
	press("second", second.IDs[0], second.AsyncButtons[1])
	if calls != 2 || b.state.Messages[asyncQuestionKey(itemKey(card), 1)].Keyboard != "" || c.sends != 2 {
		t.Fatalf("stale buttons or repeated answer: calls=%d sends=%d", calls, c.sends)
	}
	for _, body := range c.texts {
		if strings.Contains(body, "[Q1]") || strings.Contains(body, "[Q2]") || strings.Contains(body, "/answer") {
			t.Fatalf("internal marker leaked: %q", body)
		}
	}
	if c.texts[len(c.texts)-1] != "选择大小\n回答已提交。" {
		t.Fatalf("missing settled status: %#v", c.texts)
	}
}

func TestTelegramLegacySingleMessageMultiQuestionCallbackCompatibility(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "legacy-multi", Kind: "assistant", TurnKey: "turn", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{
		{Title: "选择颜色", Options: []string{"蓝色", "绿色"}}, {Title: "选择大小", Options: []string{"大", "小"}},
	}}
	card, err := control.AsyncCard(item, "owner")
	if err != nil {
		t.Fatal(err)
	}
	s := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	var answers []string
	control.SetAsyncAnswerer(func(_ context.Context, _ textchannel.Inbound, input string) (api.Receipt, error) {
		answers = append(answers, input)
		return api.Receipt{Outcome: "accepted"}, nil
	})
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	questions := control.ChannelQuestions(item.ID)
	legacyBody, legacyKeys, ok := asyncQuestionButtonsLegacy(questions)
	if !ok || legacyKeys == nil {
		t.Fatal("legacy keyboard missing")
	}
	b.state.Messages[itemKey(card)] = delivery{
		IDs:          []int{77},
		Hashes:       []string{outgoingDigest(plainText(legacyBody))},
		Keyboard:     keyboardDigest(legacyKeys),
		AsyncPair:    b.endpointLocked().Binding,
		AsyncBinding: questions[0].Fingerprint,
		AsyncButtons: asyncButtonCallbacks(legacyKeys),
	}
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	b.mirror(t.Context(), c, s)
	if c.sends != 0 {
		t.Fatalf("upgrade duplicated legacy card: sends=%d", c.sends)
	}
	record := b.state.Messages[itemKey(card)]
	press := func(id string, data string) {
		b.callback(t.Context(), c, &tg.CallbackQuery{ID: id, From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: 10}}, Data: data})
		b.recoveryWait.Wait()
	}
	press("old-q1", record.AsyncButtons[1])
	press("old-q1-dup", record.AsyncButtons[0])
	if len(answers) != 1 || !strings.Contains(answers[0], `"answer":"绿色"`) {
		t.Fatalf("legacy callback failed or duplicated: %#v", answers)
	}
	if got := b.state.Messages[itemKey(card)]; len(got.AsyncButtons) != 2 || got.Keyboard == "" {
		t.Fatalf("remaining legacy sibling buttons lost: %#v", got)
	}
	if last := c.texts[len(c.texts)-1]; strings.Contains(last, "[Q") || strings.Contains(last, "/answer") || !strings.Contains(last, "回答已提交。") {
		t.Fatalf("updated legacy card leaked internal format: %q", last)
	}
	press("old-q2", record.AsyncButtons[3])
	if len(answers) != 2 || !strings.Contains(answers[1], `"answer":"小"`) || b.state.Messages[itemKey(card)].Keyboard != "" || c.sends != 0 {
		t.Fatalf("second legacy callback failed: answers=%#v sends=%d", answers, c.sends)
	}
}

func TestTelegramMultiQuestionNativeFormCleanOrderedAndButtons(t *testing.T) {
	var decisions []api.Decision
	control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
		decisions = append(decisions, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{
		ID:      "multi-form",
		Status:  "pending",
		Owner:   "task",
		Title:   "Helium 需要你的确认",
		Action:  "question",
		Choices: []api.Choice{{ID: "answer", Label: "提交"}},
		Questions: []api.Question{
			{ID: "color", Title: "选择颜色", Required: true, Type: "select", Options: []api.Choice{{ID: "red", Label: "Red"}, {ID: "Other", Label: "Other"}}},
			{ID: "size", Title: "选择尺寸", Required: true, Type: "select", Options: []api.Choice{{ID: "small", Label: "Small"}, {ID: "large", Label: "Large"}}},
		},
	}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	if c.sends != 2 {
		t.Fatalf("expected two ordered question messages: sends=%d texts=%#v", c.sends, c.texts)
	}
	for _, body := range c.texts {
		for _, forbidden := range []string{"[Q", "[A", "[1]", "[2]", "/answer", "/approve", "提示：", "状态：", "必填", "如需填写可选字段", "question"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("forbidden marker %q in Telegram card: %q", forbidden, body)
			}
		}
	}
	if !strings.Contains(c.texts[0], "Helium 需要你的确认") || !strings.Contains(c.texts[0], "选择颜色") || c.texts[1] != "选择尺寸" {
		t.Fatalf("unexpected question ordering or title: %#v", c.texts)
	}
	if c.keyboards[0].InlineKeyboard[0][0].Text != "Red" || c.keyboards[0].InlineKeyboard[1][0].Text != "Other" {
		t.Fatalf("first question buttons leaked prefix: %#v", c.keyboards[0])
	}
	if c.keyboards[1].InlineKeyboard[0][0].Text != "Small" || c.keyboards[1].InlineKeyboard[1][0].Text != "Large" {
		t.Fatalf("second question buttons leaked prefix: %#v", c.keyboards[1])
	}
	if !strings.HasPrefix(c.keyboards[0].InlineKeyboard[1][0].CallbackData, "p:") {
		t.Fatalf("callback_data lost p: prefix: %#v", c.keyboards[0])
	}
	firstRecord := b.state.Messages[approvalQuestionKey(a.ID, 0)]
	secondRecord := b.state.Messages["approval:"+a.ID]
	click := func(id string, msg int, data string) {
		b.callback(t.Context(), c, &tg.CallbackQuery{ID: id, From: tg.User{ID: 20}, Message: &tg.Message{MessageID: msg, Chat: tg.Chat{ID: 10}}, Data: data})
		b.recoveryWait.Wait()
	}
	click("pick-other", firstRecord.IDs[0], c.keyboards[0].InlineKeyboard[1][0].CallbackData)
	click("pick-other-dup", firstRecord.IDs[0], c.keyboards[0].InlineKeyboard[0][0].CallbackData)
	if len(decisions) != 0 {
		t.Fatalf("partial form submitted early: %#v", decisions)
	}
	if got := b.state.Messages[approvalQuestionKey(a.ID, 0)]; got.Keyboard != "" {
		t.Fatalf("answered question kept live keyboard: %#v", got)
	}
	if !strings.Contains(c.texts[len(c.texts)-1], "已回答。") {
		t.Fatalf("answered question missing settled state: %#v", c.texts)
	}
	click("pick-large", secondRecord.IDs[0], c.keyboards[1].InlineKeyboard[1][0].CallbackData)
	if len(decisions) != 1 || decisions[0].ID != a.ID || decisions[0].Choice != "answer" || decisions[0].Answers["color"][0] != "Other" || decisions[0].Answers["size"][0] != "large" {
		t.Fatalf("completed multi-question form sent wrong decision: %#v", decisions)
	}
	if b.state.Messages["approval:"+a.ID].Keyboard != "" || b.state.Messages[approvalQuestionKey(a.ID, 0)].Keyboard != "" {
		t.Fatal("settled multi-question form retained live buttons")
	}
}

func TestTelegramMultiQuestionNativeFormDirectReplyAndLegacyCallback(t *testing.T) {
	var decisions []api.Decision
	control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
		decisions = append(decisions, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{
		ID:      "form-text",
		Status:  "pending",
		Owner:   "task",
		Title:   "补充信息",
		Action:  "question",
		Choices: []api.Choice{{ID: "answer", Label: "提交"}},
		Questions: []api.Question{
			{ID: "note", Title: "说明原因", Required: true, Type: "text"},
			{ID: "token", Title: "访问口令", Required: true, Type: "text", Secret: true},
		},
	}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	if c.sends != 2 || c.keyboards[0] != nil || c.keyboards[1] != nil {
		t.Fatalf("expected two free-text question messages: sends=%d texts=%#v", c.sends, c.texts)
	}
	for _, body := range c.texts {
		if strings.Contains(body, "/answer") || strings.Contains(body, "/approve") || strings.Contains(body, "[Q") || !strings.Contains(body, "回复") {
			t.Fatalf("free-text question exposed internal command or lost reply hint: %q", body)
		}
	}
	noteMsgID := b.state.Messages[approvalQuestionKey(a.ID, 0)].IDs[0]
	tokenMsgID := b.state.Messages["approval:"+a.ID].IDs[0]
	noteReply := message(1, 10, 20, "需要核对日志")
	noteReply.Message.ReplyToMessage = &tg.Message{MessageID: noteMsgID, Chat: tg.Chat{ID: 10, Type: "private"}}
	b.input(t.Context(), c, noteReply)
	tokenReply := message(2, 10, 20, "SENTINEL_SECRET")
	tokenReply.Message.ReplyToMessage = &tg.Message{MessageID: tokenMsgID, Chat: tg.Chat{ID: 10, Type: "private"}}
	b.input(t.Context(), c, tokenReply)
	if len(decisions) != 1 || decisions[0].Answers["note"][0] != "需要核对日志" || decisions[0].Answers["token"][0] != "SENTINEL_SECRET" {
		t.Fatalf("direct replies did not route to exact question fields: %#v", decisions)
	}
	if strings.Contains(strings.Join(c.texts, "\n"), "SENTINEL_SECRET") {
		t.Fatal("secret answer leaked into Telegram output")
	}

	// Legacy pre-upgrade single-message multi-question native form remains clickable.
	legacy := api.Approval{
		ID:      "legacy-form",
		Status:  "pending",
		Owner:   "task",
		Choices: []api.Choice{{ID: "answer", Label: "Submit"}},
		Questions: []api.Question{
			{ID: "first", Title: "First", Required: true, Type: "select", Options: []api.Choice{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Other"}}},
			{ID: "second", Title: "Second", Required: true, Type: "select", Options: []api.Choice{{ID: "c", Label: "Gamma"}}},
		},
	}
	legacyText, _, err := control.Card(legacy)
	if err != nil {
		t.Fatal(err)
	}
	legacyButtons := control.NativeButtons(legacy)
	legacyKeys := nativeKeyboardLegacy(legacy, legacyButtons)
	if legacyKeys == nil {
		t.Fatal("legacy native keyboard missing")
	}
	s.Approvals = append(s.Approvals, legacy)
	b.state.Messages["approval:"+legacy.ID] = delivery{
		IDs:          []int{91},
		Hashes:       []string{outgoingDigest(plainText(legacyText))},
		Keyboard:     keyboardDigest(legacyKeys),
		ApprovalPair: b.endpointLocked().Binding,
		ApprovalBody: approvalBodyParts(legacyText),
	}
	if err := control.BindCard("telegram", "10", "91", legacy); err != nil {
		t.Fatal(err)
	}
	beforeSends := c.sends
	b.mirror(t.Context(), c, s)
	if c.sends != beforeSends {
		t.Fatalf("legacy native form duplicated on mirror: before=%d after=%d", beforeSends, c.sends)
	}
	b.callback(t.Context(), c, &tg.CallbackQuery{ID: "legacy-1", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 91, Chat: tg.Chat{ID: 10}}, Data: legacyKeys.InlineKeyboard[1][0].CallbackData})
	b.recoveryWait.Wait()
	b.callback(t.Context(), c, &tg.CallbackQuery{ID: "legacy-2", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 91, Chat: tg.Chat{ID: 10}}, Data: legacyKeys.InlineKeyboard[2][0].CallbackData})
	b.recoveryWait.Wait()
	if len(decisions) != 2 || decisions[1].ID != legacy.ID || decisions[1].Answers["first"][0] != "b" || decisions[1].Answers["second"][0] != "c" {
		t.Fatalf("legacy native form callbacks failed: %#v", decisions)
	}
}

func TestTelegramLongOptionTruncatesWithoutInternalNumber(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	longA := strings.Repeat("长选项内容", 20) + "末尾甲"
	longB := strings.Repeat("长选项内容", 20) + "末尾乙"
	item := api.Item{ID: "long-opt", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "选一项", Options: []string{longA, longB}}}}
	card, err := control.AsyncCard(item, "owner")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, client := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), client, snapshot)
	if client.sends != 1 || client.keyboards[0] == nil || len(client.keyboards[0].InlineKeyboard) != 2 {
		t.Fatalf("long option card missing: %#v %#v", client.texts, client.keyboards)
	}
	if !strings.Contains(client.texts[0], longA) || !strings.Contains(client.texts[0], longB) {
		t.Fatalf("full option text omitted from body: %q", client.texts[0])
	}
	for _, row := range client.keyboards[0].InlineKeyboard {
		label := row[0].Text
		if utf16Length(label) > 64 || strings.Contains(label, "[Q") || strings.Contains(label, "选项 ") {
			t.Fatalf("invalid truncated button label: %q", label)
		}
	}
	if client.keyboards[0].InlineKeyboard[0][0].Text == client.keyboards[0].InlineKeyboard[1][0].Text {
		t.Fatalf("colliding truncated labels: %#v", client.keyboards[0].InlineKeyboard)
	}
}

func TestTelegramIncrementalWorkerFieldsDeliverAndBindIndependently(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order []string
		want  []int
	}{
		{"forward", []string{"Q1", "Q2"}, []int{0, 1}},
		{"reverse", []string{"Q2", "Q1"}, []int{1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control, err := textchannel.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			item := api.Item{
				ID: "worker-inc", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call",
				AsyncQuestions: []api.AsyncQuestion{
					{Title: "选择颜色", Options: []string{"红", "蓝"}},
					{Title: "选择尺寸", Options: []string{"大", "小"}},
				},
			}
			if _, err := control.AsyncWorkCard(item, "owner", "worker-task"); err != nil {
				t.Fatal(err)
			}
			var answers []string
			control.SetAsyncWorkAnswerer(func(_ context.Context, _ textchannel.Inbound, _, _, _, input string) (api.Receipt, error) {
				answers = append(answers, input)
				return api.Receipt{Outcome: "accepted"}, nil
			})
			card, err := control.PresentWorkerQuestion(tc.order[0], nil, "")
			if err != nil {
				t.Fatal(err)
			}
			s := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
			b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
			paired(b)
			b.mirror(t.Context(), c, s)
			firstKey := asyncQuestionKey(itemKey(card), tc.want[0])
			first := b.state.Messages[firstKey]
			if c.sends != 1 || !first.hasConfirmedMessage() || first.AsyncField != tc.order[0] {
				t.Fatalf("first field did not use stable per-field binding: sends=%d key=%s rec=%#v", c.sends, firstKey, first)
			}
			if b.state.Messages[itemKey(card)].hasConfirmedMessage() {
				t.Fatal("Worker field should not use the singleton item key")
			}
			card, err = control.PresentWorkerQuestion(tc.order[1], nil, "")
			if err != nil {
				t.Fatal(err)
			}
			s.Items = []api.Item{card}
			b.mirror(t.Context(), c, s)
			secondKey := asyncQuestionKey(itemKey(card), tc.want[1])
			second := b.state.Messages[secondKey]
			if c.sends != 2 || !second.hasConfirmedMessage() || second.AsyncField != tc.order[1] {
				t.Fatalf("second sibling skipped or misbound: sends=%d key=%s rec=%#v", c.sends, secondKey, second)
			}
			// Cross-message spoof: clicking first field's callback on second message ID must dispatch nothing.
			b.callback(t.Context(), c, &tg.CallbackQuery{
				ID: "spoof", From: tg.User{ID: 20},
				Message: &tg.Message{MessageID: second.IDs[0], Chat: tg.Chat{ID: 10}},
				Data:    first.AsyncButtons[0],
			})
			b.recoveryWait.Wait()
			if len(answers) != 0 {
				t.Fatalf("cross-message callback dispatched answer: %#v", answers)
			}
			// Valid clicks on each field's own confirmed message dispatch exactly once.
			b.callback(t.Context(), c, &tg.CallbackQuery{
				ID: "click-1", From: tg.User{ID: 20},
				Message: &tg.Message{MessageID: first.IDs[0], Chat: tg.Chat{ID: 10}},
				Data:    first.AsyncButtons[1],
			})
			b.recoveryWait.Wait()
			b.callback(t.Context(), c, &tg.CallbackQuery{
				ID: "click-2", From: tg.User{ID: 20},
				Message: &tg.Message{MessageID: second.IDs[0], Chat: tg.Chat{ID: 10}},
				Data:    second.AsyncButtons[0],
			})
			b.recoveryWait.Wait()
			if len(answers) != 2 {
				t.Fatalf("expected 2 answers, got %#v", answers)
			}
			if b.state.Messages[firstKey].Keyboard != "" || b.state.Messages[secondKey].Keyboard != "" {
				t.Fatal("settled per-field keyboards remained active")
			}
		})
	}
}

func TestTelegramPreUpgradeSingletonWorkerQuestionDoesNotBlockSibling(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{
		ID: "worker-upgrade", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call",
		AsyncQuestions: []api.AsyncQuestion{
			{Title: "选择颜色", Options: []string{"红", "蓝"}},
			{Title: "选择尺寸", Options: []string{"大", "小"}},
		},
	}
	if _, err := control.AsyncWorkCard(item, "owner", "worker-task"); err != nil {
		t.Fatal(err)
	}
	var answers []string
	control.SetAsyncWorkAnswerer(func(_ context.Context, _ textchannel.Inbound, _, _, _, input string) (api.Receipt, error) {
		answers = append(answers, input)
		return api.Receipt{Outcome: "accepted"}, nil
	})
	card, err := control.PresentWorkerQuestion("Q1", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	s := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	// Simulate a pre-fix singleton delivery of Q1 under item:<id> with no AsyncField.
	q1 := control.ChannelQuestions(item.ID)[0]
	q1Body, q1Keys, ok := asyncQuestionCardMessage(q1)
	if !ok || q1Keys == nil {
		t.Fatal("q1 card failed")
	}
	b.state.Messages[itemKey(card)] = delivery{
		IDs:          []int{55},
		Hashes:       []string{outgoingDigest(plainText(q1Body))},
		Keyboard:     keyboardDigest(q1Keys),
		AsyncPair:    b.endpointLocked().Binding,
		AsyncBinding: q1.Fingerprint,
		AsyncButtons: asyncButtonCallbacks(q1Keys),
	}
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	card, err = control.PresentWorkerQuestion("Q2", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	s.Items = []api.Item{card}
	b.mirror(t.Context(), c, s)
	q2Rec := b.state.Messages[asyncQuestionKey(itemKey(card), 1)]
	if c.sends != 1 || !q2Rec.hasConfirmedMessage() || q2Rec.AsyncField != "Q2" {
		t.Fatalf("sibling Q2 blocked by pre-upgrade singleton Q1: sends=%d rec=%#v", c.sends, q2Rec)
	}
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "legacy-q1", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: 55, Chat: tg.Chat{ID: 10}},
		Data:    asyncButtonCallbacks(q1Keys)[0],
	})
	b.recoveryWait.Wait()
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "new-q2", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: q2Rec.IDs[0], Chat: tg.Chat{ID: 10}},
		Data:    q2Rec.AsyncButtons[1],
	})
	b.recoveryWait.Wait()
	if len(answers) != 2 || !strings.Contains(answers[0], `"answer":"红"`) || !strings.Contains(answers[1], `"answer":"小"`) {
		t.Fatalf("expected both legacy singleton and new sibling answers: %#v", answers)
	}
}

func TestTelegramOversizedAggregateAsyncQuestionsAllowPerMessageCallbacks(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	titleA := "问题甲：" + strings.Repeat("长", 2096)
	titleB := "问题乙：" + strings.Repeat("文", 2096)
	item := api.Item{
		ID: "oversized-async", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call",
		AsyncQuestions: []api.AsyncQuestion{
			{Title: titleA, Options: []string{"甲一", "甲二"}},
			{Title: titleB, Options: []string{"乙一", "乙二"}},
		},
	}
	card, err := control.AsyncCard(item, "owner")
	if err != nil {
		t.Fatal(err)
	}
	var answers []string
	control.SetAsyncAnswerer(func(_ context.Context, _ textchannel.Inbound, input string) (api.Receipt, error) {
		answers = append(answers, input)
		return api.Receipt{Outcome: "accepted"}, nil
	})
	s := api.Snapshot{Connection: "ready", RuntimeOwner: "owner", Items: []api.Item{card}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	first := b.state.Messages[asyncQuestionKey(itemKey(card), 0)]
	second := b.state.Messages[asyncQuestionKey(itemKey(card), 1)]
	if c.sends != 2 || !first.hasConfirmedMessage() || !second.hasConfirmedMessage() {
		t.Fatalf("expected 2 separate messages for oversized aggregate: sends=%d", c.sends)
	}
	// Mismatched message ID is rejected even when callback_data is valid.
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "mismatch", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: second.IDs[0], Chat: tg.Chat{ID: 10}},
		Data:    first.AsyncButtons[0],
	})
	b.recoveryWait.Wait()
	if len(answers) != 0 {
		t.Fatalf("mismatched message accepted callback: %#v", answers)
	}
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "q1", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: first.IDs[0], Chat: tg.Chat{ID: 10}},
		Data:    first.AsyncButtons[1],
	})
	b.recoveryWait.Wait()
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "q2", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: second.IDs[0], Chat: tg.Chat{ID: 10}},
		Data:    second.AsyncButtons[0],
	})
	b.recoveryWait.Wait()
	if len(answers) != 2 || !strings.Contains(answers[0], `"answer":"甲二"`) || !strings.Contains(answers[1], `"answer":"乙一"`) {
		t.Fatalf("oversized aggregate blocked valid per-message callbacks: %#v", answers)
	}
	if b.state.Messages[asyncQuestionKey(itemKey(card), 0)].Keyboard != "" || b.state.Messages[asyncQuestionKey(itemKey(card), 1)].Keyboard != "" {
		t.Fatal("answered oversized question keyboards remained active")
	}
}

func TestTelegramOversizedAggregateNativeFormCallbacks(t *testing.T) {
	var decisions []api.Decision
	control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
		decisions = append(decisions, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	makeOptions := func(prefix string, count int) []api.Choice {
		out := make([]api.Choice, count)
		for i := range count {
			out[i] = api.Choice{ID: fmt.Sprintf("%s-%d", prefix, i), Label: fmt.Sprintf("%s %d", prefix, i)}
		}
		return out
	}
	a := api.Approval{
		ID:      "big-split-form",
		Status:  "pending",
		Owner:   "task",
		Title:   "需要选择",
		Action:  "question",
		Choices: []api.Choice{{ID: "answer", Label: "提交"}},
		Questions: []api.Question{
			{ID: "first", Title: "第一题", Required: true, Type: "select", Options: makeOptions("optA", 50)},
			{ID: "second", Title: "第二题", Required: true, Type: "select", Options: makeOptions("optB", 50)},
		},
	}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	if c.sends != 2 || len(c.keyboards[0].InlineKeyboard) != 50 || len(c.keyboards[1].InlineKeyboard) != 50 {
		t.Fatalf("expected 2 split 50-button keyboards: sends=%d", c.sends)
	}
	firstMsg := b.state.Messages[approvalQuestionKey(a.ID, 0)].IDs[0]
	secondMsg := b.state.Messages["approval:"+a.ID].IDs[0]
	// Cross-message callback must be rejected.
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "bad-field", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: secondMsg, Chat: tg.Chat{ID: 10}},
		Data:    c.keyboards[0].InlineKeyboard[3][0].CallbackData,
	})
	b.recoveryWait.Wait()
	if len(decisions) != 0 {
		t.Fatalf("cross-message native callback dispatched: %#v", decisions)
	}
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "pick-1", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: firstMsg, Chat: tg.Chat{ID: 10}},
		Data:    c.keyboards[0].InlineKeyboard[3][0].CallbackData,
	})
	b.recoveryWait.Wait()
	b.callback(t.Context(), c, &tg.CallbackQuery{
		ID: "pick-2", From: tg.User{ID: 20},
		Message: &tg.Message{MessageID: secondMsg, Chat: tg.Chat{ID: 10}},
		Data:    c.keyboards[1].InlineKeyboard[7][0].CallbackData,
	})
	b.recoveryWait.Wait()
	if len(decisions) != 1 || decisions[0].Answers["first"][0] != "optA-3" || decisions[0].Answers["second"][0] != "optB-7" {
		t.Fatalf("oversized aggregate native form blocked valid split callbacks: %#v", decisions)
	}
}
