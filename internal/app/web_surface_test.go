package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type conversationOwner struct {
	api.WorkRuntime
	api.SystemDelivery
	historyError error
	ids          []string
}

func (*conversationOwner) WorkStates() []api.WorkState {
	return []api.WorkState{{Task: api.Task{ID: "original-task", Status: "completed", Outcome: "accepted"}}}
}
func (f *conversationOwner) ReadWork(_ context.Context, id string) (api.Task, error) {
	f.ids = append(f.ids, id)
	return api.Task{ID: id, Status: "completed", Outcome: "accepted"}, nil
}
func (f *conversationOwner) ReadWorkConversation(ctx context.Context, id string) ([]api.TaskConversationMessage, error) {
	f.ids = append(f.ids, id)
	if f.historyError != nil {
		return nil, f.historyError
	}
	if history := workerread.History(ctx); history != nil {
		history.Items = []api.Item{{ID: "original-tool", TurnKey: "original-turn", Kind: "activity", Artifacts: []api.Artifact{{ID: "fixture-file"}}}}
		history.ElapsedMS = map[string]int64{"original-turn": 65_000}
	}
	return []api.TaskConversationMessage{{ID: "original-user", Role: "user", Text: "fixture question"}, {ID: "original-final", Role: "assistant", Text: "fixture final answer"}}, nil
}

func TestBotAndWebReadSameOriginalTaskConversation(t *testing.T) {
	root := t.TempDir()
	f := &conversationOwner{}
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", f, f, func() api.Snapshot { return api.Snapshot{} })
	if err != nil {
		t.Fatal(err)
	}
	a := &Application{tasks: m}
	r, err := bot.New(filepath.Join(root, "bot.json"), nil)
	if err != nil || r.ConfigureTasks(m, nil) != nil {
		t.Fatal("task port unavailable")
	}
	web, err := a.SurfaceTaskConversation(t.Context(), "original-task")
	if err != nil || web.Status != "completed" || len(web.Messages) != 2 {
		t.Fatal("Web task conversation unavailable", err)
	}
	desktop := backend.NewService(nil, nil, nil, nil, nil)
	desktop.ConfigureWorkerTaskView(m)
	native, err := desktop.WorkerTaskConversation(t.Context(), "original-task")
	if err != nil || !reflect.DeepEqual(native, web) || web.History == nil ||
		web.History.Items[0].Artifacts[0].ID != api.TaskArtifactID("original-task", "fixture-file") ||
		web.History.ElapsedMS["original-turn"] != 65_000 {
		t.Fatal("desktop and Web must project the same owned history and file handles", err)
	}
	call := func(query map[string]any) api.ToolResult {
		t.Helper()
		query["type"], query["task"] = "read", "original-task"
		raw, _ := json.Marshal(map[string]any{"request": query})
		return r.CallTool(t.Context(), "tasks", raw)
	}
	// This legacy owner has history but no native execution or final-answer evidence.
	result := call(map[string]any{})
	data, ok := result.StructuredContent["data"].(map[string]any)
	if result.IsError || !ok || data["verified"] != false || data["messages"] != nil {
		t.Fatal("default read presented an unverified history message as a result")
	}
	page := call(map[string]any{"view": "history", "offset": 1, "limit": 1})
	if page.IsError || !reflect.DeepEqual(page.StructuredContent["data"].(map[string]any)["messages"], web.Messages[1:]) {
		t.Fatal("Bot page lost the Web final message")
	}
	detail := call(map[string]any{"view": "history", "messageId": web.Messages[1].ID})
	if detail.IsError || !reflect.DeepEqual(detail.StructuredContent["data"].(map[string]any)["message"], web.Messages[1]) {
		t.Fatal("Bot detail changed original message identity")
	}
	f.historyError = errors.New("fixture native history unavailable")
	if failed, err := a.SurfaceTaskConversation(t.Context(), "original-task"); err == nil || failed.Messages != nil {
		t.Fatal("Web converted a native read failure to empty success")
	}
	failed := call(map[string]any{"view": "history"})
	if !failed.IsError || failed.StructuredContent["error"].(map[string]string)["code"] != "native_history_unreadable" {
		t.Fatal("Bot hid a real native read failure")
	}
	for _, id := range f.ids {
		if id != "original-task" {
			t.Fatal("read rebound the original task")
		}
	}
}
