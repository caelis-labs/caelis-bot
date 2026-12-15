package codex

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func TestBotTasksReadWorkerResultUpdatesOriginalReadState(t *testing.T) {
	for _, mode := range []string{
		"success", "whole-page", "single-chunk", "chunks", "full-pages", "revision-between-pages", "skipped-chunk", "failed-delivery", "conflict-with-new-result", "conflict-with-user-mark", "unsupported", "disconnected",
		"old-protocol", "malformed-revision", "already-read", "explicit-unread", "older-result", "folded-result", "last-block-only", "two-final-blocks",
		"newer-unread-result", "interrupted-turn", "missing-message", "invalid-cursor", "history-failure", "unrelated",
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
			var revised atomic.Bool
			resultText := "Original Worker result"
			if mode == "whole-page" || mode == "single-chunk" || mode == "folded-result" {
				resultText = strings.Repeat("完整结果", 2000)
			}
			if mode == "chunks" || mode == "skipped-chunk" {
				// Keep a gap between the initial chunk and the last byte even
				// when a reply uses the full 31 KiB tool budget.
				resultText = strings.Repeat("完整结果", 6000)
			}
			if mode == "full-pages" {
				resultText = strings.Repeat("Full result. ", 150)
			}
			old := nativeTurn{ID: "old-turn", Status: "completed", Items: []nativeItem{
				{ID: "old-result", Type: "agentMessage", Text: "Earlier result"},
			}}
			if mode == "interrupted-turn" {
				old.Status = "interrupted"
			}
			final := nativeTurn{ID: turnID, Status: "completed", Items: []nativeItem{
				{ID: "input", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "Original prompt"}}},
				{ID: "result", Type: "agentMessage", Phase: "final_answer", Text: resultText},
			}}
			if mode == "last-block-only" {
				final.Items = append([]nativeItem{{ID: "first-block", Type: "agentMessage", Phase: "final_answer", Text: "First part"}}, final.Items...)
			}
			if mode == "two-final-blocks" {
				final.Items = []nativeItem{final.Items[0], {ID: "first-block", Type: "agentMessage", Phase: "final_answer", Text: "First part"}, final.Items[1]}
			}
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
					case "whole-page", "newer-unread-result", "full-pages", "revision-between-pages", "interrupted-turn":
						position = map[string]string{"type": "turn", "turnId": old.ID}
					}
					observed := revision
					if revised.Load() {
						observed = "new-revision-after-page"
					}
					response["readState"] = map[string]any{"revision": observed, "firstUnread": position}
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
				if kind == "read" && args["view"] == nil {
					args["view"] = "history"
				}
				if kind == "status" {
					args["type"], args["view"] = "read", "status"
				}
				if _, ok := args["task"]; !ok && kind != "list" {
					args["task"] = task.ID
				}
				out := resident.CallTool(t.Context(), "tasks", raw(map[string]any{"request": args}))
				if out.OnDelivery != nil {
					out.OnDelivery(mode != "failed-delivery")
				}
				return out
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
			case "whole-page":
				args = map[string]any{}
			case "folded-result":
				args = map[string]any{"view": "preview"}
			case "missing-message":
				args["messageId"] = "missing"
			case "invalid-cursor":
				args["cursor"] = "invalid"
			case "unrelated":
				for _, kind := range []string{"list", "status"} {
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
			switch mode {
			case "full-pages", "revision-between-pages":
				// The first page can carry an exact short result even in preview.
				// The next page must carry the original long result, not its fold.
				if out := call("read", map[string]any{"offset": 0, "limit": 1, "view": "preview"}); out.IsError {
					t.Fatal(out)
				}
				checkNoUpdate()
				if mode == "revision-between-pages" {
					revised.Store(true)
				} else {
					preview := call("read", map[string]any{"offset": 2, "limit": 1, "view": "preview"})
					if preview.IsError || preview.OnDelivery != nil {
						t.Fatal("folded preview was accepted as a full result")
					}
					checkNoUpdate()
				}
				args = map[string]any{"offset": 2, "limit": 1, "view": "history"}
			}
			out := call("read", args)
			if wantFailure := mode == "history-failure" || mode == "missing-message" || mode == "invalid-cursor"; out.IsError != wantFailure {
				t.Fatalf("read outcome changed: %+v", out)
			}
			if mode == "skipped-chunk" {
				data := out.StructuredContent["data"].(map[string]any)
				if data["complete"] != false || len(data["json"].(string)) >= data["totalBytes"].(int)-1 {
					t.Fatal("fixture has no missing bytes")
				}
				skipped := map[string]any{"Fingerprint": data["sha256"], "Offset": data["totalBytes"].(int) - 1}
				args["cursor"] = base64.RawURLEncoding.EncodeToString(raw(skipped))
				last := call("read", args)
				if last.IsError || last.StructuredContent["data"].(map[string]any)["complete"] != true {
					t.Fatal("fixture did not reach the final chunk")
				}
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
			case "success", "whole-page", "single-chunk", "chunks", "full-pages", "conflict-with-new-result", "conflict-with-user-mark", "unsupported", "disconnected":
				switch mode {
				case "whole-page":
					messages := out.StructuredContent["data"].(map[string]any)["messages"].([]api.TaskConversationMessage)
					if len(messages) != 3 || messages[0].Text != "Earlier result" || messages[2].Text != resultText {
						t.Fatal("original page was replaced")
					}
				case "single-chunk":
					data := out.StructuredContent["data"].(map[string]any)
					var payload struct{ Message api.TaskConversationMessage }
					if data["complete"] != true || data["nextCursor"] != nil || json.Unmarshal([]byte(data["json"].(string)), &payload) != nil || payload.Message.Text != resultText {
						t.Fatal("single chunk did not deliver the full original message")
					}
				case "chunks":
				case "full-pages":
					if got := out.StructuredContent["data"].(map[string]any)["messages"].([]api.TaskConversationMessage); len(got) != 1 || got[0].Text != resultText {
						t.Fatal("full page did not return the original result")
					}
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
