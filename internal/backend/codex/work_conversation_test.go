package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestWorkerConversationReadsNativeFullPagesAndOnlyCompletedMessages(t *testing.T) {
	s, fixture, _, manager := taskPair(t)
	sendSynthetic(t, s, "native-history-parent")
	task := newTask(t, manager, "native-message-history")
	s.mu.Lock()
	threadID := s.binding.Tasks[task.ID].Thread
	s.mu.Unlock()
	start, end, elapsed := int64(100), int64(163), int64(63_212)
	turns := make([]nativeTurn, 0, 22)
	for i := range 21 {
		turns = append(turns, nativeTurn{ID: fmt.Sprintf("turn-%02d", i), Status: "completed", Items: []nativeItem{
			{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: fmt.Sprintf("input %d", i)}}},
			{ID: "tool", Type: "commandExecution", Output: "private tool output"},
			{ID: "reply", Type: "agentMessage", Phase: "final_answer", Text: fmt.Sprintf("answer %d", i)},
		}})
	}
	turns[0].StartedAt, turns[0].CompletedAt, turns[0].DurationMS = &start, &end, &elapsed
	turns[20].StartedAt, turns[20].CompletedAt = &start, &end
	turns = append(turns, nativeTurn{ID: "active-turn", DurationMS: &elapsed, Status: "inProgress", Items: []nativeItem{
		{ID: "active-user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "follow up"}}},
		{ID: "complete-process", Type: "agentMessage", Status: "completed", Text: "process complete"},
		{ID: "partial", Type: "agentMessage", Status: "inProgress", Text: "partial secret"},
	}})
	fixture.mu.Lock()
	worker := fixture.workers[threadID]
	worker.Turns = turns
	fixture.workers[threadID] = worker
	fixture.mu.Unlock()
	fixture.emit(wireMessage{Method: "item/completed", Params: raw(map[string]any{"threadId": threadID, "turnId": "active-turn", "item": nativeItem{ID: "complete-process", Type: "agentMessage", Text: "process complete"}})})
	awaitState(t, s, func(api.Snapshot) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.binding.Tasks[task.ID].CompletedMessages[opaque("active-turn", "complete-process")]
	})
	data, err := os.ReadFile(s.opts.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	var restored binding
	if json.Unmarshal(data, &restored) != nil || !restored.Tasks[task.ID].CompletedMessages[opaque("active-turn", "complete-process")] {
		t.Fatal("native completed-item identity was not durable")
	}
	conversation, err := manager.ReadTaskConversation(testContext(t), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if conversation.Status != "working" || len(conversation.Messages) != 44 {
		t.Fatal("full FIFO history was not projected", conversation.Status, len(conversation.Messages))
	}
	if first := conversation.Messages[0]; first.Role != "user" || first.Text != "input 0" || first.ID == "" {
		t.Fatal("first original message missing", first)
	}
	if last := conversation.Messages[len(conversation.Messages)-1]; last.Role != "assistant" || last.Text != "process complete" {
		t.Fatal("completed process message missing", last)
	}
	if previous := conversation.Messages[len(conversation.Messages)-2]; previous.Role != "user" || previous.Text != "follow up" {
		t.Fatal("latest user message missing", previous)
	}
	for _, message := range conversation.Messages {
		if message.Text == "partial secret" || message.Text == "private tool output" {
			t.Fatal("unfinished or tool output leaked", message)
		}
	}
	if conversation.History != nil {
		t.Fatal("message-only reads must not include the workbench timeline")
	}
	for range 2 {
		workbench, err := manager.ReadTaskConversation(workerread.WithHistory(testContext(t)), task.ID)
		if err != nil || workbench.History == nil {
			t.Fatal("workbench history unavailable", err)
		}
		h := workbench.History
		if len(h.Items) != 66 || len(h.ElapsedMS) != 2 {
			t.Fatalf("expected both native pages and exactly two timed turns, got %d items, %d timings", len(h.Items), len(h.ElapsedMS))
		}
		if len(h.TurnStatuses) != 21 || h.TurnStatuses[opaque(threadID, "active-turn")] != "" {
			t.Fatalf("expected terminal outcomes across both pages only, got %#v", h.TurnStatuses)
		}
		for _, index := range []int{0, 20} {
			rows := h.Items[index*3 : index*3+3]
			key := opaque(threadID, turns[index].ID)
			tool := rows[1]
			if rows[0].TurnKey != key || tool.TurnKey != key || rows[2].TurnKey != key || h.TurnStatuses[key] != "completed" ||
				rows[0].HistoryID != workbench.Messages[index*2].ID || rows[2].HistoryID != workbench.Messages[index*2+1].ID ||
				tool.WorkerTool == nil || tool.Text != "private tool output" || rows[2].WorkerPhase != "final_answer" {
				t.Fatalf("historical input, activity and result lost their identity or order on turn %d", index)
			}
		}
		if h.ElapsedMS[h.Items[0].TurnKey] != elapsed || h.ElapsedMS[h.Items[60].TurnKey] != 63_000 {
			t.Fatal("authoritative duration or timestamp fallback was lost")
		}
	}
	if _, err := s.ReadWorkConversation(testContext(t), "foreign"); err == nil {
		t.Fatal("foreign task history was readable")
	}
}

func TestWorkerConversationRecoversHistoricalProgressWithoutLocalItemReceipts(t *testing.T) {
	s, fixture, _, manager := taskPair(t)
	sendSynthetic(t, s, "history-parent-without-markers")
	task := newTask(t, manager, "history-without-markers")
	s.mu.Lock()
	thread := s.binding.Tasks[task.ID].Thread
	s.binding.Tasks[task.ID].CompletedMessages = nil // pre-upgrade or missed event
	if err := s.save(); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	fixture.mu.Lock()
	worker := fixture.workers[thread]
	worker.Turns = []nativeTurn{
		{ID: "old-complete", Status: "completed", Items: []nativeItem{
			{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "start"}}},
			{ID: "progress", Type: "agentMessage", Phase: "commentary", Text: "finished progress"},
			{ID: "tool", Type: "commandExecution", Output: "private"},
			{ID: "final", Type: "agentMessage", Phase: "final_answer", Text: "finished result"},
		}},
		{ID: "steered", Status: "completed", Items: []nativeItem{
			{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "more"}}},
			{ID: "partial", Type: "agentMessage", Text: "interrupted prefix"},
			{ID: "steer-user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "steer"}}},
			{ID: "final", Type: "agentMessage", Text: "complete after steer"},
		}},
		{ID: "working", Status: "inProgress", Items: []nativeItem{
			{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "continue"}}},
			{ID: "done", Type: "agentMessage", Text: "finished while working"},
			{ID: "tool", Type: "commandExecution"},
			{ID: "stream", Type: "agentMessage", Text: "unfinished stream"},
		}},
	}
	fixture.workers[thread] = worker
	fixture.mu.Unlock()
	assertHistory := func() []api.TaskConversationMessage {
		t.Helper()
		messages, err := s.ReadWorkConversation(testContext(t), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"start", "finished progress", "finished result", "more", "steer", "complete after steer", "continue", "finished while working"}
		if len(messages) != len(want) {
			t.Fatalf("native history lost completed messages: %+v", messages)
		}
		for i, message := range messages {
			if message.Text != want[i] || message.ID == "" {
				t.Fatalf("message %d: %+v", i, message)
			}
		}
		return messages
	}
	before := assertHistory()
	resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureTasks(manager, nil); err != nil {
		t.Fatal(err)
	}
	listArgs, _ := json.Marshal(map[string]any{"request": map[string]any{"type": "read", "view": "history", "task": task.ID, "limit": 20}})
	list := resident.CallTool(t.Context(), "tasks", listArgs)
	if list.IsError {
		t.Fatal("Bot list could not read original native history", list)
	}
	listed := list.StructuredContent["data"].(map[string]any)["messages"].([]api.TaskConversationMessage)
	if len(listed) != len(before) || listed[1].ID != before[1].ID || listed[1].Text != "finished progress" {
		t.Fatal("Bot list dropped pre-upgrade progress", listed)
	}
	detailArgs, _ := json.Marshal(map[string]any{"request": map[string]any{"type": "read", "view": "history", "task": task.ID, "messageId": before[1].ID}})
	detail := resident.CallTool(t.Context(), "tasks", detailArgs)
	if detail.IsError || detail.StructuredContent["data"].(map[string]any)["message"].(api.TaskConversationMessage).Text != "finished progress" {
		t.Fatal("Bot messageId detail dropped pre-upgrade progress", detail)
	}
	data, err := os.ReadFile(s.opts.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	var restored binding
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.binding = restored
	s.mu.Unlock()
	after := assertHistory()
	for i := range before {
		if before[i].ID != after[i].ID {
			t.Fatal("restart changed native message identity", i)
		}
	}
}

func TestWorkerHistoryPageRetainsOriginalCodexText(t *testing.T) {
	s, fixture, _, manager := taskPair(t)
	sendSynthetic(t, s, "paged-history-parent")
	task := newTask(t, manager, "paged-worker-history")
	s.mu.Lock()
	thread := s.binding.Tasks[task.ID].Thread
	s.mu.Unlock()
	longText := strings.Repeat("完整正文 alphabet ", 12000)
	var turns []nativeTurn
	for i := range 17 {
		turns = append(turns, nativeTurn{ID: fmt.Sprintf("turn-%02d", i), Status: "completed", Items: []nativeItem{
			{ID: "input", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: fmt.Sprintf("input %02d %s", i, longText)}}},
			{ID: "progress", Type: "agentMessage", Phase: "commentary", Text: "progress"},
			{ID: "steer", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "steer"}}},
			{ID: "result", Type: "agentMessage", Phase: "final_answer", Text: fmt.Sprintf("result %02d %s", i, longText)},
		}})
	}
	fixture.mu.Lock()
	worker := fixture.workers[thread]
	worker.Turns = turns
	fixture.workers[thread] = worker
	fixture.mu.Unlock()
	for _, cursor := range []string{"", "8", "16"} {
		out, err := manager.ReadTaskConversation(workerread.WithPage(testContext(t), cursor), task.ID)
		if err != nil || len(out.Messages) != 0 || out.History == nil || !out.History.Paged {
			t.Fatal("workbench did not use Codex's native cursor", cursor, err)
		}
		first, last, next := 9, 16, "8"
		if cursor == "8" {
			first, last, next = 1, 8, "16"
		} else if cursor == "16" {
			first, last, next = 0, 0, ""
		}
		rows := out.History.Items
		if out.History.Before != next || len(rows) != (last-first+1)*4 {
			t.Fatal("unexpected Codex page boundary", cursor, out.History.Before, len(rows))
		}
		for i := first; i <= last; i++ {
			offset := (i - first) * 4
			if rows[offset].Text != fmt.Sprintf("input %02d %s", i, longText) ||
				rows[offset+1].Text != "progress" || rows[offset+2].Text != "steer" ||
				rows[offset+3].Text != fmt.Sprintf("result %02d %s", i, longText) {
				t.Fatal("Codex history clipped or reordered an authored message", i)
			}
		}
	}
}

func TestCodexDeliverableUsesAllFinalBlocksOnlyFromOriginalTurn(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "result-parent")
	task := newTask(t, manager, "result-input")
	s.mu.Lock()
	thread, turn := s.binding.Tasks[task.ID].Thread, s.binding.Tasks[task.ID].Run
	s.mu.Unlock()
	f.mu.Lock()
	w := f.workers[thread]
	w.Status.Type = "idle"
	w.Turns = []nativeTurn{
		{ID: "old", Status: "completed", Items: []nativeItem{{ID: "old", Type: "agentMessage", Phase: "final_answer", Text: "old result"}}},
		{ID: turn, Status: "completed", Items: []nativeItem{
			{ID: "part1", Type: "agentMessage", Phase: "final_answer", Text: "one"},
			{ID: "progress", Type: "agentMessage", Phase: "commentary", Text: "progress"},
			{ID: "part2", Type: "agentMessage", Phase: "final_answer", Text: "two"},
			{ID: "question", Type: "agentMessage", Phase: "final_answer", Delivery: "async", Text: "pending"},
		}},
	}
	f.workers[thread] = w
	f.mu.Unlock()
	read := &workerread.Scope{ResultOnly: true}
	got, err := manager.ReadTaskConversation(workerread.WithScope(t.Context(), read), task.ID)
	if err != nil || len(got.Messages) != 2 || got.Messages[0].Text != "one" || got.Messages[1].Text != "two" || got.History != nil || read.ResultFingerprint == "" {
		t.Fatal(got, err)
	}
}

func TestModelWorkerHistorySize(t *testing.T) {
	s, f, _, m := taskPair(t)
	sendSynthetic(t, s, "size-parent")
	task := newTask(t, m, "size-worker")
	resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resident.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	thread, run := s.binding.Tasks[task.ID].Thread, s.binding.Tasks[task.ID].Run
	s.mu.Unlock()
	old := nativeTurn{ID: "old", Status: "completed", Items: []nativeItem{{ID: "a", Type: "agentMessage", Phase: "final_answer", Text: "prior"}}}
	final := nativeTurn{ID: run, Status: "completed", Items: []nativeItem{
		{ID: "prompt", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "start"}}},
		{ID: "extra", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "supplement"}}},
		{ID: "b", Type: "agentMessage", Phase: "final_answer", Text: "current"}}}
	var single, advance atomic.Bool
	f.mu.Lock()
	w := f.workers[thread]
	w.Status.Type = "idle"
	w.Turns = []nativeTurn{old, final}
	f.workers[thread] = w
	prev := f.handle
	f.handle = func(msg wireMessage) (any, bool) {
		var p struct {
			ThreadID, ItemsView, Cursor, SortDirection string
			Limit                                      int
		}
		_ = json.Unmarshal(msg.Params, &p)
		if msg.Method != "thread/turns/list" || p.ThreadID != thread || p.ItemsView != "full" {
			return prev(msg)
		}
		if p.SortDirection != "asc" {
			t.Errorf("direction %s", p.SortDirection)
		}
		switch p.Cursor {
		case "":
			return turnPage{Data: []nativeTurn{old}, NextCursor: "same"}, true
		case "same":
			if p.Limit > 10 || single.Load() {
				return map[string]any{"padding": strings.Repeat("x", 8<<20)}, true
			}
			if advance.Load() {
				s.mu.Lock()
				s.binding.Tasks[task.ID].Run = "next-run"
				s.mu.Unlock()
			}
			return turnPage{Data: []nativeTurn{final}}, true
		default:
			t.Errorf("cursor %q", p.Cursor)
			return turnPage{}, true
		}
	}
	f.mu.Unlock()
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turn": final})})
	awaitState(t, s, func(api.Snapshot) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.childTerminals[opaque(thread, run)]
	})
	call := func(view string) api.ToolResult {
		q := map[string]any{"type": "read", "task": task.ID}
		if view != "" {
			q["view"] = view
		}
		return resident.CallTool(t.Context(), "tasks", raw(map[string]any{"request": q}))
	}
	for _, view := range []string{"", "result", "history"} {
		out := call(view)
		data, _ := out.StructuredContent["data"].(map[string]any)
		msgs, _ := data["messages"].([]api.TaskConversationMessage)
		if view == "history" {
			if len(msgs) != 4 || msgs[0].Text != "prior" || msgs[1].Text != "start" || msgs[2].Text != "supplement" || msgs[3].Text != "current" {
				t.Errorf("history: %v", out.StructuredContent)
			}
		} else if data["verified"] != true || len(msgs) != 1 || msgs[0].Text != "current" {
			t.Errorf("result: %v", out.StructuredContent)
		}
	}
	single.Store(true)
	for _, view := range []string{"result", "history"} {
		out := call(view)
		if !out.IsError || !strings.Contains(fmt.Sprint(out.StructuredContent), "native_history_too_large") || strings.Contains(fmt.Sprint(out.StructuredContent), "reconnect") {
			t.Errorf("single: %v", out.StructuredContent)
		}
	}
	if out := call("status"); out.IsError {
		t.Fatal(out)
	}
	single.Store(false)
	advance.Store(true)
	if out := call("result"); !out.IsError || out.OnDelivery != nil || !strings.Contains(fmt.Sprint(out.StructuredContent), "native_history_unreadable") {
		t.Fatal("accepted stale result across execution change", out.StructuredContent)
	}
}
