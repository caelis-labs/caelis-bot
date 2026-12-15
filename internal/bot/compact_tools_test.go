package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type compactTasks struct {
	catalogFixture
	start         api.TaskStart
	sent          api.TaskMessage
	reads, stops  int
	execution     string
	starts, sends int
}

type uncertainCompactTasks struct{ compactTasks }

func (f *uncertainCompactTasks) StartTask(_ context.Context, in api.TaskStart) (api.Task, error) {
	f.start = in
	f.starts++
	return api.Task{ID: "owned", Status: "unknown", Outcome: "unknown"}, context.DeadlineExceeded
}
func TestUnconfirmedDelegationReturnsOriginalOperationForReconciliation(t *testing.T) {
	r, _, _ := fixture(t)
	f := &uncertainCompactTasks{}
	r.ConfigureTasks(f, nil)
	invocation := api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "lost-create"}
	ctx := api.WithToolInvocation(t.Context(), invocation)
	out := r.CallTool(ctx, "delegate", json.RawMessage(`{"title":"Review","prompt":"Check assigned source"}`))
	if !out.IsError {
		t.Fatal("unknown became success")
	}
	data := out.StructuredContent["data"].(map[string]any)
	if data["requestId"] != toolSubmissionID(invocation) || data["id"] != "owned" || f.starts != 1 {
		t.Fatal("original receipt is not available to reconcile", data)
	}
}

func (f *compactTasks) StartTask(_ context.Context, in api.TaskStart) (api.Task, error) {
	f.start = in
	f.starts++
	return api.Task{ID: "owned", Status: "working", Outcome: "accepted"}, nil
}
func (f *compactTasks) SendTask(_ context.Context, in api.TaskMessage) (api.Task, error) {
	f.sent = in
	f.sends++
	return api.Task{ID: "owned", Status: "working", Outcome: "accepted"}, nil
}
func (f *compactTasks) ReadTask(context.Context, string) (api.Task, error) {
	f.reads++
	return api.Task{ID: "owned", Status: "completed", Outcome: "accepted", Result: "verified fixture"}, nil
}
func (f *compactTasks) ReadTaskRequest(ctx context.Context, id string) (api.Task, error) {
	if id != f.start.RequestID {
		return api.Task{}, context.Canceled
	}
	return f.ReadTask(ctx, "owned")
}
func (f *compactTasks) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	if f.execution == "" {
		f.execution = "turn"
	}
	return api.WorkObservation{State: api.WorkState{Activity: "active", ExecutionKey: f.execution, Task: api.Task{ID: "owned", Status: "working", StatusCurrent: true}}}, nil
}
func (f *compactTasks) StopTaskAt(ctx context.Context, id, token string) (api.Task, error) {
	if token != api.WorkerStopTokenFor("owned", f.execution, "") {
		return api.Task{}, errors.New("execution changed")
	}
	return f.StopTask(ctx, id)
}
func TestModelStopCannotFollowContinuation(t *testing.T) {
	for _, invocation := range []api.ToolInvocation{
		{Provider: "codex", Session: "resident", Turn: "turn", CallID: "stop-original"},
		{Provider: "caelis", CaelisMCP: true, CallID: "stdio:stop-original"},
	} {
		t.Run(invocation.Provider, func(t *testing.T) {
			r, _, _ := fixture(t)
			f := &compactTasks{}
			r.ConfigureTasks(f, nil)
			ctx := api.WithToolInvocation(t.Context(), invocation)
			stop := func(task string) api.ToolResult {
				return r.CallTool(ctx, "tasks", encoded(map[string]any{"request": map[string]string{"type": "stop", "task": task}}))
			}
			if !stop("other").IsError || stop("owned").IsError {
				t.Fatal("wrong stop admission")
			}
			f.execution = "next"
			if !stop("owned").IsError || f.stops != 1 {
				t.Fatal("replayed stop hit a later turn")
			}
		})
	}
}
func (f *compactTasks) StopTask(context.Context, string) (api.Task, error) {
	f.stops++
	return api.Task{ID: "owned", Status: "working"}, nil
}
func (*compactTasks) TaskMachines() []api.TaskMachine {
	return []api.TaskMachine{{ID: "remote-one", Name: "Fedora", Ready: true}, {ID: "remote-two", Name: "Other", Ready: false}}
}
func (f *compactTasks) QueryTaskHistory(q api.TaskHistoryQuery) ([]api.TaskHistoryEntry, error) {
	f.calls++
	return []api.TaskHistoryEntry{{ID: "owned", Title: "Review", Status: "working", Environment: "local", CreatedAt: "2026-10-13T10:00:00Z"}}, nil
}
func (f *compactTasks) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	f.reads++
	return api.TaskConversation{Status: "working", Messages: []api.TaskConversationMessage{{ID: "user-1", Role: "user", Text: "Review assigned project"}, {ID: "assistant-1", Role: "assistant", Text: "progress"}}}, nil
}
func invokeCompact(t *testing.T, r *Runtime, name, raw string) api.ToolResult {
	t.Helper()
	out := r.CallTool(t.Context(), name, json.RawMessage(raw))
	if out.IsError {
		t.Fatalf("%s: %v", name, out.Content)
	}
	return out
}
func TestDelegateCreationEffort(t *testing.T) {
	r, _, _ := fixture(t)
	f := &compactTasks{}
	r.ConfigureTasks(f, nil)
	ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "effort-choice"})
	for _, bad := range []string{`{"prompt":"x","task":"owned","effort":"deep"}`, `{"prompt":"x","effort":""}`, `{"prompt":"x","effort":" "}`, `{"prompt":"x","effort":42}`} {
		if !r.CallTool(ctx, "delegate", json.RawMessage(bad)).IsError || f.starts+f.sends != 0 {
			t.Fatal(bad)
		}
	}
	out := r.CallTool(ctx, "delegate", json.RawMessage(`{"prompt":"x","environment":"remote-one","profile":"target","effort":"deep"}`))
	if out.IsError || f.start.Profile != "target" || f.start.Machine != "remote-one" || f.start.Effort != "deep" {
		t.Fatal(out, f.start)
	}
}

func TestCompactTaskFlowsAndInvalidBranches(t *testing.T) {
	r, _, _ := fixture(t)
	f := &compactTasks{}
	r.ConfigureTasks(f, nil)
	call := func(id, raw string) api.ToolResult {
		ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: id})
		return r.CallTool(ctx, "delegate", json.RawMessage(raw))
	}
	out := call("start-once", `{"title":"Review","prompt":"Review assigned project"}`)
	firstID := f.start.RequestID
	if out.IsError || f.start.RequestID != toolSubmissionID(api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "start-once"}) {
		t.Fatal("native invocation did not own start", out, f.start)
	}
	if retry := call("start-once", `{"title":"Review","prompt":"Review assigned project"}`); retry.IsError || f.start.RequestID == "" {
		t.Fatal("same invocation receipt failed", retry)
	}
	if different := call("another-call", `{"title":"Review","prompt":"Review assigned project"}`); different.IsError || f.starts != 3 || f.start.RequestID == firstID {
		t.Fatal("distinct same-text invocation deduplicated", different, f.starts)
	}
	out = invokeCompact(t, r, "tasks", `{"request":{"type":"read","task":"owned"}}`)
	if out.StructuredContent["data"].(map[string]any)["status"] != "working" {
		t.Fatal("read confused with completion", out)
	}
	out = call("continue-once", `{"task":"owned","prompt":"Check result"}`)
	if out.IsError || f.sent.ID != "owned" || f.sent.RequestID == "" || f.start.Machine != "" {
		t.Fatal("binding overwritten")
	}
	out = invokeCompact(t, r, "models", `{"request":{"type":"environments"}}`)
	if len(out.StructuredContent["data"].([]map[string]string)) != 3 {
		t.Fatal("environment list", out)
	}
	for _, op := range []string{"pin", "finish", "observe", "reconcile", "file", "profiles", "environments"} {
		if !r.CallTool(t.Context(), "tasks", encoded(map[string]any{"request": map[string]string{"type": op, "task": "owned"}})).IsError {
			t.Fatal(op)
		}
	}
	if f.stops != 0 || f.pinned != "" {
		t.Fatal("pin executed worker")
	}
	invokeCompact(t, r, "tasks", `{"request":{"type":"stop","task":"owned"}}`)
	if f.stops != 1 {
		t.Fatal("stop missing")
	}
	before := f.calls
	for _, raw := range []string{`{"request":{"type":"list","limit":51}}`, `{"request":{"type":"read","task":"owned","requestId":"start-once"}}`, `{"request":{"type":"watchlist","action":"clear","task":"owned"}}`, `{"request":{"type":"read","task":"owned","view":"history","messageId":"assistant-1","limit":1}}`, `{"request":{"type":"list","runtime":"codex"}}`, `{"request":{"type":"list","type":"stop","task":"owned"}}`} {
		if !r.CallTool(t.Context(), "tasks", json.RawMessage(raw)).IsError {
			t.Fatal("invalid branch accepted", raw)
		}
	}
	for _, raw := range []string{`{"task":"owned","prompt":"x","title":"new title"}`, `{"task":"owned","prompt":"x","environment":"remote-one"}`, `{"request":{"type":"start","requestId":"small","prompt":"x"}}`} {
		if !call("invalid", raw).IsError {
			t.Fatal("invalid delegation")
		}
	}
	if !call("start-once", `{"title":"Review","prompt":"different"}`).IsError {
		t.Fatal("original invocation intent changed")
	}
	if f.calls != before {
		t.Fatal("invalid query reached manager")
	}
}

func TestTaskReadUsesCompletedMessageIdentityAndUTF8ByteFolding(t *testing.T) {
	value := strings.Repeat("界", 400)
	folded := collapsedTaskText(value)
	if !utf8.ValidString(folded) || !strings.Contains(folded, "[已折叠 ") || len(folded) >= len(value) {
		t.Fatal("UTF-8 byte summary corrupted", folded)
	}
	if got := collapsedTaskText("short 文本"); got != "short 文本" {
		t.Fatal("short message altered", got)
	}
	r, _, _ := fixture(t)
	f := &compactTasks{}
	r.ConfigureTasks(f, nil)
	out := invokeCompact(t, r, "tasks", `{"request":{"type":"read","task":"owned","view":"history","messageId":"assistant-1"}}`)
	data := out.StructuredContent["data"].(map[string]any)
	if data["status"] != "working" || data["message"].(api.TaskConversationMessage).Text != "progress" || data["messages"] != nil {
		t.Fatal("detail repeated list fields", data)
	}
	if !r.CallTool(t.Context(), "tasks", json.RawMessage(`{"request":{"type":"read","task":"owned","view":"history","messageId":"missing"}}`)).IsError {
		t.Fatal("unknown native message ID became empty success")
	}
}
func TestCompactScheduleRegistrationAndNamespaces(t *testing.T) {
	r, base, now := fixture(t)
	grant := &scheduleGrantEngine{fakeEngine: base, deny: true}
	r.engine = grant
	calendar := `{"request":{"type":"save","id":"same-id","label":"Calendar","prompt":"Reminder","trigger":{"type":"calendar","timeZone":"UTC","schedule":{"type":"interval","everyMinutes":1}}}}`
	invokeCompact(t, r, "schedule_update", calendar)
	if grant.authorized != "" {
		t.Fatal("calendar registration called the old grant hook")
	}
	invokeCompact(t, r, "schedule_update", `{"request":{"type":"after","id":"same-id","seconds":60,"label":"Event","context":"Follow up"}}`)
	if len(r.events.Snapshot().Plans) != 1 || grant.authorized != "" {
		t.Fatal("native event schedule required a callback grant")
	}
	out := invokeCompact(t, r, "schedule", `{"request":{"type":"list","limit":1}}`)
	data := out.StructuredContent["data"].(map[string]any)
	cursor := data["nextCursor"].(string)
	invokeCompact(t, r, "schedule", `{"request":{"type":"list","limit":1,"cursor":"`+cursor+`"}}`)
	if !r.CallTool(t.Context(), "schedule", json.RawMessage(`{"request":{"type":"list","kind":"calendar","cursor":"`+cursor+`"}}`)).IsError {
		t.Fatal("cursor filters not fenced")
	}
	if !r.CallTool(t.Context(), "schedule", json.RawMessage(`{"request":{"type":"test","when":"true","sample":{}}}`)).IsError {
		t.Fatal("retired CEL condition test accepted")
	}
	if !r.CallTool(t.Context(), "schedule_update", json.RawMessage(`{"request":{"type":"dry_run","observe":"echo {}","when":"true"}}`)).IsError {
		t.Fatal("retired dry_run accepted")
	}
	invokeCompact(t, r, "schedule_update", `{"request":{"type":"remove","automation":"calendar:same-id"}}`)
	if len(r.State().Schedules) != 0 || len(r.events.Snapshot().Plans) != 1 {
		t.Fatal("namespace collision")
	}
	invokeCompact(t, r, "schedule_update", `{"request":{"type":"remove","automation":"schedule:same-id"}}`)
	if r.events.Snapshot().Plans[0].Status != "cancelled" {
		t.Fatal("event remove")
	}
	*now = now.Add(time.Minute)
	r.Tick(t.Context())
	if len(base.submissions) != 0 {
		t.Fatal("removed schedule still dispatched")
	}
	for _, raw := range []string{`{"request":{"type":"context","prompt":"write"}}`, `{"request":{"type":"test","trigger":{"type":"event","sources":["clock.minute"],"condition":"true","timeZone":"UTC"},"event":{},"policy":{}}}`} {
		if !r.CallTool(t.Context(), "schedule", json.RawMessage(raw)).IsError {
			t.Fatal("read gained write")
		}
	}
}
func TestGestureIsHostOnly(t *testing.T) {
	r, _, _ := fixture(t)
	calls := 0
	r.action = func(string) error { calls++; return nil }
	for _, defs := range [][]api.ToolDefinition{r.Definitions(), r.LegacyDefinitions()} {
		for _, d := range defs {
			if d.Name == "bot_gesture" {
				t.Error("gesture still discoverable")
			}
		}
	}
	args := json.RawMessage(`{"action":"nod"}`)
	current := r.CallTool(t.Context(), "bot_gesture", args)
	legacy := r.callLegacyTool(t.Context(), "bot_gesture", args)
	if !current.IsError || !legacy.IsError || calls != 0 {
		t.Fatal("model reached the native character")
	}
	for _, action := range []string{"attention", "nod", "celebrate"} {
		if err := r.Perform(action); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 {
		t.Fatal("host animation path changed")
	}
}

func TestCompactTransportUncertaintyKeepsOriginalRecovery(t *testing.T) {
	out := forwardFailure(toolRequest{Version: 2, Name: "delegate", Arguments: json.RawMessage(`{"prompt":"Test"}`)}, "Connection interrupted")
	if !out.IsError || out.StructuredContent["outcome"] != "unknown" || out.StructuredContent["next"] != nil {
		t.Fatal("transport uncertainty suggested a new model ID", out)
	}
	out = forwardFailure(toolRequest{Version: 2, Name: "interactions", Arguments: json.RawMessage(`{"request":{"type":"decide","approval":"original","choice":"once"}}`)}, "Connection interrupted")
	if !out.IsError || out.StructuredContent["outcome"] != "unknown" || string(encoded(out.StructuredContent["next"])) != string(encoded(approvalRead("original"))) {
		t.Fatal("lost original approval after transport failure")
	}
}

func TestCompactBudgetPreservesMutationReceipt(t *testing.T) {
	out := compactValue(map[string]any{"ok": true, "outcome": "accepted", "data": map[string]any{"id": "original-task", "status": "working", "result": strings.Repeat("x", 40000)}, "next": map[string]any{"tool": "tasks", "request": map[string]any{"type": "read", "task": "original-task"}}}, false)
	if !out.IsError || out.StructuredContent["nativeOK"] != true || out.StructuredContent["outcome"] != "accepted" || out.StructuredContent["data"].(map[string]any)["id"] != "original-task" {
		t.Fatal("budget lost original native receipt")
	}
	b, _ := json.Marshal(out)
	if len(b) > 32<<10 {
		t.Fatal("unbounded fallback")
	}
}

type sshConfigTasks struct{ compactTasks }

func (*sshConfigTasks) SSHHosts() (api.SSHHosts, error) {
	return api.SSHHosts{Hosts: []string{"fedora"}}, nil
}
func TestSSHHostsExposeSuggestionsWithoutFileManagement(t *testing.T) {
	r, _, _ := fixture(t)
	f := &sshConfigTasks{}
	r.ConfigureTasks(f, nil)
	out := invokeCompact(t, r, "tasks", `{"request":{"type":"ssh_hosts"}}`)
	b, _ := json.Marshal(out.StructuredContent)
	if !strings.Contains(string(b), "fedora") || strings.Contains(string(b), "path") || f.starts != 0 {
		t.Fatal(string(b))
	}
	if !r.CallTool(t.Context(), "tasks", json.RawMessage(`{"request":{"type":"ssh_config"}}`)).IsError {
		t.Fatal("retired file management route exposed")
	}
}

type rejectedCreationTasks struct {
	compactTasks
	err error
}

func (f *rejectedCreationTasks) StartTask(_ context.Context, in api.TaskStart) (api.Task, error) {
	f.starts++
	f.start = in
	return api.Task{ID: "rejected-original", Status: "failed", Outcome: "rejected"}, f.err
}
func TestDelegateDefiniteCreationRejectionNotUnconfirmed(t *testing.T) {
	for _, definite := range []bool{true, false} {
		r, _, _ := fixture(t)
		cause := errors.New("private workspace")
		var err error = cause
		if definite {
			err = &api.WorkMessageRejection{Cause: cause}
		}
		f := &rejectedCreationTasks{err: err}
		r.ConfigureTasks(f, nil)
		ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "creation"})
		out := r.CallTool(ctx, "delegate", json.RawMessage(`{"title":"Review","prompt":"Review project"}`))
		want := "unconfirmed"
		if definite {
			want = "submission_rejected"
		}
		if !out.IsError || out.StructuredContent["error"].(map[string]string)["code"] != want || f.starts != 1 {
			t.Fatalf("wrong receipt: %#v", out)
		}
		if out.StructuredContent["data"].(map[string]any)["id"] != "rejected-original" {
			t.Fatal("original identity lost")
		}
	}
}
