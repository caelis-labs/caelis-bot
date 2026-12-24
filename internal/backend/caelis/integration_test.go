package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
)

type modelStep struct {
	BuildArgs func() any
	Reply     string
	Name      string
	CallID    string
	Args      any
	Block     <-chan struct{}
	Entered   chan<- struct{}
}
type acceptanceModel struct {
	mu        sync.Mutex
	plans     map[string][]modelStep
	nextReply string
	counts    map[string]int
	requests  map[string][]map[string]any
	sequence  int
}

var casePattern = regexp.MustCompile(`CASE_[A-Z_]+`)

func hasNativeMCPServer(servers []wire.SessionMCPServer, name string) bool {
	for _, server := range servers {
		if server.Name == name {
			return true
		}
	}
	return false
}

func newAcceptanceModel() *acceptanceModel {
	return &acceptanceModel{plans: map[string][]modelStep{}, counts: map[string]int{}, requests: map[string][]map[string]any{}}
}
func (m *acceptanceModel) serve(w http.ResponseWriter, r *http.Request) {
	m.serveCase(w, r, "")
}
func (m *acceptanceModel) serveCase(w http.ResponseWriter, r *http.Request, key string) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	cases := casePattern.FindAllString(string(raw), -1)
	if key == "" && len(cases) > 0 {
		key = cases[len(cases)-1]
	}
	m.mu.Lock()
	var step modelStep
	if m.nextReply != "" {
		step.Reply = m.nextReply
		m.nextReply = ""
	} else {
		index := m.counts[key]
		m.counts[key]++
		m.requests[key] = append(m.requests[key], body)
		if index < len(m.plans[key]) {
			step = m.plans[key][index]
		}
	}
	m.sequence++
	seq := m.sequence
	m.mu.Unlock()
	if step.Entered != nil {
		select {
		case step.Entered <- struct{}{}:
		default:
		}
	}
	if step.Block != nil {
		select {
		case <-step.Block:
		case <-r.Context().Done():
			return
		}
	}
	if step.BuildArgs != nil {
		step.Args = step.BuildArgs()
	}
	args, _ := json.Marshal(step.Args)
	reply := step.Reply
	if reply == "" {
		reply = "ACCEPTANCE_COMPLETE"
	}
	id := fmt.Sprintf("fixture-%d", seq)
	if step.CallID != "" {
		id = step.CallID
	}
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(w, "data: %s\n\n", b) }
	if _, responses := body["input"]; responses {
		if step.Name != "" {
			emit(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": id, "type": "function_call", "call_id": id, "name": step.Name}})
			emit(map[string]any{"type": "response.function_call_arguments.delta", "item_id": id, "output_index": 0, "delta": string(args)})
			emit(map[string]any{"type": "response.completed", "response": map[string]any{"model": body["model"], "status": "completed", "output": []any{map[string]any{"id": id, "type": "function_call", "call_id": id, "name": step.Name, "arguments": string(args)}}}})
		} else {
			emit(map[string]any{"type": "response.output_text.delta", "item_id": id, "output_index": 0, "delta": reply})
			emit(map[string]any{"type": "response.completed", "response": map[string]any{"model": body["model"], "status": "completed", "output": []any{map[string]any{"id": id, "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": reply}}}}}})
		}
	} else {
		delta := map[string]any{"role": "assistant", "content": reply}
		finish := "stop"
		if step.Name != "" {
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": step.Name, "arguments": string(args)}}}}
			finish = "tool_calls"
		}
		emit(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}
func (m *acceptanceModel) set(key string, steps ...modelStep) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plans[key] = steps
}
func (m *acceptanceModel) replyNext(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextReply = text
}
func (m *acceptanceModel) seen(key string) []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clone(m.requests[key])
}

type acceptanceTools struct {
	defs []api.ToolDefinition
	call func(context.Context, string, json.RawMessage) api.ToolResult
}

func (h *acceptanceTools) Definitions() []api.ToolDefinition { return h.defs }
func (h *acceptanceTools) CallTool(ctx context.Context, name string, args json.RawMessage) api.ToolResult {
	return h.call(ctx, name, args)
}
func fixtureDefinitions(kind string) []api.ToolDefinition {
	out := []api.ToolDefinition{}
	for _, name := range []string{"FixtureLookup", "FixtureDelegate", "FixtureSchedule", "FixtureNativeEvent"} {
		out = append(out, api.ToolDefinition{Name: name, Description: "Controlled acceptance tool", InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"key":{"type":%q}},"additionalProperties":false}`, kind))})
	}
	return out
}
func waitAcceptance(t *testing.T, ctx context.Context, check func() bool) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for !check() {
		select {
		case <-ctx.Done():
			t.Fatal("acceptance condition timed out")
		case <-tick.C:
		}
	}
}
func waitTurn(t *testing.T, ctx context.Context, s *Session, previous string) {
	t.Helper()
	waitAcceptance(t, ctx, func() bool {
		v := s.Snapshot()
		allowFixtureMCP(t, ctx, s, v.Approvals)
		if v.CurrentTurn == "" || v.CurrentTurn == previous || !v.CanSend {
			return false
		}
		switch v.Phase {
		case "completed":
			return true
		case "failed", "interrupted":
			t.Fatalf("turn ended %s: %s", v.Phase, v.Message)
		case "idle":
			observed := s.ConversationState()
			if observed.Turn != v.CurrentTurn {
				return false
			}
			if observed.Status != "" {
				return observed.Status == "completed"
			}
			// After a Host restart, replacement history can include the
			// completed reply without the live run lifecycle. Require sync
			// and the fixture's final reply on this exact new turn.
			return observed.Observed && observed.Idle && slices.ContainsFunc(v.Items, func(item api.Item) bool {
				return item.TurnKey == v.CurrentTurn && item.Kind == "assistant" &&
					item.Status == "completed" && item.Text == "ACCEPTANCE_COMPLETE"
			})
		}
		return false
	})
}
func submitAcceptance(t *testing.T, ctx context.Context, s *Session, key string) {
	t.Helper()
	before := s.Snapshot().CurrentTurn
	r, e := s.Submit(ctx, api.Submission{ID: strings.ToLower(key), Text: key}, nil)
	if e != nil || r.Outcome != "accepted" {
		t.Fatalf("submit %s: %+v %v", key, r, e)
	}
	waitTurn(t, ctx, s, before)
}

func TestNativeHostIntegration(t *testing.T) {
	bin := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if bin == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for isolated external Host acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	model := newAcceptanceModel()
	server := httptest.NewServer(http.HandlerFunc(model.serve))
	defer closeNativeHTTP(server)
	hostFixture := newNativeHostFixture(t, bin)
	root, settings := hostFixture.Root, hostFixture.settings
	environment := newExecutionFixture(t, root)
	hostFixture.Env = environment.env
	hostFixture.start(t, ctx)
	d, token, e := Discover(settings)
	if e != nil {
		t.Fatal(e)
	}
	host, e := newClient(d.Endpoint, token)
	if e != nil {
		t.Fatal(e)
	}
	info, e := initialize(ctx, host)
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range required {
		found := false
		for _, v := range info.Capabilities {
			if c == v {
				found = true
			}
		}
		if !found {
			t.Fatal("missing capability", c)
		}
	}
	for _, name := range []string{"gpt-5.4-mini", "gpt-5.4"} {
		var status wire.StatusSnapshot
		if e = host.json(ctx, "GET", "/status", nil, &status, "", ""); e != nil {
			t.Fatal(e)
		}
		op := "configure-" + name
		var result wire.CommandResult
		e = host.json(ctx, "POST", "/configuration/connect-model", wire.ConnectModelRequest{OperationId: &op, ExpectedRevision: &status.Configuration.Revision, Config: wire.ConnectConfig{Provider: "custom-responses", Model: name, ReasoningLevels: []string{"low", "medium", "high"}, ImageInput: pointer(true), BaseUrl: pointer(server.URL + "/v1"), ApiKey: pointer("SYNTHETIC_ONLY")}}, &result, op, string(status.Configuration.Revision))
		if e != nil || !succeeded(result.Outcome) {
			t.Fatalf("configure: %+v %v", result, e)
		}
	}
	miniSelector := fixtureModelSelector(t, ctx, host, "gpt-5.4-mini")
	fullSelector := fixtureModelSelector(t, ctx, host, "gpt-5.4")
	vault, e := notebook.OpenVault(filepath.Join(root, "Notebook"))
	if e != nil {
		t.Fatal(e)
	}
	defer vault.Close()
	if err := os.WriteFile(filepath.Join(vault.Path(), "AGENTS.md"), []byte("UNINHERITED_CONTEXT_SENTINEL"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := botworkspace.EnsureNotebookRules(vault.Path()); err != nil {
		t.Fatal(err)
	}
	h := &acceptanceTools{defs: fixtureDefinitions("string")}
	var s *Session
	nativeEngine, nativeErr := eventplan.Open(filepath.Join(root, "events.json"), time.Now())
	if nativeErr != nil {
		t.Fatal(nativeErr)
	}
	var taskError atomic.Value
	workerA, workerB := make(chan struct{}), make(chan struct{})
	enteredA, enteredB := make(chan struct{}, 1), make(chan struct{}, 1)
	h.call = func(callCtx context.Context, name string, args json.RawMessage) api.ToolResult {
		callCtx = context.WithValue(callCtx, workOwnerKey{}, s)
		var err error
		switch name {
		case "FixtureDelegate":
			for _, id := range []string{"a", "b"} {
				dir := filepath.Join(root, "worker-"+id)
				parent, _ := filepath.EvalSymlinks(root)
				dir = filepath.Join(parent, "worker-"+id)
				_ = os.Mkdir(dir, 0700)
				start := api.WorkStart{ID: "task-" + id, Workspace: dir, TaskStart: api.TaskStart{RequestID: "fixture-worker-" + id, Title: id, Prompt: "CASE_WORKER_" + strings.ToUpper(id), Workspace: dir}}
				if id == "b" {
					start.Profile = api.WorkerProfileID("caelis", miniSelector)
					start.ExecutionOverride = &api.WorkExecutionSettings{Profile: start.Profile, Model: miniSelector, Effort: "medium"}
				}
				_, err = s.StartWork(callCtx, start)
				if err != nil {
					taskError.Store(err.Error())
					break
				}
			}
		}
		text := "FIXTURE_CALLBACK_OK"
		if err != nil {
			text = err.Error()
		}
		return api.ToolResult{IsError: err != nil, Content: []map[string]string{{"type": "text", "text": text}}}
	}
	skillPath, e := botskills.Install(root)
	if e != nil {
		t.Fatal(e)
	}
	// Instrument only this temporary installed bundle. Assert staged native reads
	// without coupling the contract to the guide's editorial headings.
	skillMarkers := map[string]string{}
	for _, relative := range []string{"SKILL.md", "references/tasks.md", "references/interactions.md", "references/screen-input.md", "references/recovery.md", "references/telegram-setup.md", "../caelis-visualization/SKILL.md", "../caelis-visualization/references/charts.md"} {
		path := filepath.Join(filepath.Dir(skillPath), relative)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		marker := "progressive-body-fixture:" + relative
		skillMarkers[relative] = marker
		if err := os.WriteFile(path, append(body, []byte("\n"+marker+"\n")...), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var deliveryResident *bot.Runtime
	defer func() {
		if deliveryResident != nil {
			deliveryResident.Close()
		}
	}()
	config := &api.ToolConnection{ApprovedTools: []string{"FixtureLookup", "FixtureDelegate", "FixtureSchedule", "FixtureNativeEvent"}, NotebookDirectory: vault.Path(), PrepareTurn: func(ctx context.Context) error { return vault.Refresh(ctx, time.Now()) }, FinishTurn: func() { _ = vault.Refresh(context.Background(), time.Now()) }}
	config.PrepareContext = vault.PrepareContext
	open := func() {
		if deliveryResident != nil {
			deliveryResident.Close()
		}
		deliveryResident, e = bot.NewForRuntime(filepath.Join(root, "delivery-bot.json"), "caelis", nil)
		if e != nil {
			t.Fatal(e)
		}
		config.DeliverSystem = deliveryResident.SubmitSystem
		s = New(Options{RequireApproval: true, Directory: filepath.Join(root, "bot"), Settings: settings, Execution: api.ExecutionSettings{Model: miniSelector, Effort: "low", ApprovalMode: "workspace-write"}})
		registerNativeFixture(t, s)
		if e = s.ConfigureBotTools(config); e != nil {
			t.Fatal(e)
		}
		if e = s.Connect(ctx); e != nil {
			t.Fatal(e)
		}
		waitAcceptance(t, ctx, func() bool { return s.Snapshot().CanSend })
		deliveryResident.Start(s)
	}
	open()

	if !t.Run("B00_shared_principal_plugins", func(t *testing.T) {
		ids := map[string]string{}
		s.mu.Lock()
		initialPrincipal := s.state.PrincipalID
		s.mu.Unlock()
		for _, name := range []string{"plugin-a", "plugin-b"} {
			dir := filepath.Join(root, name)
			openBot := func(connection *api.ToolConnection) *Session {
				bot := New(Options{RequireApproval: true, Directory: dir, Settings: settings, Execution: api.ExecutionSettings{Model: miniSelector, ApprovalMode: "workspace-write"}})
				registerNativeFixture(t, bot)
				if err := bot.ConfigureBotTools(connection); err != nil {
					t.Fatal(err)
				}
				if err := bot.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				return bot
			}
			old := openBot(config)
			sid := old.ConversationState().Session
			selected := plugins.Selection{Revision: 1, ExplicitRevision: 1, SkillRoots: []string{filepath.Dir(skillPath)}}
			if err := old.UpdateBotPlugins(ctx, selected); err != nil {
				t.Fatal(err)
			}
			if err := old.Close(ctx); err != nil {
				t.Fatal(err)
			}

			updated := config.Clone()
			updated.Plugins = plugins.Selection{Revision: 2, ExplicitRevision: 2}
			bot := openBot(updated)
			initial, err := bot.Configuration(ctx)
			if err != nil || initial.SessionId != sid || !slices.Equal(initial.Profile.SkillRoots, selected.SkillRoots) || !bot.BotPluginProjectionPending() || bot.Snapshot().CanSend {
				t.Fatal("attachment lost the binding, implicitly rebound, or admitted a pending selection", err)
			}
			if err := bot.UpdateBotPlugins(ctx, updated.Plugins); err != nil {
				t.Fatal(err)
			}
			waitAcceptance(t, ctx, func() bool { return bot.Snapshot().CanSend })
			final, err := bot.Configuration(ctx)
			if err != nil || final.SessionId != sid || len(final.Profile.SkillRoots) != 0 || bot.BotPluginProjectionPending() {
				t.Fatal("explicit clear did not reach the retained Session", err)
			}
			bot.mu.Lock()
			records, principal := clone(bot.state.Typed), bot.state.PrincipalID
			bot.mu.Unlock()
			if principal != initialPrincipal {
				t.Fatal("Bots did not share the same Host principal")
			}
			for id, record := range records {
				if !strings.HasPrefix(id, "plugin-") {
					continue
				}
				if record.Outcome != "committed" || ids[id] != "" {
					t.Fatal("plugin operation collision", id, record.Outcome)
				}
				var receipt wire.CommandResult
				if err := host.json(ctx, "GET", "/operations/"+idPath(id), nil, &receipt, "", ""); err != nil || receipt.OperationId != id || receipt.Outcome != "committed" || receipt.Configuration == nil || receipt.Configuration.SessionId != sid || receipt.Configuration.Profile == nil {
					t.Fatal("Core did not retain original plugin receipt", err)
				}
				want := initial
				if record.PluginRevision == 2 {
					want = final
				} else if record.PluginRevision != 1 {
					t.Fatal("unexpected plugin revision")
				}
				if want.Revision != receipt.Configuration.Revision || !slices.Equal(want.Profile.SkillRoots, receipt.Configuration.Profile.SkillRoots) {
					t.Fatal("receipt changed after restart")
				}
				ids[id] = sid
			}
			// An independent client now changes the same capability. Neither
			// ordinary attachment nor model replacement may undo this change.
			op := "host-skill-" + name
			body := map[string]any{"operation_id": op, "expected_configuration_revision": final.Revision, "patch": map[string]any{"skill_roots": selected.SkillRoots}}
			var result wire.CommandResult
			if err := host.json(ctx, "POST", "/sessions/"+idPath(sid)+"/configuration", body, &result, op, ""); err != nil || result.Outcome != "committed" || result.Configuration == nil {
				t.Fatal("Host edit", err)
			}
			if err := bot.Close(ctx); err != nil {
				t.Fatal(err)
			}
			bot = openBot(updated)
			actual, err := bot.Configuration(ctx)
			if err != nil || actual.SessionId != sid || actual.Revision != result.Configuration.Revision || !slices.Equal(actual.Profile.SkillRoots, selected.SkillRoots) || bot.BotPluginProjectionPending() {
				t.Fatal("reattachment replaced a Host-owned change", err)
			}
			waitAcceptance(t, ctx, func() bool { return bot.Snapshot().CanSend })
			if err := bot.ChangeExecution(ctx, api.ExecutionSettings{Model: fullSelector, ApprovalMode: "workspace-write"}, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			actual, err = bot.Configuration(ctx)
			if err != nil || actual.SessionId != sid || actual.Profile.Model != fullSelector || !slices.Equal(actual.Profile.SkillRoots, selected.SkillRoots) || !bot.Snapshot().CanSend {
				t.Fatal("model selection lost a Host-owned capability or fenced sending", err)
			}
			if err := bot.Close(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if len(ids) != 4 {
			t.Fatal("expected four independent plugin receipts", ids)
		}
	}) {
		return
	}
	if !t.Run("B00_native_project_mcp", func(t *testing.T) {
		verifyNativeProjectMCP(t, ctx, s, host, config, settings, root, environment.home, miniSelector)
	}) {
		return
	}
	if !t.Run("B00_reviewed_plugin_activation", func(t *testing.T) {
		submitAcceptance(t, ctx, s, "CASE_BEFORE_PLUGIN")
		workspaceSkillDir := filepath.Join(vault.Path(), ".agents", "skills")
		privateSkillName := "workspace-private-fixture"
		privateSkillDir := filepath.Join(workspaceSkillDir, privateSkillName)
		if err := os.MkdirAll(privateSkillDir, 0700); err != nil {
			t.Fatal(err)
		}
		privateSkillDescription := "PRIVATE_NOTEBOOK_SKILL_METADATA_FIXTURE"
		privateSkill := `---
name: ` + privateSkillName + `
description: ` + privateSkillDescription + `
---
Use this fixture only when asked about private Notebook skill discovery.
`
		if err := os.WriteFile(filepath.Join(privateSkillDir, "SKILL.md"), []byte(privateSkill), 0600); err != nil {
			t.Fatal(err)
		}
		manager, err := plugins.Open(filepath.Join(root, "Plugins"))
		if err != nil {
			t.Fatal(err)
		}
		mutatePlugin := func(action string) error {
			if _, err := manager.Mutate(ctx, "markdown-work", action, nil); err != nil {
				return err
			}
			// The package commit is independent of the resident Runtime.
			// This fixture then performs the host's second, automatic phase
			// explicitly through the public configuration contract.
			if action == "install" {
				actual, err := s.Configuration(ctx)
				if err != nil || len(actual.Profile.SkillRoots) != 0 {
					return fmt.Errorf("management commit changed Runtime before projection: %v", err)
				}
			}
			selection := manager.Selection()
			err := s.WithBotPluginAdmission(ctx, func(apply func(context.Context, plugins.Selection) error) error {
				return apply(ctx, selection)
			})
			if err != nil {
				var remote *remoteError
				if errors.As(err, &remote) {
					t.Logf("synthetic plugin %s: path=%s status=%d code=%s detail=%q", action, remote.path, remote.Status, remote.Code, remote.detail)
				}
				s.mu.Lock()
				for id, record := range s.state.Typed {
					if strings.HasPrefix(id, "plugin-") {
						t.Logf("original plugin operation=%s path=%s outcome=%s", id, record.Path, record.Outcome)
					}
				}
				s.mu.Unlock()
			}
			return err
		}
		if err = mutatePlugin("install"); err != nil {
			t.Fatal(err)
		}
		selected := manager.Selection()
		configuration, err := s.Configuration(ctx)
		if err != nil || len(selected.SkillRoots) != 1 || !slices.Equal(configuration.Profile.SkillRoots, selected.SkillRoots) || !slices.Equal(configuration.Profile.SkillDirs, []string{workspaceSkillDir}) || len(configuration.Profile.McpServers) != 0 {
			t.Fatal("installed Skill was not committed through Core configuration", configuration.Profile, err)
		}
		// Creation uses the same public profile schema as the later CAS patch.
		// An unreachable external MCP service must not block the resident Bot.
		created := config.Clone()
		created.Plugins = selected.Clone()
		created.Plugins.Servers = append(created.Plugins.Servers, plugins.SelectedServer{PackageID: "fixture", Name: "unavailable", Root: root, Server: plugins.Server{Type: "streamable-http", URL: "http://127.0.0.1:1/mcp"}})
		fresh := New(Options{RequireApproval: true, Directory: filepath.Join(root, "bot-plugin-create"), Settings: settings, Execution: api.ExecutionSettings{Model: miniSelector, Effort: "low", ApprovalMode: "workspace-write"}})
		defer closeNativeFixture(t, fresh)
		if err = fresh.ConfigureBotTools(created); err != nil {
			t.Fatal(err)
		}
		if err = fresh.Connect(ctx); err != nil {
			t.Fatal("Core rejected the public atomic creation profile", err)
		}

		createdConfig, err := fresh.Configuration(ctx)
		if err != nil || !slices.Equal(createdConfig.Profile.SkillRoots, selected.SkillRoots) || !slices.Equal(createdConfig.Profile.SkillDirs, []string{workspaceSkillDir}) || !hasNativeMCPServer(createdConfig.Profile.McpServers, plugins.RuntimeName("fixture", "unavailable")) {
			t.Fatal("public creation/configuration roundtrip lost the atomic selection", createdConfig.Profile, err)
		}
		waitAcceptance(t, ctx, func() bool { return fresh.Snapshot().CanSend })
		model.set("CASE_PLUGIN", modelStep{Name: "Skill", Args: map[string]string{"name": privateSkillName}}, modelStep{Name: "Skill", Args: map[string]string{"name": "markdown-work"}})
		submitAcceptance(t, ctx, s, "CASE_PLUGIN")
		requests := model.seen("CASE_PLUGIN")
		if len(requests) != 3 || !strings.Contains(fmt.Sprint(requests[1]), "Use this fixture only when asked") || !strings.Contains(fmt.Sprint(requests[2]), "Keep the heading hierarchy shallow") {
			t.Fatal("live Skill calls did not return the installed and private Skill bodies", len(requests))
		}
		if strings.Contains(fmt.Sprint(requests[0]), privateSkillDescription) {
			t.Fatal("ordinary turn advanced pinned Skill metadata")
		}
		sid := s.ConversationState().Session
		var head wire.SessionState
		if err := host.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &head, "", ""); err != nil {
			t.Fatal(err)
		}
		op := "fixture-compact-skills"
		var compact wire.CommandResult
		model.replyNext(syntheticHandoff)
		if err := host.json(ctx, "POST", "/sessions/"+idPath(sid)+"/compact", wire.CompactSessionRequest{OperationId: &op, ExpectedRevision: &head.Revision, ExpectedControllerEpoch: head.Controller.EpochId}, &compact, op, string(head.Revision)); err != nil || compact.Outcome != "committed" {
			t.Fatal("Skill summary adoption", compact.Outcome, compact.ErrorCode, value(compact.Detail), err)
		}
		submitAcceptance(t, ctx, s, "CASE_SKILLS_AFTER_COMPACT")
		after := model.seen("CASE_SKILLS_AFTER_COMPACT")
		if len(after) != 1 {
			t.Fatalf("expected one resumed model request, got %d", len(after))
		}
		request, err := json.Marshal(after[0])
		if err != nil || !strings.Contains(string(request), privateSkillDescription) || !strings.Contains(string(request), syntheticPendingCheck) {
			t.Fatal("resumed request omitted the adopted handoff or refreshed Skill metadata", err)
		}
		var status wire.SessionMCPStatus
		if err = s.client.json(ctx, "GET", "/sessions/"+idPath(sid)+"/mcp-status", nil, &status, "", ""); err != nil {
			t.Fatal(err)
		}
		ready := false
		for _, skill := range status.Skills {
			if skill.Path == selected.SkillRoots[0] && skill.Status == "ready" {
				ready = true
			}
		}
		if !ready {
			t.Fatal("installed Skill not ready", status.Skills)
		}
		privateReady := false
		for _, skill := range status.Skills {
			if skill.Status == "ready" && (skill.Name != nil && *skill.Name == privateSkillName || strings.Contains(skill.Path, privateSkillName)) {
				privateReady = true
			}
		}
		if !privateReady {
			t.Fatal("private Notebook Skill was not registered by Caelis", status.Skills)
		}
		if err = mutatePlugin("disable"); err != nil {
			t.Fatal(err)
		}
		configuration, err = s.Configuration(ctx)
		if err != nil || len(configuration.Profile.SkillRoots) != 0 || !slices.Equal(configuration.Profile.SkillDirs, []string{workspaceSkillDir}) || len(configuration.Profile.McpServers) != 0 || manager.Snapshot().Items[0].Enabled {
			t.Fatal("disabled plugin selection removed private Notebook extensions", configuration.Profile, err)
		}
		if err = mutatePlugin("enable"); err != nil {
			t.Fatal(err)
		}
		configuration, err = s.Configuration(ctx)
		if err != nil || !slices.Equal(configuration.Profile.SkillRoots, selected.SkillRoots) || !slices.Equal(configuration.Profile.SkillDirs, []string{workspaceSkillDir}) || len(configuration.Profile.McpServers) != 0 || !manager.Snapshot().Items[0].Enabled {
			t.Fatal("reviewed Skill was not restored through Core configuration", configuration.Profile, err)
		}
		if err = mutatePlugin("disable"); err != nil {
			t.Fatal(err)
		}
		configuration, err = s.Configuration(ctx)
		if err != nil || len(configuration.Profile.SkillRoots) != 0 || !slices.Equal(configuration.Profile.SkillDirs, []string{workspaceSkillDir}) || len(configuration.Profile.McpServers) != 0 {
			t.Fatal("restored Skill was not cleared while private Notebook extensions remained", configuration.Profile, err)
		}
	}) {
		return
	}
	if !t.Run("B00_execution_environment", func(t *testing.T) {
		verifyExecutionConfiguration(t, ctx, s, host, model, root, vault.Path(), environment)
	}) {
		return
	}
	if !t.Run("B00_progressive_skill", func(t *testing.T) {
		// Exercise the production native-root path independently of the legacy
		// instruction guide used by the surrounding compatibility scenarios.
		skillConfig := *config
		projectSkillPath, err := botskills.InstallProject(vault.Path(), nil)
		if err != nil {
			t.Fatal(err)
		}
		// The markers are at EOF. Ask for each complete guide, including
		// references that have grown beyond the default Read page.
		lines := make(map[string]int)
		for relative := range skillMarkers {
			b, err := os.ReadFile(filepath.Join(filepath.Dir(skillPath), relative))
			if err != nil {
				t.Fatal(err)
			}
			lines[relative] = bytes.Count(b, []byte("\n")) + 1
			if err := os.WriteFile(filepath.Join(filepath.Dir(projectSkillPath), relative), b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		openResident := func() *Session {
			t.Helper()
			resident := New(Options{Directory: filepath.Join(root, "native-skill-bot"), Settings: settings})
			registerNativeFixture(t, resident)
			if err := resident.ConfigureBotTools(&skillConfig); err != nil {
				t.Fatal(err)
			}
			if err := resident.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			waitAcceptance(t, ctx, func() bool { return resident.Snapshot().CanSend })
			return resident
		}
		s := openResident()
		steps := []modelStep{{Name: "Skill", Args: map[string]string{"name": "bot-core"}}}
		refs := []string{"references/tasks.md", "references/interactions.md", "references/screen-input.md", "references/recovery.md", "references/telegram-setup.md", "../caelis-visualization/SKILL.md", "../caelis-visualization/references/charts.md"}
		for _, ref := range refs {
			if ref == "../caelis-visualization/SKILL.md" {
				steps = append(steps, modelStep{Name: "Skill", Args: map[string]string{"name": "caelis-visualization"}})
				continue
			}
			steps = append(steps, modelStep{Name: "Read", Args: map[string]any{
				"path":  filepath.Join(filepath.Dir(projectSkillPath), ref),
				"limit": lines[ref],
			}})
		}
		model.set("CASE_SKILL", steps...)
		submitAcceptance(t, ctx, s, "CASE_SKILL")
		correlated := false
		for _, item := range s.Snapshot().Items {
			if item.Kind == "user" && item.RequestID == "case_skill" {
				correlated = true
			}
		}
		if !correlated {
			t.Fatal("native user input did not preserve submission identity")
		}
		requests := model.seen("CASE_SKILL")
		if len(requests) != len(steps)+1 {
			t.Fatalf("skill/reference loading did not complete: %d requests", len(requests))
		}
		first, _ := json.Marshal(requests[0])
		second, _ := json.Marshal(requests[1])
		if strings.Count(string(first), "# Personal Agent") != 1 || strings.Count(string(first), "UNINHERITED_CONTEXT_SENTINEL") != 1 {
			t.Fatal("Caelis did not receive exactly one Notebook rule block and user rule")
		}
		if strings.Contains(string(first), "Workspace rules from Notebook/AGENTS.md") {
			t.Fatal("Caelis injected manual Notebook/AGENTS.md prefix into the first user prompt")
		}
		if !strings.Contains(string(first), "- caelis-visualization:") || !strings.Contains(string(first), "- bot-core:") || strings.Contains(string(first), skillMarkers["SKILL.md"]) {
			t.Fatal("skill metadata absent or body eagerly injected")
		}
		if !strings.Contains(string(second), skillMarkers["SKILL.md"]) {
			t.Fatal("native Skill did not expose the guide body")
		}
		for i, ref := range refs {
			marker := skillMarkers[ref]
			before, _ := json.Marshal(requests[i+1])
			after, _ := json.Marshal(requests[i+2])
			if strings.Contains(string(before), marker) || !strings.Contains(string(after), marker) {
				t.Fatal("conditional guide did not load", marker)
			}
		}
		sessionID := s.ConversationState().Session
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}
		s = openResident()
		if s.ConversationState().Session != sessionID {
			t.Fatal("reconnect opened a replacement Session")
		}
		const resumed = "CASE_RULES_RESUME"
		submitAcceptance(t, ctx, s, resumed)
		requests = model.seen(resumed)
		if len(requests) != 1 {
			t.Fatalf("unexpected provider requests after resume: %d", len(requests))
		}
		raw, _ := json.Marshal(requests[0])
		if strings.Count(string(raw), "# Personal Agent") != 1 {
			t.Fatal("Core resume lost rules or sent another copy")
		}
		ordinary := filepath.Join(root, "ordinary-skill-scope")
		if err := os.Mkdir(ordinary, 0700); err != nil {
			t.Fatal(err)
		}
		op := "ordinary-skill-session"
		var created, result wire.CommandResult
		if err := host.json(ctx, "POST", "/sessions", wire.CreateSessionRequest{OperationId: &op, Cwd: &ordinary}, &created, op, ""); err != nil || !succeeded(created.Outcome) {
			t.Fatal("ordinary session creation failed", err)
		}
		sid := value(created.SessionId)
		if sid == "" && created.Resource != nil {
			sid = value(created.Resource.Ref)
		}
		model.set("CASE_SKILL_ORDINARY")
		op = "ordinary-skill-prompt"
		if err := host.json(ctx, "POST", "/sessions/"+idPath(sid)+"/prompt", wire.PromptRequest{OperationId: &op, Input: pointer("CASE_SKILL_ORDINARY")}, &result, op, ""); err != nil || !succeeded(result.Outcome) {
			t.Fatal("ordinary prompt rejected", err)
		}
		waitAcceptance(t, ctx, func() bool { return len(model.seen("CASE_SKILL_ORDINARY")) > 0 })
		payload, _ := json.Marshal(model.seen("CASE_SKILL_ORDINARY")[0])
		if strings.Contains(string(payload), "caelis-visualization") || strings.Contains(string(payload), skillPath) || strings.Contains(string(payload), "- bot-core:") || strings.Contains(string(payload), skillMarkers["SKILL.md"]) {
			t.Fatal("resident skill leaked into an ordinary session")
		}
	}) {
		return
	}
	// Keep the synthetic fixture separate from the plugin-scoping matrix above.
	config = fixtureMCPConfig(t, config, h)
	if err := s.ConfigureBotTools(config); err != nil {
		t.Fatal(err)
	}
	fixtureHead, err := s.Configuration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateConfiguration(ctx, "attach-test-mcp", string(fixtureHead.Revision), map[string]any{"mcp_servers": s.profile.McpServers}); err != nil {
		t.Fatal(err)
	}
	if !t.Run("B00_running_inputs", func(t *testing.T) {
		release := make(chan struct{})
		var once sync.Once
		unblock := func() { once.Do(func() { close(release) }) }
		defer unblock()
		entered := make(chan struct{}, 1)
		step := fixtureMCPStep("FixtureLookup", map[string]string{"key": "steer"})
		step.Block, step.Entered = release, entered
		model.set("CASE_STEER", step)
		before := s.Snapshot().CurrentTurn
		r, err := s.Submit(ctx, api.Submission{ID: "steer-prompt", Text: "CASE_STEER"}, nil)
		if err != nil || r.Outcome != "accepted" {
			t.Fatal(r, err)
		}
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// The provider can receive the request before the Bot observes the
		// live target. Hold the model until both inputs reach that same turn.
		s.mu.Lock()
		turn := s.state.Operations["steer-prompt"].TurnID
		s.mu.Unlock()
		if turn == "" || turn == before {
			t.Fatal("running prompt has no new turn receipt")
		}
		for _, id := range []string{"steer-one", "steer-two"} {
			waitAcceptance(t, ctx, func() bool {
				v := s.Snapshot()
				return v.CurrentTurn == turn && v.CanSteer
			})
			r, err = s.Submit(ctx, api.Submission{ID: id, Text: "additional context"}, nil)
			if err != nil || r.Outcome != "accepted" {
				t.Fatal(r, err)
			}
		}
		waitForFixtureMCP(t, ctx, s)
		unblock()
		waitTurn(t, ctx, s, before)
		counts := map[string]int{}
		for _, item := range s.Snapshot().Items {
			if item.Kind == "user" {
				counts[item.RequestID]++
			}
		}
		for _, id := range []string{"steer-prompt", "steer-one", "steer-two"} {
			if counts[id] != 1 {
				t.Fatalf("input %s projected %d times", id, counts[id])
			}
		}
	}) {
		return
	}
	if !t.Run("B00_native_event_activation", func(t *testing.T) {
		now := time.Now()
		definition := eventplan.Event{ID: "native-event", Label: "Native event", Kind: "wake", Context: "CASE_NATIVE_EVENT_FIRE"}
		plan, err := nativeEngine.Save(eventplan.Plan{ID: definition.ID, Kind: "after", Seconds: 1}, &definition, now)
		if err != nil {
			t.Fatal("seed scheduler fixture", err)
		}
		now = plan.Next
		saved := nativeEngine.Snapshot()

		model.set("CASE_NATIVE_EVENT_FIRE", modelStep{Reply: api.SilentReminder})
		before := s.Snapshot().CurrentTurn
		delivery := eventplan.Delivery{Ready: func() bool { return s.Snapshot().CanSend }, Receipt: func(id string) string { return deliveryResident.SystemReceipt(id).Outcome }, Revoke: func(id string) error { return s.RevokeBackground(ctx, id) }, Submit: func(ctx context.Context, wake eventplan.Wake) (string, error) {
			receipt, err := deliveryResident.SubmitSystem(ctx, api.SystemMessage{Source: api.SystemCallback, ID: wake.ID, Clock: &wake.Clock, Grants: []string{"schedule:" + wake.Plan}})
			return receipt.Outcome, err
		}}
		err = nativeEngine.Tick(ctx, now, delivery)
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, ctx, s, before)
		a := nativeEngine.Snapshot().Occurrences[0]
		if a.Status != "completed" || s.SystemReceipt(a.ID).Outcome != "accepted" || !s.Snapshot().Quiet {
			t.Fatal("native event did not use native silent background path")
		}

		delivery.Ready = nil
		if err = nativeEngine.Tick(ctx, now, delivery); err != nil {
			t.Fatal(err)
		}
		if nativeEngine.Snapshot().Occurrences[0].Status != "completed" {
			t.Fatal("original native completion lost")
		}
		if err = nativeEngine.Remove(saved.Plans[0].ID, now); err != nil {
			t.Fatal(err)
		}

	}) {
		return
	}
	if !t.Run("B01_B02_native_notebook", func(t *testing.T) {
		prior, e := s.Configuration(ctx)
		if e != nil {
			t.Fatal(e)
		}
		model.set("CASE_NATIVE", modelStep{Name: "Write", Args: map[string]string{"path": "MEMORY.md", "content": "# Memory\nNative identity sentinel"}}, modelStep{Name: "Write", Args: map[string]string{"path": "2026/09/23/acceptance.md", "content": "Dated note sentinel"}}, modelStep{Name: "RunCommand", Args: map[string]string{"command": "/bin/cat MEMORY.md > result.txt"}})
		submitAcceptance(t, ctx, s, "CASE_NATIVE")
		for _, name := range []string{"MEMORY.md", "result.txt"} {
			b, e := os.ReadFile(filepath.Join(vault.Path(), name))
			if e != nil || !strings.Contains(string(b), "Native identity sentinel") {
				t.Fatalf("native file %s: %q %v", name, b, e)
			}
		}
		model.set("CASE_READ", modelStep{Name: "Read", Args: map[string]string{"path": "MEMORY.md"}})
		submitAcceptance(t, ctx, s, "CASE_READ")
		after, e := s.Configuration(ctx)
		if e != nil || after.Revision != prior.Revision {
			t.Fatal("Notebook writes changed configuration", e)
		}
		requests := model.seen("CASE_READ")
		raw, _ := json.Marshal(requests[len(requests)-1])
		if !strings.Contains(string(raw), "Native identity sentinel") || strings.Count(string(raw), "UNINHERITED_CONTEXT_SENTINEL") != 1 || strings.Contains(string(raw), "Workspace rules from Notebook/AGENTS.md") {
			t.Fatal("native read or native CWD instruction inheritance failed")
		}
		waitAcceptance(t, ctx, func() bool {
			raw, _ := os.ReadFile(filepath.Join(vault.Path(), "INDEX.md"))
			return strings.Contains(string(raw), "acceptance.md")
		})
	}) {
		return
	}
	if !t.Run("B03_B04_B05_B06_hot_configuration", func(t *testing.T) {
		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		step := modelStep{Name: "Read", Args: map[string]string{"path": filepath.Join(vault.Path(), "AGENTS.md")}}
		step.Block, step.Entered = release, entered
		model.set("CASE_HOT", step)
		before := s.Snapshot().CurrentTurn
		receipt, e := s.Submit(ctx, api.Submission{ID: "hot-request", Text: "CASE_HOT"}, nil)
		if e != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, e)
		}
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		current, e := s.Configuration(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.UpdateConfiguration(ctx, "unsupported-priority", string(current.Revision), map[string]any{"service_tier": "priority"}); e == nil {
			close(release)
			t.Fatal("synthetic endpoint should not advertise official priority service")
		}
		var rejected wire.CommandResult
		if readErr := s.client.json(ctx, "GET", "/operations/unsupported-priority", nil, &rejected, "", ""); readErr != nil || rejected.Outcome != "rejected" || rejected.ErrorCode != "unsupported" {
			close(release)
			t.Fatalf("unsupported configuration lost original rejection: %+v, %v", rejected, readErr)
		}
		updated, e := s.UpdateConfiguration(ctx, "hot-update", string(current.Revision), map[string]any{"model": fullSelector, "reasoning_effort": "high", "service_tier": ""})
		if e != nil {
			close(release)
			var remote *remoteError
			if errors.As(e, &remote) {
				t.Fatalf("synthetic configuration error: %s (%s)", e, remote.detail)
			}
			t.Fatal(e)
		}
		if updated.Revision == current.Revision || updated.LastRequest == nil || updated.LastRequest.Revision != current.Revision {
			close(release)
			t.Fatal("saved revision confused with active request")
		}
		close(release)
		waitTurn(t, ctx, s, before)
		used, e := s.Configuration(ctx)
		if e != nil || used.LastRequest == nil || used.LastRequest.Revision != updated.Revision || used.LastRequest.TurnId != updated.LastRequest.TurnId {
			t.Fatal("same-turn hot configuration not applied", e)
		}
		requests := model.seen("CASE_HOT")
		if len(requests) != 2 {
			t.Fatalf("actual provider request count: %d, want 2", len(requests))
		}
		beforeGuidance, _ := requests[0]["instructions"].(string)
		if requests[0]["model"] != "gpt-5.4-mini" || requests[1]["model"] != "gpt-5.4" || beforeGuidance == "" || requests[1]["instructions"] != beforeGuidance {
			t.Fatalf("actual synthetic provider configuration differs: models=%v -> %v, instructions=%q", requests[0]["model"], requests[1]["model"], requests[1]["instructions"])
		}
		reasoning, _ := requests[1]["reasoning"].(map[string]any)
		if reasoning["effort"] != "high" {
			t.Fatal("actual provider effort differs")
		}
		if len(used.Profile.Tools) != 0 || !hasNativeMCPServer(used.Profile.McpServers, fixtureMCPName()) {
			t.Fatal("hot configuration restored legacy application tools")
		}
		noop, e := s.UpdateConfiguration(ctx, "hot-noop", string(updated.Revision), map[string]any{"reasoning_effort": "high"})
		if e != nil || noop.Revision != updated.Revision {
			t.Fatal("noop changed revision", e)
		}
		if _, e = s.UpdateConfiguration(ctx, "stale-config", string(current.Revision), map[string]any{"reasoning_effort": "low"}); e == nil {
			t.Fatal("stale CAS accepted")
		}
		if used.Profile.ToolsVersion != nil {
			t.Fatal("new resident carried a callback catalog identity")
		}
		model.set("CASE_REUSED", modelStep{Name: "Read", Args: map[string]string{"path": filepath.Join(vault.Path(), "AGENTS.md")}})
		submitAcceptance(t, ctx, s, "CASE_REUSED")
		if out := fmt.Sprint(dtwLastToolOutput(model.seen("CASE_REUSED"))); !strings.Contains(out, "UNINHERITED_CONTEXT_SENTINEL") {
			t.Fatal("native filesystem tool unavailable after restore")
		}
	}) {
		return
	}
	if !t.Run("B08_B09_B11_workers_background", func(t *testing.T) {
		// Bot keeps its own model while newly delegated work follows the Host.
		current, err := s.Configuration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.UpdateConfiguration(ctx, "bot-model-before-delegation", string(current.Revision), map[string]any{"model": miniSelector, "reasoning_effort": "low"}); err != nil {
			t.Fatal(err)
		}
		var status wire.StatusSnapshot
		if err = host.json(ctx, "GET", "/status", nil, &status, "", ""); err != nil {
			t.Fatal(err)
		}
		op := "runtime-model-before-delegation"
		var result wire.CommandResult
		if err = host.json(ctx, "POST", "/configuration/use-model", wire.UseModelRequest{OperationId: &op, ExpectedRevision: &status.Configuration.Revision, Model: fullSelector, ReasoningEffort: pointer("high")}, &result, op, string(status.Configuration.Revision)); err != nil || !succeeded(result.Outcome) {
			t.Fatal("runtime model selection", result.Outcome, err)
		}
		model.set("CASE_WORKER_A", modelStep{Name: "RunCommand", Args: map[string]any{"command": environment.check(t, filepath.Join(root, "worker-a")) + " && printf ok > worker-env.txt"}}, modelStep{Name: "Write", Args: map[string]string{"path": "workspace-sentinel", "content": "selected workspace"}}, modelStep{Block: workerA, Entered: enteredA})
		const originalReply = "retained worker context sentinel"
		model.set("CASE_WORKER_B", modelStep{Reply: originalReply, Block: workerB, Entered: enteredB})
		model.set("CASE_DELEGATE", fixtureMCPStep("FixtureDelegate", map[string]string{}))
		submitAcceptance(t, ctx, s, "CASE_DELEGATE")
		if err := taskError.Load(); err != nil {
			t.Fatal(err)
		}
		for _, ch := range []chan struct{}{enteredA, enteredB} {
			select {
			case <-ch:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		selectedData, selectedErr := os.ReadFile(filepath.Join(root, "worker-a", "workspace-sentinel"))
		if selectedErr != nil || string(selectedData) != "selected workspace" {
			t.Fatal("worker did not execute in selected workspace", selectedErr)
		}
		requireExecutionFile(t, filepath.Join(root, "worker-a"), "worker-env.txt", "ok")
		if len(s.WorkStates()) != 2 {
			t.Fatal("missing workers")
		}
		for _, id := range []string{"task-a", "task-b"} {
			s.mu.Lock()
			sid := s.state.Workers[id].Binding.SessionId
			s.mu.Unlock()
			target, err := s.WorkTerminal(ctx, id)
			if err != nil || target.Session != sid || target.Endpoint != host.origin || target.Runtime != "caelis" {
				t.Fatal("terminal did not resolve owned native Worker", target, err)
			}
			launch, err := taskterminal.TerminalArguments(target)
			wantArgs := []string{"attach", "--control-url", target.Endpoint, "--session", sid, "--store-dir", target.Store, "--control-token-file", target.TokenFile}
			if err != nil || !slices.Equal(launch.Args, wantArgs) {
				t.Fatal("terminal did not attach the owned session without a prompt", err)
			}
			var state wire.SessionState
			if err := host.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &state, "", ""); err != nil || state.SessionId != sid {
				t.Fatal("user cannot attach native Worker", err)
			}
			key := "CASE_WORKER_" + strings.ToUpper(strings.TrimPrefix(id, "task-"))
			requests := model.seen(key)
			wantModel := "gpt-5.4"
			if id == "task-b" {
				wantModel = "gpt-5.4-mini"
				s.mu.Lock()
				execution := s.state.Workers[id].Task.Execution
				s.mu.Unlock()
				if execution == nil || execution.Model != miniSelector || execution.Effort != "medium" {
					t.Fatal("explicit native execution was not read back and saved", execution)
				}
				if len(requests) != 1 {
					t.Fatalf("first explicit native prompt reached the provider %d times", len(requests))
				}
			}
			if len(requests) == 0 || requests[0]["model"] != wantModel {
				t.Fatalf("Worker did not use %s", wantModel)
			}
			payload, _ := json.Marshal(requests[0])
			if strings.Contains(string(payload), "caelis-visualization") || strings.Contains(string(payload), skillPath) || strings.Contains(string(payload), "- bot-core:") || strings.Contains(string(payload), skillMarkers["SKILL.md"]) || strings.Contains(string(payload), "Native identity sentinel") {
				t.Fatal("resident skill/memory leaked into worker")
			}
		}
		resident, err := s.Configuration(ctx)
		if err != nil || resident.Profile.Model != miniSelector {
			t.Fatal("work model changed Bot", err)
		}
		observation, err := s.ObserveWork(ctx, "task-a")
		if err != nil || observation.State.StopExecutionKey == "" {
			t.Fatal("missing original Worker stop target", err)
		}
		stop := api.WorkStop{ID: "task-a", RequestID: "fixture-stop-a", ExecutionKey: observation.State.StopExecutionKey}
		if result, err := s.StopWorkRequest(ctx, stop); err != nil || result.Outcome != "accepted" {
			t.Fatal("native Worker stop", result, err)
		}
		close(workerA)
		// Detach and reconnect the same application while B stays in flight.
		sid := s.state.Session.SessionId
		if e = s.Close(ctx); e != nil {
			t.Fatal(e)
		}
		open()
		if s.state.Session.SessionId != sid {
			t.Fatal("reconnect replaced resident session")
		}
		if result, err := s.StopWorkRequest(ctx, stop); err != nil || result.Outcome != "accepted" {
			t.Fatal("original stop receipt lost after reconnect", result, err)
		}
		if other, err := s.ReadWork(ctx, "task-b"); err != nil || other.Status != "working" {
			t.Fatal("stop crossed Worker boundary", other, err)
		}
		close(workerB)
		terminal, stopTerminal := context.WithTimeout(ctx, 25*time.Second)
		defer stopTerminal()
		// The normal observer needs the admission lock to attach its streams
		// after reconnect. Polling ReadWork here can starve that observation.
		waitAcceptance(t, terminal, func() bool {
			workers := s.WorkStates()
			return slices.ContainsFunc(workers, func(w api.WorkState) bool { return w.Task.ID == "task-a" && w.Task.Status == "interrupted" }) &&
				slices.ContainsFunc(workers, func(w api.WorkState) bool { return w.Task.ID == "task-b" && w.Task.Status == "completed" })
		})
		for _, expected := range []struct{ id, status string }{{"task-a", "interrupted"}, {"task-b", "completed"}} {
			s.mu.Lock()
			w := s.state.Workers[expected.id]
			prompt := s.state.Operations[w.PromptID]
			stopID := w.operationID("stop", stop.RequestID)
			cancel := s.state.Operations[stopID]
			s.mu.Unlock()
			sid := w.Binding.SessionId
			var receipt wire.CommandResult
			if err := host.json(ctx, "GET", "/operations/"+idPath(w.PromptID), nil, &receipt, "", ""); err != nil ||
				receipt.OperationId != w.PromptID || value(receipt.SessionId) != sid || receipt.Outcome != "committed" ||
				receipt.Target == nil || value(receipt.Target.TurnId) != prompt.TurnID || prompt.TurnID == "" {
				t.Fatal("terminal projection lost the original Worker prompt receipt", expected.id, err)
			}
			if expected.id == stop.ID {
				var receipt wire.CommandResult
				if err := host.json(ctx, "GET", "/operations/"+idPath(stopID), nil, &receipt, "", ""); err != nil ||
					receipt.OperationId != stopID || value(receipt.SessionId) != sid || receipt.Outcome != "committed" ||
					cancel.StopTarget == nil || cancel.StopTarget.TurnId != prompt.TurnID {
					t.Fatal("Worker stop lost its original native target", err)
				}
			}
			if result, err := s.ReadWork(ctx, expected.id); err != nil || result.Status != expected.status {
				t.Fatal("original Worker terminal could not be read after reconnect", expected.id, result.Status, err)
			}
		}
		for _, key := range []string{"CASE_WORKER_A", "CASE_WORKER_B"} {
			raw, _ := json.Marshal(model.seen(key))
			if strings.Contains(string(raw), "## Resident context") || strings.Contains(string(raw), "MEMORY.md") {
				t.Fatal("worker inherited resident context")
			}
		}
		const followupPrompt, followupReply = "CASE_WORKER_FOLLOWUP", "continued original worker"
		originalOwner, err := s.WorkCapabilities(ctx, "task-b")
		if err != nil {
			t.Fatal(err)
		}
		model.set(followupPrompt, modelStep{Reply: followupReply})
		followup := api.TaskMessage{ID: "task-b", RequestID: "fixture-original-worker-followup", Prompt: followupPrompt}
		task, err := s.SendWork(context.WithValue(ctx, workOwnerKey{}, s), followup)
		if err != nil || task.Outcome != "accepted" {
			t.Fatal("original Worker did not accept its follow-up after reopening", task, err)
		}
		waitAcceptance(t, terminal, func() bool {
			return slices.ContainsFunc(s.WorkStates(), func(w api.WorkState) bool {
				return w.Task.ID == followup.ID && w.Task.Status == "completed" && strings.Contains(w.Task.Result, followupReply)
			})
		})
		requests := model.seen(followupPrompt)
		if len(requests) != 1 || requests[0]["model"] != "gpt-5.4-mini" {
			t.Fatalf("follow-up changed the selected model or reached the provider %d times", len(requests))
		}
		body, err := json.Marshal(requests[0]["input"])
		if err != nil || !bytes.Contains(body, []byte(originalReply)) {
			t.Fatal("follow-up did not carry original Worker context", err)
		}
		owner, err := s.WorkCapabilities(ctx, followup.ID)
		if err != nil || owner.Owner != originalOwner.Owner {
			t.Fatal("follow-up changed the native Worker owner", err)
		}
		operation, err := s.ReadWorkOperation(ctx, api.WorkOperationQuery{
			TaskID: followup.ID, RequestID: followup.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(followup),
		})
		if err != nil || operation.Outcome != "accepted" {
			t.Fatal("follow-up's original receipt could not be read", operation.Outcome, err)
		}
		history, err := s.ReadWorkConversation(ctx, followup.ID)
		if err != nil || !slices.ContainsFunc(history, func(message api.TaskConversationMessage) bool { return strings.Contains(message.Text, originalReply) }) ||
			!slices.ContainsFunc(history, func(message api.TaskConversationMessage) bool { return strings.Contains(message.Text, followupReply) }) {
			t.Fatal("history lost a native Worker result after reopening and continuation", err)
		}
		exerciseRetainedBackgroundGrant(t, ctx, s, model, "case_delegate")
	}) {
		return
	}
	if !t.Run("B10_native_files", func(t *testing.T) {
		const key = "CASE_NATIVE_FILES"
		const body = "NATIVE_INPUT_SENTINEL"
		source := filepath.Join(root, "report.txt")
		if err := os.WriteFile(source, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		original := s.ConversationState()
		in := api.Submission{ID: "files-roundtrip", Text: key}
		staged := filepath.ToSlash(filepath.Join(filepath.Dir(s.path), residentInputs, digest([]byte(original.Session+"\x00"+in.ID)), "0-report.txt"))
		model.set(key,
			modelStep{Name: "Read", Args: map[string]string{"path": staged}},
			modelStep{Name: "Write", Args: map[string]string{"path": "result.txt", "content": body}},
			modelStep{Reply: "[Report](result.txt)"})
		before := s.Snapshot().CurrentTurn
		if r, err := s.Submit(ctx, in, []api.InputFile{{Name: "report.txt", Path: source}}); err != nil || r.Outcome != "accepted" {
			t.Fatal(r, err)
		}
		waitTurn(t, ctx, s, before)
		requests := model.seen(key)
		if len(requests) != 3 || !strings.Contains(fmt.Sprint(requests[0]), staged) || !strings.Contains(fmt.Sprint(dtwLastToolOutput(requests[:2])), body) {
			t.Fatal("native reader did not return the staged attachment")
		}
		var link string
		for _, item := range s.Snapshot().Items {
			for _, l := range item.Links {
				if l.File.Name == "result.txt" {
					link = l.File.ID
				}
			}
		}
		if link == "" || strings.HasPrefix(link, "resource:") {
			t.Fatal("missing native file link")
		}
		verify := func() {
			t.Helper()
			path, err := s.Artifact(link)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != body {
				t.Fatal("linked file contents differ", err)
			}
		}
		verify()
		head := s.ConversationState()
		if head.Session != original.Session || head.Turn == original.Turn {
			t.Fatal("file delivery did not finish on the original resident")
		}
		if err := s.RenewIdleConversation(ctx, "file-history-rotation", head); err != nil || s.ConversationState().Session == original.Session {
			t.Fatal("rotate after file delivery", err)
		}
		verify()
		t.Log("resident read the staged attachment and delivered a file that remained readable after rotation")
	}) {
		return
	}
	if !t.Run("B12_late_approval_followup", func(t *testing.T) {
		if !slices.Contains(s.info.Capabilities, commandObservationCapability) {
			t.Skip("Host has no optional terminal observation capability; baseline connection and workspace scenarios remain supported")
		}
		defer func() {
			if t.Failed() {
				s.mu.Lock()
				t.Logf("phase=%s issue=%s followups=%+v", s.snapshotLocked().Phase, s.issue, s.state.CommandFollowups)
				t.Logf("result evidence=%+v", s.state.Views[s.state.Session.SessionId].CommandResults)
				sid := s.state.Session.SessionId
				s.mu.Unlock()
				var directory wire.TaskList
				err := s.client.json(ctx, "GET", "/sessions/"+idPath(sid)+"/tasks", nil, &directory, "", "")
				data, _ := json.Marshal(directory)
				t.Logf("tasks=%s error=%v requests=%d", data, err, len(model.seen("CASE_APPROVAL")))
			}
		}()

		model.set("CASE_APPROVAL", modelStep{Name: "RunCommand", Args: map[string]any{"command": "/bin/sleep 1; " + environment.check(t, vault.Path()) + " && printf x >> approval-once.txt", "yield_time_ms": 0, "sandbox_permissions": "require_escalated", "justification": "Synthetic late-approval regression"}}, modelStep{Reply: "APPROVAL_WAITING_SENTINEL"}, modelStep{Reply: "APPROVAL_FOLLOWUP_SENTINEL"})
		receipt, err := s.Submit(ctx, api.Submission{ID: "case-approval", Text: "CASE_APPROVAL"}, nil)
		if err != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, err)
		}
		approvalCtx, approvalCancel := context.WithTimeout(ctx, 10*time.Second)
		defer approvalCancel()
		waitAcceptance(t, approvalCtx, func() bool { return len(s.Snapshot().Approvals) == 1 && len(model.seen("CASE_APPROVAL")) >= 2 })
		// No forced refresh/reconnect: the normal live stream must expose it.
		a := s.Snapshot().Approvals[0]
		choice := ""
		for _, c := range a.Choices {
			if c.Scope == "allow_once" {
				choice = c.ID
			}
		}
		if choice == "" {
			t.Fatal("native allow_once missing")
		}
		var pending wire.TaskList
		if err = s.client.json(ctx, "GET", "/sessions/"+idPath(s.state.Session.SessionId)+"/tasks", nil, &pending, "", ""); err != nil {
			t.Fatal(err)
		}
		handle := ""
		for _, task := range pending.Tasks {
			if task.State == "waiting_approval" {
				handle = task.Handle
			}
		}
		if handle == "" {
			t.Fatal("missing approved command handle")
		}
		model.mu.Lock()
		model.plans["CASE_APPROVAL"] = append(model.plans["CASE_APPROVAL"][:2], modelStep{Name: "Task", Args: map[string]string{"action": "wait", "handle": handle}}, modelStep{Reply: "APPROVAL_FOLLOWUP_SENTINEL"})
		model.mu.Unlock()
		if err = s.Decide(ctx, api.Decision{ID: a.ID, Choice: choice}); err != nil {
			t.Fatal(err)
		}
		waitAcceptance(t, approvalCtx, func() bool { return len(model.seen("CASE_APPROVAL")) >= 4 && s.Snapshot().CanSend })
		// The Host task directory can lag behind the completion followup.
		waitAcceptance(t, approvalCtx, func() bool {
			var completed wire.TaskList
			if err := s.client.json(approvalCtx, "GET", "/sessions/"+idPath(s.state.Session.SessionId)+"/tasks", nil, &completed, "", ""); err != nil {
				return false
			}
			for _, task := range completed.Tasks {
				if task.Handle == handle && task.State == "completed" {
					return true
				}
			}
			return false
		})
		data, err := os.ReadFile(filepath.Join(vault.Path(), "approval-once.txt"))
		if err != nil || string(data) != "x" {
			t.Fatal("approved command missing or repeated", err)
		}
		if len(s.Snapshot().Approvals) != 0 {
			t.Fatal("settled approval remained visible")
		}
	}) {
		return
	}

	if !t.Run("B13_timely_approval_no_duplicate", func(t *testing.T) {
		model.set("CASE_TIMELY", modelStep{Name: "RunCommand", Args: map[string]any{"command": "printf timely > timely.txt", "yield_time_ms": 10000, "sandbox_permissions": "require_escalated", "justification": "Synthetic timely-approval regression"}}, modelStep{Reply: "TIMELY_RESULT_SENTINEL"})
		receipt, err := s.Submit(ctx, api.Submission{ID: "case-timely", Text: "CASE_TIMELY"}, nil)
		if err != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, err)
		}
		waitAcceptance(t, ctx, func() bool { return len(s.Snapshot().Approvals) == 1 })
		a := s.Snapshot().Approvals[0]
		choice := ""
		for _, c := range a.Choices {
			if c.Scope == "allow_once" {
				choice = c.ID
			}
		}
		if choice == "" {
			t.Fatal("allow once missing")
		}
		if err = s.Decide(ctx, api.Decision{ID: a.ID, Choice: choice}); err != nil {
			t.Fatal(err)
		}
		waitAcceptance(t, ctx, func() bool { return len(model.seen("CASE_TIMELY")) >= 2 && s.Snapshot().CanSend })
		for range 3 {
			if err = s.reportApprovedCommands(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if n := len(model.seen("CASE_TIMELY")); n != 2 {
			t.Fatalf("normal completion invoked %d model requests, want 2", n)
		}
	}) {
		return
	}
	if !t.Run("B15_busy_host_keeps_original_turn", func(t *testing.T) {
		entered, release := make(chan struct{}, 1), make(chan struct{})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		model.set("CASE_BUSY_UPGRADE", modelStep{Entered: entered, Block: release})
		before := s.Snapshot().CurrentTurn
		if _, err := s.Submit(ctx, api.Submission{ID: "busy-upgrade", Text: "CASE_BUSY_UPGRADE"}, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		current, err := setupClient(ctx, settings)
		if err != nil {
			t.Fatal(err)
		}
		defer current.http.CloseIdleConnections()
		info, err := initialize(ctx, current)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(info.Capabilities, "host-idle-shutdown-v1") {
			t.Fatal("idle replacement capability missing")
		}
		var ack wire.HostStatus
		err = current.json(ctx, "POST", "/host/shutdown", wire.HostShutdownRequest{ExpectedInstanceId: info.InstanceId, IfIdle: pointer(true)}, &ack, "", "")
		var remote *remoteError
		if !errors.As(err, &remote) || remote.Status != http.StatusConflict {
			t.Fatalf("active work allowed Host replacement: %v", err)
		}
		close(release)
		waitTurn(t, ctx, s, before)
		if len(model.seen("CASE_BUSY_UPGRADE")) != 1 {
			t.Fatal("busy upgrade replayed the original prompt")
		}
	}) {
		return
	}
	if !t.Run("B07_restart", func(t *testing.T) {
		before, e := s.Configuration(ctx)
		if e != nil {
			t.Fatal(e)
		}
		sid := s.state.Session.SessionId
		items := s.Snapshot().Items
		// A replacement stream initially serves one turn. Wait for its actual
		// sync (the local snapshot can still be the pre-restart view), then
		// traverse the same bounded history API used by the conversation.
		checkTranscript := func() {
			t.Helper()
			waitAcceptance(t, ctx, func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				v := s.state.Views[sid]
				return v != nil && v.CommandCaughtUp
			})
			view := s.Snapshot()
			for len(view.Items) < len(items) && view.HasEarlier {
				if err := s.LoadEarlier(ctx); err != nil {
					t.Fatal(err)
				}
				view = s.Snapshot()
			}
			if len(view.Items) != len(items) {
				t.Fatalf("restart transcript count %d, want %d", len(view.Items), len(items))
			}
			for i, item := range items {
				got := view.Items[i]
				if got.ID != item.ID || got.Kind != item.Kind || got.Text != item.Text {
					t.Fatalf("restart changed transcript row %d (%s/%s)", i, item.Kind, got.Kind)
				}
			}
			t.Logf("after sync, verified %d original transcript rows", len(items))
		}
		_ = s.Close(ctx)
		hostFixture.stopForeground(t)
		hostFixture.start(t, ctx)
		open()
		after, e := s.Configuration(ctx)
		if e != nil || after.Revision != before.Revision || s.state.Session.SessionId != sid {
			t.Fatal("restart lost configuration or binding", e)
		}
		checkTranscript()
		if !reflect.DeepEqual(after.Profile.ExecutionConfig, before.Profile.ExecutionConfig) {
			t.Fatal("restart changed execution configuration")
		}
		if len(after.Profile.SkillRoots) != 0 || !slices.Equal(after.Profile.SkillDirs, []string{filepath.Join(vault.Path(), ".agents", "skills")}) || !hasNativeMCPServer(after.Profile.McpServers, fixtureMCPName()) {
			t.Fatal("restart restored a disabled plugin selection or lost private Notebook Skills", after.Profile)
		}
		// An idle Host replacement succeeds with the Bot still subscribed.
		current, err := setupClient(ctx, settings)
		if err != nil {
			t.Fatal(err)
		}
		defer current.http.CloseIdleConnections()
		currentInfo, err := initialize(ctx, current)
		if err != nil {
			t.Fatal(err)
		}
		hostFixture.stopIdle(t, ctx, current, currentInfo.InstanceId)
		hostFixture.start(t, ctx)
		if err := s.Reconnect(ctx); err != nil {
			t.Fatal("in-process reconnect", err)
		}
		after, e = s.Configuration(ctx)
		if e != nil || after.Revision != before.Revision || s.state.Session.SessionId != sid {
			t.Fatal("reconnect replaced binding", e)
		}
		if len(after.Profile.SkillRoots) != 0 || !slices.Equal(after.Profile.SkillDirs, []string{filepath.Join(vault.Path(), ".agents", "skills")}) || !hasNativeMCPServer(after.Profile.McpServers, fixtureMCPName()) {
			t.Fatal("reconnect restored a disabled plugin selection or lost private Notebook Skills", after.Profile)
		}
		checkTranscript()
	}) {
		return
	}
	if !t.Run("B07_environment_after_restart", func(t *testing.T) {
		model.set("CASE_ENV_RESTART", modelStep{Name: "RunCommand", Args: map[string]any{"command": environment.check(t, vault.Path()) + " && printf ok > restarted-env.txt"}})
		submitAcceptance(t, ctx, s, "CASE_ENV_RESTART")
		requireExecutionFile(t, vault.Path(), "restarted-env.txt", "ok")
	}) {
		return
	}
	if !t.Run("B14_screen_input", func(t *testing.T) {
		currentHost, err := setupClient(ctx, settings)
		if err != nil {
			t.Fatal(err)
		}
		defer currentHost.http.CloseIdleConnections()
		screenHostAcceptance(t, ctx, s, currentHost, model, server.URL)
	}) {
		return
	}

	if !t.Failed() {
		t.Logf("external Host acceptance complete; optional terminal observation=%t; synthetic provider, real macOS native tools; no daily Store or real credentials", slices.Contains(s.info.Capabilities, commandObservationCapability))
	}
}

// Resolve the selector advertised by the external Host instead of guessing
// a provider alias or endpoint-qualified durable identity in the peer fixture.
func fixtureModelSelector(t *testing.T, ctx context.Context, host *client, name string) string {
	t.Helper()
	rows, err := rawCatalog(ctx, host, "model")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if value(row.Display) == "custom/"+name {
			return row.Value
		}
	}
	t.Fatalf("Host did not advertise fixture model %s", name)
	return ""
}
