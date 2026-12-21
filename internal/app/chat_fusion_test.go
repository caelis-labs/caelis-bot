package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

func TestChatFusionKeepsOriginalQuestionAndApprovalThroughSwitch(t *testing.T) {
	t.Skip("legacy test directly decides a Bot-owned approval")
	a, engines := routingApp(t)
	selectChat := func(runtime string) {
		t.Helper()
		if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", runtime, api.WorkExecutionSettings{Model: runtime + "-chat"}); err != nil {
			t.Fatal(err)
		}
	}
	makeInteractions := func(e *routingEngine, title string) string {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.view.Items = append(e.view.Items, api.Item{
			ChatOwner: e.session, ID: "local-question", TurnKey: "local-turn", Kind: "assistant",
			Status: "completed", AsyncCallID: "local-call",
			AsyncQuestions: []api.AsyncQuestion{{Title: title, Options: []string{"original choice", "other"}}},
		})
		e.view.Approvals = []api.Approval{{ID: e.session + "-approval", Status: "pending", Owner: "bot",
			Choices: []api.Choice{{ID: "allow_once", Label: "Allow once"}}}}
		e.publish()
		return api.ChatID(e.session, "local-question")
	}

	selectChat("codex")
	old := engines["codex"]
	first := makeInteractions(old, "Original Codex question")
	waitRuntimeItems(t, a, first)
	selectChat("caelis")
	next := engines["caelis"]
	second := makeInteractions(next, "Independent Caelis question")
	waitRuntimeItems(t, a, first, second)

	v := a.Backend.Snapshot()
	if !slices.ContainsFunc(v.Approvals, func(p api.Approval) bool { return p.ID == old.session+"-approval" }) {
		t.Fatal("original approval lost after switch")
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: old.session + "-approval", Choice: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	var card api.QuestionCard
	for _, item := range v.Items {
		if item.ID == first && len(item.QuestionCards) == 1 {
			card = item.QuestionCards[0]
		}
	}
	if card.ShortID == "" || card.Binding == "" {
		t.Fatal("original question lost after switch")
	}
	request := card.AnswerScope + ".chat-fusion-answer"
	feedback := a.Backend.AnswerQuestion(t.Context(), card.ShortID, card.Binding, "original choice", request)
	if !strings.Contains(feedback, "已提交") {
		t.Fatal(feedback)
	}
	old.mu.Lock()
	calls, decisions := slices.Clone(old.deliveries), slices.Clone(old.decisions)
	old.mu.Unlock()
	next.mu.Lock()
	other := len(next.deliveries)
	next.mu.Unlock()
	if other != 0 || len(calls) != 1 || calls[0].SystemOwner != old.session || !strings.Contains(calls[0].ModelInputText(), "Original Codex question") ||
		len(decisions) != 1 || a.Backend.ProviderInfo().ID != "caelis" {
		t.Fatal("original control lost its bound Session", calls, decisions, other)
	}
	selectChat("codex")
	selectChat("caelis")
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	store := chatlog.Open(filepath.Join(a.root, "chat.sqlite"))
	defer store.Close()
	for _, id := range []string{first, second, request} {
		if _, err := store.Find(t.Context(), id); err != nil {
			t.Fatal("SQLite omitted original chat record", id, err)
		}
	}
	ready := time.NewTicker(time.Millisecond)
	defer ready.Stop()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		items, _ := store.Snapshot()
		items = slices.DeleteFunc(items, func(item api.Item) bool { return item.Kind == "approvalNotice" })
		if len(items) >= 3 {
			if items[0].ID != first || items[1].ID != second {
				t.Fatal("SQLite moved the original question bubbles", items)
			}
			break
		}
		select {
		case <-ready.C:
		case <-timeout.C:
			t.Fatal("SQLite history did not reopen")
		}
	}
}
