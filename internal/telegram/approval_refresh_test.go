package telegram

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

type delayedApprovalEdit struct {
	*fakeClient
	started, release chan struct{}
}

func (c delayedApprovalEdit) Edit(ctx context.Context, chat int64, id int, value outgoingText, keys *tg.InlineKeyboardMarkup) error {
	if strings.Contains(value.Text, "Submitted;") {
		close(c.started)
		<-c.release
	}
	return c.fakeClient.Edit(ctx, chat, id, value, keys)
}

func TestConcurrentApprovalRefreshCannotOverwriteNativeResolution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		control, err := textchannel.Open(t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		approval := api.Approval{ID: "original", Owner: "task", TaskID: "worker", Title: "cua_repl", Status: "pending", Choices: []api.Choice{{ID: "session", Label: "Allow", Scope: "session"}}}
		view := func(status string, resolution *api.ApprovalResolution) api.Snapshot {
			a := approval
			a.Status, a.Resolution = status, resolution
			return api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
		}
		pending, submitted := view("pending", nil), view("sent", nil)
		resolved := view("resolved", &api.ApprovalResolution{Outcome: "allowed", Scope: "session"})
		b, f := testBridge(t, Host{TextControl: control})
		paired(b)
		c := delayedApprovalEdit{f, make(chan struct{}), make(chan struct{})}
		b.mirror(t.Context(), c, pending)
		go b.mirror(t.Context(), c, submitted)
		<-c.started
		go b.mirror(t.Context(), c, resolved)
		synctest.Wait()
		close(c.release)
		synctest.Wait()
		if last := f.texts[len(f.texts)-1]; !strings.HasSuffix(last, "✅ Allowed (this session)") {
			t.Errorf("delayed refresh overwrote original resolution: %q", f.texts)
		}
		for _, snapshot := range []api.Snapshot{pending, submitted, resolved, resolved} {
			b.mirror(t.Context(), c, snapshot)
		}
		if f.sends != 1 || f.edits != 2 || f.editIDs[0] != 1 || f.editIDs[1] != 1 || b.state.Messages["approval:original"].Keyboard != "" {
			t.Fatal("stale or duplicate refresh changed settled card", f.texts)
		}
	})
}

func TestWorkerNoticeKeepsOnlyTheConfirmedTelegramApproval(t *testing.T) {
	var decisions []api.Decision
	control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
		decisions = append(decisions, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "original", Owner: "task", TaskID: "worker", Title: "cua_repl", Status: "pending",
		Choices: []api.Choice{{ID: "accept-session", Label: "Allow", Scope: "session"}}}
	hidden := a
	hidden.ID = "never-delivered"
	_, short, err := control.Card(hidden) // A prompt on another surface.
	if err != nil {
		t.Fatal(err)
	}
	current := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a, hidden}}
	read := func() api.Snapshot { return current }
	notified := false
	b, f := testBridge(t, Host{TextControl: control, Snapshot: read, ApprovalSnapshot: read,
		SuppressApproval: func(card api.Approval) bool { return notified || card.ID == hidden.ID },
	})
	paired(b)
	b.reflectOutput(t.Context(), f)
	if f.sends != 1 || f.keyboards[0] == nil || !b.confirmedApproval(a) {
		t.Fatal("wrong initial approval delivery", f.texts)
	}
	button := f.keyboards[0].InlineKeyboard[0][0].CallbackData
	notified = true
	// A poll sampled before either request arrived can finish after the send.
	b.mirror(t.Context(), f, api.Snapshot{Connection: "ready"})
	b.reflectOutput(t.Context(), f)
	if f.sends != 1 || f.edits != 0 || f.markupEdits != 0 || !b.confirmedApproval(a) {
		t.Fatal("refresh retired or replaced pending keyboard", f.texts)
	}
	b.input(t.Context(), f, message(10, 10, 20, "/approve "+short+" 1"))
	click := func(id string, user int64, msg int) {
		b.callback(t.Context(), f, &tg.CallbackQuery{ID: id, From: tg.User{ID: user}, Message: &tg.Message{MessageID: msg, Chat: tg.Chat{ID: 10, Type: "private"}}, Data: button})
		b.recoveryWait.Wait()
	}
	click("wrong-owner", 21, 1)
	click("wrong-message", 20, 2)
	current.Approvals[0].Target = "changed"
	click("changed-target", 20, 1)
	current.Approvals[0] = a
	if len(decisions) != 0 {
		t.Fatal("unbound command or stale button dispatched", decisions)
	}
	click("valid", 20, 1)
	click("repeat", 20, 1)
	if len(decisions) != 1 || decisions[0].ID != a.ID || decisions[0].Choice != "accept-session" {
		t.Fatal("original button did not submit exactly one native decision", decisions)
	}
	current.Approvals[0].Status = "resolved"
	current.Approvals[0].Resolution = &api.ApprovalResolution{Outcome: "declined"}
	b.mirror(t.Context(), f, api.Snapshot{Connection: "ready"})
	card := b.state.Messages["approval:"+a.ID]
	if !card.Closed || card.Keyboard != "" || card.Terminal != "❌ Declined" || f.editIDs[len(f.editIDs)-1] != 1 {
		t.Fatal("hidden native result did not settle the original message", f.texts)
	}
}
