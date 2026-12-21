package app

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// A stdio ACP v1 peer that emits sanitized agy-shaped permission requests.
// The fixture verifies the selected option and never executes the command.
func runWorkerPermissionFixture(input io.Reader, output io.Writer) error {
	scanner, writer := bufio.NewScanner(input), json.NewEncoder(output)
	var pending json.RawMessage
	for scanner.Scan() {
		var request struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
			Result struct {
				Outcome struct{ OptionID, Outcome string }
				Action  string
				Content map[string]any
			}
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return err
		}
		if request.ID == nil {
			continue
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}}
		case "session/new":
			result = map[string]any{"sessionId": "fixture"}
		case "session/prompt":
			if strings.Contains(string(request.Params), "previous-turn") {
				result = map[string]any{"stopReason": "end_turn"}
				break
			}
			pending = request.ID
			if strings.Contains(string(request.Params), "test-form") {
				field := map[string]any{"type": "string", "enum": []string{"one", "two"}}
				if strings.Contains(string(request.Params), "unsupported") {
					field["extension"] = "private-sentinel"
				}
				if strings.Contains(string(request.Params), "secret") {
					field = map[string]any{"type": "string", "writeOnly": true, "title": "private-sentinel"}
				}
				schema := map[string]any{"type": "object", "properties": map[string]any{"item": field, "flag": map[string]any{"type": "boolean"}}, "required": []string{"item", "flag"}}
				if err := writer.Encode(map[string]any{"jsonrpc": "2.0", "id": "fixture-native-reverse-id", "method": "elicitation/create", "params": map[string]any{"sessionId": "fixture", "mode": "form", "message": "Choose", "requestedSchema": schema}}); err != nil {
					return err
				}
				continue
			}
			choices := []map[string]string{
				{"optionId": "native-allow-once", "kind": "allow_once", "name": "Allow once"},
				{"optionId": "native-reject-once", "kind": "reject_once", "name": "Reject"},
			}
			if strings.Contains(string(request.Params), "persistent-option") {
				choices = append(choices, map[string]string{"optionId": "native-allow-always", "kind": "allow_always", "name": "Always allow"})
			}
			command := map[string]any{"CommandLine": "git push --dry-run fixture HEAD", "BypassSandbox": true, "WaitMsBeforeAsync": 10000, "toolSummary": "Check the fixture push"}
			tool := map[string]any{
				"kind": "execute", "name": "run_command", "status": "pending", "toolCallId": "fixture-shell",
				"rawInput": command, "args": command, "sessionUpdate": "tool_call",
			}
			switch {
			case strings.Contains(string(request.Params), "agy160"):
				delete(command, "BypassSandbox")
				command["CommandLine"] = "printf bot_probe"
			case strings.Contains(string(request.Params), "long-command"):
				command["CommandLine"] = "printf " + strings.Repeat("fixture", 100)
			case strings.Contains(string(request.Params), "raw-edit"):
				tool = map[string]any{
					"kind": "edit", "name": "edit_file", "toolCallId": "fixture-raw-edit", "status": "pending",
					"title":     "Edit README.md",
					"locations": []map[string]any{{"path": "/fixture/README.md"}},
					"rawInput":  map[string]any{"path": "/fixture/README.md", "newText": "bridge-edit-regression"},
				}
			case strings.Contains(string(request.Params), "opaque-edit"):
				choices = append(choices, map[string]string{"optionId": "native-allow-always", "kind": "allow_always", "name": "Always allow"})
				tool = map[string]any{"kind": "edit", "toolCallId": "fixture-edit", "status": "pending",
					"title": "File ../../opaque-fixture.go", "rawInput": map[string]any{"diff": "opaque-fixture-diff"}}
			}
			if strings.Contains(string(request.Params), "long-command") || strings.Contains(string(request.Params), "opaque-edit") {
				update := map[string]any{"sessionUpdate": "tool_call", "toolCallId": tool["toolCallId"], "kind": tool["kind"], "title": "Review task", "status": "pending"}
				if err := writer.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "fixture", "update": update}}); err != nil {
					return err
				}
			}
			if err := writer.Encode(map[string]any{
				"jsonrpc": "2.0", "id": "fixture-native-reverse-id", "method": "session/request_permission",
				"params": map[string]any{"sessionId": "fixture", "options": choices, "toolCall": tool},
			}); err != nil {
				return err
			}
			continue
		case "":
			if string(request.ID) != `"fixture-native-reverse-id"` || pending == nil {
				return io.ErrUnexpectedEOF
			}
			request.ID, pending = pending, nil
			switch {
			case request.Result.Action == "decline" && len(request.Result.Content) == 0:
				result = map[string]any{"stopReason": "end_turn"}
			case request.Result.Action == "accept" && request.Result.Content["item"] == "two" && request.Result.Content["flag"] == false && len(request.Result.Content) == 2:
				result = map[string]any{"stopReason": "end_turn"}
			case request.Result.Outcome.Outcome == "cancelled":
				result = map[string]any{"stopReason": "cancelled"}
			case request.Result.Outcome.OptionID == "native-reject-once":
				result = map[string]any{"stopReason": "end_turn"}
			default:
				return io.ErrUnexpectedEOF
			}
		default:
			if err := writer.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "Fixture method not found"}}); err != nil {
				return err
			}
			continue
		}
		if err := writer.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func permissionOwner(t *testing.T, a *Application, root string) *acp.Engine {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := acp.New(acp.Options{
		Agent:     acp.Agent{ID: acp.Antigravity, Name: "Isolated agy permission peer", Command: executable, Args: []string{"--worker-permission-fixture"}},
		Directory: filepath.Join(root, "acp"), WorkRoot: root,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	a.localWork.mu.Lock()
	a.localWork.owners[acp.Antigravity] = owner
	a.localWork.mu.Unlock()
	return owner
}

func startApprovalFixture(t *testing.T, ctx context.Context, owner *acp.Engine, root, id, prompt string) api.Approval {
	t.Helper()
	workspace := filepath.Join(root, id)
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.StartWork(ctx, api.WorkStart{ID: id, Workspace: workspace,
		TaskStart: api.TaskStart{RequestID: "start-" + id, Prompt: prompt, Title: id}}); err != nil {
		t.Fatal(err)
	}
	for revision := uint64(0); ; {
		view, err := owner.WaitSnapshot(ctx, revision)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(view.Approvals, func(card api.Approval) bool { return card.TaskID == id }); i >= 0 {
			return view.Approvals[i]
		}
		revision = view.Revision
	}
}
