package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func TestBotTasksReadWorkerResultUpdatesOriginalReadState(t *testing.T) {
	for _, mode := range []string{
		"success", "whole-page", "chunks", "conflict-with-new-result", "conflict-with-user-mark", "unsupported", "disconnected",
		"old-protocol", "malformed-revision", "already-read", "explicit-unread", "older-result", "folded-result",
		"newer-unread-result", "missing-message", "invalid-cursor", "history-failure", "unrelated",
	} {
		t.Run(mode, func(t *testing.T) {
			s, fixture, _, manager := taskPair(t)
			sendSynthetic(t, s, "read-state-parent")
			task := newTask(t, manager, "read-state-worker")
			s.mu.Lock()
			threadID, turnID := s.binding.Tasks[task.ID].Thread, s.binding.Tasks[task.ID].Run
			client := s.client
			s.mu.Unlock()

			const revision = "observed-opaque-revision"
			resultText := "Original Worker result"
			if mode == "chunks" || mode == "folded-result" {
				resultText = strings.Repeat("完整结果", 2000)
			}
			old := nativeTurn{ID: "old-turn", Status: "completed", Items: []nativeItem{
				{ID: "old-result", Type: "agentMessage", Text: "Earlier result"},
			}}
			final := nativeTurn{ID: turnID, Status: "completed", Items: []nativeItem{
				{ID: "input", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "Original prompt"}}},
				{ID: "result", Type: "agentMessage", Phase: "final_answer", Text: resultText},
			}}
			updates := make(chan wireMessage, 4)
			release := make(chan struct{})
			defer close(release)
			fixture.mu.Lock()
			worker := fixture.workers[threadID]
			worker.Status.Type = "idle"
			worker.Turns = []nativeTurn{old, final}
			fixture.workers[threadID] = worker
			previous := fixture.handle
			fixture.handle = func(msg wireMessage) (any, bool) {
				var params struct {
					ThreadID  string `json:"threadId"`
					ItemsView string `json:"itemsView"`
				}
				_ = json.Unmarshal(msg.Params, &params)
				switch {
				case msg.Method == "thread/read" && (params.ThreadID == threadID || params.ThreadID == "thread-native"):
					response := map[string]any{"thread": worker}
					if params.ThreadID == "thread-native" {
						response["thread"] = nativeThread{ID: "thread-native"}
					}
					position := any(map[string]string{"type": "turn", "turnId": turnID})
					switch mode {
					case "old-protocol":
						return response, true
					case "malformed-revision":
						response["readState"] = map[string]any{"revision": 42, "firstUnread": position}
						return response, true
					case "already-read":
						position = nil
					case "explicit-unread":
						position = map[string]string{"type": "threadStart"}
					case "whole-page", "newer-unread-result":
						position = map[string]string{"type": "turn", "turnId": old.ID}
					}
					response["readState"] = map[string]any{"revision": revision, "firstUnread": position}
					return response, true
				case msg.Method == "thread/turns/list" && params.ThreadID == threadID && params.ItemsView == "full" && mode == "history-failure":
					return &NativeError{Code: -32603, Message: "unavailable"}, true
				case msg.Method == "thread/readState/update":
					updates <- msg
					switch mode {
					case "success":
						<-release
					case "conflict-with-new-result", "conflict-with-user-mark":
						position := map[string]string{"type": "turn", "turnId": turnID}
						if mode == "conflict-with-user-mark" {
							position = map[string]string{"type": "threadStart"}
						}
						return &NativeError{Code: -32600, Message: "read state conflict", Data: raw(map[string]any{
							"reason": "readStateConflict", "readState": map[string]any{"revision": "newer", "firstUnread": position},
						})}, true
					case "unsupported":
						return &NativeError{Code: -32601, Message: "method not found"}, true
					case "disconnected":
						client.rpc.fail(ErrClosed)
					}
					return map[string]any{"readState": map[string]any{"revision": "after", "firstUnread": nil}}, true
				}
				return previous(msg)
			}
			fixture.mu.Unlock()

			resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := resident.ConfigureTasks(manager, nil); err != nil {
				t.Fatal(err)
			}
			call := func(kind string, args map[string]any) api.ToolResult {
				args["type"] = kind
				if _, ok := args["task"]; !ok && kind != "list" {
					args["task"] = task.ID
				}
				return resident.CallTool(t.Context(), "bot_tasks", raw(map[string]any{"request": args}))
			}
			checkNoUpdate := func() {
				t.Helper()
				select {
				case msg := <-updates:
					t.Fatalf("unexpected read-state update: %s", msg.Params)
				case <-time.After(40 * time.Millisecond):
				}
			}
			resultID := "msg-" + opaque(threadID, turnID, "result")
			args := map[string]any{"messageId": resultID}
			switch mode {
			case "older-result", "newer-unread-result":
				args["messageId"] = "msg-" + opaque(threadID, old.ID, "old-result")
			case "whole-page", "folded-result":
				args = map[string]any{}
			case "missing-message":
				args["messageId"] = "missing"
			case "invalid-cursor":
				args["cursor"] = "invalid"
			case "unrelated":
				for _, kind := range []string{"list", "observe"} {
					if result := call(kind, map[string]any{}); result.IsError {
						t.Fatalf("%s failed: %+v", kind, result)
					}
				}
				if _, err := manager.ReadTaskConversation(t.Context(), task.ID); err != nil {
					t.Fatal(err)
				}
				if out := call("read", map[string]any{"task": "unowned"}); !out.IsError {
					t.Fatal("unowned task was readable")
				}
				checkNoUpdate()
				return
			}
			out := call("read", args)
			if wantFailure := mode == "history-failure" || mode == "missing-message" || mode == "invalid-cursor"; out.IsError != wantFailure {
				t.Fatalf("read outcome changed: %+v", out)
			}
			if mode == "chunks" {
				data := out.StructuredContent["data"].(map[string]any)
				if data["complete"] != false {
					t.Fatal("large result did not use chunks")
				}
				checkNoUpdate()
				for data["complete"] == false {
					args["cursor"] = data["nextCursor"]
					out = call("read", args)
					if out.IsError {
						t.Fatal("valid next chunk failed")
					}
					data = out.StructuredContent["data"].(map[string]any)
				}
			}
			switch mode {
			case "success", "whole-page", "chunks", "conflict-with-new-result", "conflict-with-user-mark", "unsupported", "disconnected":
				switch mode {
				case "whole-page":
					messages := out.StructuredContent["data"].(map[string]any)["messages"].([]api.TaskConversationMessage)
					if len(messages) != 3 || messages[0].Text != "Earlier result" || messages[2].Text != resultText {
						t.Fatal("original page was replaced")
					}
				case "chunks":
				default:
					if out.StructuredContent["data"].(map[string]any)["message"].(api.TaskConversationMessage).Text != resultText {
						t.Fatal("original result was replaced")
					}
				}
				select {
				case msg := <-updates:
					want := raw(map[string]any{"threadId": threadID, "expectedRevision": revision, "operation": map[string]string{"type": "read"}})
					if string(msg.Params) != string(want) {
						t.Fatalf("update did not use the original thread and revision: %s", msg.Params)
					}
					if mode == "success" {
						client.rpc.mu.Lock()
						pending := client.rpc.pending[string(msg.ID)] != nil
						client.rpc.mu.Unlock()
						if !pending {
							t.Fatal("tool waited for the optional update response")
						}
					}
				case <-testContext(t).Done():
					t.Fatal("no update for a successfully retrieved result")
				}
			}
			checkNoUpdate()
		})
	}
}
