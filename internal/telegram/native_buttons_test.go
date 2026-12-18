package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestNativeWorkerLongPermissionAndStaleButton(t *testing.T) {
	root := t.TempDir()
	var decisions []api.Decision
	control, _ := textchannel.Open(root, func(_ context.Context, d api.Decision) error { decisions = append(decisions, d); return nil })
	a := api.Approval{ID: "native", Owner: "task", TaskTitle: "Fixture", Status: "pending", Action: "permission", Command: &api.ApprovalCommand{Tool: "run_command", Line: strings.Repeat("界", 4300) + " END", Directory: "/fixture", BypassSandbox: new(true)}, Details: `{"sessionId":"HIDDEN","toolCallId":"PRIVATE"}`, ChannelDisclosure: &api.ApprovalDisclosure{Tool: "run_command"}, Choices: []api.Choice{{ID: "x", Label: "Allow", Scope: "allow_once"}, {ID: "y", Label: "Allow", Scope: "allow_always"}, {ID: "z", Label: "No", Scope: "reject_once"}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	body := strings.Join(c.texts, "")
	if len(c.texts) != 2 || strings.Contains(body, "HIDDEN") || !strings.Contains(body, "END") || !strings.Contains(body, "/fixture") || !strings.Contains(body, "绕过沙箱：是") || c.keyboards[0] != nil || c.keyboards[1] == nil {
		t.Fatal("incomplete permission or raw disclosure")
	}
	keys := c.keyboards[1].InlineKeyboard
	if len(keys) != 3 || keys[0][0].Text == keys[1][0].Text || !strings.Contains(keys[1][0].Text, "始终") || len(keys[0][0].CallbackData) > 64 {
		t.Fatal(keys)
	}
	query := &tg.CallbackQuery{ID: "wrong", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: keys[0][0].CallbackData}
	b.callback(t.Context(), c, query)
	query.Message = &tg.Message{MessageID: 2, Chat: tg.Chat{ID: 10}}
	query.ID = "stale"
	s.Approvals[0].Target = "changed"
	b.callback(t.Context(), c, query)
	b.recoveryWait.Wait()
	if len(decisions) != 0 {
		t.Fatal(decisions)
	}
	s.Approvals[0] = a
	query.ID = "real"
	b.callback(t.Context(), c, query)
	b.recoveryWait.Wait()
	query.ID = "duplicate"
	b.callback(t.Context(), c, query)
	b.recoveryWait.Wait()
	if len(decisions) != 1 || decisions[0].Choice != "x" || decisions[0].ID != a.ID {
		t.Fatal(decisions)
	}
}

func TestNativeFormUsesBoundButtonsAndOriginalReceipt(t *testing.T) {
	var decisions []api.Decision
	control, _ := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error { decisions = append(decisions, d); return nil })
	a := api.Approval{ID: "form", Status: "pending", Owner: "task", Choices: []api.Choice{{ID: "accept", Label: "Submit"}}, Questions: []api.Question{{ID: "color", Title: "Color", Required: true, Type: "select", Options: []api.Choice{{ID: "a", Label: "Red"}, {ID: "b", Label: "Blue"}}}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	if c.keyboards[0] == nil {
		t.Fatal(c.texts)
	}
	q := &tg.CallbackQuery{ID: "answer", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: c.keyboards[0].InlineKeyboard[1][0].CallbackData}
	b.callback(t.Context(), c, q)
	b.recoveryWait.Wait()
	q.ID = "repeat"
	b.callback(t.Context(), c, q)
	b.recoveryWait.Wait()
	if len(decisions) != 1 || decisions[0].Answers["color"][0] != "b" || decisions[0].Choice != "accept" || c.edits == 0 || c.keyboards[len(c.keyboards)-1] != nil {
		t.Fatal(decisions, c.texts)
	}
}

func TestOversizedNativeApprovalBindsOnlyCompleteDisclosure(t *testing.T) {
	for _, kind := range []string{"command", "diff"} {
		t.Run(kind, func(t *testing.T) {
			var decisions []api.Decision
			control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
				decisions = append(decisions, d)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a := api.Approval{ID: "native", Owner: "task", TaskID: "worker", Status: "pending", Choices: []api.Choice{{ID: "original", Label: "Reject", Scope: "reject_once"}}}
			body := strings.Repeat("+A short fixture row for a document.\n", 472) + "+FINALROW"
			if kind == "command" {
				body = strings.Repeat("x", 19572) + "END"
				a.Action = "permission"
				a.Command = &api.ApprovalCommand{Tool: "run_command", Line: body, Directory: "/fixture"}
				a.ChannelDisclosure = &api.ApprovalDisclosure{Tool: a.Command.Tool}
			} else {
				a.Details = body
			}
			s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
			b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
			paired(b)
			b.mirror(t.Context(), c, s)
			b.mirror(t.Context(), c, s)
			card := b.state.Messages["approval:native"]
			last := len(card.IDs) - 1
			if last < 4 || len(card.ApprovalBody) != 0 || len(c.texts) != last+1 || !strings.Contains(strings.Join(c.texts, ""), body) || c.keyboards[last] == nil {
				t.Fatal("missing original content, oversized cache or incomplete keyboard")
			}
			query := &tg.CallbackQuery{ID: "wrong-part", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: card.IDs[0], Chat: tg.Chat{ID: 10}}, Data: c.keyboards[last].InlineKeyboard[0][0].CallbackData}
			b.callback(t.Context(), c, query)
			b.recoveryWait.Wait()
			if len(decisions) != 0 {
				t.Fatal("first part authorized the decision")
			}
			query.Message = &tg.Message{MessageID: card.IDs[last], Chat: tg.Chat{ID: 10}}
			for _, id := range []string{"valid", "duplicate"} {
				query.ID = id
				b.callback(t.Context(), c, query)
				b.recoveryWait.Wait()
			}
			if len(decisions) != 1 || decisions[0].ID != a.ID || decisions[0].Choice != "original" {
				t.Fatal("last confirmed button did not deliver one original decision", decisions)
			}
		})
	}
}

func TestWorkerHistoryUnknownStaysUnconfirmedUntilOriginalResolution(t *testing.T) {
	root := t.TempDir()
	calls := 0
	control, err := textchannel.Open(root, func(context.Context, api.Decision) error {
		calls++
		return context.Canceled
	})
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "native", Owner: "task", TaskID: "worker", TurnKey: "turn", Status: "pending", Title: "Review command", Choices: []api.Choice{{ID: "reject", Label: "Reject", Scope: "reject_once"}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	host := Host{Chinese: func() bool { return true }, Snapshot: func() api.Snapshot { return s }, TextControl: control}
	b, err := Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	paired(b)
	c := new(fakeClient)
	b.mirror(t.Context(), c, s)
	q := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: c.keyboards[0].InlineKeyboard[0][0].CallbackData}
	b.callback(t.Context(), c, q)
	b.recoveryWait.Wait()
	if got := c.texts[len(c.texts)-1]; !strings.Contains(got, "未确认") || strings.Contains(got, "已提交") {
		t.Fatal("uncertain claim shown as submitted", got)
	}
	a.Status, a.HistoryOnly = "unknown", true
	s.Approvals = []api.Approval{a}
	b.mirror(t.Context(), c, s)
	b, err = Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	s.Approvals = nil
	b.mirror(t.Context(), c, s)
	q.ID = "repeated"
	b.callback(t.Context(), c, q)
	b.recoveryWait.Wait()
	card := b.state.Messages["approval:native"]
	if got := c.texts[len(c.texts)-1]; !card.Closed || card.Keyboard != "" || !strings.Contains(got, "未确认") || strings.Contains(got, "已处理") || calls != 1 {
		t.Fatal(c.texts, calls)
	}
	a.Status = "resolved"
	a.Resolution = &api.ApprovalResolution{ChoiceID: "reject", Outcome: "declined"}
	s.Approvals = []api.Approval{a}
	b.mirror(t.Context(), c, s)
	if !strings.Contains(c.texts[len(c.texts)-1], "已拒绝") || c.sends != 1 || c.editIDs[len(c.editIDs)-1] != 1 || calls != 1 {
		t.Fatal(c.texts, calls)
	}
}

type unconfirmedApprovalPart struct{ *fakeClient }

func (c unconfirmedApprovalPart) Send(ctx context.Context, chat int64, value outgoingText, keys *tg.InlineKeyboardMarkup) (int, error) {
	if c.sends == 1 {
		c.sendErr = &transportError{issue: "network"}
	}
	return c.fakeClient.Send(ctx, chat, value, keys)
}

func TestOversizedApprovalCannotBindAfterUnknownMiddlePart(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "large", Status: "pending", Details: strings.Repeat("+line\n", 3000), Choices: []api.Choice{{ID: "decline", Label: "Reject"}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), unconfirmedApprovalPart{c}, s)
	c.sendErr = nil
	b.mirror(t.Context(), c, s)
	record := b.state.Messages["approval:large"]
	if c.sends != 2 || len(record.IDs) != 2 || record.IDs[1] != -1 || record.Keyboard != "" || control.ConfirmedCard("telegram", "10", "1", a) {
		t.Fatal("partial approval bound, continued or replayed after uncertain send", record.IDs)
	}
}

func TestOversizedWorkerDisconnectKeepsButtonMessageAndUncertainty(t *testing.T) {
	a := api.Approval{ID: "worker", Owner: "task", TaskID: "job", Status: "pending", Action: "permission",
		Command:           &api.ApprovalCommand{Tool: "run_command", Line: strings.Repeat("x", 19572) + "END"},
		ChannelDisclosure: &api.ApprovalDisclosure{Tool: "run_command"},
		Choices:           []api.Choice{{ID: "reject", Label: "Reject", Scope: "reject_once"}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	calls := 0
	control, err := textchannel.Open(t.TempDir(), func(context.Context, api.Decision) error {
		calls++
		s.Approvals = []api.Approval{{ID: a.ID, Owner: a.Owner, TaskID: a.TaskID, Status: "unknown", HistoryOnly: true}}
		return context.Canceled
	})
	if err != nil {
		t.Fatal(err)
	}
	b, c := testBridge(t, Host{Chinese: func() bool { return true }, Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), c, s)
	before := c.sends
	if before < 5 || c.keyboards[before-1] == nil {
		t.Fatal("missing original keyboard")
	}
	last := c.texts[before-1]
	card := b.state.Messages["approval:worker"]
	id := card.IDs[before-1]
	q := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: id, Chat: tg.Chat{ID: 10}}, Data: c.keyboards[before-1].InlineKeyboard[0][0].CallbackData}
	b.callback(t.Context(), c, q)
	b.recoveryWait.Wait()
	b.mirror(t.Context(), c, s)
	if got := c.texts[len(c.texts)-1]; calls != 1 || c.sends != before || len(c.editIDs) != 1 || c.editIDs[0] != id || !strings.HasPrefix(got, last+"\n") || !strings.Contains(got, "未确认") || b.state.Messages["approval:worker"].Keyboard != "" {
		t.Fatalf("missing original tail or uncertainty: calls=%d sends=%d edits=%v", calls, c.sends, c.editIDs)
	}
	s.Approvals[0].Status = "resolved"
	s.Approvals[0].Resolution = &api.ApprovalResolution{ChoiceID: "reject", Outcome: "declined"}
	b.mirror(t.Context(), c, s)
	if got := c.texts[len(c.texts)-1]; !strings.HasPrefix(got, last+"\n") || !strings.Contains(got, "已拒绝") || strings.Contains(got, "未确认") || c.sends != before || calls != 1 {
		t.Fatal("late Worker receipt did not replace the status in place")
	}
}

func TestTelegramIncompleteFileCardCannotBeApprovedByNumber(t *testing.T) {
	calls := 0
	control, err := textchannel.Open(t.TempDir(), func(context.Context, api.Decision) error { calls++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "edit", Owner: "task", TaskID: "worker", TitleKey: "chat.approveFiles", FileChange: true, Status: "pending", Details: "notes.txt\n" + strings.Repeat("+line\n", 3000), Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}}
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, TextControl: control})
	paired(b)
	b.mirror(t.Context(), unconfirmedApprovalPart{c}, s)
	c.sendErr = nil
	b.input(t.Context(), c, message(77, 10, 20, "/approve A1 1"))
	if calls != 0 {
		t.Fatal("short ID bypassed missing part")
	}
}
