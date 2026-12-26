package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// agyV1SteerFixture replicates official agy acp v1 wire semantics with
// deterministic file gates so every race and boundary is reproducible.
type agyV1SteerFixture struct {
	ready      chan struct{}
	connection *wire.Connection
	serverName string
	version    string
	useMsgID   bool

	mu      sync.Mutex
	active  *agyV1SteerSlot
	waiting bool // waiting for permission or elicitation
}

type agyV1SteerSlot struct {
	name     string
	handoff  chan struct{}
	cancelCh chan struct{}
}

func runAGYV1SteerFixture() {
	serverName := "Antigravity ACP Server"
	if v := os.Getenv("BOT_TEST_AGY_SERVER_NAME"); v != "" {
		serverName = v
	}
	version := "1.5.27"
	if v := os.Getenv("BOT_TEST_AGY_VERSION"); v != "" {
		version = v
	}
	a := &agyV1SteerFixture{
		ready:      make(chan struct{}),
		serverName: serverName,
		version:    version,
		useMsgID:   version == "1.6.0" && os.Getenv("BOT_TEST_AGY_NO_MSG_ID") != "1",
	}
	// Use wire.NewUnstartedConnection directly instead of AgentSideConnection
	// so overlapping session/prompt RPCs do not cancel the earlier prompt's ctx
	// before our fixture decides whether to hand off or return -32603.
	c, err := wire.NewUnstartedConnection(a.handle, os.Stdout, os.Stdin, wire.ConnectionOptions{
		AcceptNotification: func(method string) bool { return method == wire.AgentMethodSessionCancel },
	})
	if err != nil {
		os.Exit(1)
	}
	a.connection = c
	close(a.ready)
	c.Start()
	_ = c.Wait(context.Background())
}

func (a *agyV1SteerFixture) rpc() *wire.Connection {
	<-a.ready
	return a.connection
}

func (a *agyV1SteerFixture) handle(ctx context.Context, method string, raw json.RawMessage) (any, *wire.RequestError) {
	switch method {
	case wire.AgentMethodInitialize:
		var req wire.InitializeRequest
		_ = json.Unmarshal(raw, &req)
		res, err := a.Initialize(ctx, req)
		return fixtureResult(res, err)
	case wire.AgentMethodSessionNew:
		var req wire.NewSessionRequest
		_ = json.Unmarshal(raw, &req)
		res, err := a.NewSession(ctx, req)
		return fixtureResult(res, err)
	case wire.AgentMethodSessionLoad:
		var req wire.LoadSessionRequest
		_ = json.Unmarshal(raw, &req)
		res, err := a.LoadSession(ctx, req)
		return fixtureResult(res, err)
	case wire.AgentMethodSessionSetConfigOption:
		var req wire.SetSessionConfigOptionRequest
		_ = json.Unmarshal(raw, &req)
		res, err := a.SetSessionConfigOption(ctx, req)
		return fixtureResult(res, err)
	case wire.AgentMethodSessionPrompt:
		var req wire.PromptRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, wire.NewInvalidParams(nil)
		}
		res, err := a.Prompt(ctx, req)
		return fixtureResult(res, err)
	case wire.AgentMethodSessionCancel:
		var req wire.CancelNotification
		_ = json.Unmarshal(raw, &req)
		return nil, toFixtureErr(a.Cancel(ctx, req))
	default:
		return nil, wire.NewMethodNotFound(method)
	}
}

func fixtureResult(res any, err error) (any, *wire.RequestError) {
	if err != nil {
		return nil, toFixtureErr(err)
	}
	return res, nil
}

func toFixtureErr(err error) *wire.RequestError {
	if err == nil {
		return nil
	}
	var rpc *wire.RequestError
	if errors.As(err, &rpc) {
		return rpc
	}
	return wire.NewInternalError(nil)
}

func (a *agyV1SteerFixture) Initialize(_ context.Context, _ wire.InitializeRequest) (wire.InitializeResponse, error) {
	var meta map[string]json.RawMessage
	switch {
	case os.Getenv("BOT_TEST_AGY_NO_META") == "1":
	case os.Getenv("BOT_TEST_AGY_META") != "":
		meta = map[string]json.RawMessage{
			"antigravity": json.RawMessage(os.Getenv("BOT_TEST_AGY_META")),
		}
	default:
		meta = map[string]json.RawMessage{
			"antigravity": json.RawMessage(`{"tier":true,"systemPrompt":{"append":true},"autoReview":true,"turnUsage":true}`),
		}
	}
	return wire.InitializeResponse{
		ProtocolVersion: wire.WireProtocolVersion,
		AgentCapabilities: wire.AgentCapabilities{
			LoadSession: true,
			Meta:        meta,
		},
		AgentInfo: &wire.Implementation{
			Name:    a.serverName,
			Version: a.version,
		},
	}, nil
}

func (a *agyV1SteerFixture) configOptions() []wire.SessionConfigOption {
	raw := `[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"gemini-4-neon","options":[{"value":"gemini-4-neon","name":"Gemini 4 Neon"}]},{"id":"thought_level","category":"thought_level","name":"Thinking Level","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"}]},{"id":"mode","category":"mode","name":"Mode","type":"select","currentValue":"auto","options":[{"value":"default","name":"Default"},{"value":"auto","name":"Auto"}]}]`
	var out []wire.SessionConfigOption
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic(err)
	}
	return out
}

func (a *agyV1SteerFixture) NewSession(_ context.Context, _ wire.NewSessionRequest) (wire.NewSessionResponse, error) {
	return wire.NewSessionResponse{SessionId: wire.SessionId("agy-" + rand.Text()), ConfigOptions: a.configOptions()}, nil
}

func (a *agyV1SteerFixture) LoadSession(_ context.Context, in wire.LoadSessionRequest) (wire.LoadSessionResponse, error) {
	if err := publishReceiptMarker("loaded.session", []byte(in.SessionId)); err != nil {
		return wire.LoadSessionResponse{}, err
	}
	return wire.LoadSessionResponse{ConfigOptions: a.configOptions()}, nil
}

func (a *agyV1SteerFixture) SetSessionConfigOption(_ context.Context, _ wire.SetSessionConfigOptionRequest) (wire.SetSessionConfigOptionResponse, error) {
	return wire.SetSessionConfigOptionResponse{ConfigOptions: a.configOptions()}, nil
}

func (a *agyV1SteerFixture) sendChunk(ctx context.Context, sid wire.SessionId, msgID, text string) error {
	upd := wire.UpdateAgentMessageText(text)
	if a.useMsgID && msgID != "" {
		id := wire.MessageId(msgID)
		upd.AgentMessageChunk.MessageId = &id
	}
	return a.rpc().SendNotification(ctx, wire.ClientMethodSessionUpdate, wire.SessionNotification{SessionId: sid, Update: upd})
}

func waitGateFile(ctx context.Context, path string) (string, error) {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(data)), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

func claimPromptMarker(name string, sid wire.SessionId) error {
	f, err := os.OpenFile(name+".claim", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		_ = os.WriteFile(name+".replayed", nil, 0600)
		return wire.NewInvalidParams(nil)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return publishReceiptMarker(name+".entered", []byte(sid))
}

func readSessionMarker(t *testing.T, workspace, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workspace, name))
	if err != nil || len(data) == 0 {
		t.Fatalf("missing session ID in %s: %q, %v", name, data, err)
	}
	return data
}

func (a *agyV1SteerFixture) Prompt(ctx context.Context, in wire.PromptRequest) (wire.PromptResponse, error) {
	text := ""
	for _, b := range in.Prompt {
		if b.Text != nil {
			text += b.Text.Text
		}
	}
	_, spec, ok := strings.Cut(text, "agy-steer:")
	if !ok {
		_ = a.sendChunk(ctx, in.SessionId, "step-1", "plain-ok")
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
	}
	name, mode, _ := strings.Cut(spec, ":")
	if err := claimPromptMarker(name, in.SessionId); err != nil {
		return wire.PromptResponse{}, err
	}

	if mode == "wait-before-active" {
		if _, err := waitGateFile(ctx, name+".install.release"); err != nil {
			return wire.PromptResponse{}, err
		}
		mode = "stream-initial"
	}
	if mode == "race-permission-refusal" {
		return wire.PromptResponse{}, &wire.RequestError{
			Code:    wire.NewInternalError(nil).Code,
			Message: "Can't add this prompt to session " + string(in.SessionId) + ": the running prompt is waiting for a permission or question answer; answer it or send session/cancel, then send this prompt again",
		}
	}
	if mode == "generic-internal-error" {
		return wire.PromptResponse{}, wire.NewInternalError(nil)
	}
	if mode == "invalid-params-refusal" {
		return wire.PromptResponse{}, wire.NewInvalidParams(nil)
	}
	if mode == "method-not-found-refusal" {
		return wire.PromptResponse{}, wire.NewMethodNotFound(wire.AgentMethodSessionPrompt)
	}
	if mode == "auth-required-refusal" {
		return wire.PromptResponse{}, wire.NewAuthRequired(nil)
	}
	if mode == "queued-followup" {
		// Accept the RPC over the wire without handing off or interrupting the
		// active prompt. Wait until the test releases this queued prompt.
		if _, err := waitGateFile(ctx, name+".release"); err != nil {
			return wire.PromptResponse{}, err
		}
		if err := a.sendChunk(ctx, in.SessionId, "step-3", "P2 queued final"); err != nil {
			return wire.PromptResponse{}, err
		}
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
	}

	a.mu.Lock()
	if a.waiting {
		a.mu.Unlock()
		return wire.PromptResponse{}, &wire.RequestError{
			Code:    wire.NewInternalError(nil).Code,
			Message: "Can't add this prompt to session " + string(in.SessionId) + ": the running prompt is waiting for a permission or question answer; answer it or send session/cancel, then send this prompt again",
		}
	}
	prev := a.active
	slot := &agyV1SteerSlot{name: name, handoff: make(chan struct{}), cancelCh: make(chan struct{})}
	a.active = slot
	// Record the peer's installation order while still holding the slot lock.
	if a.serverName == "Concurrent Peer" && mode == "hold" {
		if err := publishReceiptMarker("peer.current", []byte(name)); err != nil {
			a.mu.Unlock()
			return wire.PromptResponse{}, err
		}
	}
	if prev != nil {
		// Replicate real agy acp handoff: earlier session/prompt immediately
		// resolves end_turn while trailing output continues on the session.
		close(prev.handoff)
	}
	a.mu.Unlock()
	// Concurrent RPC handlers can acquire mu out of wire order. Tests
	// requiring a particular predecessor synchronize here, before output.
	_ = os.WriteFile(name+".active", nil, 0600)

	defer func() {
		a.mu.Lock()
		if a.active == slot {
			a.active = nil
		}
		a.mu.Unlock()
	}()

	switch mode {
	case "tool-activity":
		call := wire.SessionUpdate{ToolCall: &wire.SessionUpdateToolCall{
			SessionUpdate: "tool_call", ToolCallId: "c1-read", Title: "Read synthetic file", Kind: wire.ToolKindRead, Status: wire.ToolCallStatusInProgress,
		}}
		if err := a.rpc().SendNotification(ctx, wire.ClientMethodSessionUpdate, wire.SessionNotification{SessionId: in.SessionId, Update: call}); err != nil {
			return wire.PromptResponse{}, err
		}
	case "wait-before-activity":
		// Hold before emitting any activity so tests can verify steering is
		// available before the first live activity event.
		if _, err := waitGateFile(ctx, name+".activity.release"); err != nil {
			return wire.PromptResponse{}, err
		}
		if err := a.sendChunk(ctx, in.SessionId, "step-1", "P1 part1 "); err != nil {
			return wire.PromptResponse{}, err
		}
	case "stream-initial", "delayed-handoff":
		if err := a.sendChunk(ctx, in.SessionId, "step-1", "P1 part1 "); err != nil {
			return wire.PromptResponse{}, err
		}
	case "permission":
		if err := a.sendChunk(ctx, in.SessionId, "step-1", "P1 before permission "); err != nil {
			return wire.PromptResponse{}, err
		}
		if _, err := waitGateFile(ctx, name+".ask.release"); err != nil {
			return wire.PromptResponse{}, err
		}
		a.mu.Lock()
		a.waiting = true
		a.mu.Unlock()
		resp, err := wire.SendRequest[wire.RequestPermissionResponse](a.rpc(), ctx, wire.ClientMethodSessionRequestPermission, wire.RequestPermissionRequest{
			SessionId: in.SessionId,
			ToolCall:  wire.ToolCallUpdate{ToolCallId: "perm-tool-1"},
			Options: []wire.PermissionOption{
				{OptionId: "allow-once", Name: "Allow once", Kind: wire.PermissionOptionKindAllowOnce},
				{OptionId: "reject-once", Name: "Deny", Kind: wire.PermissionOptionKindRejectOnce},
			},
		})
		a.mu.Lock()
		a.waiting = false
		a.mu.Unlock()
		if err != nil {
			return wire.PromptResponse{}, err
		}
		if resp.Outcome.Selected == nil || resp.Outcome.Selected.OptionId != "allow-once" {
			return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
		}
		_ = a.sendChunk(ctx, in.SessionId, "step-1", "P1 after permission")
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
	case "elicitation":
		if err := a.sendChunk(ctx, in.SessionId, "step-1", "P1 before question "); err != nil {
			return wire.PromptResponse{}, err
		}
		if _, err := waitGateFile(ctx, name+".ask.release"); err != nil {
			return wire.PromptResponse{}, err
		}
		a.mu.Lock()
		a.waiting = true
		a.mu.Unlock()
		resp, err := wire.SendRequest[wire.CreateElicitationResponse](a.rpc(), ctx, wire.ClientMethodElicitationCreate, wire.CreateElicitationRequest{
			Form: &wire.CreateElicitationForm{
				Mode:      "form",
				Message:   "Pick an option",
				SessionId: &in.SessionId,
				RequestedSchema: wire.ElicitationSchema{
					Properties: map[string]any{"choice": map[string]any{"type": "string", "enum": []string{"yes", "no"}}},
					Required:   []string{"choice"},
				},
			},
		})
		a.mu.Lock()
		a.waiting = false
		a.mu.Unlock()
		if err != nil {
			return wire.PromptResponse{}, err
		}
		if resp.Accept == nil {
			return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
		}
		_ = a.sendChunk(ctx, in.SessionId, "step-1", "P1 after question")
		return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
	}

	// Wait for either handoff (new steer arrived), session/cancel, or explicit gate.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-slot.handoff:
			if mode == "delayed-handoff" {
				if _, err := waitGateFile(ctx, name+".handoff.release"); err != nil {
					return wire.PromptResponse{}, err
				}
			}
			// Early end_turn on handoff; signal via file so test can verify
			// trailing output arrives AFTER P1 resolved end_turn.
			_ = os.WriteFile(name+".handed_off", []byte("1"), 0600)
			return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
		case <-slot.cancelCh:
			_ = os.WriteFile(name+".cancelled", []byte("1"), 0600)
			return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
		case <-ctx.Done():
			return wire.PromptResponse{}, ctx.Err()
		case <-tick.C:
		}
		if data, err := os.ReadFile(name + ".release"); err == nil {
			action := strings.TrimSpace(string(data))
			switch {
			case action == "rpc-error":
				return wire.PromptResponse{}, wire.NewInternalError(nil)
			case action == "disconnect":
				os.Exit(0)
			case action == "cancel":
				return wire.PromptResponse{StopReason: wire.StopReasonCancelled}, nil
			case strings.HasPrefix(action, "trailing+finish:"):
				// Emit trailing P1 chunk on step-1, then P2 reply on step-3.
				payload := strings.TrimPrefix(action, "trailing+finish:")
				trailing, final, _ := strings.Cut(payload, "|")
				if trailing != "" {
					if err := a.sendChunk(ctx, in.SessionId, "step-1", trailing); err != nil {
						return wire.PromptResponse{}, err
					}
				}
				if final != "" {
					if err := a.sendChunk(ctx, in.SessionId, "step-3", final); err != nil {
						return wire.PromptResponse{}, err
					}
				}
				return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
			case strings.HasPrefix(action, "trailing-only:"):
				trailing := strings.TrimPrefix(action, "trailing-only:")
				_ = os.Remove(name + ".release")
				if err := a.sendChunk(ctx, in.SessionId, "step-1", trailing); err != nil {
					return wire.PromptResponse{}, err
				}
				_ = os.WriteFile(name+".trailing_sent", []byte("1"), 0600)
			default:
				if action != "" && action != "finish" {
					if err := a.sendChunk(ctx, in.SessionId, "step-3", action); err != nil {
						return wire.PromptResponse{}, err
					}
				}
				return wire.PromptResponse{StopReason: wire.StopReasonEndTurn}, nil
			}
		}
	}
}

func (a *agyV1SteerFixture) Cancel(_ context.Context, _ wire.CancelNotification) error {
	_ = os.WriteFile("cancel.received", []byte("1"), 0600)
	a.mu.Lock()
	if a.active != nil {
		select {
		case <-a.active.cancelCh:
		default:
			close(a.active.cancelCh)
		}
	}
	a.mu.Unlock()
	return nil
}

type recordingReportSink struct {
	mu      sync.Mutex
	reports []api.SystemMessage
}

func (s *recordingReportSink) SubmitSystem(_ context.Context, msg api.SystemMessage) (api.Receipt, error) {
	s.mu.Lock()
	s.reports = append(s.reports, msg)
	s.mu.Unlock()
	return api.Receipt{ID: msg.ID, Outcome: "accepted"}, nil
}

func (s *recordingReportSink) SystemReceipt(id string) api.Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.reports {
		if r.ID == id {
			return api.Receipt{ID: id, Outcome: "accepted"}
		}
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}

func (s *recordingReportSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reports)
}

// The product binds the runtime in localWorkers before creating the task.
// A raw Engine alone leaves the ledger unbound and cannot certify results.
type agyWorkerRouter struct{ *Engine }

func (agyWorkerRouter) BindWork(context.Context, api.TaskStart, string, string) (string, error) {
	return Antigravity, nil
}

func (agyWorkerRouter) OwnsWork(runtime string) bool { return runtime == Antigravity }

func agyV1SteerHarness(t *testing.T, extraEnv ...string) (*Engine, *tasks.Manager, *backend.Service, *recordingReportSink, func(context.Context, string, string, map[string]string) api.ToolResult) {
	t.Helper()
	for _, kv := range extraEnv {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	options := fixtureOptions(t, "")
	options.Agent = AntigravityAgent(options.Agent.Command)
	options.Agent.Args = []string{"--acp-agy-v1-steer-fixture"}
	e := fixtureEngine(t, options, true)
	m, service, sink, callTool := agyWorkerServices(t, e)
	return e, m, service, sink, callTool
}

func agyWorkerServices(t *testing.T, e *Engine) (*tasks.Manager, *backend.Service, *recordingReportSink, func(context.Context, string, string, map[string]string) api.ToolResult) {
	t.Helper()
	root := e.options.Directory
	sink := &recordingReportSink{}
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, agyWorkerRouter{e}, sink, func() api.Snapshot {
		return api.Snapshot{Connection: "ready", Phase: "idle", CanSend: true}
	})
	if err != nil {
		t.Fatal(err)
	}
	service := backend.NewService(e, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	t.Cleanup(func() {
		if err := service.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), Antigravity, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	if err := r.ConfigureTasks(m, nil); err != nil {
		t.Fatal(err)
	}
	callTool := func(ctx context.Context, tool, call string, args map[string]string) api.ToolResult {
		invocation := api.ToolInvocation{Provider: Antigravity, Session: "resident", Turn: "turn", CallID: call}
		var input any = args
		if tool == "tasks" {
			input = map[string]any{"request": args}
		}
		data, _ := json.Marshal(input)
		return r.CallTool(api.WithToolInvocation(ctx, invocation), tool, data)
	}
	return m, service, sink, callTool
}

func TestV1WorkerSteerCapabilityNegotiation(t *testing.T) {
	const agyServer = "Antigravity ACP Server"
	cases := []struct {
		name string
		resp wire.InitializeResponse
		want bool
	}{
		{
			name: "official 1.5.0",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "1.5.0"}},
			want: true,
		},
		{
			name: "official 1.5.27",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "1.5.27"}},
			want: true,
		},
		{
			name: "official 1.6.0 with meta",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.0"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"tier":true,"autoReview":true}`)}},
			},
			want: true,
		},
		{
			name: "official 1.6.1 undeclared",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.1"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"tier":true,"autoReview":true}`)}},
			},
			want: true,
		},
		{
			name: "official v1.6.1-rc.1",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "v1.6.1-rc.1"}},
			want: true,
		},
		{
			name: "official future 2.0.0",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "2.0.0"}},
			want: true,
		},
		{
			name: "older 1.4.9",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "1.4.9"}},
			want: true,
		},
		{
			name: "malformed version",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: agyServer, Version: "1"}},
			want: true,
		},
		{
			name: "missing agent info",
			resp: wire.InitializeResponse{ProtocolVersion: 1},
			want: true,
		},
		{
			name: "other ACP v1 server",
			resp: wire.InitializeResponse{ProtocolVersion: 1, AgentInfo: &wire.Implementation{Name: "Other ACP Server", Version: "0.9.0"}},
			want: true,
		},
		{
			name: "explicit midTurnSteering true",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.1"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"midTurnSteering":true}`)}},
			},
			want: true,
		},
		{
			name: "non-boolean meta does not invent opt-out",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.1"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"midTurnSteering":"unknown"}`)}},
			},
			want: true,
		},
		{
			name: "explicit midTurnSteering opt-out",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.1"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"midTurnSteering":false}`)}},
			},
			want: false,
		},
		{
			name: "explicit steering opt-out",
			resp: wire.InitializeResponse{
				ProtocolVersion:   1,
				AgentInfo:         &wire.Implementation{Name: agyServer, Version: "1.6.1"},
				AgentCapabilities: wire.AgentCapabilities{Meta: map[string]json.RawMessage{"antigravity": json.RawMessage(`{"steering":false}`)}},
			},
			want: false,
		},
		{
			name: "non-v1 protocol",
			resp: wire.InitializeResponse{ProtocolVersion: 2, AgentInfo: &wire.Implementation{Name: agyServer, Version: "1.6.1"}},
			want: false,
		},
		{
			name: "zero protocol",
			resp: wire.InitializeResponse{ProtocolVersion: 0},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := supportsV1WorkerSteer(tc.resp); got != tc.want {
				t.Fatalf("supportsV1WorkerSteer = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAGYV1WorkerSteerWorkbenchAndDelegateEndToEnd(t *testing.T) {
	for _, entrance := range []string{"workbench", "delegate"} {
		for _, msgIDMode := range []string{"with-message-id", "no-message-id"} {
			t.Run(entrance+"/"+msgIDMode, func(t *testing.T) {
				var env []string
				if msgIDMode == "with-message-id" {
					env = append(env, "BOT_TEST_AGY_VERSION=1.6.0")
				}
				e, m, service, sink, callTool := agyV1SteerHarness(t, env...)
				workspace := t.TempDir()

				// Start P1 and hold before first activity to verify steer stays
				// closed until the initial prompt produces live activity.
				startDone := make(chan api.ToolResult, 1)
				go func() {
					startDone <- callTool(t.Context(), "delegate", "start-p1", map[string]string{
						"prompt": "agy-steer:p1:wait-before-activity", "workspace": workspace,
					})
				}()
				waitReceiptMarker(t, filepath.Join(workspace, "p1.entered"))
				var taskID string
				waitFor(t, e, func(api.Snapshot) bool {
					states := e.WorkStates()
					if len(states) != 1 || states[0].Activity != "active" {
						return false
					}
					taskID = states[0].Task.ID
					return true
				})
				beforeAct, err := service.WorkerTaskObservation(t.Context(), taskID)
				if err != nil || !beforeAct.Task.CanPromptWhileActive || !beforeAct.CanContinue {
					t.Fatalf("steer stayed closed after clean wire write before first output: %+v %v", beforeAct, err)
				}

				waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
				// Activity still does not confirm P1 as accepted.
				releaseReceipt(t, workspace, "p1.activity", "go")
				started := waitReceiptResult(t, startDone)
				if started.IsError {
					t.Fatalf("start failed: %v", started.StructuredContent)
				}
				var initial api.WorkerTaskObservation
				waitFor(t, e, func(api.Snapshot) bool {
					initial, _ = service.WorkerTaskObservation(t.Context(), taskID)
					return initial.Task.Status == "running" && initial.Task.CanPromptWhileActive && initial.CanContinue && initial.StopToken != "" && initial.SteerToken != ""
				})
				state := e.WorkStates()[0]
				if state.StartReceipt == nil || state.StartReceipt.Pending || state.StartReceipt.Outcome != "sent" || started.StructuredContent["outcome"] != "sent" {
					t.Fatalf("activity settled P1 or lost sent state: %+v %v", state.StartReceipt, started.StructuredContent)
				}
				initialExec := state.ExecutionKey

				// Dispatch steer P2 via the real workbench or Bot delegate entry.
				steerDone := make(chan api.Receipt, 1)
				go func() {
					if entrance == "workbench" {
						steerDone <- service.SteerWorkerTask(t.Context(), taskID, "wb-steer-p2", "agy-steer:p2:hold", initial.SteerToken)
						return
					}
					out := callTool(t.Context(), "delegate", "delegate-steer-p2", map[string]string{
						"task": taskID, "prompt": "agy-steer:p2:hold",
					})
					data, _ := out.StructuredContent["data"].(map[string]any)
					req, _ := data["requestId"].(string)
					outcome, _ := out.StructuredContent["outcome"].(string)
					steerDone <- api.Receipt{ID: req, Outcome: outcome}
				}()

				waitReceiptMarker(t, filepath.Join(workspace, "p2.entered"))
				waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))

				// Verify same native session and zero session/cancel.
				p1Session := readSessionMarker(t, workspace, "p1.entered")
				p2Session := readSessionMarker(t, workspace, "p2.entered")
				if string(p1Session) == "" || string(p1Session) != string(p2Session) {
					t.Fatalf("steer changed session: %q -> %q", p1Session, p2Session)
				}
				if _, err := os.Stat(filepath.Join(workspace, "cancel.received")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("steer used session/cancel: %v", err)
				}

				// Wait until P1's early end_turn RPC has been processed by the adapter.
				waitFor(t, e, func(api.Snapshot) bool {
					e.mu.Lock()
					defer e.mu.Unlock()
					t0 := e.workers[taskID].active
					return t0 != nil && len(t0.v1Prompts) == 2 && !t0.v1Prompts[0].inflight && t0.v1Prompts[1].inflight
				})

				// CRITICAL: After P1's early end_turn, the task MUST remain active on the
				// same execution, NEVER emit an early completion report, and NEVER mark P2 read.
				e.mu.Lock()
				p2ReqID := e.workers[taskID].active.v1Prompts[1].request
				e.mu.Unlock()
				if err := m.DeliverTaskReport(t.Context()); err != nil {
					t.Fatal(err)
				}
				if sink.count() != 0 {
					t.Fatalf("early P1 end_turn woke resident with %d reports", sink.count())
				}
				midState := e.WorkStates()[0]
				if midState.Activity != "active" || midState.Task.Status != "running" || midState.ExecutionKey != initialExec {
					t.Fatalf("early P1 end_turn altered logical turn: %+v", midState)
				}
				midOp, err := m.ReconcileTaskRequest(t.Context(), taskID, p2ReqID)
				if err != nil || midOp.Outcome != "sent" || midOp.Pending {
					t.Fatalf("P2 falsely reported read/settled on P1 early end_turn: %+v %v", midOp, err)
				}
				assertNativeReceipt(t, e, taskID, p2ReqID, "unknown")

				if entrance == "workbench" {
					got := waitReceiptResult(t, steerDone)
					if got.ID != p2ReqID || got.Outcome != "sent" || got.Pending {
						t.Fatalf("workbench steer returned non-sent receipt: %+v", got)
					}
				} else {
					got := waitReceiptResult(t, steerDone)
					if got.ID != p2ReqID || got.Outcome != "sent" {
						t.Fatalf("delegate steer did not report sent while in flight: %+v", got)
					}
				}

				// Emit trailing P1 output AFTER P1 returned end_turn, then P2's final output.
				releaseReceipt(t, workspace, "p2", "trailing+finish:P1 trailing|P2 steered final")

				waitFor(t, e, func(api.Snapshot) bool {
					st := e.WorkStates()[0]
					return st.Activity == "idle" && st.Task.Status == "completed"
				})
				if err := m.DeliverTaskReport(t.Context()); err != nil {
					t.Fatal(err)
				}
				if sink.count() != 1 {
					t.Fatalf("expected exactly 1 completion report after steered turn, got %d", sink.count())
				}

				finalState := e.WorkStates()[0]
				if finalState.ExecutionKey != initialExec {
					t.Fatalf("execution key drifted across steer: %q -> %q", initialExec, finalState.ExecutionKey)
				}
				finalOp, err := m.ReconcileTaskRequest(t.Context(), taskID, p2ReqID)
				if err != nil || finalOp.Outcome != "accepted" || finalOp.Pending {
					t.Fatalf("P2 did not settle accepted after final end_turn: %+v %v", finalOp, err)
				}
				assertNativeReceipt(t, e, taskID, p2ReqID, "accepted")

				obs, err := service.WorkerTaskObservation(t.Context(), taskID)
				if err != nil || !obs.Task.StatusCurrent {
					t.Fatalf("completed steered observation not current: %+v %v", obs.Task, err)
				}
				var allAssistant strings.Builder
				finalAnswerText := ""
				for _, item := range obs.Items {
					if item.Kind == "assistant" {
						allAssistant.WriteString(item.Text)
						if item.WorkerPhase == "final_answer" {
							finalAnswerText += item.Text
						}
					}
				}
				for _, want := range []string{"P1 part1 ", "P1 trailing", "P2 steered final"} {
					if !strings.Contains(allAssistant.String(), want) {
						t.Fatalf("missing output %q in transcript %q", want, allAssistant.String())
					}
				}
				if !strings.Contains(finalAnswerText, "P2 steered final") {
					t.Fatalf("final_answer did not include steered reply: %q (items=%+v)", finalAnswerText, obs.Items)
				}

				read := callTool(t.Context(), "tasks", "read-result", map[string]string{"type": "read", "task": taskID})
				data, _ := read.StructuredContent["data"].(map[string]any)
				body, _ := json.Marshal(data)
				if read.IsError || data["verified"] != true || !strings.Contains(string(body), "P2 steered final") {
					t.Fatalf("unverified steered result: %v", read.StructuredContent)
				}
				receipt := callTool(t.Context(), "tasks", "read-receipt", map[string]string{"type": "read", "task": taskID, "requestId": p2ReqID})
				op, ok := receipt.StructuredContent["data"].(api.WorkOperation)
				if receipt.IsError || !ok || op.RequestID != p2ReqID || op.TaskID != taskID || op.Pending || op.Outcome != "accepted" {
					t.Fatalf("unverified steer receipt: %v", receipt.StructuredContent)
				}

				stale := service.SteerWorkerTask(t.Context(), taskID, "stale-worker-input", "agy-steer:stale:finish", initial.SteerToken)
				if stale.Outcome != "rejected" || stale.Rejection != "worker_turn_changed" {
					t.Fatalf("steer after completion became an idle continuation: %+v", stale)
				}
				if _, err := os.Stat(filepath.Join(workspace, "stale.entered")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("stale steer reached the wire", err)
				}

				// Replaying the exact same request reconciles without re-dispatching.
				if entrance == "workbench" {
					replay := service.SteerWorkerTask(t.Context(), taskID, p2ReqID, "agy-steer:p2:hold", initial.SteerToken)
					if replay.Outcome != "accepted" {
						t.Fatalf("workbench replay = %+v, want accepted", replay)
					}
				} else {
					replay := callTool(t.Context(), "delegate", "delegate-steer-p2", map[string]string{
						"task": taskID, "prompt": "agy-steer:p2:hold",
					})
					if replay.IsError {
						t.Fatalf("delegate replay failed: %v", replay.StructuredContent)
					}
				}
				if _, err := os.Stat(filepath.Join(workspace, "p2.replayed")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("steer prompt replayed: %v", err)
				}
			})
		}
	}
}

func TestAGYV1WorkerSteerTripleOverlapAndTurn2ReusedSession(t *testing.T) {
	e, m, service, sink, callTool := agyV1SteerHarness(t)
	workspace := t.TempDir()

	start := callTool(t.Context(), "delegate", "start-triple", map[string]string{
		"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
	})
	if start.IsError {
		t.Fatalf("start failed: %v", start.StructuredContent)
	}
	taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
	waitFor(t, e, func(api.Snapshot) bool {
		obs, _ := service.WorkerTaskObservation(t.Context(), taskID)
		return obs.Task.CanPromptWhileActive
	})

	waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
	// Send P2 (workbench), wait for P1 handoff, then send P3 (workbench) while P2 is still running.
	r2 := service.ContinueWorkerTask(t.Context(), taskID, "steer-p2", "agy-steer:p2:hold")
	if r2.Outcome != "sent" || r2.Pending {
		t.Fatalf("P2 receipt = %+v, want sent", r2)
	}
	waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))

	mid, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || mid.SteerToken == "" || !mid.CanContinue || mid.FollowupReceipt == nil || mid.FollowupReceipt.Pending || mid.FollowupReceipt.Outcome != "sent" || mid.FollowupReceipt.ID != r2.ID {
		t.Fatalf("lost in-flight receipt or steer target: %+v %v", mid, err)
	}
	r3 := service.SteerWorkerTask(t.Context(), taskID, "steer-p3", "agy-steer:p3:hold", mid.SteerToken)
	if r3.Outcome != "sent" || r3.Pending {
		t.Fatalf("P3 receipt = %+v, want sent", r3)
	}
	waitReceiptMarker(t, filepath.Join(workspace, "p2.handed_off"))
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		t0 := e.workers[taskID].active
		return t0 != nil && len(t0.v1Prompts) == 3 && !t0.v1Prompts[1].inflight && t0.v1Prompts[2].inflight
	})

	// CRITICAL: P2 returned early end_turn ONLY because P3 superseded it.
	// P2 MUST remain sent (never falsely reported read/accepted).
	op2Mid, err := m.ReconcileTaskRequest(t.Context(), taskID, "steer-p2")
	if err != nil || op2Mid.Outcome != "sent" || op2Mid.Pending {
		t.Fatalf("superseded P2 falsely settled before P3 finished: %+v %v", op2Mid, err)
	}
	assertNativeReceipt(t, e, taskID, "steer-p2", "unknown")

	// Finish P3 -> both P2 and P3 settle accepted and StatusCurrent becomes true.
	releaseReceipt(t, workspace, "p3", "trailing+finish:P1 tail|P3 final")
	waitFor(t, e, func(api.Snapshot) bool {
		return e.WorkStates()[0].Task.Status == "completed"
	})
	if err := m.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sink.count() != 1 {
		t.Fatalf("triple steer delivered %d reports, want 1", sink.count())
	}
	obs, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || !obs.Task.StatusCurrent {
		t.Fatalf("triple steer observation not current after all receipts settled: %+v %v", obs.Task, err)
	}
	for _, reqID := range []string{"steer-p2", "steer-p3"} {
		op, err := m.ReconcileTaskRequest(t.Context(), taskID, reqID)
		if err != nil || op.Outcome != "accepted" || op.Pending {
			t.Fatalf("%s did not settle accepted: %+v %v", reqID, op, err)
		}
	}

	// Turn 2 on the same warm session: C1 stays unconfirmed until its RPC settles,
	// yet becomes steerable after emitting activity; C1's early handoff confirms C1
	// while keeping C2 pending until C2 finishes.
	c1Done := make(chan api.Receipt, 1)
	go func() {
		c1Done <- service.ContinueWorkerTask(t.Context(), taskID, "turn2-c1", "agy-steer:c1:tool-activity")
	}()
	waitReceiptMarker(t, filepath.Join(workspace, "c1.entered"))
	waitFor(t, e, func(api.Snapshot) bool {
		st := e.WorkStates()[0]
		return st.Activity == "active" && st.Task.CanPromptWhileActive
	})
	assertNativeReceipt(t, e, taskID, "turn2-c1", "unknown")
	if got := waitReceiptResult(t, c1Done); got.ID != "turn2-c1" || got.Outcome != "sent" || got.Pending {
		t.Fatal(got)
	}
	// A clean prompt write enables steering before the peer emits output.
	// Synchronize on C1's actual notification before checking its projection.
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		s := e.workers[taskID]
		return slices.ContainsFunc(s.Items, func(row api.Item) bool {
			return row.TurnKey == s.Turn && row.ID == s.Turn+"/tool/c1-read"
		})
	})
	live, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || live.Task.Status != "running" || !live.CanContinue || live.SteerToken == "" || live.StopToken == "" ||
		live.FollowupReceipt == nil || live.FollowupReceipt.Pending || live.FollowupReceipt.Outcome != "sent" || live.FollowupReceipt.ID != "turn2-c1" ||
		!slices.ContainsFunc(live.Items, func(row api.Item) bool { return row.TurnKey == live.ActiveTurnKey && row.WorkerTool != nil }) {
		t.Fatalf("second-turn tool activity lost live input or controls: %+v %v", live, err)
	}

	c2 := service.ContinueWorkerTask(t.Context(), taskID, "turn2-c2", "agy-steer:c2:hold")
	if c2.Outcome != "sent" || c2.Pending {
		t.Fatalf("Turn 2 steer = %+v, want sent", c2)
	}
	waitReceiptMarker(t, filepath.Join(workspace, "c1.handed_off"))
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.workers[taskID].Operations["turn2-c1"].Outcome == "accepted"
	})
	assertNativeReceipt(t, e, taskID, "turn2-c2", "unknown")

	releaseReceipt(t, workspace, "c2", "Turn 2 steered final")
	waitFor(t, e, func(api.Snapshot) bool {
		return e.WorkStates()[0].Task.Status == "completed"
	})
	obs2, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || !obs2.Task.StatusCurrent {
		t.Fatalf("Turn 2 observation not current: %+v %v", obs2.Task, err)
	}
	assertNativeReceipt(t, e, taskID, "turn2-c1", "accepted")
	assertNativeReceipt(t, e, taskID, "turn2-c2", "accepted")
}

func TestAGYV1WorkerSteerStopKeepsReceiptUnknownAndOutputIntact(t *testing.T) {
	for _, scenario := range []string{"double-cancel", "triple-cancel"} {
		t.Run(scenario, func(t *testing.T) {
			e, m, service, _, callTool := agyV1SteerHarness(t)
			workspace := t.TempDir()

			start := callTool(t.Context(), "delegate", "start-stop", map[string]string{
				"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
			})
			if start.IsError {
				t.Fatalf("start failed: %v", start.StructuredContent)
			}
			taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
			waitFor(t, e, func(api.Snapshot) bool {
				obs, _ := service.WorkerTaskObservation(t.Context(), taskID)
				return obs.Task.CanPromptWhileActive && obs.StopToken != ""
			})

			waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
			r2 := service.ContinueWorkerTask(t.Context(), taskID, "steer-stop-p2", "agy-steer:p2:hold")
			if r2.Outcome != "sent" || r2.Pending {
				t.Fatalf("P2 receipt = %+v", r2)
			}
			waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))

			// Emit trailing P1 output before stop to ensure stop preserves confirmed output.
			releaseReceipt(t, workspace, "p2", "trailing-only:+ trailing")
			waitReceiptMarker(t, filepath.Join(workspace, "p2.trailing_sent"))

			if scenario == "triple-cancel" {
				r3 := service.ContinueWorkerTask(t.Context(), taskID, "steer-stop-p3", "agy-steer:p3:hold")
				if r3.Outcome != "sent" || r3.Pending {
					t.Fatalf("P3 receipt = %+v", r3)
				}
				waitReceiptMarker(t, filepath.Join(workspace, "p2.handed_off"))
			}

			obs, err := service.WorkerTaskObservation(t.Context(), taskID)
			if err != nil || obs.StopToken == "" {
				t.Fatalf("missing stop token: %+v %v", obs, err)
			}
			stopOutcome := service.StopWorkerTask(t.Context(), taskID, obs.StopToken)
			if stopOutcome != "requested" && stopOutcome != "accepted" {
				t.Fatalf("stop outcome = %q", stopOutcome)
			}
			waitFor(t, e, func(api.Snapshot) bool {
				return e.WorkStates()[0].Task.Status == "interrupted"
			})

			// CRITICAL: Neither P2 (nor P3 in triple-cancel) may ever report accepted.
			checkReqs := []string{"steer-stop-p2"}
			if scenario == "triple-cancel" {
				checkReqs = append(checkReqs, "steer-stop-p3")
			}
			for _, reqID := range checkReqs {
				op, err := m.ReconcileTaskRequest(t.Context(), taskID, reqID)
				if err != nil || op.Outcome != "unknown" || op.Pending {
					t.Fatalf("%s after cancel = %+v %v, want unknown+non-pending", reqID, op, err)
				}
				assertNativeReceipt(t, e, taskID, reqID, "unknown")
			}

			// Confirmed P1 output + trailing output MUST stay intact.
			afterStop, err := service.WorkerTaskObservation(t.Context(), taskID)
			if err != nil {
				t.Fatal(err)
			}
			var assistantText strings.Builder
			for _, item := range afterStop.Items {
				if item.Kind == "assistant" {
					assistantText.WriteString(item.Text)
				}
			}
			if !strings.Contains(assistantText.String(), "P1 part1 + trailing") {
				t.Fatalf("confirmed output lost on steer stop: %q", assistantText.String())
			}

			// Re-sending the same unknown request ID reconciles without replay.
			again := service.ContinueWorkerTask(t.Context(), taskID, "steer-stop-p2", "agy-steer:p2:hold")
			if again.Outcome != "unknown" || again.Pending {
				t.Fatalf("repeat of cancelled steer = %+v", again)
			}
			if _, err := os.Stat(filepath.Join(workspace, "p2.replayed")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("cancelled steer was replayed: %v", err)
			}
		})
	}
}

func TestAGYV1WorkerSteerPermissionAndElicitationBoundaries(t *testing.T) {
	t.Run("proactive-gate-permission-and-elicitation", func(t *testing.T) {
		for _, kind := range []string{"permission", "elicitation"} {
			t.Run(kind, func(t *testing.T) {
				e, _, service, _, callTool := agyV1SteerHarness(t)
				workspace := t.TempDir()

				start := callTool(t.Context(), "delegate", "start-"+kind, map[string]string{
					"prompt": "agy-steer:p1:" + kind, "workspace": workspace,
				})
				if start.IsError {
					t.Fatalf("start failed: %v", start.StructuredContent)
				}
				taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
				waitFor(t, e, func(api.Snapshot) bool {
					obs, _ := service.WorkerTaskObservation(t.Context(), taskID)
					return obs.Task.CanPromptWhileActive
				})

				// Trigger permission or elicitation; steering MUST immediately close.
				releaseReceipt(t, workspace, "p1.ask", "go")
				var card api.WorkerApprovalStatus
				waitFor(t, e, func(api.Snapshot) bool {
					obs, _ := service.WorkerTaskObservation(t.Context(), taskID)
					if len(obs.Approvals) == 1 && obs.Approvals[0].Status == "pending" && !obs.Task.CanPromptWhileActive && !obs.CanContinue {
						card = obs.Approvals[0]
						return true
					}
					return false
				})

				wb := service.ContinueWorkerTask(t.Context(), taskID, "blocked-wb", "agy-steer:blocked-wb:hold")
				del := callTool(t.Context(), "delegate", "blocked-del", map[string]string{"task": taskID, "prompt": "agy-steer:blocked-del:hold"})
				if wb.Outcome != "rejected" || !del.IsError {
					t.Fatalf("steer admitted while %s pending: wb=%+v del=%v", kind, wb, del.StructuredContent)
				}
				for _, name := range []string{"blocked-wb", "blocked-del"} {
					if _, err := os.Stat(filepath.Join(workspace, name+".entered")); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("blocked steer reached wire during pending %s: %s", kind, name)
					}
				}

				// Resolve the pending interaction; P1 finishes cleanly.
				decision := api.Decision{ID: card.ID, Choice: "allow-once"}
				if kind == "elicitation" {
					decision = api.Decision{ID: card.ID, Choice: "accept", Answers: map[string][]string{"choice": {"yes"}}}
				}
				if err := e.DecideWork(t.Context(), api.WorkDecision{TaskID: taskID, RequestID: "decide-" + kind, Decision: decision}); err != nil {
					t.Fatal(err)
				}
				waitFor(t, e, func(api.Snapshot) bool {
					return e.WorkStates()[0].Task.Status == "completed"
				})
			})
		}
	})

	t.Run("wire-race-32603-refusal-preserves-active-turn-and-final-answer", func(t *testing.T) {
		e, m, service, _, callTool := agyV1SteerHarness(t)
		workspace := t.TempDir()

		start := callTool(t.Context(), "delegate", "start-race-perm", map[string]string{
			"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
		})
		if start.IsError {
			t.Fatalf("start failed: %v", start.StructuredContent)
		}
		taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
		waitFor(t, e, func(api.Snapshot) bool {
			obs, _ := service.WorkerTaskObservation(t.Context(), taskID)
			return obs.Task.CanPromptWhileActive
		})

		// Simulate wire race where AGY responds -32603 waiting for permission/question.
		del := callTool(t.Context(), "delegate", "raced-steer", map[string]string{
			"task": taskID, "prompt": "agy-steer:p2:race-permission-refusal",
		})
		p2Req := del.StructuredContent["data"].(map[string]any)["requestId"].(string)
		waitWorkerInput(t, e, m, taskID, p2Req, "rejected")
		del = callTool(t.Context(), "delegate", "raced-steer", map[string]string{
			"task": taskID, "prompt": "agy-steer:p2:race-permission-refusal",
		})
		if !del.IsError || del.StructuredContent["error"].(map[string]string)["code"] != "submission_rejected" {
			t.Fatalf("raced -32603 permission refusal not classified as rejection: %v", del.StructuredContent)
		}

		// P1 MUST remain healthy and active without marking session lost.
		st := e.WorkStates()[0]
		if st.Activity != "active" || st.Task.Status != "running" || !st.Task.CanPromptWhileActive {
			t.Fatalf("raced steer refusal disrupted P1: %+v", st)
		}

		// Finish P1 cleanly -> completed, StatusCurrent true, final_answer intact!
		releaseReceipt(t, workspace, "p1", "finish")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
		obs, err := service.WorkerTaskObservation(t.Context(), taskID)
		if err != nil || !obs.Task.StatusCurrent || obs.Task.Outcome != "accepted" {
			t.Fatalf("completed task after rejected steer not healthy: %+v %v", obs.Task, err)
		}
		if !slices.ContainsFunc(obs.Items, func(i api.Item) bool {
			return i.Kind == "assistant" && i.WorkerPhase == "final_answer" && strings.Contains(i.Text, "P1 part1")
		}) {
			t.Fatalf("rejected steer masked P1 final_answer: %+v", obs.Items)
		}
		op, err := m.ReconcileTaskRequest(t.Context(), taskID, p2Req)
		if err != nil || op.Outcome != "rejected" {
			t.Fatalf("reconciled raced steer = %+v %v", op, err)
		}
	})
}

func TestAGYV1WorkerSteerDisconnectAndRestartPreserveOutputWithoutReplay(t *testing.T) {
	t.Run("confirmed", func(t *testing.T) { testSteerDisconnect(t, true) })
	t.Run("before_confirmation", func(t *testing.T) { testSteerDisconnect(t, false) })
}

func testSteerDisconnect(t *testing.T, confirmed bool) {
	e, m, service, _, callTool := agyV1SteerHarness(t)
	root := e.options.Directory
	workspace := t.TempDir()

	mode := "stream-initial"
	if !confirmed {
		mode = "delayed-handoff"
	}
	start := callTool(t.Context(), "delegate", "start-disc", map[string]string{
		"prompt": "agy-steer:p1:" + mode, "workspace": workspace,
	})
	if start.IsError {
		t.Fatalf("start failed: %v", start.StructuredContent)
	}
	taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
	waitFor(t, e, func(api.Snapshot) bool {
		return e.WorkStates()[0].Task.CanPromptWhileActive
	})

	e.mu.Lock()
	p1 := e.workers[taskID].active.request
	e.mu.Unlock()
	waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
	r2 := service.ContinueWorkerTask(t.Context(), taskID, "steer-disc-p2", "agy-steer:p2:hold")
	if r2.Outcome != "sent" || r2.Pending {
		t.Fatalf("P2 receipt = %+v", r2)
	}
	// The child writes handed_off before returning the RPC response. Only
	// the engine's committed receipt proves that the response arrived.
	if confirmed {
		waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))
		waitFor(t, e, func(api.Snapshot) bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.workers[taskID].Operations[p1].Outcome == "accepted"
		})
	} else {
		// Hold the reply behind the fixture's unreleased handoff gate.
		waitReceiptMarker(t, filepath.Join(workspace, "p2.active"))
	}
	p1Session := readSessionMarker(t, workspace, "p1.entered")

	// Crash/disconnect child while P2 is in flight.
	releaseReceipt(t, workspace, "p2", "disconnect")
	waitReceiptMarker(t, filepath.Join(workspace, "loaded.session"))
	loadedSession := readSessionMarker(t, workspace, "loaded.session")
	if string(loadedSession) != string(p1Session) {
		t.Fatalf("recovery reopened different session: %q != %q", loadedSession, p1Session)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		s := e.workers[taskID]
		return !s.recovering && s.active == nil && s.Task.Status == "unknown"
	})

	// P2 stays unknown, never replayed, and only confirmed P1 output survives restart.
	op, err := m.ReconcileTaskRequest(t.Context(), taskID, "steer-disc-p2")
	if err != nil || op.Outcome != "unknown" || op.Pending {
		t.Fatalf("disconnected P2 = %+v %v", op, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "p2.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disconnected steer replayed: %v", err)
	}

	// Reopen the persisted session after recovery with P2 still unknown.
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(Options{
		Agent:     e.options.Agent,
		Directory: root,
		Notebook:  e.options.Notebook,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(context.Background())
	obs, err := reopened.ObserveWork(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	hasP1 := slices.ContainsFunc(obs.Items, func(i api.Item) bool {
		return i.Kind == "assistant" && strings.Contains(i.Text, "P1 part1")
	})
	if confirmed {
		assertNativeReceipt(t, reopened, taskID, p1, "accepted")
		if !hasP1 {
			t.Fatalf("confirmed P1 output lost across disconnect/restart: %+v", obs.Items)
		}
	} else {
		assertNativeReceipt(t, reopened, taskID, p1, "unknown")
		if hasP1 {
			t.Fatal("unconfirmed P1 output promoted across disconnect")
		}
	}
	assertNativeReceipt(t, reopened, taskID, "steer-disc-p2", "unknown")
	original := obs.State.InputReceipt
	if original == nil || original.Pending || original.RequestID != r2.ID || original.Outcome != "unknown" || obs.State.Task.CanPromptWhileActive {
		t.Fatalf("restart invented live receipt or steering: %+v", original)
	}
	// Re-open the host ledger with its original owner. A duplicate lookup
	// must not contact a launcher or resolve an unknown insertion.
	recovered, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, agyWorkerRouter{reopened}, reopened, reopened.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	again := api.TaskMessage{ID: taskID, RequestID: r2.ID, Prompt: "agy-steer:p2:hold"}
	got, err := recovered.SendTask(api.WithWorkerUserMessage(t.Context(), again), again)
	if err != nil || got.Outcome != "unknown" || got.InputPending {
		t.Fatalf("unknown after restart: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "p2.replayed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replayed after restart", err)
	}
}

func TestAGYV1WorkerSteerControlledRacesAndNonAGYRejection(t *testing.T) {
	t.Run("p1-finishes-before-p2-prewrite-failure-settles-turn-cleanly", func(t *testing.T) {
		opts := fixtureOptions(t, "")
		e := fixtureEngine(t, opts, true)
		p1 := &v1TurnPrompt{
			request:  "p1-req",
			initial:  true,
			inflight: true,
		}
		p2 := &v1TurnPrompt{
			request:  "p2-req",
			initial:  false,
			inflight: true,
		}
		tr := &turn{
			id:            "sess/p1-req",
			request:       "p1-req",
			done:          make(chan struct{}),
			cancelWritten: make(chan struct{}),
			v1Prompts:     []*v1TurnPrompt{p1, p2},
		}
		s := &session{
			path:   filepath.Join(opts.Directory, "acp-workers", "race-task.json"),
			active: tr,
			savedSession: savedSession{
				Version:     1,
				Session:     "sess",
				Workspace:   opts.Directory,
				Turn:        tr.id,
				Phase:       "working",
				Task:        api.Task{ID: "race-task", Status: "running", Outcome: "accepted"},
				LastReceipt: api.Receipt{ID: "p2-req", Outcome: "unknown"},
				Operations: map[string]operation{
					"p1-req": {Kind: "start", Outcome: "accepted", Turn: tr.id},
					"p2-req": {Kind: "send", Outcome: "unknown", Turn: tr.id},
				},
				Items: []api.Item{
					{ID: "p1-req", RequestID: "p1-req", TurnKey: tr.id, Kind: "user", Status: "completed", Text: "first"},
					{ID: tr.id + "/assistant/step-1", TurnKey: tr.id, Kind: "assistant", Status: "running", Text: "P1 done"},
					{ID: "p2-req", RequestID: "p2-req", TurnKey: tr.id, Kind: "user", Status: "pending", Text: "second"},
				},
			},
		}
		e.workers[s.Task.ID] = s

		// P1 finishes while P2 is still registered in-flight -> turn stays open.
		e.settleV1Prompt(s, tr, p1, wire.StopReasonEndTurn, nil, false)
		e.mu.Lock()
		stillActive := s.active == tr
		e.mu.Unlock()
		if !stillActive {
			t.Fatal("P1 settled turn while P2 was still registered")
		}

		// P2 now fails pre-write -> P2 rejected, and turn settles cleanly via P1's end_turn!
		e.settleV1Prompt(s, tr, p2, "", context.Canceled, true)
		select {
		case <-tr.done:
		default:
			t.Fatal("turn did not close after P2 pre-write rejection")
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if s.active != nil || s.Phase != "completed" || s.Task.Status != "completed" || s.Task.Outcome != "accepted" {
			t.Fatalf("unexpected settled state: active=%v phase=%s status=%s outcome=%s", s.active != nil, s.Phase, s.Task.Status, s.Task.Outcome)
		}
		if s.Operations["p2-req"].Outcome != "rejected" {
			t.Fatalf("P2 outcome = %q, want rejected", s.Operations["p2-req"].Outcome)
		}
		if s.Items[1].WorkerPhase != "final_answer" {
			t.Fatalf("P1 final answer masked by rejected P2: %+v", s.Items)
		}
	})

	t.Run("generic-32603-stays-unknown-and-does-not-replay", func(t *testing.T) {
		e, m, service, _, callTool := agyV1SteerHarness(t)
		workspace := t.TempDir()

		start := callTool(t.Context(), "delegate", "start-gen-err", map[string]string{
			"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
		})
		if start.IsError {
			t.Fatalf("start failed: %v", start.StructuredContent)
		}
		taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.CanPromptWhileActive
		})

		_ = service.ContinueWorkerTask(t.Context(), taskID, "steer-gen-32603", "agy-steer:p2:generic-internal-error")
		waitFor(t, e, func(api.Snapshot) bool {
			op, _ := m.ReconcileTaskRequest(t.Context(), taskID, "steer-gen-32603")
			return op.Outcome == "unknown" && !op.Pending
		})
		// P1 stays active; finishing P1 does NOT falsely mark errored P2 as accepted!
		releaseReceipt(t, workspace, "p1", "finish")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
		op, err := m.ReconcileTaskRequest(t.Context(), taskID, "steer-gen-32603")
		if err != nil || op.Outcome != "unknown" || op.Pending {
			t.Fatalf("generic -32603 steer falsely settled: %+v %v", op, err)
		}
		assertNativeReceipt(t, e, taskID, "steer-gen-32603", "unknown")
	})

	t.Run("error-after-handoff-cannot-complete-on-old-end-turn", func(t *testing.T) {
		e, m, service, sink, call := agyV1SteerHarness(t)
		dir := t.TempDir()
		out := call(t.Context(), "delegate", "start-handoff-error", map[string]string{"workspace": dir, "prompt": "agy-steer:p1:stream-initial"})
		if out.IsError {
			t.Fatal(out.StructuredContent)
		}
		id := out.StructuredContent["data"].(map[string]any)["id"].(string)
		waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.CanPromptWhileActive })
		waitReceiptMarker(t, filepath.Join(dir, "p1.active"))
		r := service.ContinueWorkerTask(t.Context(), id, "error-after-handoff", "agy-steer:p2:hold")
		if r.Outcome != "sent" || r.Pending {
			t.Fatal(r)
		}
		waitFor(t, e, func(api.Snapshot) bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			tr := e.workers[id].active
			return tr != nil && len(tr.v1Prompts) == 2 && !tr.v1Prompts[0].inflight
		})
		releaseReceipt(t, dir, "p2", "rpc-error")
		waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Activity != "active" })
		if st := e.WorkStates()[0]; st.Task.Status != "unknown" || st.Task.CanPromptWhileActive {
			t.Fatal(st)
		}
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 0 {
			t.Fatal("unverified completion reported", err)
		}
		if receipt := service.WorkerTaskReceipt(t.Context(), id, r.ID); receipt.Outcome != "unknown" || receipt.Pending {
			t.Fatal(receipt)
		}
	})

	t.Run("generic-v1-peer-allows-mid-turn-steer", func(t *testing.T) {
		t.Setenv("BOT_TEST_AGY_SERVER_NAME", "Other ACP Server")
		t.Setenv("BOT_TEST_AGY_VERSION", "0.9.0")
		t.Setenv("BOT_TEST_AGY_NO_META", "1")
		options := fixtureOptions(t, "")
		options.Agent = Agent{ID: "other-acp", Name: "Other ACP", Command: options.Agent.Command, Args: []string{"--acp-agy-v1-steer-fixture"}}
		e := fixtureEngine(t, options, true)
		sink := &recordingReportSink{}
		m, err := tasks.Open(filepath.Join(options.Directory, "tasks.json"), filepath.Join(options.Directory, "Tasks"), "other-acp", e, sink, func() api.Snapshot {
			return api.Snapshot{Connection: "ready", Phase: "idle", CanSend: true}
		})
		if err != nil {
			t.Fatal(err)
		}
		service := backend.NewService(e, nil, nil, nil, nil)
		service.ConfigureWorkerTaskView(m)
		t.Cleanup(func() {
			if err := service.Shutdown(); err != nil {
				t.Error(err)
			}
		})
		workspace := t.TempDir()
		start, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "generic-start", Prompt: "agy-steer:p1:stream-initial", Workspace: workspace})
		if err != nil || start.Outcome != "sent" || start.InputPending {
			t.Fatalf("start: %+v %v", start, err)
		}
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.CanPromptWhileActive
		})
		obs, err := service.WorkerTaskObservation(t.Context(), start.ID)
		if err != nil || !obs.Task.CanPromptWhileActive || obs.SteerToken == "" || !obs.CanContinue {
			t.Fatalf("generic v1 peer did not expose steer: %+v %v", obs, err)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
		r2 := service.SteerWorkerTask(t.Context(), start.ID, "generic-steer-p2", "agy-steer:p2:hold", obs.SteerToken)
		if r2.Outcome != "sent" || r2.Pending {
			t.Fatalf("generic steer = %+v, want sent", r2)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p2.entered"))
		waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))
		if string(readSessionMarker(t, workspace, "p1.entered")) != string(readSessionMarker(t, workspace, "p2.entered")) {
			t.Fatal("generic v1 steer changed native session")
		}
		waitFor(t, e, func(api.Snapshot) bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			tr := e.workers[start.ID].active
			return tr != nil && len(tr.v1Prompts) == 2 && !tr.v1Prompts[0].inflight && tr.v1Prompts[1].inflight
		})
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 0 {
			t.Fatalf("early handoff emitted report: %d %v", sink.count(), err)
		}
		assertNativeReceipt(t, e, start.ID, r2.ID, "unknown")
		releaseReceipt(t, workspace, "p2", "trailing+finish:P1 tail|P2 generic final")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 1 {
			t.Fatalf("expected 1 report after generic steer, got %d %v", sink.count(), err)
		}
		assertNativeReceipt(t, e, start.ID, r2.ID, "accepted")
		final, err := service.WorkerTaskObservation(t.Context(), start.ID)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, item := range final.Items {
			if item.Kind == "assistant" {
				text.WriteString(item.Text)
			}
		}
		for _, want := range []string{"P1 part1 ", "P1 tail", "P2 generic final"} {
			if !strings.Contains(text.String(), want) {
				t.Fatalf("missing %q in generic v1 transcript %q", want, text.String())
			}
		}
	})

	t.Run("generic-v1-queued-prompt-not-treated-as-read", func(t *testing.T) {
		e, m, service, sink, callTool := agyV1SteerHarness(t, "BOT_TEST_AGY_SERVER_NAME=Queue Peer", "BOT_TEST_AGY_VERSION=2.1.0", "BOT_TEST_AGY_NO_META=1")
		workspace := t.TempDir()
		start := callTool(t.Context(), "delegate", "start-queue", map[string]string{
			"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
		})
		if start.IsError {
			t.Fatalf("start failed: %v", start.StructuredContent)
		}
		taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.CanPromptWhileActive
		})
		r2 := service.ContinueWorkerTask(t.Context(), taskID, "queued-p2", "agy-steer:p2:queued-followup")
		if r2.Outcome != "sent" || r2.Pending {
			t.Fatalf("queued P2 receipt = %+v", r2)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p2.entered"))

		// Finish P1 before the queued P2 even begins replying.
		releaseReceipt(t, workspace, "p1", "trailing+finish:P1 tail|")
		waitFor(t, e, func(api.Snapshot) bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			tr := e.workers[taskID].active
			return tr != nil && len(tr.v1Prompts) == 2 && !tr.v1Prompts[0].inflight && tr.v1Prompts[1].inflight
		})
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 0 {
			t.Fatalf("queued P2 triggered premature report: %d %v", sink.count(), err)
		}
		if st := e.WorkStates()[0]; st.Activity != "active" || st.Task.Status != "running" {
			t.Fatalf("turn closed while queued P2 still running: %+v", st)
		}
		if op, err := m.ReconcileTaskRequest(t.Context(), taskID, r2.ID); err != nil || op.Outcome != "sent" || op.Pending {
			t.Fatalf("queued P2 treated as read before its own response: %+v %v", op, err)
		}
		assertNativeReceipt(t, e, taskID, r2.ID, "unknown")

		// Now allow queued P2 to execute and complete.
		releaseReceipt(t, workspace, "p2", "go")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 1 {
			t.Fatalf("expected 1 report after queued P2 finished, got %d %v", sink.count(), err)
		}
		assertNativeReceipt(t, e, taskID, r2.ID, "accepted")
		final, err := service.WorkerTaskObservation(t.Context(), taskID)
		if err != nil || !final.Task.StatusCurrent {
			t.Fatalf("final queued observation invalid: %+v %v", final.Task, err)
		}
		var text strings.Builder
		for _, item := range final.Items {
			if item.Kind == "assistant" {
				text.WriteString(item.Text)
			}
		}
		for _, want := range []string{"P1 part1 ", "P1 tail", "P2 queued final"} {
			if !strings.Contains(text.String(), want) {
				t.Fatalf("missing %q in queued transcript %q", want, text.String())
			}
		}
	})

	t.Run("generic-v1-explicit-rpc-rejections-keep-p1-healthy", func(t *testing.T) {
		for _, tc := range []struct {
			name, mode, wantCode string
		}{
			{"invalid-params", "invalid-params-refusal", "native_rejected"},
			{"method-not-found", "method-not-found-refusal", "native_rejected"},
			{"auth-required", "auth-required-refusal", "worker_auth_required"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e, m, service, _, callTool := agyV1SteerHarness(t, "BOT_TEST_AGY_SERVER_NAME=Generic Peer", "BOT_TEST_AGY_VERSION=1.6.1", "BOT_TEST_AGY_NO_META=1")
				workspace := t.TempDir()
				start := callTool(t.Context(), "delegate", "start-"+tc.name, map[string]string{
					"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
				})
				if start.IsError {
					t.Fatalf("start failed: %v", start.StructuredContent)
				}
				taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
				waitFor(t, e, func(api.Snapshot) bool {
					return e.WorkStates()[0].Task.CanPromptWhileActive
				})
				reqID := "reject-" + tc.name
				_ = service.ContinueWorkerTask(t.Context(), taskID, reqID, "agy-steer:p2:"+tc.mode)
				waitWorkerInput(t, e, m, taskID, reqID, "rejected")
				op, err := m.ReconcileTaskRequest(t.Context(), taskID, reqID)
				if err != nil || op.Outcome != "rejected" || op.Rejection != tc.wantCode {
					t.Fatalf("unexpected rejection receipt: %+v %v (want %s)", op, err, tc.wantCode)
				}
				if _, err := os.Stat(filepath.Join(workspace, "p2.replayed")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("rejected prompt replayed: %v", err)
				}
				st := e.WorkStates()[0]
				if st.Activity != "active" || st.Task.Status != "running" || !st.Task.CanPromptWhileActive {
					t.Fatalf("explicit RPC refusal disrupted P1: %+v", st)
				}
				releaseReceipt(t, workspace, "p1", "finish")
				waitFor(t, e, func(api.Snapshot) bool {
					return e.WorkStates()[0].Task.Status == "completed"
				})
				obs, err := service.WorkerTaskObservation(t.Context(), taskID)
				if err != nil || !obs.Task.StatusCurrent || obs.Task.Outcome != "accepted" {
					t.Fatalf("completed task after RPC refusal not healthy: %+v %v", obs.Task, err)
				}
				if !slices.ContainsFunc(obs.Items, func(i api.Item) bool {
					return i.Kind == "assistant" && i.WorkerPhase == "final_answer" && strings.Contains(i.Text, "P1 part1")
				}) {
					t.Fatalf("rejected steer masked P1 final_answer: %+v", obs.Items)
				}
			})
		}
	})

	t.Run("generic-v1-explicit-meta-opt-out-blocks-wire-send", func(t *testing.T) {
		for _, meta := range []string{`{"midTurnSteering":false}`, `{"steering":false}`} {
			t.Run(meta, func(t *testing.T) {
				e, _, service, _, callTool := agyV1SteerHarness(t, "BOT_TEST_AGY_VERSION=1.6.1", "BOT_TEST_AGY_META="+meta)
				workspace := t.TempDir()
				start := callTool(t.Context(), "delegate", "start-opt-out", map[string]string{
					"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
				})
				if start.IsError {
					t.Fatalf("start failed: %v", start.StructuredContent)
				}
				taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
				waitFor(t, e, func(api.Snapshot) bool {
					return e.WorkStates()[0].Activity == "active"
				})
				obs, err := service.WorkerTaskObservation(t.Context(), taskID)
				if err != nil || obs.Task.CanPromptWhileActive || obs.CanContinue {
					t.Fatalf("explicit opt-out exposed steer: %+v %v", obs, err)
				}
				del := callTool(t.Context(), "delegate", "steer-opt-out", map[string]string{
					"task": taskID, "prompt": "agy-steer:p2:hold",
				})
				if !del.IsError {
					t.Fatalf("explicit opt-out accepted steer: %v", del.StructuredContent)
				}
				if _, err := os.Stat(filepath.Join(workspace, "p2.entered")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("explicit opt-out sent P2 on wire: %v", err)
				}
				releaseReceipt(t, workspace, "p1", "finish")
				waitFor(t, e, func(api.Snapshot) bool {
					return e.WorkStates()[0].Task.Status == "completed"
				})
			})
		}
	})

	t.Run("generic-v1-concurrent-steers-serialize-on-same-session", func(t *testing.T) {
		e, m, service, sink, callTool := agyV1SteerHarness(t, "BOT_TEST_AGY_SERVER_NAME=Concurrent Peer", "BOT_TEST_AGY_VERSION=1.6.1", "BOT_TEST_AGY_NO_META=1")
		workspace := t.TempDir()
		start := callTool(t.Context(), "delegate", "start-conc", map[string]string{
			"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
		})
		if start.IsError {
			t.Fatalf("start failed: %v", start.StructuredContent)
		}
		taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.CanPromptWhileActive
		})
		obs, err := service.WorkerTaskObservation(t.Context(), taskID)
		if err != nil || obs.SteerToken == "" {
			t.Fatalf("missing steer token: %+v %v", obs, err)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
		wbDone := make(chan api.Receipt, 1)
		delDone := make(chan api.ToolResult, 1)
		go func() {
			wbDone <- service.SteerWorkerTask(t.Context(), taskID, "conc-wb-p2", "agy-steer:p2:hold", obs.SteerToken)
		}()
		go func() {
			delDone <- callTool(t.Context(), "delegate", "conc-del", map[string]string{"task": taskID, "prompt": "agy-steer:p3:hold"})
		}()
		wb := waitReceiptResult(t, wbDone)
		del := waitReceiptResult(t, delDone)
		delData, _ := del.StructuredContent["data"].(map[string]any)
		delReq, _ := delData["requestId"].(string)
		if wb.Outcome != "sent" || wb.Pending || del.IsError || delReq == "" || del.StructuredContent["outcome"] != "sent" || delData["outcome"] != "sent" {
			t.Fatalf("concurrent steers failed: wb=%+v del=%v", wb, del.StructuredContent)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p2.entered"))
		waitReceiptMarker(t, filepath.Join(workspace, "p3.entered"))
		p1Sess := string(readSessionMarker(t, workspace, "p1.entered"))
		if p1Sess != string(readSessionMarker(t, workspace, "p2.entered")) || p1Sess != string(readSessionMarker(t, workspace, "p3.entered")) {
			t.Fatal("concurrent steers switched session")
		}
		e.mu.Lock()
		tr := e.workers[taskID].active
		var tailName string
		if tr != nil && len(tr.v1Prompts) == 3 {
			if tr.v1Prompts[2].request == delReq {
				tailName = "p3"
			} else {
				tailName = "p2"
			}
		}
		e.mu.Unlock()
		if tailName == "" {
			t.Fatalf("expected 3 prompts on active turn")
		}
		// Concurrent RPC handlers can install in either order. Once both have
		// installed, release the slot still waiting on the peer.
		for _, name := range []string{"p2", "p3"} {
			waitReceiptMarker(t, filepath.Join(workspace, name+".active"))
		}
		current := string(readSessionMarker(t, workspace, "peer.current"))
		if current != "p2" && current != "p3" {
			t.Fatalf("unexpected peer slot %q (dispatch tail %q)", current, tailName)
		}
		releaseReceipt(t, workspace, current, "concurrent final")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
		if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 1 {
			t.Fatalf("expected 1 report after concurrent steers, got %d %v", sink.count(), err)
		}
		for _, reqID := range []string{wb.ID, delReq} {
			op, err := m.ReconcileTaskRequest(t.Context(), taskID, reqID)
			if err != nil || op.Outcome != "accepted" || op.Pending {
				t.Fatalf("%s did not settle accepted: %+v %v", reqID, op, err)
			}
		}
	})

	t.Run("pending-host-question-blocks-workbench-steer", func(t *testing.T) {
		e, _, service, _, callTool := agyV1SteerHarness(t)
		workspace := t.TempDir()

		start := callTool(t.Context(), "delegate", "start-host-q", map[string]string{
			"prompt": "agy-steer:p1:stream-initial", "workspace": workspace,
		})
		if start.IsError {
			t.Fatalf("start failed: %v", start.StructuredContent)
		}
		taskID := start.StructuredContent["data"].(map[string]any)["id"].(string)

		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.CanPromptWhileActive
		})
		service.ConfigureWorkerQuestions(func(id string) []api.QuestionCard {
			if id != taskID {
				return nil
			}
			return []api.QuestionCard{{ShortID: "q-1", Binding: "q-bind", Title: "Proceed?", Options: []string{"Yes", "No"}, State: ""}}
		}, func() map[string]bool { return map[string]bool{taskID: true} })

		obs, err := service.WorkerTaskObservation(t.Context(), taskID)
		if err != nil || obs.CanContinue {
			t.Fatalf("workbench allowed steer while host question pending: %+v %v", obs, err)
		}
		if got := service.ContinueWorkerTask(t.Context(), taskID, "blocked-by-question", "agy-steer:blocked-q:hold"); got.Outcome != "rejected" {
			t.Fatalf("workbench steer admitted while host question pending: %+v", got)
		}
		if _, err := os.Stat(filepath.Join(workspace, "blocked-q.entered")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("blocked steer reached wire despite pending host question: %v", err)
		}
		releaseReceipt(t, workspace, "p1", "finish")
		waitFor(t, e, func(api.Snapshot) bool {
			return e.WorkStates()[0].Task.Status == "completed"
		})
	})

	t.Run("late-active-sample-cannot-reopen-steered-completion", func(t *testing.T) {
		options := fixtureOptions(t, "")
		options.Agent = AntigravityAgent(options.Agent.Command)
		options.Agent.Args = []string{"--acp-agy-v1-steer-fixture"}
		e := fixtureEngine(t, options, true)
		owner := &delayedWorkerSample{Engine: e}
		root := options.Directory
		m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), Antigravity, owner, owner, e.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		workspace := t.TempDir()
		task, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "late-start", Prompt: "agy-steer:p1:wait-before-active", Workspace: workspace})
		if err != nil || task.Outcome != "sent" || task.InputPending {
			t.Fatalf("start: %+v %v", task, err)
		}
		waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.CanPromptWhileActive })
		// The clean write above permits steering even while the fixture
		// has not installed P1. Establish handoff order before sending P2.
		waitReceiptMarker(t, filepath.Join(workspace, "p1.entered"))
		releaseReceipt(t, workspace, "p1.install", "go")
		waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
		req := api.TaskMessage{ID: task.ID, RequestID: "late-steer", Prompt: "agy-steer:p2:hold"}
		if got, err := m.SendTask(api.WithWorkerUserMessage(t.Context(), req), req); err != nil || got.Outcome != "sent" || got.InputPending {
			t.Fatalf("steer: %+v %v", got, err)
		}
		waitReceiptMarker(t, filepath.Join(workspace, "p1.handed_off"))
		staleActive := e.WorkStates()[0]

		releaseReceipt(t, workspace, "p2", "steered done")
		waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.Status == "completed" })
		if err := m.RefreshWatchlist(); err != nil {
			t.Fatal(err)
		}

		// Deliver the captured pre-completion sample late; completed state and
		// accepted steer receipt must remain unchanged.
		owner.next = []api.WorkState{staleActive}
		if states := m.ObserveChatWorkers(nil, nil); len(states) != 0 {
			t.Fatalf("late active sample accepted after completion: %+v", states)
		}
		if statuses, _ := m.WorkerChatStatuses(); statuses[task.ID] != "completed" {
			t.Fatalf("late active sample regressed status: %v", statuses)
		}
		if receipt := m.WorkerFollowupReceipt(task.ID); receipt == nil || receipt.ID != req.RequestID || receipt.Outcome != "accepted" {
			t.Fatalf("late active sample corrupted steer receipt: %+v", receipt)
		}
	})
}

// Hold the *first* RPC until after the second has already answered. The
// order in which waiters return must not choose the execution outcome.
func TestAGYV1WorkerSteerLateFirstResponse(t *testing.T) {
	for _, final := range []string{"cancel", "finished"} {
		t.Run(final, func(t *testing.T) {
			e, m, service, sink, call := agyV1SteerHarness(t, "BOT_TEST_AGY_VERSION=1.5.27", "BOT_TEST_AGY_NO_MSG_ID=1")
			dir := t.TempDir()
			out := call(t.Context(), "delegate", "start-delayed", map[string]string{"workspace": dir, "prompt": "agy-steer:first:delayed-handoff"})
			if out.IsError {
				t.Fatal(out.StructuredContent)
			}
			id := out.StructuredContent["data"].(map[string]any)["id"].(string)
			waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.CanPromptWhileActive })
			obs, err := service.WorkerTaskObservation(t.Context(), id)
			if err != nil || !obs.CanContinue {
				t.Fatal(err, obs.Task)
			}
			waitReceiptMarker(t, filepath.Join(dir, "first.active"))
			r := service.ContinueWorkerTask(t.Context(), id, "steer-late", "agy-steer:second:hold")
			if r.Outcome != "sent" || r.Pending {
				t.Fatal(r)
			}
			waitReceiptMarker(t, filepath.Join(dir, "second.active"))
			if final == "cancel" {
				if got := service.StopWorkerTask(t.Context(), id, obs.StopToken); got != "requested" && got != "accepted" {
					t.Fatal(got)
				}
			} else {
				releaseReceipt(t, dir, "second", final)
			}
			waitFor(t, e, func(api.Snapshot) bool {
				e.mu.Lock()
				defer e.mu.Unlock()
				tr := e.workers[id].active
				return tr != nil && len(tr.v1Prompts) == 2 && !tr.v1Prompts[1].inflight
			})
			if err := m.DeliverTaskReport(t.Context()); err != nil || sink.count() != 0 {
				t.Fatal("premature report", err)
			}
			if e.WorkStates()[0].Task.CanPromptWhileActive {
				t.Error("settled tail still steerable")
			}
			releaseReceipt(t, dir, "first.handoff", "go")
			waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Activity == "idle" })
			state := e.WorkStates()[0]
			if final == "cancel" {
				if state.Task.Status != "interrupted" || !state.StopAcknowledged {
					t.Fatalf("late end_turn overrode stop: %+v", state)
				}
				assertNativeReceipt(t, e, id, r.ID, "unknown")
			} else {
				if state.Task.Status != "completed" {
					t.Fatal(state)
				}
				assertNativeReceipt(t, e, id, r.ID, "accepted")
			}
		})
	}
}

func TestAGYLoadSessionPublishesNewMarker(t *testing.T) {
	t.Chdir(t.TempDir())
	a := &agyV1SteerFixture{}
	load := func(id wire.SessionId) os.FileInfo {
		t.Helper()
		if _, err := a.LoadSession(t.Context(), wire.LoadSessionRequest{SessionId: id}); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("loaded.session")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile("loaded.session"); err != nil || string(got) != string(id) {
			t.Fatalf("load marker = %q, %v", got, err)
		}
		return info
	}
	first := load("original")
	if os.SameFile(first, load("other")) {
		t.Fatal("session marker was truncated in place while visible to the controller")
	}

	// A failed publication must fail LoadSession, not look like a successful
	// recovery with no session marker.
	if err := os.Remove("loaded.session"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("loaded.session", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LoadSession(t.Context(), wire.LoadSessionRequest{SessionId: "original"}); err == nil {
		t.Fatal("LoadSession ignored a marker publication error")
	}
}
