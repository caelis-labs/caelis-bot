package textchannel

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestAsyncQuestionCardAnswerMapsExactOptionAndSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "native-agent-item", TurnKey: "completed-turn", Kind: "assistant", AsyncCallID: "call_native_17", AsyncQuestions: []api.AsyncQuestion{{Title: "选哪项？", Options: []string{"甲", "乙", "丙"}}}}
	card, err := s.AsyncCard(item, "runtime-owner-1")
	if err != nil || !strings.Contains(card.Text, "[Q1] 选哪项？\n[1] 甲\n[2] 乙\n[3] 丙\n\n提示：发送 /answer Q1 + 选项标号") {
		t.Fatalf("card %q, %v", card.Text, err)
	}
	if card.AsyncCallID != "" || len(card.AsyncQuestions) != 0 {
		t.Fatal("native handles escaped the display card")
	}
	if len(card.QuestionCards) != 1 || card.QuestionCards[0].ShortID != "Q1" || card.QuestionCards[0].Title != "选哪项？" || strings.Join(card.QuestionCards[0].Options, ",") != "甲,乙,丙" || card.QuestionCards[0].State != "" {
		t.Fatalf("desktop question presentation lost exact options: %+v", card.QuestionCards)
	}
	var sent Inbound
	var prefix string
	s.SetAsyncAnswerer(func(_ context.Context, in Inbound, modelPrefix string) (api.Receipt, error) {
		sent, prefix = in, modelPrefix
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	})
	original := api.Snapshot{RuntimeOwner: "runtime-owner-1", Connection: "ready"}
	snapshot := api.Snapshot{RuntimeOwner: "runtime-owner-2", Connection: "ready"}
	readOriginal := func(owner string) (api.Snapshot, bool) {
		return original, owner == original.RuntimeOwner
	}
	s.SetResidentSnapshot(func(string) (api.Snapshot, bool) { return api.Snapshot{}, false })
	if err := s.ReconcileAsync(snapshot, nil); err != nil || s.state.AsyncQuestions["Q1"].State != "" {
		t.Fatal("active session superseded an attaching original owner", err)
	}
	s.SetResidentSnapshot(readOriginal)
	command := "/answer " + card.QuestionCards[0].ShortID + " 2"
	in := Inbound{Channel: "telegram", Conversation: "paired", ID: "tg-1", Text: command}
	if feedback := s.Handle(t.Context(), in, snapshot); !strings.Contains(feedback, "已提交") {
		t.Fatal(feedback)
	}
	expected := in
	expected.RuntimeOwner = original.RuntimeOwner
	if sent != expected || !strings.Contains(prefix, `"answer":"乙"`) || !strings.Contains(prefix, `"questionItemId":"[\"request_user_input_async\",\"call_native_17\",0]"`) {
		t.Fatalf("wrong exact answer binding: %#v %q", sent, prefix)
	}
	var payload []struct {
		Answer, Question, QuestionItemID string
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(prefix, "<send_user_message_question_reply>\n"), "\n</send_user_message_question_reply>")
	if err := json.Unmarshal([]byte(encoded), &payload); err != nil || len(payload) != 1 || payload[0].Answer != "乙" || payload[0].Question != "选哪项？" || payload[0].QuestionItemID != `["request_user_input_async","call_native_17",0]` {
		t.Fatalf("invalid model reply envelope: %#v %v", payload, err)
	}
	staleCard := card
	reopened, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened.SetResidentSnapshot(readOriginal)
	reopened.SetAsyncAnswerer(func(context.Context, Inbound, string) (api.Receipt, error) {
		t.Fatal("duplicate dispatched")
		return api.Receipt{}, nil
	})
	if feedback := reopened.Handle(t.Context(), Inbound{Channel: "weixin", Conversation: "paired", ID: "wx-2", Text: command}, snapshot); !strings.Contains(feedback, "已提交") {
		t.Fatal(feedback)
	}
	projected, _ := reopened.ProjectQuestions([]api.Item{staleCard})
	q := reopened.state.AsyncQuestions["Q1"]
	if len(projected) != 1 || projected[0].QuestionCards[0].State != "answered" || q.State != "answered" || q.ReplyID != "tg-1" {
		t.Fatal("stale chat history lost persisted answer state or receipt", projected, q)
	}
	archived := reopened.state.AsyncClosed[asyncKey(q)]
	if archived.State != "answered" || archived.ReplyID != q.ReplyID || archived.Fingerprint != q.Fingerprint {
		t.Fatal("answered tombstone was lost", archived)
	}
	card, err = reopened.AsyncCard(item, "runtime-owner-1")
	if err != nil || !strings.Contains(card.Text, "回答已提交") || len(card.QuestionCards) != 1 || card.QuestionCards[0].State != "answered" {
		t.Fatalf("card did not converge: %q %v", card.Text, err)
	}
}

func TestAnsweredAsyncNumberCanBeReusedForNewQuestion(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	s.SetAsyncAnswerer(func(_ context.Context, _ Inbound, _ string) (api.Receipt, error) {
		return api.Receipt{Outcome: "accepted"}, nil
	})
	old := api.Item{ID: "old-item", TurnKey: "old-turn", Kind: "assistant", AsyncCallID: "old-call", AsyncQuestions: []api.AsyncQuestion{{Title: "旧问题", Options: []string{"旧答案"}}}}
	oldCardBeforeReuse, _ := s.AsyncCard(old, "owner")
	if got := s.Handle(t.Context(), Inbound{Channel: "telegram", Conversation: "paired", ID: "old-reply", Text: "/answer Q1 1"}, api.Snapshot{RuntimeOwner: "owner", Connection: "ready"}); !strings.Contains(got, "已提交") {
		t.Fatal(got)
	}
	s.state.NextQuestion = shortIDPoolSize
	fresh := api.Item{ID: "new-item", TurnKey: "new-turn", Kind: "assistant", AsyncCallID: "new-call", AsyncQuestions: []api.AsyncQuestion{{Title: "新问题", Options: []string{"甲", "乙"}}}}
	card, err := s.AsyncCard(fresh, "owner")
	if err != nil || len(card.QuestionCards) != 1 || card.QuestionCards[0].ShortID != "Q1" || !strings.Contains(card.Text, "[Q1] 新问题") {
		t.Fatal(card, err)
	}
	var dispatched int
	s.SetAsyncAnswerer(func(_ context.Context, _ Inbound, _ string) (api.Receipt, error) {
		dispatched++
		return api.Receipt{Outcome: "accepted"}, nil
	})
	snapshot := api.Snapshot{RuntimeOwner: "owner", Connection: "ready"}
	if feedback := s.HandleDesktopQuestion(t.Context(), s.answerScope+".old-desktop-click", "Q1", oldCardBeforeReuse.QuestionCards[0].Binding, "1", snapshot); !strings.Contains(feedback, "已失效") || dispatched != 0 {
		t.Fatalf("old desktop card answered recycled Q1: %q, dispatches=%d", feedback, dispatched)
	}
	if feedback := s.HandleDesktopQuestion(t.Context(), s.answerScope+".new-desktop-click", "Q1", card.QuestionCards[0].Binding, "2", snapshot); !strings.Contains(feedback, "已提交") || dispatched != 1 {
		t.Fatalf("current desktop card failed: %q, dispatches=%d", feedback, dispatched)
	}
	oldCard, err := s.AsyncCard(old, "owner")
	if err != nil || len(oldCard.QuestionCards) != 1 || oldCard.QuestionCards[0].State != "answered" || s.state.AsyncQuestions["Q1"].ItemID != fresh.ID {
		t.Fatal("retired item reissued a new question", oldCard, err)
	}
}

func TestUnansweredAsyncQuestionExpiresAndReleasesNumber(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	old := api.Item{ID: "old-item", TurnKey: "old-turn", Kind: "assistant", AsyncCallID: "old-call", AsyncQuestions: []api.AsyncQuestion{{Title: "可选问题"}}}
	_, _ = s.AsyncCard(old, "owner")
	q := s.state.AsyncQuestions["Q1"]
	q.IssuedAt = time.Now().Add(-shortIDMaxAge - time.Hour).Unix()
	q.ExpiresAt = time.Now().Add(-time.Hour).Unix()
	s.state.AsyncQuestions["Q1"] = q
	old.AsyncExpiresAt = q.ExpiresAt
	if got := s.Handle(t.Context(), Inbound{Channel: "telegram", Conversation: "paired", ID: "late", Text: "/answer Q1 不回答"}, api.Snapshot{RuntimeOwner: "owner", Connection: "ready"}); !strings.Contains(got, "已过期") {
		t.Fatal(got)
	}
	if err := s.Reconcile(api.Snapshot{Connection: "ready"}); err != nil {
		t.Fatal(err)
	}
	if state := s.AsyncButtonQuestions(old.ID)[0].State; state != "expired" {
		t.Fatal(state)
	}
	s.state.NextQuestion = shortIDPoolSize
	fresh := api.Item{ID: "new-item", TurnKey: "new-turn", Kind: "assistant", AsyncCallID: "new-call", AsyncQuestions: []api.AsyncQuestion{{Title: "新问题"}}}
	card, err := s.AsyncCard(fresh, "owner")
	if err != nil || len(card.QuestionCards) != 1 || card.QuestionCards[0].ShortID != "Q1" {
		t.Fatal(card, err)
	}
	oldCard, err := s.AsyncCard(old, "owner")
	if err != nil || len(oldCard.QuestionCards) > 0 && oldCard.QuestionCards[0].State != "expired" {
		t.Fatal("expired item reissued a new question", oldCard, err)
	}
}

func TestUnknownAsyncResultRetainsNumberPastNormalExpiry(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	old := api.Item{ID: "uncertain-item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "结果未知"}}}
	_, _ = s.AsyncCard(old, "owner")
	q := s.state.AsyncQuestions["Q1"]
	q.State = "unknown"
	q.IssuedAt = time.Now().Add(-shortIDMaxAge - time.Hour).Unix()
	q.ExpiresAt = time.Now().Add(-time.Hour).Unix()
	s.state.AsyncQuestions["Q1"] = q
	s.state.NextQuestion = shortIDPoolSize
	fresh := api.Item{ID: "fresh-item", TurnKey: "fresh", Kind: "assistant", AsyncCallID: "fresh-call", AsyncQuestions: []api.AsyncQuestion{{Title: "新问题"}}}
	card, err := s.AsyncCard(fresh, "owner")
	if err != nil || card.QuestionCards[0].ShortID != "Q2" || s.state.AsyncQuestions["Q1"].ItemID != old.ID {
		t.Fatal("unknown original result was recycled", card, err)
	}
}

func TestWorkerQuestionCountsRequireExactFieldCoverage(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{Kind: "assistant", ID: "item", TurnKey: "turn", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "First?"}, {Title: "Second?"}}}
	state := api.WorkState{Runtime: "codex", Task: api.Task{ID: "work"}, AsyncQuestions: []api.Item{item}}
	card, err := s.AsyncWorkCard(item, state.Runtime, state.Task.ID)
	if err != nil || len(card.QuestionCards) != 2 {
		t.Fatal("field registration failed", err)
	}
	for _, change := range []func(*api.WorkState){
		func(v *api.WorkState) { v.Runtime = "other" },
		func(v *api.WorkState) { v.Task.ID = "other" },
		func(v *api.WorkState) { v.AsyncQuestions[0].TurnKey = "later" },
		func(v *api.WorkState) { v.AsyncQuestions[0].AsyncCallID = "later" },
		func(v *api.WorkState) {
			v.AsyncQuestions[0].AsyncQuestions = []api.AsyncQuestion{item.AsyncQuestions[1], item.AsyncQuestions[0]}
		},
	} {
		changed := state
		changed.AsyncQuestions = []api.Item{item}
		change(&changed)
		if _, _, ok := s.WorkerQuestionCounts(changed); ok {
			t.Fatal("a different native question reused coverage for an older item")
		}
	}
	second := card.QuestionCards[1].ShortID
	q := s.state.AsyncQuestions[second]
	delete(s.state.AsyncQuestions, second)
	if _, _, ok := s.WorkerQuestionCounts(state); ok {
		t.Fatal("missing field treated as answered")
	}
	q.State = "answered"
	s.state.AsyncClosed[asyncKey(q)] = compactQuestion(q)
	if pending, uncertain, ok := s.WorkerQuestionCounts(state); !ok || pending != 1 || uncertain != 0 {
		t.Fatal("closed field lost after short ID reuse")
	}
	first := card.QuestionCards[0].ShortID
	q = compactQuestion(s.state.AsyncQuestions[first])
	s.state.AsyncQuestions[first] = q
	if _, _, ok := s.WorkerQuestionCounts(state); ok {
		t.Fatal("uninspectable pending field treated as covered")
	}
	q.State = "unknown"
	s.state.AsyncQuestions[first] = q
	state.AsyncQuestions = nil
	if pending, uncertain, ok := s.WorkerQuestionCounts(state); !ok || pending != 0 || uncertain != 1 {
		t.Fatal("uncertain answer lost outside the native observation window")
	}
}

func TestWorkerAsyncCardAnswersOriginalWorkAndIgnoresBotOwner(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "worker-question:item", TurnKey: "worker-turn", Kind: "assistant", AsyncCallID: "native-worker-call", AsyncQuestions: []api.AsyncQuestion{{Title: "选项", Options: []string{"甲", "乙"}}}}
	card, err := s.AsyncWorkCard(item, "codex", "task-original")
	if err != nil || !strings.Contains(card.Text, "[Q1] 选项") {
		t.Fatal(card, err)
	}
	original := card.QuestionCards[0]
	if cards := s.WorkerQuestionCards("task-original"); len(cards) != 1 || cards[0].State != "" || cards[0].Binding != original.Binding {
		t.Fatalf("original pending Worker question: %+v", cards)
	}
	var workID, owner, itemID, input string
	var calls int
	s.SetAsyncWorkAnswerer(func(_ context.Context, _ Inbound, w, o, i, body string) (api.Receipt, error) {
		calls++
		workID, owner, itemID, input = w, o, i, body
		return api.Receipt{Outcome: "accepted"}, nil
	})
	command := "/answer " + card.QuestionCards[0].ShortID + " 2"
	for _, in := range []Inbound{{Channel: "telegram", Conversation: "paired", ID: "tg-worker-1", Text: command}, {Channel: "weixin", Conversation: "paired", ID: "wx-worker-2", Text: command}} {
		if feedback := s.Handle(t.Context(), in, api.Snapshot{RuntimeOwner: "different-bot-owner", Connection: "offline"}); !strings.Contains(feedback, "已提交") {
			t.Fatal(feedback)
		}
	}
	if calls != 1 || workID != "task-original" || owner != "codex" || itemID != item.ID || !strings.Contains(input, `"answer":"乙"`) || !strings.Contains(input, `"questionItemId":"[\"request_user_input_async\",\"native-worker-call\",0]"`) {
		t.Fatalf("worker answer lost original target or replayed: %d %q %q %q %q", calls, workID, owner, itemID, input)
	}
	assertHistory := func(store *Store) {
		t.Helper()
		cards := store.WorkerQuestionCards("task-original")
		if len(cards) != 1 || cards[0].State != "answered" || cards[0].ShortID != original.ShortID || cards[0].Binding != original.Binding {
			t.Fatalf("Worker history lost the answered original: %+v", cards)
		}
		if cards := store.ActiveChatQuestions(); len(cards) != 0 {
			t.Fatalf("answered original is still actionable in Chat: %+v", cards)
		}
	}
	assertHistory(s)
	s, err = Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertHistory(s)
	s.state.NextQuestion = shortIDPoolSize
	item.ID, item.AsyncCallID = "worker-question:replacement", "new-call"
	replacement, err := s.AsyncWorkCard(item, "codex", "other-task")
	if err != nil || replacement.QuestionCards[0].ShortID != original.ShortID {
		t.Fatal("fixture failed to reuse the short ID", replacement, err)
	}
	assertHistory(s)
}

func TestGuardianAnswerKeepsResultOutOfUserNotices(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "worker-question:private", TurnKey: "worker-turn", Kind: "assistant", AsyncCallID: "native-call", AsyncQuestions: []api.AsyncQuestion{{Title: "Choose", Options: []string{"甲", "乙"}}}}
	if _, err := s.AsyncWorkCard(item, "codex", "original-task"); err != nil {
		t.Fatal(err)
	}
	notices, calls := 0, 0
	s.SetNoticeObserver(func(Notice) { notices++ })
	s.SetAsyncWorkAnswerer(func(_ context.Context, _ Inbound, _, _, _, _ string) (api.Receipt, error) {
		calls++
		return api.Receipt{Outcome: "accepted"}, nil
	})
	first := s.HandleBotWorkAnswer(t.Context(), "worker-bot-answer", "Q1", "2")
	second := s.HandleBotWorkAnswer(t.Context(), "worker-bot-answer", "Q1", "2")
	if first.Outcome != "accepted" || second.Outcome != "accepted" || calls != 1 || notices != 0 || len(s.Notices()) != 0 {
		t.Fatal("private Guardian reply was duplicated or mirrored", first, second, calls, notices, s.Notices())
	}
}

func TestAsyncQuestionOwnerAndSchemaChangesInvalidateOldReference(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	item := api.Item{ID: "item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "选择", Options: []string{"甲", "乙"}}}}
	_, _ = s.AsyncCard(item, "owner-1")
	s.SetAsyncAnswerer(func(context.Context, Inbound, string) (api.Receipt, error) {
		t.Fatal("stale answer dispatched")
		return api.Receipt{}, nil
	})
	in := Inbound{Channel: "telegram", Conversation: "paired", ID: "old-owner", Text: "/answer Q1 1"}
	if feedback := s.Handle(t.Context(), in, api.Snapshot{RuntimeOwner: "owner-2", Connection: "ready"}); !strings.Contains(feedback, "失效") {
		t.Fatal(feedback)
	}
	item.AsyncQuestions[0].Options = []string{"乙", "甲"}
	card, err := s.AsyncCard(item, "owner-1")
	if err != nil || !strings.Contains(card.Text, "[Q2]") {
		t.Fatalf("changed options reused index: %q %v", card.Text, err)
	}
	if feedback := s.Handle(t.Context(), Inbound{Channel: "telegram", Conversation: "paired", ID: "old-schema", Text: "/answer Q1 1"}, api.Snapshot{RuntimeOwner: "owner-1", Connection: "ready"}); !strings.Contains(feedback, "失效") {
		t.Fatal(feedback)
	}
}

func TestAsyncQuestionPredispatchRetryAndUnknownNeverReplay(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	item := api.Item{ID: "item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "选择", Options: []string{"甲", "乙"}}}}
	_, _ = s.AsyncCard(item, "owner")
	snapshot := api.Snapshot{RuntimeOwner: "owner", Connection: "ready"}
	calls := 0
	s.SetAsyncAnswerer(func(_ context.Context, in Inbound, _ string) (api.Receipt, error) {
		calls++
		if calls == 1 {
			return api.Receipt{}, api.ErrRecoveryPending
		}
		return api.Receipt{ID: in.ID, Outcome: "unknown"}, nil
	})
	if feedback := s.Handle(t.Context(), Inbound{Channel: "telegram", Conversation: "paired", ID: "a", Text: "/answer Q1 1"}, snapshot); !strings.Contains(feedback, "未提交") {
		t.Fatal(feedback)
	}
	if feedback := s.Handle(t.Context(), Inbound{Channel: "telegram", Conversation: "paired", ID: "b", Text: "/answer Q1 2"}, snapshot); !strings.Contains(feedback, "待核对") || calls != 2 {
		t.Fatal(feedback, calls)
	}
	if feedback := s.Handle(t.Context(), Inbound{Channel: "weixin", Conversation: "paired", ID: "c", Text: "/answer Q1 1"}, snapshot); !strings.Contains(feedback, "待核对") || calls != 2 {
		t.Fatal(feedback, calls)
	}
}

func TestAsyncReplyTitleMatchesCodexByteBound(t *testing.T) {
	title := strings.Repeat("中", 171) + "\n后"
	bounded := asyncReplyTitle(title)
	if len(bounded) != 510 || strings.Contains(bounded, "\n") {
		t.Fatalf("title split a UTF-8 rune: %q", bounded)
	}
}

func TestAsyncMultipleQuestionsKeepIndependentFieldIDsAndFreeText(t *testing.T) {
	s, _ := Open(t.TempDir(), nil)
	item := api.Item{ID: "item", TurnKey: "turn", Kind: "assistant", AsyncCallID: "call", AsyncQuestions: []api.AsyncQuestion{{Title: "第一题", Options: []string{"甲", "乙"}}, {Title: "第二题"}}}
	card, err := s.AsyncCard(item, "owner")
	if err != nil || !strings.Contains(card.Text, "[Q1] 第一题") || !strings.Contains(card.Text, "[Q2] 第二题") {
		t.Fatalf("multi-question card: %q %v", card.Text, err)
	}
	var modelInput string
	s.SetAsyncAnswerer(func(_ context.Context, _ Inbound, envelope string) (api.Receipt, error) {
		modelInput = envelope
		return api.Receipt{Outcome: "accepted"}, nil
	})
	feedback := s.Handle(t.Context(), Inbound{Channel: "weixin", Conversation: "paired", ID: "reply", Text: "/answer Q2 自己写的答案"}, api.Snapshot{RuntimeOwner: "owner", Connection: "ready"})
	if !strings.Contains(feedback, "已提交") || !strings.Contains(modelInput, `"answer":"自己写的答案"`) || !strings.Contains(modelInput, `"questionItemId":"[\"request_user_input_async\",\"call\",1]"`) {
		t.Fatalf("wrong field reply: %q %q", feedback, modelInput)
	}
	card, err = s.AsyncCard(item, "owner")
	if err != nil || !strings.Contains(card.Text, "[Q1] 第一题\n[1] 甲") || !strings.Contains(card.Text, "[Q2] 第二题\n回答已提交") {
		t.Fatalf("sibling status changed: %q %v", card.Text, err)
	}
}
