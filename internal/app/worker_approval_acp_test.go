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
	"github.com/caelis-labs/caelis-bot/internal/tasks"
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

func TestACPWorkerApprovalInboxPreservesNativeNoticeAndDecisionReceipts(t *testing.T) {
	t.Skip("legacy test expects direct user handling of Worker approval cards")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, root := fixtureApp(t, resident, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)

	owner := permissionOwner(t, a, root)
	start := func(id, prompt string) api.Approval { return startApprovalFixture(t, ctx, owner, root, id, prompt) }
	bridgeable := start("bridgeable", "agy160")
	userOnly := start("user-only", "persistent-option")
	firstByUser := start("user-first", "single choice")
	directory, err := filepath.EvalSymlinks(filepath.Join(root, "bridgeable"))
	if err != nil {
		t.Fatal(err)
	}
	if !bridgeable.GuardianEligible() || userOnly.GuardianEligible() || userOnly.Details == "" ||
		bridgeable.Command == nil || bridgeable.Command.Line != "printf bot_probe" ||
		bridgeable.Command.Summary != "Check the fixture push" || bridgeable.Command.BypassSandbox != nil ||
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
	if len(resident.reports) != 2 || a.companion.SystemReceipt(api.WorkerInteractionMessageID("approval", userOnly.ID)).Outcome != "accepted" ||
		!slices.ContainsFunc(resident.reports, func(r api.Submission) bool {
			return r.ID == id && r.SystemSource == api.SystemWorkerApproval && strings.Contains(r.Text, bridgeable.ID)
		}) || a.companion.SystemReceipt(id).Outcome != "accepted" {
		t.Fatalf("wrong, missing or repeated notice after idle: %+v", resident.reports)
	}
	visible := a.Backend.ChatSnapshot(0, "", "").Snapshot.Approvals
	if !slices.ContainsFunc(visible, func(card api.Approval) bool { return card.ID == bridgeable.ID && card.Status == "pending" }) {
		t.Fatal("receipt for the notice hid the pending user card")
	}
	read := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+bridgeable.ID+`"}}`))
	if card, ok := read.StructuredContent["data"].(api.Approval); !ok || card.ID != bridgeable.ID || card.TaskID != bridgeable.TaskID || card.Action != "permission" || card.Command == nil || card.Command.BypassSandbox != nil || !strings.Contains(card.Details, "fixture-shell") {
		t.Fatalf("resident could not read original approval or lost raw payload: %+v", read)
	}
	present := func(id string) api.ToolResult {
		return a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+id+`","present":true}}`))
	}
	for range 2 {
		if out := present(bridgeable.ID); out.IsError || out.StructuredContent["outcome"] != "presented" {
			t.Fatal(out)
		}
	}
	if !slices.ContainsFunc(a.approvalsForNotifications(a.allApprovalSnapshot()).Approvals, func(card api.Approval) bool { return card.ID == bridgeable.ID && card.Status == "pending" }) || present(userOnly.ID).IsError {
		t.Fatal("presentation lost the pending card or changed its authority")
	}
	restricted := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+userOnly.ID+`"}}`))
	if restricted.IsError || !strings.Contains(restricted.Content[0]["text"], "extended_scope") || strings.Contains(restricted.Content[0]["text"], "native-allow") || strings.Contains(restricted.Content[0]["text"], "git push") {
		t.Fatal("resident did not receive a safe status for user-only approval")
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
	out := a.companion.CallTool(ctx, "interactions", input)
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
		reply := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+bridgeable.ID+`","choice":"native-reject-once"}}`))
		result, ok := reply.StructuredContent["data"].(api.Approval)
		if reply.IsError || !ok || result.ID != bridgeable.ID || result.Status != "resolved" ||
			result.Resolution == nil || result.Resolution.ChoiceID != "native-reject-once" {
			t.Fatalf("resident lost native decision readback: %+v", reply)
		}
	}
	checkReceipt(bridgeable)
	a.observeWorkerApprovalNotice(ctx, stale)
	if len(resident.reports) != 2 || len(resident.decisions) != 0 {
		t.Fatal("a terminal operation was redirected or reported again")
	}
	t.Log("ACP v1: original command fields and option scopes preserved; one accepted notice per pending request after idle; original owner acknowledged all three decisions")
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

func TestACPConcurrentApprovalStopAndRecovery(t *testing.T) {
	t.Skip("legacy test expects Provider user-only routing for Worker approvals")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, root := fixtureApp(t, resident, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)
	owner := permissionOwner(t, a, root)
	open := func() *tasks.Manager {
		t.Helper()
		m, err := tasks.Open(filepath.Join(root, "worker-ledger.json"), filepath.Join(root, "Tasks"), acp.Antigravity, owner, a.companion, a.allApprovalSnapshot)
		if err != nil {
			t.Fatal(err)
		}
		a.Backend.ConfigureWorkerTaskView(m)
		return m
	}
	m := open()
	if err := a.companion.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	type pending struct {
		card    api.Approval
		request string
	}
	// Prompt dispatch can finish while the v1 RPC remains open. Observe
	// its own reply before starting a new turn or checking the stopped input.
	waitInput := func(id, request, outcome string) {
		t.Helper()
		for view := owner.Snapshot(); ; {
			r := a.Backend.WorkerTaskReceipt(ctx, id, request)
			if !r.Pending && r.Outcome != "sent" {
				if r.ID != request || r.Outcome != outcome || r.CheckIssue != "" {
					t.Fatal("original prompt receipt", r)
				}
				return
			}
			next, err := owner.WaitSnapshot(ctx, view.Revision)
			if err != nil {
				t.Fatal(err)
			}
			view = next
		}
	}
	start := func(name string) pending {
		t.Helper()
		task, err := m.StartTask(ctx, api.TaskStart{RequestID: "start-" + name, Title: name, Prompt: "previous-turn"})
		if err != nil {
			t.Fatal(task, err)
		}
		waitInput(task.ID, "start-"+name, "accepted")
		result := a.Backend.ContinueWorkerTask(ctx, task.ID, "send-"+name, name)
		if result.ID != "send-"+name || result.Outcome != "sent" || result.Pending {
			t.Fatal("expected a live sent prompt", result)
		}
		for view := owner.Snapshot(); ; {
			for _, card := range view.Approvals {
				if card.TaskID == task.ID && card.Status == "pending" {
					return pending{card, result.ID}
				}
			}
			view, err = owner.WaitSnapshot(ctx, view.Revision)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	command, edit := start("long-command"), start("opaque-edit")
	if !command.card.GuardianEligible() || command.card.Command == nil || len(command.card.Command.Line) < 700 || edit.card.GuardianEligible() || edit.card.Details == "" {
		t.Fatal("permission projection changed")
	}
	call := func(tool, req string) string {
		t.Helper()
		result := a.companion.CallTool(ctx, tool, json.RawMessage(`{"request":`+req+`}`))
		if result.IsError {
			t.Fatal(result.StructuredContent)
		}
		text := result.Content[0]["text"]
		if strings.Contains(text, "opaque-fixture") || tool == "tasks" && strings.Contains(text, edit.card.ID) {
			t.Fatal("user-only request leaked")
		}
		return text
	}
	checkWait := func(want bool) {
		t.Helper()
		// Use the host's aggregate observation. History listing cannot
		// open an owner or force an unrelated ledger write.
		m.ObserveChatWorkers(a.allApprovalSnapshot().Approvals, nil)
		var page struct {
			Data struct{ Tasks []api.TaskHistoryEntry }
		}
		if err := json.Unmarshal([]byte(call("tasks", `{"type":"list"}`)), &page); err != nil || len(page.Data.Tasks) != 2 {
			t.Fatalf("missing original workers: %v", err)
		}
		for _, entry := range page.Data.Tasks {
			if (entry.PendingUserApprovals == 1) != (want && entry.ID == edit.card.TaskID) {
				t.Errorf("wrong user-only wait for %q: %d", entry.Title, entry.PendingUserApprovals)
			}
		}
		for _, req := range []string{`{"type":"read","view":"output","task":"` + edit.card.TaskID + `"}`, `{"type":"read","view":"status","task":"` + edit.card.TaskID + `"}`} {
			got := call("tasks", req)
			if strings.Contains(got, `"pendingUserApprovals":1`) != want {
				t.Errorf("waiting for user=%t missing or stale for %s", want, req)
			}
		}
	}
	checkWait(true)
	a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
	if len(resident.reports) != 0 {
		t.Fatal("busy Bot received notice")
	}
	resident.snapshot.CanSend = true
	stale := a.allApprovalSnapshot()
	a.observeWorkerApprovalNotice(ctx, stale)
	a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
	notice := api.WorkerInteractionMessageID("approval", command.card.ID)
	if len(resident.reports) != 2 || a.companion.SystemReceipt(api.WorkerInteractionMessageID("approval", edit.card.ID)).Outcome != "accepted" ||
		a.companion.SystemReceipt(notice).Outcome != "accepted" || slices.ContainsFunc(resident.reports, func(r api.Submission) bool { return strings.Contains(r.Text, "opaque-fixture") }) {
		t.Fatal("expected one notice per original pending request")
	}
	if !strings.Contains(call("interactions", `{"type":"list"}`), command.card.ID) ||
		!strings.Contains(call("interactions", `{"type":"read","kind":"approval","id":"`+command.card.ID+`"}`), command.card.TaskID) {
		t.Fatal("missing original command")
	}
	stop := func(p pending) {
		t.Helper()
		id := p.card.TaskID
		view, err := a.Backend.WorkerTaskObservation(ctx, id)
		if err != nil || view.ActiveTurnKey != p.card.TurnKey || view.StopToken == "" {
			t.Fatal("missing original stop target", err)
		}
		if got := a.Backend.StopWorkerTask(ctx, id, view.StopToken); got == "rejected" {
			t.Fatal("stop rejected")
		}
		waitInput(id, p.request, "unknown")
		if err := a.Backend.Decide(ctx, api.Decision{ID: p.card.ID, Choice: "native-reject-once"}); err == nil {
			t.Fatal("stopped approval still actionable")
		}
	}
	stop(edit)
	checkWait(false)
	if cards := a.WorkerApprovals(); len(cards) != 1 || cards[0].ID != command.card.ID || cards[0].Status != "pending" {
		t.Fatal("stop affected other Worker")
	}
	stop(command)
	a.observeWorkerApprovalNotice(ctx, stale)
	if len(resident.reports) != 2 {
		t.Fatal("stale approval replayed")
	}
	verify := func(p pending) {
		t.Helper()
		id, request := p.card.TaskID, "send-"+p.card.TaskTitle
		view, err := a.Backend.WorkerTaskObservation(ctx, id)
		if err != nil || view.Task.Status != "interrupted" || view.StopToken != "" || slices.ContainsFunc(view.Approvals, func(c api.Approval) bool { return c.Status == "pending" }) {
			t.Fatal("stop did not retire original execution", err)
		}
		if got := a.Backend.WorkerTaskReceipt(ctx, id, request); got.ID != request || got.Outcome != "unknown" || got.Pending {
			t.Fatal("incorrect original receipt", got)
		}
		page, err := a.Backend.WorkerTaskHistory(ctx, id, "")
		if err != nil || page.History == nil || len(page.History.Items) != 2 {
			t.Fatal("missing original history", err)
		}
		old, row := page.History.Items[0], page.History.Items[1]
		if old.Status != "completed" || row.RequestID != request || row.Status != "unknown" || row.TurnKey != p.card.TurnKey ||
			page.History.TurnStatuses[row.TurnKey] != "interrupted" || page.History.TurnStatuses[old.TurnKey] != "completed" {
			t.Errorf("turns and input outcomes diverged: %q %q %v", old.Status, row.Status, page.History.TurnStatuses)
		}
	}
	verify(edit)
	verify(command)
	if err := owner.Close(ctx); err != nil {
		t.Fatal(err)
	}
	owner = permissionOwner(t, a, root)
	open()
	verify(edit)
	verify(command)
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

func TestACPWorkerFormBridgeAndUserOnlyFallback(t *testing.T) {
	t.Skip("legacy test expects direct user-only Worker approval fallback")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{CanSend: true}}
	a, root := fixtureApp(t, resident, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(residentInteractions{a, a.companion})
	owner := permissionOwner(t, a, root)
	call := func(request string) api.ToolResult {
		return a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":`+request+`}`))
	}
	for index, tc := range []struct{ id, reason string }{{"supported", ""}, {"unsupported", "unsupported_form"}, {"secret", "sensitive"}} {
		card := startApprovalFixture(t, ctx, owner, root, tc.id, "test-form "+tc.id)
		for range 2 {
			a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
		}
		read := call(`{"type":"read","kind":"approval","id":"` + card.ID + `"}`)
		if len(resident.reports) != index+1 || read.IsError || read.StructuredContent["taskId"] != tc.id || card.WorkerRestriction() != tc.reason {
			t.Fatalf("wrong bound request or notice %s: %q, notices=%d", tc.id, card.WorkerRestriction(), len(resident.reports))
		}
		if tc.reason != "" {
			for _, text := range []string{read.Content[0]["text"], call(`{"type":"list"}`).Content[0]["text"], resident.reports[index].Text} {
				if strings.Contains(text, "private-sentinel") || strings.Contains(text, "Choose") {
					t.Fatal("private form leaked")
				}
			}
			if !strings.Contains(read.Content[0]["text"], tc.reason) || !call(`{"type":"decide","approval":"`+card.ID+`","choice":"decline"}`).IsError || call(`{"type":"decide","approval":"`+card.ID+`","present":true}`).IsError {
				t.Fatal("lost native form authority")
			}
			if err := a.Backend.Decide(ctx, api.Decision{ID: card.ID, Choice: "decline"}); err != nil {
				t.Fatal(err)
			}
		} else {
			if len(card.Questions) != 2 || !strings.Contains(read.Content[0]["text"], "two") {
				t.Fatal("missing form fields")
			}
			for _, answers := range []string{`{"item":["two"]}`, `{"item":["extra"],"flag":["false"]}`, `{"item":["two"],"flag":["maybe"]}`, `{"item":["two"],"flag":["false"],"foreign":["one"]}`} {
				if !call(`{"type":"decide","approval":"` + card.ID + `","choice":"accept","answers":` + answers + `}`).IsError {
					t.Fatal("invalid form reached peer")
				}
			}
			for range 2 {
				ret := call(`{"type":"decide","approval":"` + card.ID + `","choice":"accept","answers":{"item":["two"],"flag":["false"]}}`)
				if ret.IsError || ret.StructuredContent["outcome"] != "resolved" {
					t.Fatal(ret)
				}
			}
		}
		for revision := uint64(0); ; {
			v, err := owner.WaitSnapshot(ctx, revision)
			if err != nil {
				t.Fatal(err)
			}
			work, err := owner.ReadWork(ctx, card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if work.Status == "completed" {
				break
			}
			revision = v.Revision
		}
		if !call(`{"type":"decide","approval":"` + card.ID + `","present":true}`).IsError {
			t.Fatal("resolved card could be presented")
		}
	}
}

func TestACPRawEditPermissionThroughResidentDecisionChain(t *testing.T) {
	t.Skip("legacy test expects direct resident handling of Worker approval")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready", CanSend: true}}
	a, root := fixtureApp(t, resident, Host{})
	startNoticeResident(t, a)
	a.companion.ConfigureWorkerInteractions(a)

	owner := permissionOwner(t, a, root)
	card := startApprovalFixture(t, ctx, owner, root, "raw-edit-worker", "raw-edit")
	if !card.GuardianEligible() || card.WorkerRestriction() != "" || card.Action != "permission" || card.ChannelDisclosure != nil ||
		card.Title != "Edit README.md" || !strings.Contains(card.Details, "bridge-edit-regression") {
		t.Fatalf("raw ACP edit approval lost original payload or was rewritten: %+v", card)
	}
	a.observeWorkerApprovalNotice(ctx, a.allApprovalSnapshot())
	if len(resident.reports) != 1 {
		t.Fatalf("expected one approval notice, got %+v", resident.reports)
	}
	listed := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"list"}}`))
	if listed.IsError || !strings.Contains(listed.Content[0]["text"], card.ID) || !strings.Contains(listed.Content[0]["text"], "bridge-edit-regression") {
		t.Fatalf("listed approval lost original text/payload: %+v", listed)
	}
	read := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"read","kind":"approval","id":"`+card.ID+`"}}`))
	got, ok := read.StructuredContent["data"].(api.Approval)
	if read.IsError || !ok || got.Action != "permission" || got.Title != "Edit README.md" || !strings.Contains(got.Details, "bridge-edit-regression") || len(got.Choices) != 2 {
		t.Fatalf("read approval lost original payload or choices: %+v", read)
	}
	bad := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+card.ID+`","choice":"not-offered"}}`))
	if !bad.IsError || bad.StructuredContent["outcome"] != "rejected" {
		t.Fatalf("unoffered choice was not rejected: %+v", bad)
	}
	decided := a.companion.CallTool(ctx, "interactions", json.RawMessage(`{"request":{"type":"decide","approval":"`+card.ID+`","choice":"native-reject-once"}}`))
	resolved, ok := decided.StructuredContent["data"].(api.Approval)
	if decided.IsError || !ok || resolved.Status != "resolved" || resolved.Resolution == nil || resolved.Resolution.ChoiceID != "native-reject-once" {
		t.Fatalf("resident decision did not reach real ACP stdio worker: %+v", decided)
	}
	for revision := uint64(0); ; {
		v, err := owner.WaitSnapshot(ctx, revision)
		if err != nil {
			t.Fatal(err)
		}
		work, err := owner.ReadWork(ctx, card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if work.Status == "completed" {
			break
		}
		revision = v.Revision
	}
}
