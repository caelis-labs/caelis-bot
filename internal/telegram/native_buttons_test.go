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
	a := api.Approval{ID: "native", Owner: "task", TaskTitle: "Fixture", Status: "pending", Action: "permission", Command: &api.ApprovalCommand{Tool: "run_command", Line: strings.Repeat("界", 4300) + " END", Directory: "/fixture", BypassSandbox: true}, Details: `{"sessionId":"HIDDEN","toolCallId":"PRIVATE"}`, ChannelDisclosure: &api.ApprovalDisclosure{Tool: "run_command"}, Choices: []api.Choice{{ID: "x", Label: "Allow", Scope: "allow_once"}, {ID: "y", Label: "Allow", Scope: "allow_always"}, {ID: "z", Label: "No", Scope: "reject_once"}}}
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
