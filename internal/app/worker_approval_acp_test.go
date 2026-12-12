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
	"time"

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
			Result struct{ Outcome struct{ OptionID string } }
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
			pending = request.ID
			choices := []map[string]string{
				{"optionId": "native-allow-once", "kind": "allow_once", "name": "Allow once"},
				{"optionId": "native-reject-once", "kind": "reject_once", "name": "Reject"},
			}
			if strings.Contains(string(request.Params), "persistent-option") {
				choices = append(choices, map[string]string{"optionId": "native-allow-always", "kind": "allow_always", "name": "Always allow"})
			}
			command := map[string]any{"CommandLine": "git push --dry-run fixture HEAD", "BypassSandbox": true, "WaitMsBeforeAsync": 10000, "toolSummary": "Check the fixture push"}
			if err := writer.Encode(map[string]any{
				"jsonrpc": "2.0", "id": "fixture-native-reverse-id", "method": "session/request_permission",
				"params": map[string]any{
					"sessionId": "fixture", "options": choices,
					"toolCall": map[string]any{
						"kind": "execute", "name": "run_command", "status": "pending", "toolCallId": "fixture-shell",
						"rawInput": command, "args": command, "sessionUpdate": "tool_call",
					},
				},
			}); err != nil {
				return err
			}
			continue
		case "":
			if string(request.ID) != `"fixture-native-reverse-id"` || request.Result.Outcome.OptionID != "native-reject-once" {
				return io.ErrUnexpectedEOF
			}
			request.ID, pending = pending, nil
			result = map[string]any{"stopReason": "end_turn"}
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

func TestACPWorkerApprovalInboxPreservesNativeNoticeAndDecisionReceipts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, root := fixtureApp(t, resident, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)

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

	start := func(id, prompt string) api.Approval {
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
	bridgeable := start("bridgeable", "single choice")
	userOnly := start("user-only", "persistent-option")
	firstByUser := start("user-first", "single choice")
	directory, err := filepath.EvalSymlinks(filepath.Join(root, "bridgeable"))
	if err != nil {
		t.Fatal(err)
	}
	if !bridgeable.GuardianEligible() || userOnly.GuardianEligible() || userOnly.Details == "" ||
		bridgeable.Command == nil || bridgeable.Command.Line != "git push --dry-run fixture HEAD" ||
		bridgeable.Command.Summary != "Check the fixture push" || !bridgeable.Command.BypassSandbox ||
		bridgeable.Command.WaitMsBeforeAsync == nil || *bridgeable.Command.WaitMsBeforeAsync != 10000 ||
		bridgeable.Command.Directory != directory || len(userOnly.Choices) != 3 {
		t.Fatalf("permission projection lost an original field or crossed the scope boundary: %+v %+v", bridgeable, userOnly)
	}
	a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
	if len(resident.reports) != 0 {
		t.Fatal("busy resident received a Worker approval")
	}

	decision := func(card api.Approval) api.Decision {
		return api.Decision{ID: card.ID, Choice: "native-reject-once"}
	}
	checkReceipt := func(card api.Approval) {
		t.Helper()
		in := api.WorkDecision{TaskID: card.TaskID, Decision: decision(card)}
		in.RequestID = api.WorkDecisionRequestID(in.TaskID, in.Decision)
		receipt, err := owner.ReadWorkOperation(ctx, api.WorkOperationQuery{TaskID: in.TaskID, RequestID: in.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(in)})
		if err != nil || receipt.Outcome != "accepted" || receipt.RequestID != in.RequestID {
			t.Fatalf("lost original owner/decision receipt: %+v %v", receipt, err)
		}
	}

	resident.snapshot.CanSend = true
	stale := a.allApprovalSnapshot()
	if err := a.Backend.Decide(ctx, decision(firstByUser)); err != nil {
		t.Fatal(err)
	}
	checkReceipt(firstByUser)
	a.observeWorkerApprovalNotice(ctx, stale)
	a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
	id := api.WorkerInteractionMessageID("approval", bridgeable.ID)
	if len(resident.reports) != 1 || resident.reports[0].ID != id || resident.reports[0].SystemSource != api.SystemWorkerApproval ||
		!strings.Contains(resident.reports[0].Text, bridgeable.ID) || a.companion.SystemReceipt(id).Outcome != "accepted" {
		t.Fatalf("wrong, missing or repeated notice after idle: %+v", resident.reports)
	}
	visible := a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals
	if !slices.ContainsFunc(visible, func(card api.Approval) bool { return card.ID == bridgeable.ID && card.Status == "pending" }) {
		t.Fatal("receipt for the notice hid the pending user card")
	}
	read := a.companion.CallTool(ctx, "bot_interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+bridgeable.ID+`"}}`))
	if card, ok := read.StructuredContent["data"].(api.Approval); !ok || card.ID != bridgeable.ID || card.TaskID != bridgeable.TaskID {
		t.Fatalf("resident could not read original approval: %+v", read)
	}
	restricted := a.companion.CallTool(ctx, "bot_interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+userOnly.ID+`"}}`))
	if !restricted.IsError {
		t.Fatal("resident could read the user-only approval")
	}
	if _, err := a.DecideWorkerApproval(ctx, decision(userOnly)); err == nil {
		t.Fatal("persistent-choice payload reached the resident decision path")
	}
	if err := a.Backend.Decide(ctx, decision(userOnly)); err != nil {
		t.Fatal(err)
	}
	checkReceipt(userOnly)

	// A malformed response is rejected locally. The same native request
	// remains pending and can still accept its original offered choice.
	bad := decision(bridgeable)
	bad.Answers = map[string][]string{"extra": {"synthetic"}}
	input, _ := json.Marshal(map[string]any{"request": map[string]any{"type": "decide", "approval": bad.ID, "choice": bad.Choice, "answers": bad.Answers}})
	out := a.companion.CallTool(ctx, "bot_interactions", input)
	op := api.WorkDecision{TaskID: bridgeable.TaskID, Decision: bad}
	op.RequestID = api.WorkDecisionRequestID(op.TaskID, bad)
	receipt, err := owner.ReadWorkOperation(ctx, api.WorkOperationQuery{TaskID: op.TaskID, RequestID: op.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(op)})
	if err != nil || receipt.Pending || receipt.Outcome != "rejected" {
		t.Fatalf("unexpected validation receipt %q, pending=%t, err=%v", receipt.Outcome, receipt.Pending, err)
	}
	if !out.IsError || out.StructuredContent["outcome"] != "rejected" || !strings.Contains(out.Content[0]["text"], "does not take answers") {
		t.Errorf("resident lost the pre-dispatch reason: %v", out.StructuredContent["error"])
	}
	for range 2 {
		reply := a.companion.CallTool(ctx, "bot_interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+bridgeable.ID+`","choice":"native-reject-once"}}`))
		result, ok := reply.StructuredContent["data"].(api.Approval)
		if reply.IsError || !ok || result.ID != bridgeable.ID || result.Status != "resolved" ||
			result.Resolution == nil || result.Resolution.ChoiceID != "native-reject-once" {
			t.Fatalf("resident lost native decision readback: %+v", reply)
		}
	}
	checkReceipt(bridgeable)
	a.observeWorkerApprovalNotice(ctx, stale)
	if len(resident.reports) != 1 || len(resident.decisions) != 0 {
		t.Fatal("a terminal operation was redirected or reported again")
	}
	t.Log("ACP v1: original command fields and option scopes preserved; one accepted notice after idle; original owner acknowledged all three decisions")
}
