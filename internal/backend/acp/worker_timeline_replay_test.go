package acp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

// Generate raw ACP notifications and project them through the original session.
// BOT_WORKER_TIMELINE_REPLAY writes a disposable copy for renderer acceptance.
func TestWorkerLongToolTimelineReplay(t *testing.T) {
	type frame struct {
		Name         string                    `json:"name"`
		ThroughEvent int                       `json:"throughEvent"`
		Observation  api.WorkerTaskObservation `json:"observation"`
		Conversation api.TaskConversation      `json:"conversation"`
	}
	replay := struct {
		Events []json.RawMessage `json:"events"`
		Frames []frame           `json:"frames"`
	}{}
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, true)
	const id = "fixture-long-tools"
	s := &session{path: filepath.Join(options.Directory, "acp-workers", id+".json"), savedSession: savedSession{
		Version: 1, Session: id, Workspace: options.Directory, Task: api.Task{ID: id, Status: "running", Title: "Worker 工具记录回放"},
		Operations: map[string]operation{},
	}}
	current := &turn{id: "fixture-turn", request: "fixture-prompt", user: api.Item{
		ID: "fixture-input", Kind: "user", Text: "请核对仓库并验证核心 Go 包。",
	}}
	c := &connection{engine: e, session: s, id: id}
	s.active, s.connection = current, c
	e.workers[id] = s

	notify := func(update map[string]any) {
		t.Helper()
		params, err := json.Marshal(map[string]any{"sessionId": id, "update": update})
		if err != nil {
			t.Fatal(err)
		}
		var notification wire.SessionNotification
		if err := json.Unmarshal(params, &notification); err != nil {
			t.Fatal(err)
		}
		replay.Events = append(replay.Events, json.RawMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":%s}`, params)))
		if err := c.SessionUpdate(t.Context(), notification); err != nil {
			t.Fatal(err)
		}
	}
	text := func(value string) map[string]any { return map[string]any{"type": "text", "text": value} }
	message := func(id, value string) {
		notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": text(value)})
	}
	startTool := func(id, kind, title string) {
		event := map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "kind": kind, "title": title, "status": "in_progress"}
		if kind == "read" {
			event["locations"] = []any{map[string]string{"path": filepath.Join(options.Directory, title)}}
		}
		notify(event)
	}
	updateTool := func(id, status string, bytes int) {
		update := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": status}
		if bytes > 0 {
			update["content"] = []any{map[string]any{"type": "content", "content": text(strings.Repeat("x", bytes))}}
		}
		notify(update)
	}
	capture := func(name string, active bool) {
		t.Helper()
		view, err := e.ObserveWork(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		read := workerread.WithHistory(t.Context())
		messages, err := e.ReadWorkConversation(read, id)
		if err != nil {
			t.Fatal(err)
		}
		turnKey := ""
		if active {
			turnKey = current.id
		}
		replay.Frames = append(replay.Frames, frame{
			Name: name, ThroughEvent: len(replay.Events),
			Observation:  api.WorkerTaskObservation{Task: view.State.Task, Revision: view.Revision, Items: view.Items, ActiveTurnKey: turnKey},
			Conversation: api.TaskConversation{Status: view.State.Task.Status, Messages: messages, History: workerread.History(read)},
		})
	}

	earlier := &turn{id: "fixture-earlier", request: "fixture-earlier-input", user: api.Item{
		ID: "fixture-earlier-input", Kind: "user", Text: "先读取工程配置。",
	}}
	s.LastReceipt = api.Receipt{}
	s.active = earlier
	e.accept(s, earlier)
	for i, path := range []string{"go.mod", "README.md", "internal/worker/history.go", "go.mod"} {
		// Include repeated file reads without counting a file twice in the summary.
		toolID := fmt.Sprintf("read-%d", i)
		startTool(toolID, "read", path)
		updateTool(toolID, "completed", 0)
	}
	message("earlier-final", "已核对工程配置。")
	s.Items[len(s.Items)-1].Status = "completed"
	s.LastReceipt = api.Receipt{}
	s.active = current
	e.accept(s, current)

	message("clone", "正在克隆仓库并核对文件。")
	capture("initial-history", true)
	kinds := []string{"execute", "read", "search", "edit"}
	for i := 0; i < 110; i++ {
		toolID := fmt.Sprintf("clone-%03d", i)
		kind := kinds[i%len(kinds)]
		titles := []string{"git clone fixture worktree", "internal/worker/history.go", "worker transcript", "internal/worker/history.go"}
		startTool(toolID, kind, titles[i%len(titles)])
		updateTool(toolID, "completed", 3450)
		if i == 69 {
			capture("first-window", true)
		}
	}
	message("test", "正在运行核心 Go 包的 -race 单元测试。")
	for i := 0; i < 34; i++ {
		toolID := fmt.Sprintf("go-%03d", i)
		startTool(toolID, "execute", "go test -race ./internal/worker/...")
		status := "completed"
		if i == 33 {
			status = "in_progress"
		}
		updateTool(toolID, status, 10)
	}
	capture("both-groups", true)

	// These are updates to the same original IDs, with no new invocation.
	// The larger payloads push older rows out of a 512 KiB renderer cache.
	for i := 0; i < 34; i++ {
		updateTool(fmt.Sprintf("go-%03d", i), "completed", 3340)
	}
	capture("status-and-output-updates", true)

	startTool("go-034", "execute", "go test -race ./internal/worker/...")
	updateTool("go-034", "completed", 3340)
	message("final", "核心 Go 包的 race 测试通过。")
	for i := range s.Items {
		if s.Items[i].Kind == "assistant" {
			s.Items[i].Status = "completed"
		}
	}
	s.connection, s.active, s.Task.Status, s.Phase = nil, nil, "completed", "completed"
	e.signal()
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	e = fixtureEngine(t, options, true)
	capture("append-and-reopen", false)

	for _, frame := range replay.Frames[1:] {
		for i, kind := range kinds {
			id := fmt.Sprintf("fixture-turn/tool/clone-%03d", i)
			if !slices.ContainsFunc(frame.Conversation.History.Items, func(item api.Item) bool {
				tool := item.WorkerTool
				return item.HistoryID == id && tool != nil && tool.Kind == kind && (kind != "read" || item.WorkerReadLocation == filepath.Join(options.Directory, tool.Title)) && tool.Command == "" && tool.ExitCode == nil
			}) {
				t.Fatalf("%s lost typed ACP %s or invented shell data for %s", frame.Name, kind, id)
			}
		}
	}

	items := slices.DeleteFunc(slices.Clone(replay.Frames[3].Conversation.History.Items), func(item api.Item) bool {
		return item.TurnKey != current.id
	})
	first := items[2:112]
	second := items[113:147]
	for _, group := range []struct {
		rows   []api.Item
		prefix string
	}{{first, "clone"}, {second, "go"}} {
		for i, item := range group.rows {
			if item.HistoryID != fmt.Sprintf("fixture-turn/tool/%s-%03d", group.prefix, i) || item.Status != "completed" {
				t.Fatalf("native replay reordered or duplicated %s at %d: %s %s", group.prefix, i, item.HistoryID, item.Status)
			}
		}
	}
	if len(replay.Frames[3].Observation.Items) != 100 || len(items) != 147 ||
		!slices.ContainsFunc(replay.Frames[4].Conversation.History.Items, func(item api.Item) bool {
			return item.HistoryID == "fixture-turn/tool/go-034"
		}) {
		t.Fatal("native replay did not retain the complete conversation behind the live window")
	}
	if path := os.Getenv("BOT_WORKER_TIMELINE_REPLAY"); path != "" {
		data, err := json.Marshal(replay)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// All pages are read through the original ACP adapter. The export only
// contains synthetic inputs, notifications and presentation frames.
func TestWorkerLongHistoryPages(t *testing.T) {
	type frame struct {
		Observation api.WorkerTaskObservation `json:"observation"`
		Full        api.TaskConversation      `json:"full"`
		Pages       []api.TaskConversation    `json:"pages"`
	}
	const id = "fixture-long-history"
	const turns = 48
	options := fixtureOptions(t, "")
	engine := fixtureEngine(t, options, true)
	s := &session{path: filepath.Join(options.Directory, "acp-workers", id+".json"), savedSession: savedSession{
		Version: 1, Session: id, Workspace: options.Directory, Task: api.Task{ID: id, Title: "长会话回看", Status: "running"},
		Operations: map[string]operation{},
	}}
	c := &connection{engine: engine, session: s, id: id}
	s.connection = c
	engine.workers[id] = s
	var events []json.RawMessage
	notify := func(update map[string]any) {
		t.Helper()
		params, err := json.Marshal(map[string]any{"sessionId": id, "update": update})
		if err != nil {
			t.Fatal(err)
		}
		var notification wire.SessionNotification
		if err := json.Unmarshal(params, &notification); err != nil {
			t.Fatal(err)
		}
		events = append(events, json.RawMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":%s}`, params)))
		if err := c.SessionUpdate(t.Context(), notification); err != nil {
			t.Fatal(err)
		}
	}
	text := func(value string) map[string]any { return map[string]any{"type": "text", "text": value} }
	appendTurn := func(i int) {
		t.Helper()
		key := fmt.Sprintf("long-%02d", i)
		prompt := fmt.Sprintf("输入 %02d，核对工作记录。", i)
		if i == 1 || i == 24 || i == turns {
			prompt += strings.Repeat(" 补充验收的上下文。", 3700) + fmt.Sprintf(" 输入结尾 %02d。", i)
		}
		s.LastReceipt = api.Receipt{}
		current := &turn{id: key, request: key, user: api.Item{ID: key + "-input", Kind: "user", Text: prompt}}
		s.active = current
		engine.accept(s, current)
		to := len(s.Items)
		notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "progress", "content": text(fmt.Sprintf("进度 %02d，准备读取记录。", i))})
		if i == 24 {
			// An original user steer in the same turn, between two assistant messages.
			s.Items = append(s.Items, api.Item{ID: key + "-steer", TurnKey: key, Kind: "user", Status: "completed", Text: "补充要求，按原顺序核对。"})
		}
		notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "read", "kind": "read", "title": "records/report.txt", "status": "completed",
			"content": []any{map[string]any{"type": "content", "content": text("原始工具结果 " + key)}}})
		body := fmt.Sprintf("正文开头 %02d。\n\n", i) + strings.Repeat("已核对记录和附件。\n\n", 360) + fmt.Sprintf("正文中间 %02d。\n\n", i)
		if i == 1 || i == 24 || i == turns {
			body += strings.Repeat("附录保留原始消息。\n\n", 5200)
		}
		notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "final", "content": text(body)})
		notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "final", "content": text(fmt.Sprintf("正文结尾 %02d。", i))})
		for j := to; j < len(s.Items); j++ {
			if s.Items[j].Kind == "assistant" {
				s.Items[j].Status = "completed"
			}
		}
	}
	for i := 1; i <= turns; i++ {
		appendTurn(i)
	}
	s.active = &turn{id: "live-turn", request: "live-request", user: api.Item{ID: "live-input", Kind: "user", Text: "继续检查近期变更。"}}
	s.LastReceipt = api.Receipt{}
	engine.accept(s, s.active)
	notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "checks", "kind": "execute", "title": "go test ./internal/tasks", "status": "in_progress"})
	notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "live", "content": text("实时追加起点。")})
	capture := func() frame {
		t.Helper()
		view, err := engine.ObserveWork(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		read := workerread.WithHistory(t.Context())
		messages, err := engine.ReadWorkConversation(read, id)
		if err != nil {
			t.Fatal(err)
		}
		history := workerread.History(read)
		// Match the pre-change ACP transport, which sent all projected items
		// and duplicated completed conversation text in Messages.
		history.Items = projectWorkerItems(s.Items, true)
		out := frame{Observation: api.WorkerTaskObservation{Task: view.State.Task, Revision: view.Revision, Items: view.Items},
			Full: api.TaskConversation{Status: view.State.Task.Status, Messages: messages, History: history}}
		if s.active != nil {
			out.Observation.ActiveTurnKey = s.active.id
		}
		for before := ""; ; {
			read = workerread.WithPage(t.Context(), before)
			messages, err = engine.ReadWorkConversation(read, id)
			if err != nil || len(messages) != 0 {
				t.Fatal("page unexpectedly returned duplicated messages", err)
			}
			page := workerread.History(read)
			out.Pages = append(out.Pages, api.TaskConversation{Status: view.State.Task.Status, Messages: messages, History: page})
			before = page.Before
			if !page.Paged || before == "" {
				break
			}
		}
		return out
	}
	frames := []frame{capture()}
	for i := 1; i <= 5; i++ {
		notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "checks", "status": "in_progress",
			"content": []any{map[string]any{"type": "content", "content": text(strings.Repeat("output\n", i*900))}}})
		notify(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "live", "content": text(fmt.Sprintf(" 实时追加 %d。", i))})
		frames = append(frames, capture())
	}
	for i := range s.Items {
		if s.Items[i].Status == "running" || s.Items[i].Status == "inProgress" {
			s.Items[i].Status = "completed"
		}
	}
	s.active, s.connection, s.Task.Status = nil, nil, "completed"
	engine.signal()
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	engine = fixtureEngine(t, options, true)
	s = engine.workers[id]
	reopened := capture()
	frames = append(frames, reopened)
	var all []api.Item
	for _, page := range slices.Backward(reopened.Pages) {
		all = append(all, page.History.Items...)
	}
	if len(reopened.Pages) != 7 || len(all) != len(s.Items) {
		t.Fatal("ACP pages lost original rows", len(reopened.Pages), len(all), len(s.Items))
	}
	bytes := 0
	for i, row := range all {
		original := s.Items[i]
		if row.ID != original.ID || row.TurnKey != original.TurnKey || (row.Kind == "user" || row.Kind == "assistant") && row.Text != original.Text {
			t.Fatalf("ACP reopen changed original row %d: %s", i, row.ID)
		}
		bytes += len(row.Text)
	}
	if bytes <= 512<<10 || len(reopened.Observation.Items) != 100 || len(reopened.Pages[0].History.Items) >= len(all) {
		t.Fatal("fixture did not exercise a persisted conversation beyond its observation budget", bytes)
	}
	t.Logf("reopened %d original rows in %d pages, %d text bytes; hot observation %d rows", len(all), len(reopened.Pages), bytes, len(reopened.Observation.Items))
	if path := os.Getenv("BOT_WORKER_LONG_HISTORY_REPLAY"); path != "" {
		data, err := json.Marshal(struct {
			Events []json.RawMessage `json:"events"`
			Frames []frame           `json:"frames"`
		}{events, frames})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
