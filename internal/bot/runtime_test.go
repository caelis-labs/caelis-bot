package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localipc"
)

type fakeEngine struct {
	view        api.Snapshot
	outcome     string
	submissions []api.Submission
	onSubmit    func()
}

func (f *fakeEngine) Snapshot() api.Snapshot { return f.view }
func (f *fakeEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	if f.onSubmit != nil {
		f.onSubmit()
	}
	f.submissions = append(f.submissions, in)
	r := api.Receipt{ID: in.ID, Outcome: f.outcome}
	f.view.LastReceipt = r
	return r, nil
}
func fixture(t *testing.T) (*Runtime, *fakeEngine, *time.Time) {
	t.Helper()
	r, e := New(filepath.Join(t.TempDir(), "bot.json"), nil)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	f := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"}
	r.engine = f
	return r, f, &now
}
func saveReminder(t *testing.T, r *Runtime, id string) Schedule {
	t.Helper()
	s, e := r.Upsert(Schedule{ID: id, Label: id, Prompt: "Synthetic reminder", EveryMinutes: 1})
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestSleepCoalescesAndBusyWorkIsNeverSteered(t *testing.T) {
	r, f, now := fixture(t)
	saveReminder(t, r, "water")
	saveReminder(t, r, "break")
	*now = now.Add(6 * time.Hour)
	f.view.CanSend = false
	f.view.CanSteer = true
	if e := r.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(f.submissions) != 0 || r.State().Wake.Status != "pending" {
		t.Fatal("busy work was changed")
	}
	f.view.CanSend = true
	if e := r.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(f.submissions) != 1 || len(r.State().Wake.ScheduleIDs) != 2 {
		t.Fatal("missed occurrences must coalesce")
	}
	if e := r.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(f.submissions) != 1 {
		t.Fatal("replayed accepted occurrence")
	}

}

type reminderProbe struct {
	*fakeEngine
	probes int
}

func (p *reminderProbe) RequestReconnectProbe() { p.probes++ }

func TestDueOfflineReminderAdvancesOneReconnectProbe(t *testing.T) {
	r, f, now := fixture(t)
	p := &reminderProbe{fakeEngine: f}
	r.engine = p
	saveReminder(t, r, "due")
	*now = now.Add(time.Minute)
	f.view = api.Snapshot{Connection: "offline"}
	for range 3 {
		if err := r.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	id := r.State().Wake.ID
	if p.probes != 1 || len(f.submissions) != 0 || r.State().Wake.Status != "pending" {
		t.Fatal("offline tick replayed reminder or probe")
	}
	f.view = api.Snapshot{Connection: "ready", CanSend: true}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.submissions) != 1 || f.submissions[0].ID != id {
		t.Fatal("original reminder identity lost")
	}
}

func TestUnknownDispatchNeverReplaysAndReconcilesReceipt(t *testing.T) {
	r, f, now := fixture(t)
	saveReminder(t, r, "water")
	*now = now.Add(time.Minute)
	f.outcome = "unknown"
	_ = r.Tick(context.Background())
	id := r.State().Wake.ID
	*now = now.Add(24 * time.Hour)
	for range 3 {
		_ = r.Tick(context.Background())
	}
	if len(f.submissions) != 1 {
		t.Fatal("unknown request replayed")
	}
	f.view.LastReceipt = api.Receipt{ID: id, Outcome: "accepted"}
	_ = r.Tick(context.Background())
	if r.State().Wake.Status != "accepted" {
		t.Fatal("native receipt ignored")
	}
}
func TestPersistenceBeforeDispatchAndStableIdentity(t *testing.T) {
	now := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	var saved, savedAtSubmit Wake
	failedStatus := "pending"
	saveErr := errors.New("test wake write failed")
	f := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"}
	f.onSubmit = func() { savedAtSubmit = saved }
	r := &Runtime{
		residentState: &residentState{},
		provider:      "codex",
		now:           func() time.Time { return now },
		engine:        f,
		// Exercise system delivery with its normal in-memory ledger and no file path.
		deliveries: &systemDeliveryLog{state: systemDeliveryState{Records: map[string]systemDeliveryRecord{}}},
		persistState: func(s State) error {
			if s.Wake == nil {
				return nil
			}
			if s.Wake.Status == failedStatus {
				return saveErr
			}
			saved = *s.Wake
			return nil
		},
	}
	schedule := saveReminder(t, r, "water")
	now = schedule.Next
	if err := r.Tick(t.Context()); !errors.Is(err, saveErr) || len(f.submissions) != 0 {
		t.Fatalf("failed occurrence save did not prevent dispatch: err=%v submissions=%d", err, len(f.submissions))
	}
	if state := r.State(); state.Wake != nil || len(state.Schedules) != 1 || !state.Schedules[0].Next.Equal(schedule.Next) {
		t.Fatalf("failed occurrence save consumed the due reminder: %+v", state)
	}

	failedStatus = "dispatching"
	if err := r.Tick(t.Context()); !errors.Is(err, saveErr) || len(f.submissions) != 0 {
		t.Fatalf("failed dispatch-intent save did not prevent dispatch: err=%v submissions=%d", err, len(f.submissions))
	}
	originalID := saved.ID
	if wake := r.State().Wake; originalID == "" || saved.Status != "pending" || wake == nil || wake.ID != originalID || wake.Status != "pending" {
		t.Fatalf("failed dispatch-intent save lost the saved pending wake: saved=%+v current=%+v", saved, wake)
	}

	failedStatus = ""
	err := r.Tick(t.Context())
	if len(f.submissions) != 1 || f.submissions[0].ID != originalID {
		t.Fatalf("dispatch did not use the original wake %q: submissions=%+v err=%v", originalID, f.submissions, err)
	}
	if savedAtSubmit.ID != originalID || savedAtSubmit.Status != "dispatching" {
		t.Fatalf("submitted %q before saving its dispatch intent: %+v", originalID, savedAtSubmit)
	}
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != originalID || saved.Status != "accepted" {
		t.Fatalf("dispatch did not settle the original wake %q: saved=%+v", originalID, saved)
	}
}
func TestIdenticalSaveDoesNotMoveReminderAndRemovePreservesOtherQueuedWork(t *testing.T) {
	r, f, now := fixture(t)
	s := saveReminder(t, r, "water")
	saveReminder(t, r, "break")
	*now = now.Add(30 * time.Second)
	same := saveReminder(t, r, "water")
	if !same.Next.Equal(s.Next) {
		t.Fatal("retry rescheduled reminder")
	}
	*now = now.Add(time.Minute)
	f.view.CanSend = false
	_ = r.Tick(context.Background())
	if e := r.Remove("water"); e != nil {
		t.Fatal(e)
	}
	w := r.State().Wake
	if w == nil || len(w.ScheduleIDs) != 1 || w.ScheduleIDs[0] != "break" || strings.Contains(w.Prompt, "water") {
		t.Fatal("removed unrelated queued reminder")
	}
}
func TestRestartSkipsQuitPeriodAndDoesNotResetUnknown(t *testing.T) {
	r, _, now := fixture(t)
	saveReminder(t, r, "water")
	originalID := r.State().ID
	r.mu.Lock()
	r.state.Schedules[0].Next = time.Now().Add(-6 * time.Hour)
	r.state.Wake = &Wake{ID: "wake-uncertain", Status: "dispatching"}
	if e := r.saveLocked(); e != nil {
		t.Fatal(e)
	}
	r.mu.Unlock()
	restored, e := New(r.path, nil)
	if e != nil {
		t.Fatal(e)
	}
	s := restored.State()
	if s.ID != originalID || s.Wake == nil || s.Wake.ID != "wake-uncertain" {
		t.Fatalf("restart changed Bot or wake identity: Bot ID=%q wake=%+v", s.ID, s.Wake)
	}
	if s.Wake.Status != "unknown" || !s.Schedules[0].Next.After(time.Now().Add(-time.Second)) {
		t.Fatal("quit gap replayed")
	}
	_ = now
}
func TestDailyScheduleUsesZoneAcrossDST(t *testing.T) {
	loc, e := time.LoadLocation("America/New_York")
	if e != nil {
		t.Fatal(e)
	}
	after := time.Date(2026, 3, 7, 18, 0, 0, 0, loc)
	next, e := nextTime(Schedule{Daily: "18:00", TimeZone: "America/New_York"}, after)
	if e != nil {
		t.Fatal(e)
	}
	if next.Hour() != 18 || next.Sub(after) != 23*time.Hour {
		t.Fatal("daily wall time drifted", next)
	}
}
func TestPrivateBridgeRejectsWrongTokenAndRoundTripsRealMCP(t *testing.T) {
	r, _, _ := fixture(t)
	b, e := Serve(r)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	endpoint := b.listener.Endpoint()
	if !forward(endpoint, toolRequest{Token: "wrong", Name: "bot_clock"}).IsError {
		t.Fatal("unauthenticated command accepted")
	}
	t.Setenv("CAELIS_BOT_ENDPOINT", endpoint)
	t.Setenv("CAELIS_BOT_TOKEN", b.token)
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bot_reminders","arguments":{"operation":"save","id":"test","label":"Test","prompt":"synthetic","everyMinutes":5}}}
`
	var out bytes.Buffer
	if e = RunStdio(strings.NewReader(in), &out); e != nil {
		t.Fatal(e)
	}
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var v map[string]any
		if json.Unmarshal([]byte(line), &v) != nil {
			t.Fatal("invalid MCP output")
		}
		lines = append(lines, v)
	}
	if len(lines) != 3 || len(r.State().Schedules) != 1 || lines[2]["result"].(map[string]any)["isError"] != false {
		t.Fatal("MCP invocation did not reach host")
	}
	if b.listener.Address().Transport == localipc.UnixSocket {
		info, e := os.Stat(endpoint)
		if e != nil || info.Mode().Perm() != 0600 {
			t.Fatal("socket permissions")
		}
	} else if b.listener.Address().Transport != localipc.NamedPipe {
		t.Fatal("unknown private transport")
	}
	// The round trip above exercises localipc.Dial's native peer check on
	// Windows; Named Pipe DACL and PID/SID checks have their own native tests.
}

func TestPrivateBridgeAuthenticatesServiceAndVersion(t *testing.T) {
	r, _, _ := fixture(t)
	bridge, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	config := bridge.Config("fixture")
	var schedule *api.ToolConnection
	for _, service := range config.Services {
		scoped := config.ForService(service)
		if scoped == nil || scoped.Env["CAELIS_BOT_TOKEN"] == "" || scoped.Env["CAELIS_BOT_TOKEN"] == config.Env["CAELIS_BOT_TOKEN"] {
			t.Fatal("missing independent bearer", service.Name)
		}
		if service.Name == "caelis_schedule" {
			schedule = scoped
		}
	}
	if schedule == nil {
		t.Fatal("schedule service missing")
	}
	endpoint, token := schedule.Env["CAELIS_BOT_ENDPOINT"], schedule.Env["CAELIS_BOT_TOKEN"]
	call := toolRequest{Token: token, ID: json.RawMessage(`1`), Version: 2, Name: "bot_schedule", Arguments: json.RawMessage(`{"request":{"type":"context"}}`)}
	if out := forward(endpoint, call); out.IsError {
		t.Fatal("scoped call failed")
	}
	call.Name, call.Arguments = "bot_tasks", json.RawMessage(`{"request":{"type":"environments"}}`)
	if err := r.ConfigureTasks(&compactTasks{}, nil); err != nil {
		t.Fatal(err)
	}
	if out := forward(endpoint, call); !out.IsError {
		t.Fatal("a valid bearer reached a sibling service")
	}
	call.Name, call.Arguments, call.Version = "bot_clock", json.RawMessage(`{}`), 1
	if out := forward(endpoint, call); !out.IsError {
		t.Fatal("a scoped bearer authenticated the legacy protocol")
	}
	call.Token = config.Env["CAELIS_BOT_TOKEN"]
	if out := forward(endpoint, call); out.IsError {
		t.Fatal("the original aggregate protocol no longer works")
	}
}

type scopedResidentFixture struct{ *fakeEngine }

func (scopedResidentFixture) ResidentMCPInvocation(string, string) (api.ToolInvocation, bool) {
	return api.ToolInvocation{}, false
}

func TestDirectACPStillPublishesDream(t *testing.T) {
	r, engine, _ := fixture(t)
	r.provider, r.engine = "antigravity", scopedResidentFixture{engine}
	bridge, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	path, err := bridge.Config("fixture").PublishScopedMCP(t.TempDir(), "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	c, err := readResidentMCPConnection(path)
	if err != nil || !strings.Contains(string(encoded(c.Catalog)), "bot_dream") || strings.Contains(string(encoded(c.Catalog)), "bot_gesture") {
		t.Fatal("invalid direct ACP catalog", err)
	}
}

func TestStaleStdioCannotForwardGesture(t *testing.T) {
	input := `{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_gesture","arguments":{"action":"nod"}}}
`
	t.Setenv("CAELIS_BOT_TOOL_CATALOG", `[{"name":"bot_gesture"},{"name":"bot_tasks"}]`)
	var out bytes.Buffer
	err := serveStdio(strings.NewReader(input), &out, os.Getenv, func(toolRequest) toolResult {
		t.Fatal("forwarded retired tool")
		return toolResult{}
	})
	if err != nil || strings.Contains(out.String(), "bot_gesture") || !strings.Contains(out.String(), "bot_tasks") || !strings.Contains(out.String(), `"isError":true`) {
		t.Fatal("stale catalog or call accepted", err)
	}
}

func TestCaelisResidentBridgeKeepsHostAccessControl(t *testing.T) {
	r, err := NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.engine = &legacyDreamEngine{state: api.ConversationState{Session: "resident"}}
	if err := r.ConfigureTasks(&compactTasks{}, nil); err != nil {
		t.Fatal(err)
	}
	bridge, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	config := bridge.Config("fixture")
	path, err := config.PublishCaelisMCP(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	connection, err := readResidentMCPConnection(path)
	if err != nil {
		t.Fatal(err)
	}
	call := toolRequest{Token: connection.Token, ID: json.RawMessage(`"stdio:call"`), Version: caelisMCPBridgeVersion,
		Name: "bot_tasks", Arguments: json.RawMessage(`{"request":{"type":"list"}}`)}
	if out := forward(connection.Endpoint, call); out.IsError {
		t.Fatal("authorized task listing failed", out)
	}
	for _, test := range []struct {
		token, name string
		version     int
	}{
		{"unrelated-service-token", "bot_tasks", caelisMCPBridgeVersion},
		{connection.Token, "bot_dream", caelisMCPBridgeVersion},
		{connection.Token, "bot_gesture", caelisMCPBridgeVersion},
		{connection.Token, "bot_tasks", 2},
	} {
		invalid := call
		invalid.Token, invalid.Name, invalid.Version = test.token, test.name, test.version
		if out := forward(connection.Endpoint, invalid); !out.IsError {
			t.Fatal("task service bypassed its local bridge scope")
		}
	}
	bridge.Close()
	if out := forward(connection.Endpoint, call); !out.IsError {
		t.Fatal("closed task bridge accepted a call")
	}
}

func TestGestureAllowlist(t *testing.T) {
	r, _, _ := fixture(t)
	seen := ""
	r.action = func(action string) error { seen = action; return nil }
	if r.Perform("approve") == nil || seen != "" {
		t.Fatal("gesture gained execution authority")
	}
	if e := r.Perform("nod"); e != nil || seen != "nod" {
		t.Fatal("valid action missing")
	}
}

func TestBotApprovalIsAnExplicitToolAllowlist(t *testing.T) {
	r, _, _ := fixture(t)
	b, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c := b.Config("synthetic")
	if len(c.ApprovedTools) != 4 {
		t.Fatal("approval scope grew without review")
	}
	policy := map[string]bool{}
	for _, name := range c.ApprovedTools {
		policy[name] = true
	}
	for _, name := range []string{"bot_schedule", "bot_tasks", "bot_interactions", "bot_dream"} {
		if !policy[name] {
			t.Fatal("owned tool approval missing", name)
		}
	}

	for _, spec := range toolSpecs() {
		tool := spec.(map[string]any)
		if tool["description"] == "" {
			t.Fatal("catalog/policy mismatch")
		}
	}
}

func TestIdentitySharedButSchedulesCannotCrossRuntime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.json")
	first, e := NewForRuntime(path, "codex", nil)
	if e != nil {
		t.Fatal(e)
	}
	saved := saveReminder(t, first, "codex-only")
	second, e := NewForRuntime(path, "caelis", nil)
	if e != nil {
		t.Fatal(e)
	}
	if first.State().ID != second.State().ID {
		t.Fatal("runtime switch replaced Bot identity")
	}
	if _, e = second.Upsert(Schedule{ID: "codex-only", Label: "changed", Prompt: "changed", EveryMinutes: 1}); e == nil {
		t.Fatal("other runtime replaced schedule")
	}
	if e = second.Remove("codex-only"); e == nil {
		t.Fatal("other runtime removed schedule")
	}
	engine := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"}
	second.engine = engine
	second.now = func() time.Time { return saved.Next.Add(time.Minute) }
	if e = second.Tick(t.Context()); e != nil {
		t.Fatal(e)
	}
	if len(engine.submissions) != 0 || !second.State().Schedules[0].Next.Equal(saved.Next) {
		t.Fatal("reminder ran on wrong runtime")
	}
}

func TestQueuedWakeRetainsRuntimeAcrossRestart(t *testing.T) {
	r, f, now := fixture(t)
	saveReminder(t, r, "queued")
	*now = now.Add(time.Minute)
	f.view.CanSend = false
	if e := r.Tick(t.Context()); e != nil {
		t.Fatal(e)
	}
	wake := *r.State().Wake
	other, e := NewForRuntime(r.path, "caelis", nil)
	if e != nil {
		t.Fatal(e)
	}
	engine := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"}
	other.engine = engine
	if e = other.Tick(t.Context()); e != nil {
		t.Fatal(e)
	}
	if len(engine.submissions) != 0 || other.State().Wake.ID != wake.ID || !strings.Contains(other.Status(), "所属运行时") {
		t.Fatal("queued activation crossed runtime")
	}
	resumed, e := NewForRuntime(r.path, "codex", nil)
	if e != nil {
		t.Fatal(e)
	}
	resumed.engine = engine
	if e = resumed.Tick(t.Context()); e != nil {
		t.Fatal(e)
	}
	if len(engine.submissions) != 1 || engine.submissions[0].ID != wake.ID {
		t.Fatal("original wake not resumed")
	}
}

func TestApplicationToolHandlerHonorsCancellationAndShutdown(t *testing.T) {
	r, _, _ := fixture(t)
	defs := r.Definitions()
	if len(defs) != 6 {
		t.Fatal("incomplete application catalog")
	}
	defs[0].Name = "foreign"
	if r.Definitions()[0].Name == "foreign" {
		t.Fatal("catalog mutated")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out := r.callLegacyTool(ctx, "bot_reminders", json.RawMessage(`{"operation":"save","id":"no-write","label":"no","prompt":"no","everyMinutes":1}`)); !out.IsError || len(r.State().Schedules) != 0 {
		t.Fatal("cancelled tool mutated state")
	}
	if out := r.callLegacyTool(t.Context(), "bot_clock", json.RawMessage(`{}`)); out.IsError {
		t.Fatal(out)
	}
	r.Stop()
	if out := r.callLegacyTool(t.Context(), "bot_clock", json.RawMessage(`{}`)); !out.IsError {
		t.Fatal("stopped host still callable")
	}
}

func TestApplicationToolSchemasHaveValidRequiredFields(t *testing.T) {
	r, _, _ := fixture(t)
	for _, definition := range r.Definitions() {
		t.Run(definition.Name, func(t *testing.T) {
			var schema map[string]any
			if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
				t.Fatal(err)
			}
			properties, ok := schema["properties"].(map[string]any)
			if !ok {
				t.Fatal("tool inputs need object properties")
			}
			if raw, present := schema["required"]; present {
				required, ok := raw.([]any)
				if !ok {
					t.Fatal("JSON Schema required must be an array, not null")
				}
				for _, field := range required {
					name, ok := field.(string)
					if !ok || properties[name] == nil {
						t.Fatal("required field is not a defined input property")
					}
				}
			}
		})
	}
}

type grantEngine struct {
	*fakeEngine
	background [][]string
}

func (f *grantEngine) AuthorizeBackground(context.Context, string, string) error { return nil }
func (f *grantEngine) RevokeBackground(context.Context, string) error            { return nil }
func (f *grantEngine) SubmitSystem(_ context.Context, message api.SystemMessage) (api.Receipt, error) {
	in, ids := message.NativeInput(), message.Grants
	f.background = append(f.background, append([]string(nil), ids...))
	r := api.Receipt{ID: in.ID, Outcome: "accepted"}
	f.view.LastReceipt = r
	return r, nil
}
func TestGrantedRemindersDispatchIndividuallyWithoutUserSubmit(t *testing.T) {
	r, f, now := fixture(t)
	g := &grantEngine{fakeEngine: f}
	r.engine = g
	saveReminder(t, r, "water")
	saveReminder(t, r, "break")
	*now = now.Add(time.Minute)
	for range 3 {
		if e := r.Tick(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	if len(f.submissions) != 0 || len(g.background) != 2 || len(g.background[0]) != 1 || len(g.background[1]) != 1 || g.background[0][0] == g.background[1][0] {
		t.Fatal("grant wakes must be separate, exactly once, and never user messages", g.background, f.submissions)
	}
}

func TestReadOnlyToolsCannotCreateBackgroundWork(t *testing.T) {
	r, engine, _ := fixture(t)
	for _, name := range []string{"bot_reminders_list", "bot_care_read"} {
		for _, args := range []string{`{"operation":"save","id":"injected","prompt":"not authorized"}`, `{"operation":"configure","policy":{}}`, `{"operation":"remove","id":"existing"}`} {
			if out := r.callLegacyTool(t.Context(), name, json.RawMessage(args)); !out.IsError {
				t.Fatal("read-only route accepted mutation", name)
			}
		}
	}
	if len(r.State().Schedules) != 0 || len(engine.submissions) != 0 {
		t.Fatal("read-only path changed work")
	}
	if r.callLegacyTool(t.Context(), "bot_reminders_list", json.RawMessage(`{}`)).IsError {
		t.Fatal("read-only listing rejected")
	}
}

func (f *fakeEngine) SubmitSystem(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	return f.Submit(ctx, message.NativeInput(), nil)
}
func (f *fakeEngine) SystemReceipt(id string) api.Receipt {
	if f.view.LastReceipt.ID == id {
		return f.view.LastReceipt
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}
