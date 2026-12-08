package codex

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestCodexCallbackTurnSummaryReplayPreservesProgressBeforeFinal(t *testing.T) {
	dir := t.TempDir()
	chatPath := filepath.Join(dir, "chat.sqlite")

	// Start a live Codex session + backend Service backed by isolated SQLite.
	s, f := sessionPair(t, "")
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureChat(chatPath)

	// 1. Trigger a callback/scheduled turn (withheld by activation.Present until terminal).
	wake := api.Submission{ID: "callback-wake:synthetic-1747", Text: "1 unread callback", Scheduled: true}
	receipt, err := s.Submit(testContext(t), wake, nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatalf("callback submit failed: %+v %v", receipt, err)
	}

	const threadID = "thread-native"
	const turnID = "run-callback-1747"
	f.emit(wireMessage{Method: "turn/started", Params: raw(map[string]any{
		"threadId": threadID,
		"turn":     nativeTurn{ID: turnID, Status: "inProgress"},
	})})
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "wake-user", Type: "userMessage", ClientID: wake.ID, Content: []nativeInput{{Type: "text", Text: wake.Text}}},
	})})
	// Progress 1 -> tool -> Progress 2 -> tool -> Final answer.
	f.emit(wireMessage{Method: "item/started", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "msg-progress-1", Type: "agentMessage", Phase: "commentary", Text: ""},
	})})
	f.emit(wireMessage{Method: "item/agentMessage/delta", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID, "itemId": "msg-progress-1",
		"delta": "我会核对原发布流水线、GitHub Latest 和三平台制品的状态。",
	})})
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "msg-progress-1", Type: "agentMessage", Phase: "commentary", Text: "我会核对原发布流水线、GitHub Latest 和三平台制品的状态。"},
	})})
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "tool-check-1", Type: "commandExecution", Command: "gh release view", Status: "completed"},
	})})
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "msg-progress-2", Type: "agentMessage", Phase: "commentary", Text: "已完成三平台制品与签名清单核对，正在整理结论。"},
	})})
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": threadID, "turnId": turnID,
		"item": nativeItem{ID: "msg-final", Type: "agentMessage", Phase: "final_answer", Text: "Caelis Bot v0.29.0 已正式发布"},
	})})

	// While inProgress, scheduled items must remain hidden.
	awaitState(t, s, func(v api.Snapshot) bool { return v.CurrentTurn == opaque(turnID) && v.Phase == "working" })
	service.ObserveChat(s.Snapshot())
	if items := service.ChatSnapshot(0, "", "").Snapshot.Items; len(items) != 0 {
		t.Fatalf("scheduled turn leaked before completion: %+v", items)
	}

	// Ensure we are well past .000ms within the current second so second-level
	// truncation of CompletedAt is strictly earlier than live observation time.
	for time.Now().Nanosecond() < 15_000_000 {
		time.Sleep(5 * time.Millisecond)
	}
	completedSec := time.Now().Unix()
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{
		"threadId": threadID,
		"turn": nativeTurn{
			ID:          turnID,
			Status:      "completed",
			CompletedAt: &completedSec,
		},
	})})
	completedSnap := awaitState(t, s, func(v api.Snapshot) bool { return v.Phase == "completed" })
	service.ObserveChat(completedSnap)

	liveItems := service.ChatSnapshot(0, "", "").Snapshot.Items
	if len(liveItems) != 3 {
		t.Fatalf("expected 3 live callback items, got %d: %+v", len(liveItems), liveItems)
	}
	if liveItems[0].Text != "我会核对原发布流水线、GitHub Latest 和三平台制品的状态。" ||
		liveItems[1].Text != "已完成三平台制品与签名清单核对，正在整理结论。" ||
		liveItems[2].Text != "Caelis Bot v0.29.0 已正式发布" {
		t.Fatalf("unexpected live order: %+v", liveItems)
	}
	origIDs := []string{liveItems[0].ID, liveItems[1].ID, liveItems[2].ID}
	if err := service.Shutdown(); err != nil {
		t.Fatal(err)
	}

	// 2. Restart against the same SQLite DB and replay Codex itemsView="summary"
	// (which omits commentary items and supplies integer-second CompletedAt).
	restarted := NewSession(s.opts)
	restarted.state.Connection = "ready"
	summaryTurn := nativeTurn{
		ID:          turnID,
		Status:      "completed",
		CompletedAt: &completedSec,
		Items: []nativeItem{
			{ID: "wake-user", Type: "userMessage", ClientID: wake.ID, Content: []nativeInput{{Type: "text", Text: wake.Text}}},
			{ID: "msg-final", Type: "agentMessage", Phase: "final_answer", Text: "Caelis Bot v0.29.0 已正式发布"},
		},
	}
	restarted.applyTurn(threadID, summaryTurn, true)
	restarted.state.Phase = "completed"
	restarted.update()

	reopenedService := backend.NewService(restarted, nil, nil, nil, nil)
	reopenedService.ConfigureChat(chatPath)
	// Wait for initial SQLite load before observing summary replay.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(reopenedService.ChatSnapshot(0, "", "").Snapshot.Items) == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	reopenedService.ObserveChat(restarted.Snapshot())
	// Duplicate summary replay must also remain idempotent.
	reopenedService.ObserveChat(restarted.Snapshot())

	afterReplay := reopenedService.ChatSnapshot(0, "", "").Snapshot.Items
	if len(afterReplay) != 3 {
		t.Fatalf("expected 3 items after summary replay, got %d: %+v", len(afterReplay), afterReplay)
	}
	for i := range 3 {
		if afterReplay[i].ID != origIDs[i] {
			t.Fatalf("summary replay broke callback turn order at [%d]: got %q (%q), want %q; full=%+v",
				i, afterReplay[i].ID, afterReplay[i].Text, origIDs[i], afterReplay)
		}
	}

	// 3. Subsequent real new user turn must stay AFTER the earlier callback turn
	// (never force earlier final messages to the end).
	const nextTurnID = "run-human-followup"
	restarted.applyTurn(threadID, nativeTurn{
		ID:     nextTurnID,
		Status: "completed",
		Items: []nativeItem{
			{ID: "human-q", Type: "userMessage", ClientID: "human-req-2", Content: []nativeInput{{Type: "text", Text: "好的，辛苦"}}},
			{ID: "human-p", Type: "agentMessage", Phase: "commentary", Text: "检查收尾状态。"},
			{ID: "human-a", Type: "agentMessage", Phase: "final_answer", Text: "一切正常。"},
		},
	}, false)
	restarted.update()
	reopenedService.ObserveChat(restarted.Snapshot())

	deadline = time.Now().Add(5 * time.Second)
	var withNext []api.Item
	for time.Now().Before(deadline) {
		withNext = reopenedService.ChatSnapshot(0, "", "").Snapshot.Items
		if len(withNext) == 6 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(withNext) != 6 {
		t.Fatalf("expected 6 items after follow-up turn, got %d: %+v", len(withNext), withNext)
	}
	wantTexts := []string{
		"我会核对原发布流水线、GitHub Latest 和三平台制品的状态。",
		"已完成三平台制品与签名清单核对，正在整理结论。",
		"Caelis Bot v0.29.0 已正式发布",
		"好的，辛苦",
		"检查收尾状态。",
		"一切正常。",
	}
	for i, want := range wantTexts {
		if withNext[i].Text != want {
			t.Fatalf("follow-up turn order mismatch at [%d]: got %q, want %q", i, withNext[i].Text, want)
		}
	}
	if err := reopenedService.Shutdown(); err != nil {
		t.Fatal(err)
	}

	// 4. Second reopen confirms SQLite persistence kept the exact order.
	finalService := backend.NewService(restarted, nil, nil, nil, nil)
	finalService.ConfigureChat(chatPath)
	defer finalService.Shutdown()
	deadline = time.Now().Add(5 * time.Second)
	var persisted []api.Item
	for time.Now().Before(deadline) {
		persisted = finalService.ChatSnapshot(0, "", "").Snapshot.Items
		if len(persisted) == 6 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(persisted) != 6 {
		t.Fatalf("expected 6 persisted items on reopen, got %d", len(persisted))
	}
	for i, want := range wantTexts {
		if persisted[i].Text != want {
			t.Fatalf("reopened persisted order mismatch at [%d]: got %q, want %q", i, persisted[i].Text, want)
		}
	}
}

func TestCodexApplyTurnRecoversOmittedProgressBeforeObservedFinal(t *testing.T) {
	s := NewSession(SessionOptions{})
	s.state.Connection = "ready"
	const threadID = "thread-native"
	const turnID = "turn-omitted-progress"
	s.binding.ThreadID = threadID

	// Final message observed first (e.g. progress notification was omitted).
	s.applyItem(threadID, turnID, nativeItem{ID: "msg-final", Type: "agentMessage", Phase: "final_answer", Text: "最终结果"}, true)
	completedSec := time.Now().Unix()
	s.applyTurn(threadID, nativeTurn{
		ID:          turnID,
		Status:      "completed",
		CompletedAt: &completedSec,
		Items: []nativeItem{
			{ID: "msg-progress", Type: "agentMessage", Phase: "commentary", Text: "前置进度"},
			{ID: "msg-final", Type: "agentMessage", Phase: "final_answer", Text: "最终结果"},
		},
	}, true)
	s.update()

	items := s.Snapshot().Items
	if len(items) != 2 || items[0].Text != "前置进度" || items[1].Text != "最终结果" {
		t.Fatalf("applyTurn did not preserve native turn item order: %+v", items)
	}
}

func TestCodexSameSecondNormalTurnSurvivesSummaryReplay(t *testing.T) {
	dir := t.TempDir()
	chatPath := filepath.Join(dir, "chat.sqlite")

	s := NewSession(SessionOptions{StateFile: filepath.Join(dir, "codex.json")})
	s.state.Connection = "ready"
	const threadID = "thread-native"
	const turnID = "turn-fast-same-second"
	s.binding.ThreadID = threadID

	for time.Now().Nanosecond() < 15_000_000 {
		time.Sleep(5 * time.Millisecond)
	}
	sec := time.Now().Unix()
	s.applyTurn(threadID, nativeTurn{
		ID:          turnID,
		Status:      "completed",
		CompletedAt: &sec,
		Items: []nativeItem{
			{ID: "u1", Type: "userMessage", ClientID: "req-fast-1", Content: []nativeInput{{Type: "text", Text: "快速确认一下"}}},
			{ID: "a1", Type: "agentMessage", Phase: "final_answer", Text: "已确认完成。"},
		},
	}, false)
	s.update()

	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureChat(chatPath)
	service.ObserveChat(s.Snapshot())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(service.ChatSnapshot(0, "", "").Snapshot.Items) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := service.Shutdown(); err != nil {
		t.Fatal(err)
	}

	restarted := NewSession(s.opts)
	restarted.state.Connection = "ready"
	restarted.binding.ThreadID = threadID
	restarted.applyTurn(threadID, nativeTurn{
		ID:          turnID,
		Status:      "completed",
		CompletedAt: &sec,
		Items: []nativeItem{
			{ID: "u1", Type: "userMessage", ClientID: "req-fast-1", Content: []nativeInput{{Type: "text", Text: "快速确认一下"}}},
			{ID: "a1", Type: "agentMessage", Phase: "final_answer", Text: "已确认完成。"},
		},
	}, true)
	restarted.update()

	reopened := backend.NewService(restarted, nil, nil, nil, nil)
	reopened.ConfigureChat(chatPath)
	defer reopened.Shutdown()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(reopened.ChatSnapshot(0, "", "").Snapshot.Items) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	reopened.ObserveChat(restarted.Snapshot())
	got := reopened.ChatSnapshot(0, "", "").Snapshot.Items
	if len(got) != 2 || got[0].Kind != "user" || got[1].Kind != "assistant" {
		t.Fatalf("same-second summary replay inverted user and assistant: %+v", got)
	}
}
