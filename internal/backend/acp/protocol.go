package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/acp-go-sdk/transport/stdio"
	"github.com/caelis-labs/caelis-bot/internal/runtimeenv"
)

func (c *connection) start(ctx context.Context, binary string, args []string, cwd string) error {
	child, err := stdio.Start(context.Background(), stdio.Command{
		Executable: binary, Args: args, Dir: cwd, Env: runtimeenv.Clean(os.Environ()), WaitDelay: 2 * time.Second,
	})
	if err != nil {
		return err
	}
	rpc, err := wire.NewUnstartedConnection(c.handle, child.Input(), child.Output(), wire.ConnectionOptions{
		MaxFrameSize:         32 << 20,
		MaxNotificationBytes: 32 << 20,
		AcceptNotification:   func(method string) bool { return method == wire.ClientMethodSessionUpdate },
	})
	if err != nil {
		_ = child.Close()
		return err
	}
	c.process, c.rpc = child, rpc
	c.draft = v2.NewClientSideConnectionView(rpc, draftClient{c})
	rpc.Start()

	err = c.initialize(ctx)
	if err != nil {
		_ = c.close()
	}
	return err
}

func (c *connection) close() error {
	defer c.removeScope()
	return errors.Join(c.rpc.Close(), c.process.Close())
}

const idleAgentShutdownTimeout = 2 * time.Second

func (c *connection) shutdown(ctx context.Context) error {
	defer c.removeScope()
	closeErr := c.rpc.Close()
	processErr := c.process.Shutdown(ctx)
	waitErr := c.rpc.Wait(context.WithoutCancel(ctx))
	if errors.Is(waitErr, wire.ErrConnectionClosed) || errors.Is(waitErr, wire.ErrPeerClosed) {
		waitErr = nil
	}
	return errors.Join(closeErr, processErr, waitErr)
}

func (c *connection) removeScope() {
	if c.scopePath != "" {
		_ = os.Remove(c.scopePath)
	}
}

func (c *connection) usingV2() bool {
	return c.draft != nil && c.draft.ProtocolVersion() == v2.ProtocolVersionNumber
}

func (c *connection) initialize(ctx context.Context) error {
	selection, err := c.draft.Negotiate(ctx, v2.InitializeRequest{
		ProtocolVersion: v2.ProtocolVersionNumber,
		Info:            v2.Implementation{Name: "Caelis Bot", Version: "1"},
		Capabilities:    v2.ClientCapabilities{Elicitation: &v2.ElicitationCapabilities{Form: &v2.ElicitationFormCapabilities{}}},
	}, nil)
	if selection.V2 != nil {
		response := selection.V2
		c.agentName = advertisedAgentName(response.Info.Name, response.Info.Title)
		c.build = response.Info.Version
		if c.build == "" {
			c.build = "ACP " + v2.SchemaTag
		}
		session := response.Capabilities.Session
		if session == nil {
			return errors.New("ACP agent did not offer session support")
		}
		c.capabilities.LoadSession = true
		if session.Prompt != nil {
			c.capabilities.PromptCapabilities = wire.PromptCapabilities{Image: session.Prompt.Image != nil, Audio: session.Prompt.Audio != nil, EmbeddedContext: session.Prompt.EmbeddedContext != nil}
		}
		if session.Mcp != nil {
			c.capabilities.McpCapabilities.Http = session.Mcp.Http != nil
		}
		if session.SystemPrompt != nil {
			c.capabilities.SessionCapabilities.SystemPrompt = &wire.SessionSystemPromptCapabilities{}
		}
		return nil
	}
	var initial wire.InitializeResponse
	if len(selection.V1) > 0 {
		if err := json.Unmarshal(selection.V1, &initial); err != nil {
			return err
		}
	}
	// Some legacy peers require the v1 field names to see client capabilities.
	// A peer that rejects a second initialize can keep its first v1 response.
	if err != nil && !rpcErrorCode(err, -32602) {
		return err
	}
	response, err := wire.SendRequest[wire.InitializeResponse](c.rpc, ctx, wire.AgentMethodInitialize, wire.InitializeRequest{
		ProtocolVersion:    wire.WireProtocolVersion,
		ClientInfo:         &wire.Implementation{Name: "Caelis Bot", Version: "1"},
		ClientCapabilities: wire.ClientCapabilities{Elicitation: &wire.ElicitationCapabilities{Form: &wire.ElicitationFormCapabilities{}}},
	})
	if err != nil {
		if initial.ProtocolVersion != wire.WireProtocolVersion || !(rpcErrorCode(err, -32600) || rpcErrorCode(err, -32601)) {
			return err
		}
		response = initial
	}
	if response.ProtocolVersion != wire.WireProtocolVersion {
		return errors.New("ACP agent selected an unsupported protocol")
	}
	c.capabilities = response.AgentCapabilities
	c.v1SteerSupported = c.worker && c.engine != nil && c.engine.options.Agent.v1WorkerSteering &&
		supportsAntigravityV1Steer(c.engine.options.Agent.ID, response)
	c.build = "ACP " + wire.SchemaTag
	if info := response.AgentInfo; info != nil {
		c.agentName = advertisedAgentName(info.Name, info.Title)
		if info.Version != "" {
			c.build = info.Version
		}
	}
	return nil
}

func advertisedAgentName(name string, title *string) string {
	if title != nil {
		if display := strings.TrimSpace(*title); display != "" {
			return display
		}
	}
	return strings.TrimSpace(name)
}

func rpcErrorCode(err error, code int) bool {
	var rpc *wire.RequestError
	return errors.As(err, &rpc) && rpc.Code == code
}

func (c *connection) handle(ctx context.Context, method string, raw json.RawMessage) (any, *wire.RequestError) {
	if c.usingV2() {
		return c.draft.Handle(ctx, method, raw)
	}
	info, ok := wire.InboundInfoFromContext(ctx)
	if !ok || (info.Kind == wire.InboundNotification) != (method == wire.ClientMethodSessionUpdate) {
		return nil, wire.NewMethodNotFound(method)
	}
	switch method {
	case wire.ClientMethodSessionUpdate:
		return stableCallback(ctx, raw, func(ctx context.Context, in wire.SessionNotification) (any, error) {
			return nil, c.SessionUpdate(ctx, in)
		})
	case wire.ClientMethodSessionRequestPermission:
		return stableCallback(ctx, raw, func(ctx context.Context, in wire.RequestPermissionRequest) (wire.RequestPermissionResponse, error) {
			return c.requestPermission(ctx, in, raw)
		})
	case wire.ClientMethodElicitationCreate:
		return stableCallback(ctx, raw, c.CreateElicitation)
	default:
		return nil, wire.NewMethodNotFound(method)
	}
}

func stableCallback[T any, R any](ctx context.Context, raw json.RawMessage, call func(context.Context, T) (R, error)) (any, *wire.RequestError) {
	var params T
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, wire.NewInvalidParams(nil)
	}
	result, err := call(ctx, params)
	var rpc *wire.RequestError
	if errors.As(err, &rpc) {
		return nil, rpc
	}
	if err != nil {
		return nil, wire.NewInternalError(nil)
	}
	return result, nil
}

func (c *connection) openSession(ctx context.Context, cwd, id string, servers []wire.McpServer, system *wire.SystemPrompt, beforeCreate func() error) error {
	if id != "" && !c.capabilities.LoadSession {
		return errSessionNotRestorable
	}
	if c.usingV2() {
		return c.openDraftSession(ctx, cwd, id, servers, system, beforeCreate)
	}
	if id != "" {
		result, err := wire.SendRequest[wire.LoadSessionResponse](c.rpc, ctx, wire.AgentMethodSessionLoad, wire.LoadSessionRequest{SessionId: wire.SessionId(id), Cwd: cwd, McpServers: servers, SystemPrompt: system})
		if err != nil {
			return sessionLoadError(err)
		}
		c.config = result.ConfigOptions
		return nil
	}
	if beforeCreate != nil {
		if err := beforeCreate(); err != nil {
			return err
		}
	}
	result, err := wire.SendRequest[wire.NewSessionResponse](c.rpc, ctx, wire.AgentMethodSessionNew, wire.NewSessionRequest{Cwd: cwd, McpServers: servers, SystemPrompt: system})
	if err != nil {
		return err
	}
	if result.SessionId == "" {
		return errors.New("ACP agent omitted the session ID")
	}
	c.id, c.config = result.SessionId, result.ConfigOptions
	c.freshStableSession = true
	return nil
}

func (c *connection) setOption(ctx context.Context, id wire.SessionConfigId, value wire.SessionConfigValueId) ([]wire.SessionConfigOption, error) {
	if c.usingV2() {
		result, err := c.draft.SetSessionConfigOption(ctx, v2.SetSessionConfigOptionRequest{Id: &v2.SetSessionConfigOptionId{Type: "id",
			SessionId: v2.SessionId(c.id), ConfigId: v2.SessionConfigId(id), Value: v2.SessionConfigValueId(value),
		}})
		if err != nil {
			return nil, err
		}
		return draftConfigOptions(result.ConfigOptions)
	}
	result, err := wire.SendRequest[wire.SetSessionConfigOptionResponse](c.rpc, ctx, wire.AgentMethodSessionSetConfigOption, wire.SetSessionConfigOptionRequest{ValueId: &wire.SetSessionConfigOptionValueId{SessionId: c.id, ConfigId: id, Value: value}})
	return result.ConfigOptions, err
}

func (c *connection) cancelPrompt(ctx context.Context) error {
	if c.usingV2() {
		return c.draft.Cancel(ctx, v2.CancelSessionNotification{SessionId: v2.SessionId(c.id)})
	}
	return c.rpc.SendNotification(ctx, wire.AgentMethodSessionCancel, wire.CancelNotification{SessionId: c.id})
}

// Common unions use the same JSON fields but are distinct generated Go types.
func convertProtocol[T any](in any) (out T, err error) {
	raw, err := json.Marshal(in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

var errSessionNotRestorable = errors.New("the agent cannot reopen the original ACP session")

func sessionLoadError(err error) error {
	if rpcErrorCode(err, -32601) || rpcErrorCode(err, int(v2.ErrorCodeResourceNotFound(-32002))) {
		return errors.Join(errSessionNotRestorable, err)
	}
	return err
}
