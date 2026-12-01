// Package acp adapts an installed ACP stdio agent to Bot's existing runtime ports.
package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/acp-go-sdk/transport/stdio"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/runtimeenv"
)

const Antigravity = "antigravity"

// Agent describes a host-registered stdio launcher. Neither a task nor a
// ModelProfile can override its command, arguments, or credentials.
type Agent struct {
	ID, Name, Command string
	Args              []string
}

func AntigravityAgent(binary string) Agent {
	if binary == "" {
		binary = "agy"
	}
	return Agent{ID: Antigravity, Name: "Antigravity", Command: binary, Args: []string{"acp"}}
}

func (a Agent) binary() (string, error) {
	path, err := exec.LookPath(a.Command)
	if err != nil && a.Command == "agy" {
		if home, e := os.UserHomeDir(); e == nil {
			path, err = exec.LookPath(filepath.Join(home, ".local", "bin", "agy"))
		}
	}
	if err != nil {
		return "", &api.SetupBlockedError{Code: "runtime_missing", Message: "Install the agent CLI and sign in with the agent, then check the connection again."}
	}
	return filepath.Abs(path)
}

func (e *Engine) launch(ctx context.Context, s *session, cwd, id string, resident bool) (*connection, error) {
	binary, err := e.options.Agent.binary()
	if err != nil {
		return nil, err
	}
	client := &connection{engine: e, session: s}
	child, err := stdio.StartClient(context.Background(), client, stdio.Command{
		Executable: binary, Args: e.options.Agent.Args, Dir: cwd, Env: runtimeenv.Clean(os.Environ()), WaitDelay: 2 * time.Second,
	}, wire.ConnectionOptions{})
	if err != nil {
		return nil, err
	}
	client.child = child
	ok := false
	defer func() {
		if !ok {
			_ = child.Close()
		}
	}()
	native := child.Connection
	init, err := native.Initialize(ctx, wire.InitializeRequest{
		ProtocolVersion: wire.WireProtocolVersion, ClientCapabilities: wire.ClientCapabilities{Elicitation: &wire.ElicitationCapabilities{Form: &wire.ElicitationFormCapabilities{}}}, ClientInfo: &wire.Implementation{Name: "Caelis Bot"},
	})
	if err != nil {
		return nil, err
	}
	if init.ProtocolVersion != wire.WireProtocolVersion {
		return nil, &api.SetupBlockedError{Code: "runtime_protocol", Message: fmt.Sprintf("The agent selected ACP version %d. This Bot supports stable ACP version %d.", init.ProtocolVersion, wire.WireProtocolVersion)}
	}
	client.capabilities = init.AgentCapabilities
	if init.AgentInfo != nil {
		client.build = init.AgentInfo.Version
	}
	if client.build == "" {
		client.build = "ACP " + wire.SchemaTag
	}
	servers := []wire.McpServer{}
	var system *wire.SystemPrompt
	if resident && e.tools != nil {
		if e.tools.PublishCaelisMCP == nil {
			return nil, errors.New("private resident MCP is unavailable")
		}
		path, err := e.tools.PublishCaelisMCP(cwd)
		if err != nil {
			return nil, err
		}
		servers = append(servers, wire.McpServer{Stdio: &wire.McpServerStdio{Name: "caelis_tasks", Command: e.tools.Command, Args: append(append([]string{}, e.tools.Args...), path), Env: []wire.EnvVariable{}}})
		if init.AgentCapabilities.SessionCapabilities.SystemPrompt != nil {
			system = &wire.SystemPrompt{Mode: wire.SystemPromptModeAppend, Content: []wire.ContentBlock{wire.TextBlock(e.tools.Instructions + "\n" + e.tools.SkillInstructions)}}
			client.systemPrompt = true
		}
	}
	if id == "" {
		v, err := native.NewSession(ctx, wire.NewSessionRequest{Cwd: cwd, McpServers: servers, SystemPrompt: system})
		if err != nil {
			return nil, err
		}
		if v.SessionId == "" {
			return nil, errors.New("ACP agent omitted the session ID")
		}
		client.id, client.config = v.SessionId, v.ConfigOptions
	} else {
		if !init.AgentCapabilities.LoadSession {
			return nil, errors.New("The agent cannot reopen the original ACP session. The saved conversation is still available.")
		}
		v, err := native.LoadSession(ctx, wire.LoadSessionRequest{SessionId: wire.SessionId(id), Cwd: cwd, McpServers: servers, SystemPrompt: system})
		if err != nil {
			return nil, err
		}
		client.id, client.config = wire.SessionId(id), v.ConfigOptions
	}
	ok = true
	return client, nil
}

func configOption(options []wire.SessionConfigOption, category wire.SessionConfigOptionCategory) *wire.SessionConfigOptionSelect {
	for _, option := range options {
		v := option.Select
		if v != nil && v.Category != nil && *v.Category == category {
			return v
		}
	}
	return nil
}

func optionValues(v *wire.SessionConfigOptionSelect) []wire.SessionConfigSelectOption {
	if v == nil {
		return nil
	}
	if v.Options.Ungrouped != nil {
		return *v.Options.Ungrouped
	}
	var out []wire.SessionConfigSelectOption
	if v.Options.Grouped != nil {
		for _, group := range *v.Options.Grouped {
			out = append(out, group.Options...)
		}
	}
	return out
}

func (c *connection) models() []api.ModelOption {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	return models(c.config, c.capabilities.PromptCapabilities.Image)
}

func models(config []wire.SessionConfigOption, image bool) []api.ModelOption {
	model := configOption(config, wire.SessionConfigOptionCategoryModel)
	effort := configOption(config, wire.SessionConfigOptionCategoryThoughtLevel)
	var efforts []string
	var current string
	for _, item := range optionValues(effort) {
		efforts = append(efforts, string(item.Value))
	}
	if effort != nil {
		current = string(effort.CurrentValue)
	}
	var out []api.ModelOption
	for _, item := range optionValues(model) {
		description := ""
		if item.Description != nil {
			description = *item.Description
		}
		out = append(out, api.ModelOption{Model: string(item.Value), Name: item.Name, Description: description, Default: item.Value == model.CurrentValue, Efforts: efforts, DefaultEffort: current, ImageInput: &image})
	}
	return out
}

func (c *connection) current() api.WorkExecutionSettings {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	return current(c.config)
}

func current(config []wire.SessionConfigOption) (v api.WorkExecutionSettings) {
	if m := configOption(config, wire.SessionConfigOptionCategoryModel); m != nil {
		v.Model = string(m.CurrentValue)
	}
	if e := configOption(config, wire.SessionConfigOptionCategoryThoughtLevel); e != nil {
		v.Effort = string(e.CurrentValue)
	}
	return
}

func (c *connection) selectExecution(ctx context.Context, want api.WorkExecutionSettings) (api.WorkExecutionSettings, error) {
	if want.ServiceTier != "" {
		return api.WorkExecutionSettings{}, errors.New("This ACP agent does not offer a service tier selector.")
	}
	for _, entry := range []struct {
		category wire.SessionConfigOptionCategory
		value    string
	}{
		{wire.SessionConfigOptionCategoryModel, want.Model}, {wire.SessionConfigOptionCategoryThoughtLevel, want.Effort},
	} {
		if entry.value == "" {
			continue
		}
		c.configMu.Lock()
		option := configOption(c.config, entry.category)
		c.configMu.Unlock()
		if option == nil {
			return api.WorkExecutionSettings{}, errors.New("The requested ACP session option is unavailable. Refresh the model profiles.")
		}
		found := false
		for _, v := range optionValues(option) {
			if string(v.Value) == entry.value {
				found = true
				break
			}
		}
		if !found {
			return api.WorkExecutionSettings{}, errors.New("The requested ACP model or reasoning level is unavailable. Refresh the model profiles.")
		}
		if string(option.CurrentValue) == entry.value {
			continue
		}
		resp, err := c.child.Connection.SetSessionConfigOption(ctx, wire.SetSessionConfigOptionRequest{ValueId: &wire.SetSessionConfigOptionValueId{SessionId: c.id, ConfigId: option.Id, Value: wire.SessionConfigValueId(entry.value)}})
		if err != nil {
			return api.WorkExecutionSettings{}, err
		}
		actual := configOption(resp.ConfigOptions, entry.category)
		if actual == nil || actual.Id != option.Id || string(actual.CurrentValue) != entry.value {
			return api.WorkExecutionSettings{}, errors.New("The ACP agent did not confirm the requested setting.")
		}
		c.configMu.Lock()
		c.config = resp.ConfigOptions
		c.configMu.Unlock()
	}
	actual := c.current()
	if want.Model != "" && want.Model != actual.Model || want.Effort != "" && want.Effort != actual.Effort {
		return actual, errors.New("The ACP agent changed a previously selected setting.")
	}
	return actual, nil
}

func setupIssue(err error) string {
	var blocked *api.SetupBlockedError
	if errors.As(err, &blocked) {
		return blocked.Code
	}
	var rpc *wire.RequestError
	if errors.As(err, &rpc) && rpc.Code == wire.NewAuthRequired(nil).Code {
		return "authentication"
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "authenticate") {
		return "authentication"
	}
	return "runtime_unavailable"
}

func Inspect(ctx context.Context, agent Agent, root string) (api.SetupState, error) {
	out := api.SetupState{State: "missing", Models: []api.SetupChoice{}}
	path, err := agent.binary()
	if err != nil {
		out.Message = err.Error()
		return out, nil
	}
	out.Installation = api.RuntimeStatus{Installed: true, Path: path}
	engine := &Engine{options: Options{Agent: agent, Directory: root}}
	c, cleanup, err := engine.probe(ctx)
	if err != nil {
		out.State = "unavailable"
		switch setupIssue(err) {
		case "authentication":
			out.State = "login"
			out.Message = "Sign in using the agent CLI, then check the connection again."
		case "runtime_protocol":
			out.State = "incompatible"
			out.Message = err.Error()
		}
		return out, nil
	}
	defer cleanup()
	out.Installation.Version = c.build
	out.State = "models"
	for _, m := range c.models() {
		out.Models = append(out.Models, api.SetupChoice{Value: m.Model, Label: m.Name, Current: m.Default, Parameters: &m})
	}
	if len(out.Models) > 0 {
		out.State = "ready"
	}
	return out, nil
}

func (e *Engine) probe(ctx context.Context) (*connection, func(), error) {
	if err := os.MkdirAll(e.options.Directory, 0700); err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp(e.options.Directory, "acp-probe-")
	if err != nil {
		return nil, nil, err
	}
	c, err := e.launch(ctx, nil, dir, "", false)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	return c, func() { _ = c.child.Close(); _ = os.RemoveAll(dir) }, nil
}
