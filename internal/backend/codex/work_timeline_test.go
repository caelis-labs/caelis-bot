package codex

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkerTimelineNativeOrderAndHistory(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "timeline-parent")
	task := newTask(t, manager, "timeline-first")
	thread, first := workerNativeTarget(t, s, task.ID)
	input := func(text string) nativeItem {
		return nativeItem{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: text}}}
	}
	firstTurn := nativeTurn{ID: first, Status: "completed", Items: []nativeItem{
		input("先确认报告的时间格式。"),
		{ID: "first-answer", Type: "agentMessage", Phase: "final_answer", Text: "目前报告使用系统时区。"},
	}}
	publish := func(turn nativeTurn, all []nativeTurn) {
		f.mu.Lock()
		history := f.workers[thread]
		history.Turns = all
		history.Status.Type = "idle"
		f.workers[thread] = history
		f.mu.Unlock()
		f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turnId": turn.ID, "turn": turn})})
		awaitState(t, s, func(api.Snapshot) bool {
			v, _ := s.ObserveWork(t.Context(), task.ID)
			return v.State.Task.Status == "completed"
		})
	}
	publish(firstTurn, []nativeTurn{firstTurn})
	if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: task.ID, RequestID: "timeline-second", Prompt: "改为 UTC，补跨时区测试。"}); err != nil {
		t.Fatal(err)
	}
	_, run := workerNativeTarget(t, s, task.ID)
	message := func(id, phase, text string) nativeItem {
		return nativeItem{ID: id, Type: "agentMessage", Phase: phase, Text: text}
	}
	summary := func(id, text string) nativeItem {
		return nativeItem{ID: id, Type: "reasoning", Summary: []string{text}}
	}
	command := func(id, command string) nativeItem {
		return nativeItem{ID: id, Type: "commandExecution", Command: command, Status: "inProgress"}
	}
	rows := []nativeItem{
		input("改为 UTC，补跨时区测试。"),
		summary("summary-one", "先定位本地时区转换，再验证夏令时边界。"),
		message("report-one", "commentary", "我先读时间格式器，并检查现有测试。"),
		command("read", "sed -n '1,80p' report.ts"),
		command("find", "rg -n timezone tests"),
		summary("summary-two", "文件读取已确认，保留原字段，只改时间的表示。"),
		message("report-two", "commentary", "格式器已切换到 UTC，接下来运行跨时区测试。"),
		{ID: "patch", Type: "fileChange", Changes: []nativeChange{{Path: "src/report.ts", Diff: "@@ -14,2 +14,2 @@\n-const time = date.toLocaleString();\n+const time = date.toISOString();"}}},
		command("test", "npm test -- timezone"),
		message("answer", "final_answer", "报告现在统一输出 UTC，跨时区测试已通过。"),
	}
	rows[3].CommandActions = []commandAction{{Type: "read", Path: "src/report.ts"}}
	rows[3].Output = "export function formatReport(date: Date) { … }"
	rows[4].CommandActions = []commandAction{{Type: "search", Path: "tests/timezone.spec.ts"}}
	emit := func(method string, params map[string]any) {
		params["threadId"], params["turnId"] = thread, run
		f.emit(wireMessage{Method: method, Params: raw(params)})
	}
	for _, item := range rows[:len(rows)-1] {
		seen := item
		switch item.Type {
		case "reasoning":
			if item.ID == "summary-two" {
				read := rows[3]
				read.Status = "completed"
				emit("item/completed", map[string]any{"item": read})
			}
			seen.Summary = nil
			emit("item/started", map[string]any{"item": seen})
			emit("item/reasoning/textDelta", map[string]any{"itemId": item.ID, "delta": "REDACTED_RAW_REASONING"})
			emit("item/reasoning/summaryTextDelta", map[string]any{"itemId": item.ID, "summaryIndex": 0, "delta": item.Summary[0]})
		case "commandExecution", "fileChange":
			emit("item/started", map[string]any{"item": seen})
			if item.Type == "fileChange" {
				seen.Status = "completed"
				emit("item/completed", map[string]any{"item": seen})
			}
		default:
			emit("item/completed", map[string]any{"item": seen})
		}
	}
	observe := func() api.WorkObservation {
		result, err := s.ObserveWork(t.Context(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	waitForOutput := func(id, output string) {
		awaitState(t, s, func(api.Snapshot) bool {
			return slices.ContainsFunc(observe().Items, func(item api.Item) bool {
				return item.ID == opaque(thread, run, id) && item.Text == output
			})
		})
	}
	initial := " RUN  tests/timezone.spec.ts\n"
	emit("item/commandExecution/outputDelta", map[string]any{"itemId": "test", "delta": initial})
	waitForOutput("test", initial)
	running := observe()
	late := "已找到 3 个时区用例"
	emit("item/commandExecution/outputDelta", map[string]any{"itemId": "find", "delta": late})
	waitForOutput("find", late)
	updated := observe()

	order := func(got api.WorkObservation, want []nativeItem) {
		t.Helper()
		var actual, ids []string
		for _, row := range got.Items {
			if row.TurnKey == opaque(thread, run) {
				actual = append(actual, row.ID)
			}
		}
		for _, row := range want {
			ids = append(ids, opaque(thread, run, row.ID))
		}
		if !slices.Equal(actual, ids) {
			t.Fatalf("native order changed: %v != %v", actual, ids)
		}
	}
	order(running, rows[:9])
	order(updated, rows[:9])
	if running.Items[3].Text != rows[1].Summary[0] || running.Items[7].Text != rows[5].Summary[0] {
		t.Fatal("public summaries were missing from the live ordered observation")
	}
	if running.Items[5].Status != "completed" || running.Items[6].Status != "inProgress" ||
		running.Items[9].Status != "completed" || running.Items[10].Status != "inProgress" {
		t.Fatal("concurrent and completed calls did not retain distinct statuses")
	}
	for i := range rows {
		switch rows[i].Type {
		case "commandExecution", "fileChange":
			rows[i].Status = "completed"
		}
	}
	rows[4].Output = late
	rows[8].Output = initial + " ✓ UTC\n ✓ Asia/Shanghai\n ✓ America/Los_Angeles\n\n Test Files  1 passed\n      Tests  3 passed"
	var decoded nativeItem
	if err := json.Unmarshal(raw(rows[4]), &decoded); err != nil || decoded.Output != late {
		t.Fatalf("native output decoded as %q, %v", decoded.Output, err)
	}
	finalTurn := nativeTurn{ID: run, Status: "completed", Items: rows}
	publish(finalTurn, []nativeTurn{firstTurn, finalTurn})
	finished := observe()
	order(finished, rows)

	// Clear the connection's transient view as on a fresh host; only the
	// original persisted thread's full native history can reconstruct it.
	s.mu.Lock()
	delete(s.workItems, task.ID)
	s.mu.Unlock()
	messages, err := s.ReadWorkConversation(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	reopened := observe()
	order(reopened, rows)
	if len(reopened.Items) != 12 || reopened.Items[3].Kind != "reasoningSummary" ||
		reopened.Items[3].Text != rows[1].Summary[0] || reopened.Items[6].Text != late ||
		reopened.Items[len(reopened.Items)-1].WorkerPhase != "final_answer" {
		t.Fatalf("reopened output=%q finished=%q native=%q", reopened.Items[6].Text, finished.Items[6].Text, rows[4].Output)
	}
	if slices.ContainsFunc(updated.Items, func(item api.Item) bool { return item.Text == "REDACTED_RAW_REASONING" }) {
		t.Fatal("private reasoning reached Worker observation")
	}
	if path := os.Getenv("CAELIS_WORKER_TIMELINE_CAPTURE"); path != "" {
		data, err := json.MarshalIndent(map[string]any{"running": running.Items, "updated": updated.Items,
			"finished": finished.Items, "reopened": reopened.Items, "messages": messages,
			"activeTurnKey": opaque(thread, run)}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
