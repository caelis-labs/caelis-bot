package caelis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestWorkerToolDisplayLiveAndReplay(t *testing.T) {
	var events []wire.Envelope
	for i, raw := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"js","name":"js_exec","kind":"execute","title":"js_exec","rawInput":{"file":"verify.js","extra":"not-for-display"}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"js","status":"failed","_meta":{"code_mode_source":{"code":"return 42"}},"content":[{"type":"content","content":{"type":"text","text":"Fixture failure"}}]}`,
		`{"sessionUpdate":"tool_call","toolCallId":"wait","title":"Task wait","rawInput":{"action":"wait","handle":"task-private"},"_meta":{"caelis":{"runtime":{"tool":{"name":"Task"}}}}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"wait","status":"completed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"write","name":"Task","rawInput":{"action":"write","input":"not-for-display"},"status":"completed"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"read","name":"Task","rawOutput":{"action":"read"},"status":"completed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"cancel","name":"Task","_meta":{"caelis":{"runtime":{"tool":{"action":"cancel"}}}}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"other","name":"Task","title":"Task wait","rawInput":{"action":"unrecognized"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"lookalike","title":"js_exec","kind":"execute","rawInput":{"code":"not-for-display"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"conflict","name":"Task","rawInput":{"action":"wait"},"rawOutput":{"action":"cancel"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"source","name":"Read","kind":"read","title":"Read data/metrics.json","locations":[{"path":"data/metrics.json"}],"status":"in_progress"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"source","status":"completed","content":[{"type":"content","content":{"type":"text","text":"{}"}}]}`,
		`{"sessionUpdate":"tool_call","toolCallId":"grep","name":"Grep","kind":"search","title":"Grep report.csv","status":"completed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"save","name":"Patch","kind":"edit","title":"Patch report.csv","locations":[{"path":"report.csv"}],"status":"completed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"run","name":"RunCommand","kind":"execute","title":"RunCommand cat metrics.json","rawInput":{"command":"not-for-display"},"status":"completed"}`,
	} {
		events = append(events, wire.Envelope{Kind: "session/update", TurnId: pointer("turn"), SessionId: pointer("work"), EventId: pointer(fmt.Sprint(i)), Update: pointer(json.RawMessage(raw))})
	}
	for _, controller := range []wire.ControllerKind{wire.ControllerKindKernel, wire.ControllerKindAcp, ""} {
		t.Run(string(controller), func(t *testing.T) {
			head := nativeWorkHead("turn")
			head.Controller.Kind = controller
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/state") {
					writeFixture(w, head)
					return
				}
				workerHistoryControllerFrames(w, events, "", controller)
			})
			addServiceWorker(s, "task", "work", head)
			feedWorkerOutput(s, events)
			live, err := s.ObserveWork(t.Context(), "task")
			if err != nil {
				t.Fatal(err)
			}
			ctx := workerread.WithHistory(t.Context())
			if _, err := s.ReadWorkConversation(ctx, "task"); err != nil {
				t.Fatal(err)
			}
			result := workerread.WithScope(workerread.WithHistory(t.Context()), &workerread.Scope{ResultOnly: true})
			if _, err := s.ReadWorkConversation(result, "task"); err != nil {
				t.Fatal(err)
			}
			for _, item := range workerread.History(result).Items {
				if tool := item.WorkerTool; tool != nil && (tool.Caelis != nil || tool.Output != "") {
					t.Fatal("result delivery received workbench display data")
				}
			}
			for path, items := range map[string][]api.Item{"live": live.Items, "history": workerread.History(ctx).Items} {
				actions := []string{"script", "wait", "write", "read", "cancel", "", "", ""}
				kinds := []string{"read", "search", "edit", "execute"}
				if len(items) != len(actions)+len(kinds) {
					t.Fatalf("%s: %d rows", path, len(items))
				}
				for i, item := range items {
					want := ""
					if i >= len(actions) {
						kind := kinds[i-len(actions)]
						tool := item.WorkerTool
						if item.Activity == nil || item.Activity.Kind != kind || tool == nil || tool.Kind != kind ||
							tool.Title == "" || tool.Command != "" || tool.ExitCode != nil || item.Status != "completed" ||
							kind == "read" && (tool.Output != "{}" || item.Activity.Target != "metrics.json" || item.WorkerReadLocation != "data/metrics.json") {
							t.Fatalf("%s lost the %s invocation: %+v", path, kind, item)
						}
					} else if controller == wire.ControllerKindKernel {
						want = actions[i]
					}
					display := item.WorkerTool.Caelis
					if value(display).Action != want || want == "" && display != nil {
						t.Fatalf("%s: unexpected display for %s: %+v", path, item.ID, display)
					}
					if want == "script" && (display.File != "verify.js" || display.Code != "return 42") {
						t.Fatalf("%s: lost script details %#v", path, display)
					}
					if i == 0 && (item.Status != "failed" || item.WorkerTool.Output != "Fixture failure") {
						t.Fatalf("%s: lost failure or output %s %s %#v", path, item.ID, item.Status, item.WorkerTool)
					}
					encoded, _ := json.Marshal(item)
					if strings.Contains(string(encoded), "not-for-display") || strings.Contains(string(encoded), "task-private") {
						t.Fatal("leaked raw tool fields")
					}
				}
			}
		})
	}
}

func TestWorkerToolTerminalObservationRetainsFailure(t *testing.T) {
	v := &view{WorkerOutput: newWorkerTranscript("work")}
	v.State.Controller.Kind = wire.ControllerKindKernel
	applyToolActivity(v, wire.Envelope{TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"native","name":"Task","rawInput":{"action":"read"}}`))})
	applyToolActivity(v, wire.Envelope{TurnId: pointer("later"), ParentTool: &wire.ParentToolRelation{ToolCallId: pointer("native")}, Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"native","status":"failed","content":[{"type":"terminal","content":{"type":"text","text":"Fixture failure"}}]}`))})
	if len(v.Items) != 1 || v.Items[0].Status != "failed" || v.Items[0].WorkerTool.Output != "Fixture failure" || value(v.Items[0].WorkerTool.Caelis).Action != "read" {
		t.Fatal("terminal failure lost or projected as a second invocation")
	}
}
