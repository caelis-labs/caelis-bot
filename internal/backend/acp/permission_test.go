package acp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// The agent fixture exchanges options only. It never executes the command.
const fixtureApprovalCommand = `pnpx modern-web-guidance@latest search "toolbar button icons accessibility"`
const fixtureCommandInput = `{"BypassSandbox":true,"CommandLine":"pnpx modern-web-guidance@latest search \"toolbar button icons accessibility\"","WaitMsBeforeAsync":10000,"toolSummary":"Search modern web guidance for toolbar buttons"}`
const fixtureCommandTool = `{"kind":"execute","name":"run_command","rawInput":` + fixtureCommandInput + `,"status":"pending","toolCallId":"fixture-tool"}`
const fixtureCommandPermission = `{"sessionId":"fixture-session","toolCall":` + fixtureCommandTool +
	`,"options":[{"optionId":"fixture-allow","name":"Allow once","kind":"allow_once"},{"optionId":"fixture-reject","name":"Reject","kind":"reject_once"}]}`

func TestACPWorkerCommandKeepsOriginalPermissionScopeAndResponse(t *testing.T) {
	opts := fixtureOptions(t, "")
	e := fixtureEngine(t, opts, true)
	work := api.WorkStart{ID: "worker", Workspace: filepath.Join(opts.Directory, "workspace"),
		TaskStart: api.TaskStart{RequestID: "start", Prompt: "fixture-command-permission", Title: "Synthetic Worker"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	card := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
	if !card.GuardianEligible() || card.ID == "" || card.TaskID != work.ID || card.Command == nil || card.Available == nil || !*card.Available {
		t.Fatalf("invalid Worker command projection: %+v", card)
	}
	directory, err := filepath.EvalSymlinks(work.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	command := card.Command
	if command.Tool != "run_command" || command.Line != fixtureApprovalCommand || command.Directory != directory ||
		command.BypassSandbox == nil || !*command.BypassSandbox || command.WaitMsBeforeAsync == nil || *command.WaitMsBeforeAsync != 10000 || command.Summary == "" {
		t.Fatalf("lost original execution fields: %+v", command)
	}
	if len(card.Choices) != 2 || card.Choices[0].ID != "fixture-allow" || card.Choices[0].Label != "Allow once" ||
		card.Choices[0].Scope != "allow_once" || card.Choices[1].ID != "fixture-reject" || card.Choices[1].Scope != "reject_once" {
		t.Fatalf("changed native choices: %+v", card.Choices)
	}
	if !strings.Contains(card.Details, `"BypassSandbox": true`) || card.Action != "permission" {
		t.Fatalf("direct card lost original payload or action: %+v", card)
	}
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, ref, err := control.Card(card)
	if err != nil || ref == "" || !strings.Contains(body, fixtureApprovalCommand) || !strings.Contains(body, directory) || strings.Contains(body, "toolCallId") || strings.Contains(body, "BypassSandbox") || len(control.NativeButtons(card)) != 2 {
		t.Fatal("mobile projection lost native context or emitted protocol", body, err)
	}
	bad := api.Decision{ID: card.ID, Choice: "not-offered"}
	if err := e.DecideWork(t.Context(), api.WorkDecision{TaskID: work.ID, RequestID: "invalid", Decision: bad}); err == nil {
		t.Fatal("unoffered choice accepted")
	}
	d := api.Decision{ID: card.ID, Choice: "fixture-reject"}
	decision := api.WorkDecision{TaskID: work.ID, RequestID: api.WorkDecisionRequestID(work.ID, d), Decision: d}
	if err := e.DecideWork(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		resolved, _ := e.ReadWork(t.Context(), work.ID)
		return resolved.Status == "completed" && strings.HasPrefix(resolved.Result, "done ")
	})
	op, err := e.ReadWorkOperation(t.Context(), api.WorkOperationQuery{TaskID: work.ID, RequestID: decision.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(decision)})
	result := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 && v.Approvals[0].Status == "resolved" }).Approvals[0]
	if result.ID != card.ID || result.SeenAt != card.SeenAt || result.Resolution == nil || result.Resolution.ChoiceID != d.Choice {
		t.Fatalf("original card lost terminal confirmation: %+v", result)
	}
	if err != nil || op.Outcome != "accepted" {
		t.Fatalf("original ACP response receipt: %+v %v", op, err)
	}
}

func TestACPWorkerOpaqueCommandStaysOnOriginalCard(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement string
		restriction            string
		hasCommand             bool
	}{
		{"unrecognized-input", `"BypassSandbox":true`, `"BypassSandbox":true,"Environment":{"TOKEN":"fixture-only"}`, "", false},
		{"sensitive-tool-metadata", `"kind":"execute"`, `"kind":"execute","_meta":{"sensitive":true}`, "", false},
		{"unknown-tool-member", `"kind":"execute"`, `"kind":"execute","unknown":"fixture-only"`, "", false},
		{"option-metadata", `"optionId":"fixture-allow"`, `"optionId":"fixture-allow","_meta":{"scope":"fixture-only"}`, "", true},
		{"unknown-envelope-member", `"sessionId":`, `"extension":"fixture-only","sessionId":`, "", false},
		{"non-exact-key", `"BypassSandbox":true`, `"bypassSandbox":true`, "", false},
		{"duplicate-scope", `"BypassSandbox":true`, `"BypassSandbox":true,"BypassSandbox":false`, "", false},
		{"null-scope", `"BypassSandbox":true`, `"BypassSandbox":null`, "", false},
		{"missing-scope", `"BypassSandbox":true,`, "", "", false},
		{"persistent-option", `"allow_once"`, `"allow_always"`, "extended_scope", true},
		{"unrecognized-option", `"allow_once"`, `"allow_new_scope"`, "unsupported_request", true},
		{"different-tool", `"run_command"`, `"run_another_tool"`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(strings.Replace(fixtureCommandPermission, tc.old, tc.replacement, 1))
			var in wire.RequestPermissionRequest
			if err := json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			card, err := stablePermissionCard(in, raw, "/fixture/worker", Antigravity)
			card.Owner = "task"
			if textchannel.ChannelActionable(card) {
				t.Fatal("unprojected or contradictory request was actionable on mobile")
			}
			if err != nil || (card.Command != nil) != tc.hasCommand || card.Action != "permission" ||
				card.WorkerRestriction() != tc.restriction || card.GuardianEligible() != (tc.restriction == "") ||
				len(card.Choices) != 2 || card.Choices[0].ID != "fixture-allow" || card.Choices[1].ID != "fixture-reject" ||
				!strings.Contains(card.Details, "fixture-tool") {
				t.Fatalf("unexpected projection or lost native payload/choices: %+v %v", card, err)
			}
		})
	}
}

func TestACPWorkerCommandExplicitSandboxFalse(t *testing.T) {
	raw := json.RawMessage(strings.Replace(fixtureCommandPermission, `"BypassSandbox":true`, `"BypassSandbox":false`, 1))
	var in wire.RequestPermissionRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	card, err := stablePermissionCard(in, raw, "/fixture/worker", Antigravity)
	if err != nil || card.Command == nil || card.Command.BypassSandbox == nil || *card.Command.BypassSandbox {
		t.Fatalf("explicit false lost: %+v %v", card.Command, err)
	}
}

func TestACPWorkerPermissionPreservesRawEditAndRestrictsUnjudgable(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "README.md")
	raw, err := json.Marshal(map[string]any{
		"sessionId": "fixture-session",
		"toolCall": map[string]any{
			"kind": "edit", "name": "edit_file", "title": "Edit README.md", "status": "pending", "toolCallId": "file-tool",
			"locations": []map[string]string{{"path": path}},
			"rawInput":  map[string]string{"path": path, "newText": "updated"},
		},
		"options": []map[string]string{
			{"optionId": "allow", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var in wire.RequestPermissionRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	card, err := stablePermissionCard(in, raw, directory, Antigravity)
	card.Owner = "task"
	if err != nil || !card.GuardianEligible() || card.Action != "permission" || card.Target != "" ||
		card.ChannelDisclosure != nil || card.Title != "Edit README.md" || !strings.Contains(card.Details, "newText") {
		t.Fatalf("edit permission was rewritten or lost raw payload: %+v err=%v", card, err)
	}
	if len(card.Choices) != 2 || card.Choices[0].ID != "allow" || card.Choices[1].ID != "deny" {
		t.Fatalf("native edit options were changed: %+v", card.Choices)
	}
	if textchannel.ChannelActionable(card) {
		t.Fatalf("unprojected raw payload became mobile-actionable: %+v", card)
	}

	emptyRaw := json.RawMessage(`{"sessionId":"fixture-session","toolCall":{"toolCallId":"empty-tool"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"}]}`)
	var emptyIn wire.RequestPermissionRequest
	if err := json.Unmarshal(emptyRaw, &emptyIn); err != nil {
		t.Fatal(err)
	}
	emptyCard, err := stablePermissionCard(emptyIn, emptyRaw, directory, Antigravity)
	emptyCard.Owner = "task"
	if err != nil || emptyCard.WorkerRestriction() != "incomplete_request" || emptyCard.GuardianEligible() || !strings.Contains(emptyCard.Details, "empty-tool") || len(emptyCard.Choices) != 1 {
		t.Fatalf("empty toolCall lost context or bypassed restriction: %+v err=%v", emptyCard, err)
	}

	dupRaw := json.RawMessage(`{"sessionId":"fixture-session","toolCall":{"toolCallId":"dup-tool","title":"Dup"},"options":[{"optionId":"same","name":"A","kind":"allow_once"},{"optionId":"same","name":"B","kind":"reject_once"}]}`)
	var dupIn wire.RequestPermissionRequest
	if err := json.Unmarshal(dupRaw, &dupIn); err != nil {
		t.Fatal(err)
	}
	if _, err := stablePermissionCard(dupIn, dupRaw, directory, Antigravity); err == nil {
		t.Fatal("duplicate optionId did not return protocol error")
	}
}

func TestAntigravityWorkerCommandRequiresMatchingNativeArguments(t *testing.T) {
	const update = `"sessionUpdate":"tool_call",`
	const args = `"args":` + fixtureCommandInput + `,`
	for _, tc := range []struct {
		name, agentID, fields string
		normalized            bool
	}{
		{"matching", Antigravity, update + args, true},
		{"another-agent", "other", update + args, false},
		{"missing-args", Antigravity, update, false},
		{"missing-tag", Antigravity, args, false},
		{"different-tag", Antigravity, `"sessionUpdate":"tool_call_update",` + args, false},
		{"different-sandbox-scope", Antigravity, update + strings.Replace(args, `"BypassSandbox":true`, `"BypassSandbox":false`, 1), false},
		{"unknown-args-field", Antigravity, update + strings.Replace(args, `"BypassSandbox":true`, `"BypassSandbox":true,"Environment":{"TOKEN":"fixture-only"}`, 1), false},
		{"duplicate-args-field", Antigravity, update + strings.Replace(args, `"BypassSandbox":true`, `"BypassSandbox":true,"BypassSandbox":true`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(strings.Replace(fixtureCommandPermission, `"rawInput":`, tc.fields+`"rawInput":`, 1))
			var in wire.RequestPermissionRequest
			if err := json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			card, err := stablePermissionCard(in, raw, "/fixture/worker", tc.agentID)
			card.Owner = "task"
			if err != nil || (card.Command != nil) != tc.normalized || (card.ChannelDisclosure != nil) != tc.normalized ||
				!card.GuardianEligible() || len(card.Choices) != 2 || card.Choices[0].ID != "fixture-allow" || card.Choices[1].ID != "fixture-reject" {
				t.Fatalf("incorrect command normalization or native options: %+v %v", card, err)
			}
			if !strings.Contains(card.Details, "fixture-tool") {
				t.Fatal("user lost the original permission payload")
			}
		})
	}
}

func TestACPSettledUnknownRemainsHistoryWithOriginalDecisionReceipt(t *testing.T) {
	task := api.Task{ID: "fixture-worker", Status: "completed"}
	card := api.Approval{ID: "original-acp-request", ChannelDisclosure: &api.ApprovalDisclosure{CommandLine: "example", Directory: "/fixture"}, SeenAt: 42, Status: "sending", Choices: []api.Choice{{ID: "deny"}}}
	decision := api.Decision{ID: card.ID, Choice: "deny"}
	request := api.WorkDecisionRequestID(task.ID, decision)
	work := api.WorkDecision{TaskID: task.ID, RequestID: request, Decision: decision}
	fp := api.WorkFingerprint(work)
	worker := &session{savedSession: savedSession{Task: task, Phase: "completed", Operations: map[string]operation{
		request: {Kind: "decision", Fingerprint: fp, Outcome: "unknown"},
	}}}
	// The stdio write callback retired the request without a confirmed reply.
	worker.retainPermissionResult(card, decision.Choice, false, false)
	e := &Engine{workers: map[string]*session{task.ID: worker}}
	view, err := e.ObserveWork(t.Context(), task.ID)
	if err != nil || view.State.Activity != "idle" || len(view.Approvals) != 1 {
		t.Fatalf("retired decision still affected Worker lifecycle: %+v (%v)", view, err)
	}
	history := view.Approvals[0]
	if history.ChannelDisclosure != nil {
		t.Fatal("settled Worker decision retained channel-only command details")
	}
	if history.ID != card.ID || history.SeenAt != card.SeenAt || history.Status != "unknown" || !history.HistoryOnly || len(history.Choices) != 0 {
		t.Fatalf("unknown outcome was lost or exposed as an active decision: %+v", history)
	}
	if err := e.DecideWork(t.Context(), work); err == nil || !strings.Contains(err.Error(), "could not be confirmed") {
		t.Fatalf("same original decision should read uncertainty: %v", err)
	}
	query := api.WorkOperationQuery{TaskID: task.ID, RequestID: request, Kind: "decision", Fingerprint: fp}
	receipt, err := e.ReadWorkOperation(t.Context(), query)
	if err != nil || receipt.Outcome != "unknown" || len(worker.Operations) != 1 {
		t.Fatalf("retired decision was replayed or overwritten: %+v (%v)", receipt, err)
	}
}

func TestDraftCommandDisclosurePreservesUnknownSandboxAndOriginalScope(t *testing.T) {
	for _, tc := range []struct {
		extra string
		ok    bool
	}{{"", true}, {`,"_meta":{"sensitive":true}`, false}, {`,"extra":true`, false}, {`,"command":"different"`, false}} {
		raw := json.RawMessage(`{"type":"command","cwd":"/fixture","command":"example"` + tc.extra + "}")
		var subject v2.RequestPermissionSubject
		if err := json.Unmarshal(raw, &subject); err != nil {
			t.Fatal(err)
		}
		d := draftPermissionDisclosure(&subject, raw)
		if (d != nil) != tc.ok {
			t.Fatal(tc, d)
		}
		if tc.ok {
			a := api.Approval{ID: "draft", Action: "permission", Status: "pending", ChannelDisclosure: d, Details: string(raw), Choices: []api.Choice{{ID: "persist", Label: "Always allow", Scope: "allow_always"}}}
			s, err := textchannel.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			body, ref, err := s.Card(a)
			if err != nil || ref == "" || strings.Contains(body, "绕过沙箱") || !strings.Contains(body, "example") || !strings.Contains(body, "/fixture") || !strings.Contains(body, "始终允许") {
				t.Fatal(body, err)
			}
		}
	}
}

func TestStoppingWorkerRefusesOutstandingChoice(t *testing.T) {
	e, m, _ := receiptFixture(t)
	task, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "start-approval", Prompt: "fixture-command-permission"})
	if err != nil {
		t.Fatal(err)
	}
	card := waitFor(t, e, func(s api.Snapshot) bool { return len(s.Approvals) == 1 }).Approvals[0]
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.workers[task.ID]
	// Reproduce the interval between stop admission and the permission handler exiting.
	s.active.stopSent = true
	defer func() { s.active.stopSent = false }()
	if visible := publicApprovals(s); len(visible) > 0 && visible[0].Available != nil && *visible[0].Available {
		t.Error("stop still offers a live approval")
	}
	if _, err := pendingDecision(s, api.Decision{ID: card.ID, Choice: card.Choices[0].ID}); err == nil {
		t.Error("stop still admits the original choice")
	}
}

func TestWorkerRowsUseOnlyMatchingInputReceipt(t *testing.T) {
	row := api.Item{ID: "message", RequestID: "message", Kind: "user", TurnKey: "run", Status: "unknown"}
	for _, tc := range []struct{ kind, turn, outcome, want string }{
		{"send", "run", "accepted", "completed"}, {"send", "run", "unknown", "unknown"},
		{"send", "other", "accepted", "unknown"}, {"stop", "run", "accepted", "unknown"},
	} {
		s := &session{savedSession: savedSession{Operations: map[string]operation{"message": {Kind: tc.kind, Turn: tc.turn, Outcome: tc.outcome, Terminal: "interrupted"}}}}
		got := projectWorkerSessionItems(s, []api.Item{row}, false)
		if got[0].Status != tc.want {
			t.Errorf("%+v: %q", tc, got[0].Status)
		}
	}
}

// Sanitized AGY 1.6.0 Neon High v1 request from an isolated printf probe.
// Both copies omitted BypassSandbox. Absence carries no confinement evidence.
func TestAGY160CommandWithoutSandboxMarker(t *testing.T) {
	const input = `{"CommandLine":"printf bot_probe","WaitMsBeforeAsync":5000,"toolSummary":"Print a marker"}`
	raw := json.RawMessage(`{"sessionId":"probe","toolCall":{"sessionUpdate":"tool_call","toolCallId":"probe-tool","name":"run_command","args":` + input + `,"status":"pending","kind":"execute","title":"Print","rawInput":` + input + `},"options":[{"optionId":"a","name":"Allow once","kind":"allow_once"},{"optionId":"r","name":"Reject","kind":"reject_once"}]}`)
	var in wire.RequestPermissionRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	card, err := stablePermissionCard(in, raw, "/fixture", Antigravity)
	card.Owner = "task"
	if err != nil || !card.GuardianEligible() || card.Command == nil || card.Command.Line != "printf bot_probe" || !strings.Contains(card.Details, "printf bot_probe") {
		t.Fatal("fully represented command classified user-only or lost payload", err)
	}
	encoded, _ := json.Marshal(card.Command)
	if !strings.Contains(string(encoded), `"bypassSandbox":null`) {
		t.Fatalf("inferred sandbox setting: %s", encoded)
	}
}

func TestUnsupportedWorkerElicitationsRequireOriginalSession(t *testing.T) {
	for _, tc := range []struct{ body, reason string }{
		{`{"mode":"url","sessionId":"original","message":"private","url":"https://example.invalid/private","elicitationId":"id"}`, "external_authorization"},
		{`{"mode":"_future","message":"private","sessionId":"original","unknown":"private"}`, "unsupported_request"},
		{`{"mode":"form","sessionId":"original","message":"private","requestedSchema":{"type":"object","properties":{"value":{"type":"string","extra":true}}}}`, "unsupported_form"},
		{`{"mode":"_future","message":"private","requestId":"unknown","unknown":"private"}`, ""},
	} {
		var input wire.CreateElicitationRequest
		if err := json.Unmarshal([]byte(tc.body), &input); err != nil {
			t.Fatal(err)
		}
		sid, i := elicitationRequest(input, []byte(tc.body), true)
		if tc.reason == "" {
			if sid != nil || i != nil {
				t.Fatal("unbound request acquired a Worker")
			}
			continue
		}
		if sid == nil || *sid != "original" || i == nil || i.card.WorkerRestriction() != tc.reason || len(i.card.Choices) != 1 || i.card.Choices[0].ID != "decline" {
			t.Fatal("lost restricted route", tc.reason)
		}
		if data, _ := json.Marshal(i.card); strings.Contains(string(data), "private") {
			t.Fatal("raw payload leaked")
		}
	}
}
