package codex

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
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
		command("check", "test -f src/report.ts"),
		message("answer", "final_answer", "报告现在统一输出 UTC，跨时区测试已通过。"),
	}
	rows[3].CommandActions = []commandAction{{Type: "read", Path: "src/report.ts"}}
	rows[3].Output = "export function formatReport(date: Date) { … }"
	rows[4].CommandActions = []commandAction{{Type: "search", Path: "tests/timezone.spec.ts"}}
	exitOK := 0
	rows[9].ExitCode = &exitOK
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
			seen.Output = "" // This fixture sends aggregate output only on completion.
			emit("item/started", map[string]any{"item": seen})
			if item.Type == "fileChange" || item.ID == "check" {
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
	waitForOutput("read", rows[3].Output)
	running := observe()
	late := "已找到 3 个时区用例"
	emit("item/commandExecution/outputDelta", map[string]any{"itemId": "find", "delta": late})
	waitForOutput("find", late)
	rows[8].Output = initial + " ✓ UTC\n ✓ Asia/Shanghai\n ✓ America/Los_Angeles\n\n Test Files  1 passed\n      Tests  3 passed"
	testDone := rows[8]
	testDone.Status = "completed"
	emit("item/completed", map[string]any{"item": testDone})
	waitForOutput("test", testDone.Output)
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
	order(running, rows[:len(rows)-1])
	order(updated, rows[:len(rows)-1])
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
	rows[4].Output = late + "\n已扫描 1 个文件" // Canonical output arrives with the turn completion.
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
	if len(reopened.Items) != len(firstTurn.Items)+len(rows) || reopened.Items[3].Kind != "reasoningSummary" ||
		reopened.Items[3].Text != rows[1].Summary[0] ||
		reopened.Items[len(reopened.Items)-1].WorkerPhase != "final_answer" {
		t.Fatal("reopened timeline lost the public summary or final answer")
	}
	checkOutput := func(stage string, state api.WorkObservation, row nativeItem) {
		t.Helper()
		index := slices.IndexFunc(state.Items, func(item api.Item) bool { return item.ID == opaque(thread, run, row.ID) })
		if index < 0 || state.Items[index].Text != row.Output || state.Items[index].Status != "completed" {
			t.Errorf("%s %s did not retain exactly the completed command output %q (row %d)", stage, row.ID, row.Output, index)
		}
	}
	checkOutput("running", running, rows[3])
	checkOutput("running", running, rows[9])
	checkOutput("updated", updated, rows[8])
	for _, row := range []nativeItem{rows[3], rows[4], rows[8], rows[9]} {
		checkOutput("finished", finished, row)
		checkOutput("reopened", reopened, row)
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

// Replay the relationship between a steer, a final and post-turn command
// completions. The fixture uses invented IDs, input and command output.
func TestWorkerTimelineReplaysPostFinalItemsAndUpdatesOriginalTool(t *testing.T) {
	s, fixture, _, manager := taskPair(t)
	sendSynthetic(t, s, "native-order-parent")
	task := newTask(t, manager, "native-order")
	thread, first := workerNativeTarget(t, s, task.ID)
	user := func(id, text string) nativeItem {
		return nativeItem{ID: id, Type: "userMessage", Content: []nativeInput{{Type: "text", Text: text}}}
	}
	itemEvent := func(run, method string, item nativeItem) {
		fixture.emit(wireMessage{Method: method, Params: raw(map[string]any{"threadId": thread, "turnId": run, "item": item})})
	}
	firstItems := []nativeItem{
		user("user", "Prepare the fixture report"),
		{ID: "run", Type: "commandExecution", Command: "fixture-check", Status: "inProgress"},
		user("steer", "Use UTC"),
		{ID: "commentary", Type: "agentMessage", Phase: "commentary", Text: "Checking dates"},
		{ID: "final", Type: "agentMessage", Phase: "final_answer", Text: "Report ready"},
	}
	for i, item := range firstItems {
		method := "item/completed"
		if i == 1 {
			method = "item/started"
		}
		itemEvent(first, method, item)
	}
	duration := int64(63_000)
	firstTurn := nativeTurn{ID: first, Status: "completed", DurationMS: &duration, Items: firstItems}
	fixture.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turnId": first, "turn": firstTurn})})
	late := nativeItem{ID: "cleanup", Type: "commandExecution", Command: "fixture-cleanup", Output: "finished after the turn", Status: "failed"}
	itemEvent(first, "item/completed", late)
	firstTurn.Items = append(firstTurn.Items, late)
	fixture.mu.Lock()
	threadSnapshot := fixture.workers[thread]
	threadSnapshot.Turns = []nativeTurn{firstTurn}
	threadSnapshot.Status.Type = "idle"
	fixture.workers[thread] = threadSnapshot
	fixture.mu.Unlock()
	awaitState(t, s, func(api.Snapshot) bool {
		v, _ := s.ObserveWork(t.Context(), task.ID)
		return v.State.Task.Status == "completed" && slices.ContainsFunc(v.Items, func(row api.Item) bool {
			return row.ID == opaque(thread, first, late.ID)
		})
	})
	if _, err := s.SendWork(t.Context(), api.TaskMessage{ID: task.ID, RequestID: "next-fixture", Prompt: "Check the second report"}); err != nil {
		t.Fatal(err)
	}
	_, second := workerNativeTarget(t, s, task.ID)
	next := user("user", "Check the second report") // Same native item ID, distinct turn.
	itemEvent(second, "item/completed", next)
	updated := firstItems[1]
	updated.Status, updated.Output = "completed", "result for the original invocation"
	itemEvent(first, "item/completed", updated)
	want := []string{}
	for _, item := range firstTurn.Items {
		want = append(want, opaque(thread, first, item.ID))
	}
	want = append(want, opaque(thread, second, next.ID))
	assertOrder := func(rows []api.Item) {
		t.Helper()
		keys := make([]string, len(rows))
		for i, row := range rows {
			keys[i] = row.ID
		}
		if !slices.Equal(keys, want) || rows[1].Text != updated.Output || rows[5].TurnKey != rows[4].TurnKey || rows[5].TurnKey == rows[6].TurnKey {
			t.Fatal("original tool result, turn ownership or item sequence changed", keys)
		}
	}
	awaitState(t, s, func(api.Snapshot) bool {
		v, _ := s.ObserveWork(t.Context(), task.ID)
		return len(v.Items) == len(want) && v.Items[1].Text == updated.Output
	})
	live, err := s.ObserveWork(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(live.Items)

	fixture.mu.Lock()
	firstTurn.Items[1] = updated
	threadSnapshot = fixture.workers[thread]
	threadSnapshot.Turns = []nativeTurn{firstTurn, {ID: second, Status: "inProgress", Items: []nativeItem{next}}}
	fixture.workers[thread] = threadSnapshot
	fixture.mu.Unlock()
	s.mu.Lock()
	delete(s.workItems, task.ID)
	s.mu.Unlock()
	replayed, err := manager.ReadTaskConversation(workerread.WithHistory(t.Context()), task.ID)
	if err != nil || replayed.History == nil {
		t.Fatal("native history unavailable after reopen", err)
	}
	assertOrder(replayed.History.Items)
	if replayed.History.ElapsedMS[opaque(thread, first)] != duration {
		t.Fatal("the native turn's elapsed time was lost")
	}
}
