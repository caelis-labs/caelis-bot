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
		notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "kind": kind, "title": title, "status": "in_progress"})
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
