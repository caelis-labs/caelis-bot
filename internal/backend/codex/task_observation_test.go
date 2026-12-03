package codex

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestHumanWorkerTurnAndItemResultAreObservedWithoutPolling(t *testing.T) {
	s, f, _, m := taskPair(t)
	sendSynthetic(t, s, "task-parent-human")
	v := newTask(t, m, "task-human-shared")
	finishTask(s, f, v.ID, "completed")
	awaitState(t, s, func(api.Snapshot) bool { return s.WorkStates()[0].Task.Status == "completed" })
	s.mu.Lock()
	thread := s.binding.Tasks[v.ID].Thread
	oldRun := s.binding.Tasks[v.ID].Run
	s.mu.Unlock()
	var reads atomic.Int32
	f.mu.Lock()
	previous := f.handle
	f.handle = func(msg wireMessage) (any, bool) {
		if msg.Method == "thread/read" {
			reads.Add(1)
		}
		return previous(msg)
	}
	f.mu.Unlock()
	f.emit(wireMessage{Method: "turn/started", Params: raw(map[string]any{"threadId": thread, "turn": nativeTurn{ID: "human-run", Status: "inProgress"}})})
	awaitState(t, s, func(api.Snapshot) bool { return s.WorkStates()[0].Task.Status == "working" })
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{"threadId": thread, "turnId": "human-run", "item": nativeItem{ID: "human-answer", Type: "agentMessage", Text: "Result from terminal turn"}})})
	// Standard terminal notifications need not repeat their already emitted items.
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turn": nativeTurn{ID: "human-run", Status: "completed"}})})
	awaitState(t, s, func(api.Snapshot) bool {
		return s.WorkStates()[0].Task.Result == "Result from terminal turn" && s.WorkStates()[0].Task.Status == "completed"
	})
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turn": nativeTurn{ID: oldRun, Status: "completed"}})})
	// Let a snapshot observer witness a subsequent ordered event before asserting.
	f.emit(wireMessage{Method: "turn/started", Params: raw(map[string]any{"threadId": thread, "turn": nativeTurn{ID: "next-human-run", Status: "inProgress"}})})
	awaitState(t, s, func(api.Snapshot) bool { return s.WorkStates()[0].Task.Status == "working" })
	ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
	defer cancel()
	_, _ = s.WaitSnapshot(ctx, s.Snapshot().Revision) // Longer than the removed 350ms polling interval.
	if reads.Load() != 0 {
		t.Fatal("background worker was polled")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.binding.Tasks[v.ID].Run != "next-human-run" || s.binding.Tasks[v.ID].View.Result != "" {
		t.Fatal("new turn rewound or retained an old result")
	}
}

func TestWorkerAsyncQuestionItemAndTurnSummaryKeepNativeIdentity(t *testing.T) {
	s, f, _, m := taskPair(t)
	sendSynthetic(t, s, "task-parent-async")
	v := newTask(t, m, "task-async")
	s.mu.Lock()
	thread, run := s.binding.Tasks[v.ID].Thread, s.binding.Tasks[v.ID].Run
	s.mu.Unlock()
	f.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{
		"threadId": thread, "turnId": run,
		"item": map[string]any{"id": "native-question-1", "type": "agentMessage", "delivery": "async", "text": "请选择甲或乙", "questions": []map[string]any{{"title": "选择", "options": []string{"甲", "乙"}}}},
	})})
	awaitState(t, s, func(api.Snapshot) bool {
		states := s.WorkStates()
		return len(states) == 1 && len(states[0].AsyncQuestions) == 1
	})
	first := s.WorkStates()[0]
	if first.Task.Result != "" || first.AsyncQuestions[0].AsyncCallID != "native-question-1" || first.AsyncQuestions[0].AsyncQuestions[0].Options[1] != "乙" {
		t.Fatal("native Worker question was flattened into result", first)
	}
	// Missed item notifications are recovered from the authoritative turn body.
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{
		"threadId": thread, "turn": map[string]any{"id": run, "status": "completed", "items": []map[string]any{
			{"id": "native-question-2", "type": "agentMessage", "delivery": "async", "questions": []map[string]any{{"title": "补充说明", "options": []string{}}}},
		}},
	})})
	awaitState(t, s, func(api.Snapshot) bool { return len(s.WorkStates()[0].AsyncQuestions) == 2 })
	// Replying to field one starts a continuation turn. Field two still belongs
	// to the original async item and must remain visible to the owner.
	s.mu.Lock()
	s.binding.Tasks[v.ID].Run = "answer-continuation"
	s.mu.Unlock()
	if questions := s.WorkStates()[0].AsyncQuestions; len(questions) != 2 || questions[0].AsyncCallID == "" || questions[1].AsyncCallID == "" {
		t.Fatalf("continuation hid original async fields: %+v", questions)
	}
	if got := s.WorkStates()[0].Task.Result; got != "" {
		t.Fatal("async question became Worker result", got)
	}
}

func TestDispatchReceiptCannotRewindEarlyCompletionOrHumanTurn(t *testing.T) {
	s := NewSession(SessionOptions{})
	s.resetProjection()
	task := &taskRecord{Thread: "owned", Pending: "request-one", View: api.Task{Status: "unknown"}, Requests: map[string]taskReceipt{"request-one": {Outcome: "unknown"}}}
	s.observeTaskTurn(task, nativeTurn{ID: "bot-turn", Status: "inProgress"})
	task.View.Result = "early streamed result"
	s.observeTaskTurn(task, nativeTurn{ID: "bot-turn", Status: "completed"})
	s.childTerminals[opaque("owned", "bot-turn")] = true
	if _, err := s.taskSendResult(task, "request-one", nativeTurn{ID: "bot-turn", Status: "inProgress"}, nil); err != nil {
		t.Fatal(err)
	}
	if task.View.Status != "completed" || task.View.Result != "early streamed result" || task.Pending != "" {
		t.Fatal("early result lost", task)
	}
	s.observeTaskTurn(task, nativeTurn{ID: "human-turn", Status: "inProgress"})
	if _, err := s.taskSendResult(task, "request-one", nativeTurn{ID: "bot-turn", Status: "inProgress"}, nil); err != nil {
		t.Fatal(err)
	}
	if task.Run != "human-turn" || task.View.Status != "working" || task.View.Result != "" {
		t.Fatal("late receipt rewound user turn")
	}
}

func TestWorkerActivityUsesNativeTimeOnRecovery(t *testing.T) {
	s := NewSession(SessionOptions{})
	defer s.cancelLife()
	started, ended := int64(1760000000), int64(1760000060)
	record := &taskRecord{Thread: "original-thread", Run: "original-run", View: api.Task{Status: "working"}}
	s.observeLatestTaskTurn(record, nativeTurn{ID: record.Run, Status: "completed", StartedAt: &started, CompletedAt: &ended})
	if record.LastActivityAt != ended*1000 {
		t.Fatalf("recovered completion: got %d, want %d", record.LastActivityAt, ended*1000)
	}
	s.observeLatestTaskTurn(record, nativeTurn{ID: record.Run, Status: "completed"})
	if record.LastActivityAt != ended*1000 {
		t.Fatal("timeless read advanced completion activity")
	}
	next := ended + 86400
	s.observeLatestTaskTurn(record, nativeTurn{ID: "later-run", Status: "inProgress", StartedAt: &next})
	if record.LastActivityAt != next*1000 {
		t.Fatal("recovered continuation kept the previous run's activity")
	}
	late := next + 1
	s.observeTaskTurn(record, nativeTurn{ID: "original-run", Status: "completed", CompletedAt: &late})
	if record.LastActivityAt != next*1000 {
		t.Fatal("superseded run advanced current activity")
	}
}
