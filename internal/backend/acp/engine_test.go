package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/acp-go-sdk/transport/stdio"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--bot-tools" {
		if bot.RunStdioArgs(os.Args[2:], os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--acp-draft-fixture" {
		runDraftFixture()
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--acp-agy-v1-steer-fixture" {
		runAGYV1SteerFixture()
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--acp-fixture" {
		if dir := os.Getenv("BOT_TEST_ACP_LAUNCH_LOG"); dir != "" {
			cwd, _ := os.Getwd()
			launch, _ := json.Marshal(acpFixtureLaunch{Cwd: cwd, Args: os.Args[1:]})
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", os.Getpid())), launch, 0600); err != nil {
				os.Exit(1)
			}
		}
		a := &fixtureAgent{ready: make(chan struct{}), cancelled: make(chan struct{}, 1), mode: os.Args[2], model: "alpha", effort: "medium"}
		c, err := stdio.NewAgentConnection(a, wire.ConnectionOptions{})
		if err != nil {
			os.Exit(1)
		}
		a.connection = c
		close(a.ready)
		_ = c.Wait(context.Background())
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fixtureAgent struct {
	ready               chan struct{}
	connection          *wire.AgentSideConnection
	cancelled           chan struct{}
	mode, model, effort string
}

func (a *fixtureAgent) Initialize(_ context.Context, _ wire.InitializeRequest) (wire.InitializeResponse, error) {
	if a.mode == "renewal-exit" && os.Getenv("BOT_TEST_ACP_EXIT") == "initialize" {
		os.Exit(1)
	}
	version := wire.ProtocolVersion(wire.WireProtocolVersion)
	if a.mode == "version" {
		version += 2
	}
	response := wire.InitializeResponse{ProtocolVersion: version, AgentCapabilities: wire.AgentCapabilities{LoadSession: a.mode != "no-load"}}
	if a.mode == "upload-input" {
		response.AgentCapabilities.PromptCapabilities.Image = true
	}
	if a.mode == "bridge" || a.mode == "renamed-agent" {
		title := " Fixture Agent v1 "
		if a.mode == "renamed-agent" {
			title = "Renamed Fixture Agent"
		}
		response.AgentInfo = &wire.Implementation{Name: "fixture-agent-v1", Title: &title, Version: "1"}
	}
	return response, nil
}

func (a *fixtureAgent) options() []wire.SessionConfigOption {
	raw := fmt.Sprintf(`[{"id":"pick","category":"model","name":"Model","type":"select","currentValue":%q,"options":[{"value":"alpha","name":"Alpha"},{"group":"other","name":"Other","options":[{"value":"beta","name":"Beta"}]}]},{"id":"effort","category":"thought_level","name":"Effort","type":"select","currentValue":%q,"options":[{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]`, a.model, a.effort)
	if a.mode == "per-model" && a.model == "beta" {
		raw = strings.Replace(raw, `{"value":"medium","name":"Medium"}`, `{"value":"deep","name":"Deep"}`, 1)
	}
	var config []wire.SessionConfigOption
	// The model catalog can be nested in named groups.
	raw = strings.Replace(raw, `{"value":"alpha","name":"Alpha"},`, `{"group":"default","name":"Default","options":[{"value":"alpha","name":"Alpha"}]},`, 1)
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		panic(err)
	}
	return config
}
func (a *fixtureAgent) NewSession(_ context.Context, in wire.NewSessionRequest) (wire.NewSessionResponse, error) {
	if a.mode == "renewal-exit" && os.Getenv("BOT_TEST_ACP_EXIT") == "session/new" {
		os.Exit(1)
	}
	if a.mode == "auth-required" {
		return wire.NewSessionResponse{}, wire.NewAuthRequired(nil)
	}
	if filepath.Base(in.Cwd) == "Notebook" && a.mode == "bridge" && (len(in.McpServers) != 1 || in.McpServers[0].Stdio == nil || in.McpServers[0].Stdio.Name != "caelis_bot") {
		return wire.NewSessionResponse{}, wire.NewInvalidParams(nil)
	}
	if filepath.Base(in.Cwd) != "Notebook" && len(in.McpServers) != 0 {
		return wire.NewSessionResponse{}, errors.New("Worker received resident MCP")
	}
	if a.mode == "release-cwd" {
		// A live Windows process pins its current directory. Leave the
		// workspace so the test can move it with the session still connected.
		if err := os.Chdir(filepath.Dir(in.Cwd)); err != nil {
			return wire.NewSessionResponse{}, err
		}
	}
	return wire.NewSessionResponse{SessionId: wire.SessionId(rand.Text()), ConfigOptions: a.options()}, nil
}
func (a *fixtureAgent) LoadSession(ctx context.Context, in wire.LoadSessionRequest) (wire.LoadSessionResponse, error) {
	if a.mode == "invalid-load" {
		return wire.LoadSessionResponse{}, wire.NewInvalidParams(nil)
	}
	if err := a.update(ctx, in.SessionId, "REPLAY MUST STAY OUT"); err != nil {
		return wire.LoadSessionResponse{}, err
	}
	return wire.LoadSessionResponse{ConfigOptions: a.options()}, nil
}
func (a *fixtureAgent) SetSessionConfigOption(_ context.Context, in wire.SetSessionConfigOptionRequest) (wire.SetSessionConfigOptionResponse, error) {
	setting := in.ValueId
	if setting == nil {
		return wire.SetSessionConfigOptionResponse{}, wire.NewInvalidParams(nil)
	}
	if a.mode != "ignore-config" {
		if setting.ConfigId == "pick" {
			a.model = string(setting.Value)
			if a.mode == "per-model" && a.model == "beta" {
				a.effort = "deep"
			}
		} else if setting.ConfigId == "effort" {
			a.effort = string(setting.Value)
		}
	}
	return wire.SetSessionConfigOptionResponse{ConfigOptions: a.options()}, nil
}
func (a *fixtureAgent) rpc() *wire.AgentSideConnection {
	<-a.ready
	return a.connection
}

func (a *fixtureAgent) update(ctx context.Context, id wire.SessionId, body string) error {
	return a.rpc().SessionUpdate(ctx, wire.SessionNotification{SessionId: id, Update: wire.UpdateAgentMessageText(body)})
}
func (a *fixtureAgent) Prompt(ctx context.Context, in wire.PromptRequest) (wire.PromptResponse, error) {
	text := ""
	for _, block := range in.Prompt {
		if block.Text != nil {
			text += block.Text.Text
		}
	}
	if a.mode == "silent-event" {
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, a.update(ctx, in.SessionId, api.SilentReminder)
	}
	if a.mode == "upload-input" {
		data, err := json.Marshal(in.Prompt)
		if err != nil {
			return wire.PromptResponse{}, err
		}
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, a.update(ctx, in.SessionId, string(data))
	}
	if a.mode == "resident-input" {
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, a.update(ctx, in.SessionId, text)
	}
	if _, gate, ok := strings.Cut(text, "fixture-input-receipt:"); ok {
		marker, err := os.OpenFile(gate+".entered", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			_ = os.WriteFile(gate+".replayed", nil, 0600)
			return wire.PromptResponse{}, err
		}
		_ = marker.Close()
		if a.mode == "continuation" && gate == "followup" {
			call := wire.SessionUpdate{ToolCall: &wire.SessionUpdateToolCall{
				SessionUpdate: "tool_call", ToolCallId: wire.ToolCallId(rand.Text()), Title: "Read synthetic verification file",
				Kind: wire.ToolKindRead, Status: wire.ToolCallStatusInProgress,
			}}
			if err := a.rpc().SessionUpdate(ctx, wire.SessionNotification{SessionId: in.SessionId, Update: call}); err != nil {
				return wire.PromptResponse{}, err
			}
		}
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			switch action, err := os.ReadFile(gate + ".release"); {
			case err == nil && string(action) == "cancel":
				return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
			case err == nil && string(action) == "reject":
				return wire.PromptResponse{}, wire.NewInvalidParams(nil)
			case err == nil && string(action) == "disconnect":
				os.Exit(0)
			case err == nil && string(action) == "stream":
				if err := a.update(ctx, in.SessionId, "first prompt output before its response"); err != nil {
					return wire.PromptResponse{}, err
				}
				for {
					if _, err := os.Stat(gate + ".finish.release"); err == nil {
						return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
					}
					select {
					case <-ctx.Done():
						return wire.PromptResponse{}, ctx.Err()
					case <-tick.C:
					}
				}
			case err == nil:
				return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, a.update(ctx, in.SessionId, "accepted fixture prompt")
			}
			select {
			case <-ctx.Done():
				return wire.PromptResponse{}, ctx.Err()
			case <-tick.C:
			}
		}
	}
	if a.mode == "memory-input" {
		if strings.HasSuffix(text, "fixture-resident-input memory-refuse") {
			return wire.PromptResponse{}, wire.NewInvalidParams(nil)
		}
		if strings.HasSuffix(text, "fixture-resident-input memory-disconnect") {
			os.Exit(0)
		}

		// Echo this request only, even after an accepted turn or session/load.
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, a.update(ctx, in.SessionId, text)
	}
	if strings.Contains(text, "rpc-refusal") {
		return wire.PromptResponse{}, wire.NewInvalidParams(nil)
	}
	if strings.Contains(text, "hold-unconfirmed") {
		<-a.cancelled
		return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
	}
	if err := a.update(ctx, "unowned-session", "WRONG SESSION"); err != nil {
		return wire.PromptResponse{}, err
	}
	if strings.Contains(text, "fixture-command-permission") {
		var permission wire.RequestPermissionRequest
		if err := json.Unmarshal([]byte(fixtureCommandPermission), &permission); err != nil {
			return wire.PromptResponse{}, err
		}
		permission.SessionId = in.SessionId
		response, err := a.rpc().RequestPermission(ctx, permission)
		if err != nil {
			return wire.PromptResponse{}, err
		}
		if response.Outcome.Selected == nil || response.Outcome.Selected.OptionId != "fixture-reject" {
			return wire.PromptResponse{StopReason: wire.StopReasonRefusal}, nil
		}
	}
	if strings.Contains(text, "needs-permission") {
		response, err := a.rpc().RequestPermission(ctx, wire.RequestPermissionRequest{SessionId: in.SessionId, ToolCall: wire.ToolCallUpdate{ToolCallId: "tool-1"}, Options: []wire.PermissionOption{
			{OptionId: "allow-original", Name: "Allow this operation", Kind: wire.PermissionOptionKindAllowOnce},
			{OptionId: "reject-original", Name: "Reject this operation", Kind: wire.PermissionOptionKindRejectOnce},
		}})
		if err != nil {
			return wire.PromptResponse{}, err
		}
		if response.Outcome.Selected == nil || response.Outcome.Selected.OptionId != "allow-original" {
			return wire.PromptResponse{StopReason: wire.StopReasonRefusal}, nil
		}
	}
	if strings.Contains(text, "needs-answer") {
		response, err := a.rpc().CreateElicitation(ctx, wire.CreateElicitationRequest{Form: &wire.CreateElicitationForm{
			Mode: "form", Message: "Choose the synthetic value", SessionId: &in.SessionId,
			RequestedSchema: wire.ElicitationSchema{Properties: map[string]any{"value": map[string]any{"type": "string", "enum": []string{"one", "two"}}}, Required: []string{"value"}},
		}})
		if err != nil {
			return wire.PromptResponse{}, err
		}
		if response.Accept == nil || response.Accept.Content["value"] != "one" {
			return wire.PromptResponse{StopReason: wire.StopReasonRefusal}, nil
		}
	}
	if err := a.update(ctx, in.SessionId, "done "+a.model+" "+a.effort); err != nil {
		return wire.PromptResponse{}, err
	}
	if strings.Contains(text, "cancel-me") {
		<-a.cancelled
		return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
	}
	if strings.Contains(text, "token-limit") {
		return wire.PromptResponse{StopReason: wire.StopReasonMaxTokens}, nil
	}
	return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
}
func (a *fixtureAgent) Cancel(context.Context, wire.CancelNotification) error {
	select {
	case a.cancelled <- struct{}{}:
	default:
	}
	return nil
}

func fixtureOptions(t *testing.T, mode string) Options {
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Options{Agent: Agent{ID: Antigravity, Name: "Test agent", Command: executable, Args: []string{"--acp-fixture", mode}}, Directory: root, Notebook: filepath.Join(root, "Notebook")}
}
func fixtureEngine(t *testing.T, options Options, retained bool) *Engine {
	t.Helper()
	e, err := New(options, retained)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return e
}

func TestACPCloseWaitsForPendingPromptSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := fixtureEngine(t, fixtureOptions(t, ""), false)
		finish := e.trackPromptSettlement()
		release := make(chan struct{})
		allowSettlement := sync.OnceFunc(func() { close(release) })
		defer allowSettlement()
		go func() {
			<-release
			finish()
		}()

		closeEngine := func(ctx context.Context) <-chan error {
			t.Helper()
			result := make(chan error, 1)
			go func() { result <- e.Close(ctx) }()
			synctest.Wait()
			select {
			case err := <-result:
				t.Fatalf("Close returned before the prompt settled: %v", err)
			default:
			}
			return result
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := closeEngine(ctx)
		cancel()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatalf("interrupted Close: %v", err)
		}

		// Receipt persistence holds mu. Both the post-transport join and a
		// new Close must return on deadline while that writer still owns it.
		e.mu.Lock()
		joinContext, cancelJoin := context.WithTimeout(t.Context(), time.Second)
		joinErr := e.waitForPromptSettlements(joinContext)
		cancelJoin()
		closeContext, cancelClose := context.WithTimeout(t.Context(), time.Second)
		closeErr := e.Close(closeContext)
		cancelClose()
		e.mu.Unlock()
		if !errors.Is(joinErr, context.DeadlineExceeded) || !errors.Is(closeErr, context.DeadlineExceeded) {
			t.Fatalf("Close under projection lock: join=%v, repeated Close=%v", joinErr, closeErr)
		}

		second := closeEngine(t.Context())
		allowSettlement()
		if err := <-second; err != nil {
			t.Fatalf("Close after settlement: %v", err)
		}
	})
}

func waitFor(t *testing.T, e *Engine, condition func(api.Snapshot) bool) api.Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	v := e.Snapshot()
	for !condition(v) {
		next, err := e.WaitSnapshot(ctx, v.Revision)
		if err != nil {
			t.Fatalf("waiting for ACP event: %+v %v", v, err)
		}
		v = next
	}
	return v
}
func TestStableACPOriginalReceiptAndReconnect(t *testing.T) {
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := e.Snapshot().RuntimeOwner
	submit := func(id, text string) api.Receipt {
		t.Helper()
		r, err := e.Submit(t.Context(), api.Submission{ID: id, Text: text}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := submit("first", "hold-unconfirmed"); r.Outcome != "unknown" {
		t.Fatalf("write receipt = %+v", r)
	}
	if err := e.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "interrupted" })
	if r := submit("first", "hold-unconfirmed"); r.Outcome != "unknown" {
		t.Fatalf("cancellation claimed insertion without native evidence: %+v", r)
	}
	submit("limited", "token-limit")
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "failed" })
	submit("lost", "hold-unconfirmed")
	e.mu.Lock()
	child := e.resident.connection.process
	e.mu.Unlock()
	_ = child.Close()
	ready := waitFor(t, e, func(v api.Snapshot) bool { return v.CanSend && v.Phase == "unknown" })
	if ready.RuntimeOwner != original || ready.LastReceipt.Outcome != "unknown" {
		t.Fatalf("original binding drifted: %+v", ready)
	}
	for _, item := range ready.Items {
		if strings.Contains(item.Text, "WRONG SESSION") || strings.Contains(item.Text, "REPLAY") {
			t.Fatalf("non-live output leaked: %+v", item)
		}
	}
	submit("second", "reply")
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
}

func TestACPDistinguishesPermissionAndQuestion(t *testing.T) {
	e := fixtureEngine(t, fixtureOptions(t, ""), false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Submit(t.Context(), api.Submission{ID: "interaction", Text: "needs-permission needs-answer"}, nil); err != nil {
		t.Fatal(err)
	}
	permission := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 && v.Approvals[0].Action == "permission" }).Approvals[0]
	if permission.Choices[0].Scope != "allow_once" {
		t.Fatal(permission)
	}
	if err := e.Decide(t.Context(), api.Decision{ID: permission.ID, Choice: "invented"}); err == nil {
		t.Fatal("invented permission accepted")
	}
	if err := e.Decide(t.Context(), api.Decision{ID: permission.ID, Choice: "allow-original"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool {
		return approvalByAction(v.Approvals, "question").ID != ""
	})
	question := approvalByAction(e.Snapshot().Approvals, "question")
	if err := e.Decide(t.Context(), api.Decision{ID: question.ID, Choice: "accept", Answers: map[string][]string{"value": {"wrong"}}}); err == nil {
		t.Fatal("invalid answer accepted")
	}
	if err := e.Decide(t.Context(), api.Decision{ID: question.ID, Choice: "accept", Answers: map[string][]string{"value": {"one"}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
}

type delayedResponseWriter struct {
	frames  chan string
	release <-chan struct{}
}

func (w delayedResponseWriter) Write(p []byte) (int, error) {
	w.frames <- string(p)
	<-w.release
	return len(p), nil
}

func TestACPQuestionWriteCanCompleteAfterTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		active := &turn{id: "turn", done: make(chan struct{})}
		s := &session{active: active}
		e := &Engine{resident: s, changed: make(chan struct{})}
		c := &connection{engine: e, session: s, id: "session"}
		peerOutput, peerInput := io.Pipe()
		release := make(chan struct{}, 1)
		writer := delayedResponseWriter{frames: make(chan string, 1), release: release}
		rpc, err := wire.NewUnstartedConnection(func(ctx context.Context, _ string, raw json.RawMessage) (any, *wire.RequestError) {
			return stableCallback(ctx, raw, c.CreateElicitation)
		}, writer, peerOutput, wire.ConnectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			close(release)
			_ = rpc.Close()
			_ = rpc.Wait(context.Background())
		}()
		c.rpc, s.connection = rpc, c
		rpc.Start()
		const question = `{"jsonrpc":"2.0","id":1,"method":"elicitation/create","params":{` +
			`"mode":"form","message":"Choose a value","sessionId":"session",` +
			`"requestedSchema":{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}}}`
		if _, err := io.WriteString(peerInput, question+"\n"); err != nil {
			t.Fatal(err)
		}
		card := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
		service := backend.NewService(e, nil, nil, nil, nil)
		result := make(chan error, 1)
		go func() {
			result <- service.Decide(t.Context(), api.Decision{ID: card.ID, Choice: "accept", Answers: map[string][]string{"value": {"one"}}})
		}()
		var reply struct {
			Result wire.CreateElicitationResponse
		}
		if frame := <-writer.frames; json.Unmarshal([]byte(frame), &reply) != nil || reply.Result.Accept == nil || reply.Result.Accept.Content["value"] != "one" {
			t.Fatalf("unexpected answer on the wire: %s", frame)
		}
		// The peer can finish the prompt as soon as it reads the response.
		// Hold the writer's return so its callback cannot publish the receipt yet.
		close(active.done)
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("decision returned before its write was confirmed: %v", err)
		default:
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := service.CommitRuntime(ctx, backend.RuntimeBinding{Engine: &Engine{}}, false, func() error { return nil }, nil, nil); err != nil {
			t.Fatalf("Runtime switch held by an unconfirmed question response: %v", err)
		}
		release <- struct{}{}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	})
}

func TestACPPerModelEffort(t *testing.T) {
	options := fixtureOptions(t, "per-model")
	e := fixtureEngine(t, options, true)
	catalog, err := Inspect(t.Context(), options.Agent, options.Directory)
	if err != nil || len(catalog.Models) != 2 {
		t.Fatal(catalog, err)
	}
	a, b := catalog.Models[0].Parameters, catalog.Models[1].Parameters
	if !a.Default || b.Default || a.DefaultEffort != "medium" || b.DefaultEffort != "deep" || strings.Join(a.Efforts, ",") != "medium,high" || strings.Join(b.Efforts, ",") != "deep,high" {
		t.Fatal(a, b)
	}
	saved := api.WorkExecutionSettings{Model: "beta", Effort: "deep"}
	in := api.WorkStart{ID: "effort", Workspace: filepath.Join(options.Directory, "work"), TaskStart: api.TaskStart{RequestID: "request-effort", Title: "task", Prompt: "reply", Profile: api.WorkerProfileID(Antigravity, "beta"), Effort: "medium"}, ExecutionOverride: &saved}
	var rejection *api.WorkMessageRejection
	if task, err := e.StartWork(t.Context(), in); !errors.As(err, &rejection) || rejection.Code != "worker_effort_unsupported" || task.Outcome != "rejected" || len(e.WorkStates()) != 0 {
		t.Fatal(task, err)
	}
	in.ID, in.RequestID, in.Effort = "valid", "request-valid", "high"
	task, err := e.StartWork(t.Context(), in)
	if err != nil || task.Execution == nil || task.Execution.Model != "beta" || task.Execution.Effort != "high" || saved.Effort != "deep" {
		t.Fatal(task, err, saved)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		states := e.WorkStates()
		return len(states) == 1 && states[0].Task.Status == "completed"
	})
	if got := e.WorkStates()[0].Task.Result; got != "done beta high" {
		t.Fatal(got)
	}
}

func TestACPWorkerProfileConfirmedAndFrozen(t *testing.T) {
	options := fixtureOptions(t, "bridge")
	e := fixtureEngine(t, options, true)
	start := func(id, model, effort string) api.WorkStart {
		t.Helper()
		profile := api.WorkerProfileID(Antigravity, model)
		return api.WorkStart{ID: id, Workspace: filepath.Join(options.Directory, id), TaskStart: api.TaskStart{RequestID: "request-" + id, Title: id, Prompt: "reply", Profile: profile}, ExecutionOverride: &api.WorkExecutionSettings{Profile: profile, Model: model, Effort: effort}}
	}
	first, second := start("work-alpha", "alpha", "medium"), start("work-beta", "beta", "high")
	if _, err := e.StartWork(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StartWork(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		out := e.WorkStates()
		return len(out) == 2 && out[0].Task.Status == "completed" && out[1].Task.Status == "completed"
	})
	for _, request := range []api.WorkStart{first, second} {
		task, err := e.ReadWork(t.Context(), request.ID)
		if err != nil || task.Profile != request.Profile || task.Execution.Model != request.ExecutionOverride.Model || task.Result != "done "+request.ExecutionOverride.Model+" "+request.ExecutionOverride.Effort {
			t.Fatalf("task=%+v err=%v", task, err)
		}
		if task.RuntimeName != "Fixture Agent v1" || task.ModelSelector != task.Execution.Model || task.ModelName != map[string]string{"alpha": "Alpha", "beta": "Beta"}[task.Execution.Model] {
			t.Fatalf("task lost its confirmed Agent catalog identity: %+v", task)
		}
	}
	invalid := start("wrong", "missing", "medium")
	if task, err := e.StartWork(t.Context(), invalid); err == nil || task.Outcome != "rejected" {
		t.Fatalf("unavailable model executed: %+v %v", task, err)
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	options.Agent.Args[1] = "renamed-agent"
	e = fixtureEngine(t, options, true)
	if _, err := e.SendWork(t.Context(), api.TaskMessage{ID: second.ID, RequestID: "continued-beta", Prompt: "reply"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		task, _ := e.ReadWork(t.Context(), second.ID)
		return task.Status == "completed"
	})
	out, _ := e.ReadWork(t.Context(), second.ID)
	if out.RuntimeName != "Fixture Agent v1" || out.Execution.Model != "beta" || out.ModelSelector != "beta" || out.ModelName != "Beta" || out.Result != "done beta high" {
		t.Fatalf("restored worker drifted: %+v", out)
	}
}

func TestACPNegotiatesStableVersionAndRequiresConfirmation(t *testing.T) {
	for _, mode := range []string{"version", "ignore-config"} {
		t.Run(mode, func(t *testing.T) {
			options := fixtureOptions(t, mode)
			options.Execution = api.ExecutionSettings{Model: "beta"}
			e := fixtureEngine(t, options, false)
			if err := e.Connect(t.Context()); err == nil || e.Snapshot().CanSend {
				t.Fatal("unnegotiated configuration became ready")
			}
		})
	}
}

func TestACPResidentPromotionKeepsRunningWorkerAndToolIsolation(t *testing.T) {
	options := fixtureOptions(t, "bridge")
	e := fixtureEngine(t, options, true)
	in := api.WorkStart{ID: "retained-job", Workspace: filepath.Join(options.Directory, "worker"), TaskStart: api.TaskStart{RequestID: "original-worker", Prompt: "cancel-me"}}
	if _, err := e.StartWork(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		v, _ := e.ObserveWork(t.Context(), in.ID)
		return v.State.Task.Status == "running" && v.State.InputReceipt.Outcome == "sent" && !v.State.InputReceipt.Pending &&
			slices.ContainsFunc(v.Items, func(row api.Item) bool { return row.Kind == "assistant" })
	})
	e.mu.Lock()
	original := e.workers[in.ID].connection
	e.mu.Unlock()
	rejected := errors.New("fixture tool binding refused")
	if enabled, err := e.TryEnableResident(t.Context(), options.Agent, api.ExecutionSettings{Model: "beta"}, func() error {
		return rejected
	}); enabled || !errors.Is(err, rejected) {
		t.Fatalf("failed binding = %v, %v", enabled, err)
	}
	e.mu.Lock()
	restored := e.retained && e.resident == nil && e.workers[in.ID].connection == original
	e.mu.Unlock()
	if !restored {
		t.Fatal("failed resident binding changed the original Worker owner")
	}
	enabled, err := e.TryEnableResident(t.Context(), options.Agent, api.ExecutionSettings{Model: "beta", Effort: "high"}, func() error {
		return e.ConfigureBotTools(&api.ToolConnection{NotebookDirectory: options.Notebook, Command: options.Agent.Command, Args: []string{"--bot-tools"}, PublishCaelisMCP: func(dir string) (string, error) {
			if dir != options.Notebook {
				t.Fatalf("MCP escaped Notebook: %s", dir)
			}
			return filepath.Join(dir, "fixture-mcp.json"), nil
		}})
	})
	if err != nil || !enabled {
		t.Fatalf("enable ACP resident = %v, %v", enabled, err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	residentModels, err := e.Models(t.Context())
	if err != nil || len(residentModels) != 2 || !residentModels[1].Default || residentModels[1].DefaultEffort != "high" {
		t.Fatalf("unexpected resident catalog: %+v, %v", residentModels, err)
	}
	workerModels, err := e.WorkerModels(t.Context())
	if err != nil || len(workerModels) != 2 || !workerModels[0].Default || workerModels[0].DefaultEffort != "medium" {
		t.Fatalf("resident settings leaked into the Worker catalog: %+v, %v", workerModels, err)
	}
	e.mu.Lock()
	if e.workers[in.ID].connection != original {
		t.Error("resident promotion replaced the live Worker process")
	}
	e.mu.Unlock()
	key := e.WorkStates()[0].StopExecutionKey
	stop := api.WorkStop{ID: in.ID, RequestID: "stop-original-worker", ExecutionKey: key}
	if _, err := e.StopWorkRequest(t.Context(), stop); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool { v, _ := e.ReadWork(t.Context(), in.ID); return v.Status == "interrupted" })
	proof, err := e.ReadWorkOperation(t.Context(), api.WorkOperationQuery{TaskID: in.ID, RequestID: stop.RequestID, Kind: "stop", Fingerprint: api.WorkFingerprint(stop)})
	if err != nil || proof.Outcome != "accepted" {
		t.Fatalf("native cancel receipt = %+v, %v", proof, err)
	}
	if _, err := e.StopWorkRequest(t.Context(), stop); err != nil {
		t.Fatal(err)
	}
	if !e.Snapshot().CanSend {
		t.Fatal("Worker stop affected the resident")
	}
}

func TestACPReopenWithoutLoadKeepsHistoryUnderOriginalOwner(t *testing.T) {
	options := fixtureOptions(t, "no-load")
	initial := fixtureEngine(t, options, false)
	if err := initial.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := initial.Snapshot().RuntimeOwner
	if _, err := initial.Submit(t.Context(), api.Submission{ID: "before-restart", Text: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, initial, func(v api.Snapshot) bool { return v.Phase == "completed" })
	if err := initial.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restored := fixtureEngine(t, options, false)
	if err := restored.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v := restored.Snapshot(); v.RuntimeOwner == owner || !v.CanSend || len(v.Items) != 3 || v.Items[0].ChatOwner != owner || v.Items[2].Kind != "controlNotice" || v.LastReceipt.ID != "" {
		t.Fatalf("original identity drifted: %+v", v)
	}
}

func TestACPSystemEventKeepsOriginalReceiptAcrossBusyExpiryAndDuplicate(t *testing.T) {
	e := fixtureEngine(t, fixtureOptions(t, ""), false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Submit(t.Context(), api.Submission{ID: "native-busy", Text: "cancel-me"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.LastReceipt.Outcome == "accepted" })
	callback := api.SystemMessage{Source: api.SystemCallback, ID: "callback-original", Text: "Synthetic callback",
		OriginRequests: []string{"previous-user"}, Grants: []string{"schedule:previous-registration"}}
	if r, err := e.SubmitSystem(t.Context(), callback); err != nil || r.Outcome != "rejected" || !r.Deferred {
		t.Fatalf("busy result %+v %v", r, err)
	}
	if err := e.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.CanSend })
	deadline := time.Now()
	expired := api.WithSystemDispatchDeadline(t.Context(), deadline, func() time.Time { return deadline })
	if r, err := e.SubmitSystem(expired, callback); !errors.Is(err, api.ErrSystemDispatchExpired) || !r.Deferred {
		t.Fatalf("expired dispatch result %+v %v", r, err)
	}
	if r := e.SystemReceipt(callback.ID); r.Outcome != "unknown" {
		t.Fatalf("pre-dispatch expiry wrote a terminal receipt: %+v", r)
	}
	for _, emission := range []api.SystemMessage{
		callback,
		{Source: api.SystemReminder, ID: "reminder-original", Text: "Synthetic reminder", Grants: []string{"legacy-grant"}},
	} {
		if r, err := e.SubmitSystem(t.Context(), emission); err != nil || r.Outcome == "rejected" {
			t.Fatalf("idle submission: %+v %v", r, err)
		}
		waitFor(t, e, func(v api.Snapshot) bool {
			return v.CanSend && v.Phase == "completed" && v.LastReceipt.ID == emission.ID
		})
		prior := e.Snapshot().Revision
		if r, err := e.SubmitSystem(t.Context(), emission); err != nil || r.Outcome != "accepted" || prior != e.Snapshot().Revision {
			t.Fatalf("repeat delivery wrote a second prompt: %+v %v", r, err)
		}
		if e.SystemReceipt(emission.ID).Outcome != "accepted" {
			t.Fatal("saved receipt disappeared")
		}
	}
}

func TestACPModelWithoutOptionalControlsUsesEmptyArrays(t *testing.T) {
	var config []wire.SessionConfigOption
	err := json.Unmarshal([]byte(`[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"alpha","options":[{"value":"alpha","name":"Alpha"}]}]`), &config)
	if err != nil {
		t.Fatal(err)
	}
	catalog := models(config, false)
	if len(catalog) != 1 || catalog[0].Efforts == nil || catalog[0].ServiceTiers == nil {
		t.Fatalf("picker needs empty option arrays: %+v", catalog)
	}
}

func TestInspectOptionalAgentDistinguishesMissingStartupAndAuth(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, command string
		args          []string
		installed     bool
		state         string
	}{
		{name: "missing", command: filepath.Join(t.TempDir(), "absent-agy"), state: "missing"},
		{name: "startup failure", command: binary, args: []string{"-not-a-fixture"}, installed: true, state: "unavailable"},
		{name: "authentication", command: binary, args: []string{"--acp-fixture", "auth-required"}, installed: true, state: "login"},
		{name: "ready", command: binary, args: []string{"--acp-fixture", "normal"}, installed: true, state: "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
			defer stop()
			agent := Agent{ID: "fixture-acp", Name: "Fixture ACP Agent", Command: tc.command, Args: tc.args}
			state, err := Inspect(ctx, agent, t.TempDir())
			if err != nil || state.Installation.Installed != tc.installed || state.State != tc.state {
				t.Fatalf("optional Runtime inspection: installed=%v state=%s error=%v", state.Installation.Installed, state.State, err)
			}
			if state.AgentName != agent.Name {
				t.Fatalf("optional Runtime display name = %q, want %q", state.AgentName, agent.Name)
			}
		})
	}
}

func approvalByAction(approvals []api.Approval, action string) api.Approval {
	for _, approval := range approvals {
		if approval.Action == action && approval.Status == "pending" {
			return approval
		}
	}
	return api.Approval{}
}

func TestExistingSessionRequiresOriginalOperationLedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	for _, data := range []string{`{"Version":1,"Phase":"idle"}`, `{"Operations":{},"Phase":"working"}`, "null"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSession(path); err == nil {
			t.Error("accepted a partial binding without its version or operations")
		}
		if original, err := os.ReadFile(path); err != nil || string(original) != data {
			t.Fatal("replaced the original binding", err)
		}
	}
}
