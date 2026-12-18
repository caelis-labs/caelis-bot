package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type telegramApprovalEngine struct{ *replyEngineFixture }

func (e *telegramApprovalEngine) SubmitSystem(_ context.Context, in api.SystemMessage) (api.Receipt, error) {
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestTelegramWorkerApprovalAcrossResidentNoticeAndPresentation(t *testing.T) {
	phone, root := pairedPhoneFixture(t)
	engine := &telegramApprovalEngine{newReplyEngine(api.Snapshot{
		Connection: "ready", RuntimeOwner: fixtureReplySession, ChatOwner: fixtureReplySession,
	})}
	a, err := newApplication(root, Host{Locale: func() i18n.Locale { return i18n.Chinese }}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) { return engine, nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if !a.replyRoutes.Refresh(engine.Snapshot(), replyroute.Endpoint{Channel: "telegram", Binding: "tg-pair"}, "fixture") {
		t.Fatal("Telegram did not acquire the reply route")
	}
	card := api.Approval{ID: "worker-review", Owner: "task", TaskID: "fixture-task", TurnKey: "worker-turn", Title: "cua_repl",
		Status: "pending", SeenAt: time.Now().UnixMicro(), Choices: []api.Choice{{ID: "accept-session", Label: "Allow", Scope: "session"}}}
	engine.view.Approvals = []api.Approval{card}
	engine.work = []api.WorkState{{Task: api.Task{ID: card.TaskID, Status: "working"}, ExecutionKey: card.TurnKey}}
	engine.update()
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	// The resident is busy until Telegram confirms the original keyboard.
	waitReplyFixture(t, "no confirmed Telegram approval", func() bool { return a.Telegram.FileReviewDelivered(card, "") })
	buttons := a.textControl.NativeButtons(card)
	if len(buttons) != 1 {
		t.Fatal("missing original option")
	}
	engine.guard.Lock()
	engine.view.CanSend = true
	engine.guard.Unlock()
	a.observeWorkerApprovalNotice(t.Context(), engine.Snapshot())
	if a.companion.SystemReceipt(api.WorkerInteractionMessageID("approval", card.ID)).Outcome != "accepted" || len(a.channelSnapshot().Approvals) != 0 {
		t.Fatal("the private notice must suppress fresh phone notifications")
	}
	// Each newly observed assistant item precedes the approval sweep on its
	// output pass. Two distinct deliveries bracket at least one entire sweep.
	refresh := func(marker string) {
		engine.reply(marker, marker, true)
		waitReplyFixture(t, "Telegram did not observe "+marker, func() bool {
			_, sent := phone.messages()
			return strings.Contains(sent, marker)
		})
	}
	check := func(phase string) {
		t.Helper()
		_, sent := phone.messages()
		read := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"worker-review"}}`))
		if original, ok := read.StructuredContent["data"].(api.Approval); read.IsError || !ok || original.ID != card.ID || original.Status != "pending" {
			t.Fatalf("%s: original Worker approval was no longer pending", phase)
		}
		if !a.Telegram.FileReviewDelivered(card, "") || strings.Count(sent, "cua_repl") != 1 || strings.Contains(sent, "已处理") {
			t.Errorf("%s: pending original was edited or closed: %s", phase, sent)
		}
		if got := a.textControl.NativeButtons(card); len(got) != 1 || got[0] != buttons[0] {
			t.Errorf("%s: original button lost or replaced", phase)
		}
	}
	refresh("notice-start")
	refresh("notice-observed")
	check("private notice")
	result := a.companion.CallTool(t.Context(), "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"worker-review","present":true}}`))
	if result.IsError || result.StructuredContent["outcome"] != "presented" || !a.textControl.PresentedApproval(card) {
		t.Fatal("presentation did not leave the original pending")
	}
	refresh("present-start")
	refresh("present-observed")
	check("present")
	card.Status = "resolved"
	card.Resolution = &api.ApprovalResolution{Outcome: "allowed", Scope: "session", ChoiceID: "accept-session"}
	engine.guard.Lock()
	engine.view.Approvals = []api.Approval{card}
	engine.work = []api.WorkState{{Task: api.Task{ID: card.TaskID, Status: "working"}, ExecutionKey: card.TurnKey}}
	engine.update()
	engine.guard.Unlock()
	waitReplyFixture(t, "original resolution was not reflected", func() bool {
		_, sent := phone.messages()
		return strings.Contains(sent, "已允许（本会话）")
	})
}
