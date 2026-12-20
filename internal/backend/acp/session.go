// Package acp adapts an installed ACP stdio agent to Bot's existing runtime ports.
package acp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	wire "github.com/caelis-labs/acp-go-sdk"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
)

const Antigravity = "antigravity"

// Agent describes a host-registered stdio launcher. Neither a task nor a
// ModelProfile can override its command, arguments, or credentials.
type Agent struct {
	ID, Name, Command string
	Args              []string
	AccountIdentity   func() string // Nonsecret identity for discovery observations.
	// Workspace rules and project Skills are native to the official agy CLI.
	nativeWorkspaceDiscovery bool
}

func AntigravityAgent(binary string) Agent {
	if binary == "" {
		binary = "agy"
	}
	return Agent{ID: Antigravity, Name: "Antigravity", Command: binary, Args: []string{"acp"}, AccountIdentity: antigravityAccountIdentity, nativeWorkspaceDiscovery: true}
}

func (a Agent) binary() (string, error) {
	path, err := exec.LookPath(a.Command)
	if err != nil && a.Command == "agy" {
		if runtime.GOOS == "windows" {
			if dir, e := os.UserCacheDir(); e == nil && filepath.IsAbs(dir) {
				path, err = exec.LookPath(filepath.Join(dir, "agy", "bin", "agy.exe"))
			}
		} else if home, e := os.UserHomeDir(); e == nil {
			path, err = exec.LookPath(filepath.Join(home, ".local", "bin", "agy"))
		}
	}
	if err != nil {
		return "", &api.SetupBlockedError{Code: "runtime_missing", Message: "Install the agent CLI and sign in with the agent, then check the connection again."}
	}
	return filepath.Abs(path)
}

// CatalogIdentity fences the registered launcher and its account configuration.
func (a Agent) CatalogIdentity() string {
	if a.AccountIdentity == nil {
		return ""
	}
	account := a.AccountIdentity()
	if account == "" {
		return ""
	}
	path, _ := a.binary()
	identity := strings.Join(append([]string{a.ID, a.Command, path}, a.Args...), "\x00")
	if info, err := os.Stat(path); err == nil {
		identity += fmt.Sprintf(":%d:%d", info.ModTime().UnixNano(), info.Size())
	}
	return identity + "\x00" + account
}

func antigravityAccountIdentity() string {
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, ".gemini")
	if dir := os.Getenv("GEMINI_HOME"); filepath.IsAbs(dir) {
		root = filepath.Join(dir, ".gemini")
	}
	profile := filepath.Join(root, "antigravity-cli")
	identity := profile
	for _, file := range []string{"installation_id", "jetski_state.pbtxt"} {
		if info, err := os.Stat(filepath.Join(profile, file)); err == nil {
			identity += fmt.Sprintf(":%s:%d:%d", file, info.ModTime().UnixNano(), info.Size())
		}
	}
	return identity
}

func (e *Engine) launch(ctx context.Context, s *session, cwd, id string, resident bool) (*connection, error) {
	return e.launchSession(ctx, s, cwd, id, resident, nil)
}

func (e *Engine) launchSession(ctx context.Context, s *session, cwd, id string, resident bool, beforeCreate func() error) (*connection, error) {
	binary, err := e.options.Agent.binary()
	if err != nil {
		return nil, err
	}
	var tools *api.ToolConnection
	if resident {
		e.mu.Lock()
		tools = e.tools
		e.mu.Unlock()
		if tools != nil && e.options.Agent.nativeWorkspaceDiscovery && cwd != "" {
			if err := botworkspace.SyncSkillLinks(cwd, tools.BuiltinSkillRoots, tools.Plugins.SkillRoots); err != nil {
				return nil, err
			}
		}
	}
	args := e.options.Agent.Args
	residentPolicy := resident && s != nil && tools != nil && e.options.Agent.ID == Antigravity && e.options.Agent.nativeWorkspaceDiscovery
	if residentPolicy {
		// agy exposes no ACP MCP-rule setting. These process flags only apply
		// to this Notebook child, including when the same Session is loaded.
		args = append(slices.Clone(args), "--sandbox", "--dangerously-skip-permissions")
	}
	client := &connection{
		directory: cwd, engine: e, session: s, id: wire.SessionId(id), tools: tools,
		worker: s != nil && !resident, workerResume: s != nil && !resident && id != "",
		workerReady: make(chan struct{}), stopFence: rand.Text(),
	}
	if err := client.start(ctx, binary, args, cwd); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = client.close()
		}
	}()
	servers := []wire.McpServer{}
	var system *wire.SystemPrompt
	if resident && tools != nil {
		if tools.PublishCaelisMCP == nil {
			return nil, errors.New("private resident MCP is unavailable")
		}
		var path string
		var err error
		if tools.PublishScopedMCP != nil {
			client.scope = "acp-" + rand.Text()
			path, err = tools.PublishScopedMCP(cwd, client.scope)
			client.scopePath = path
		} else {
			path, err = tools.PublishCaelisMCP(cwd)
		}
		if err != nil {
			return nil, err
		}
		servers = append(servers, wire.McpServer{Stdio: &wire.McpServerStdio{Name: "caelis_bot", Command: tools.Command, Args: append(append([]string{}, tools.Args...), path), Env: []wire.EnvVariable{}}})
		selected, _ := client.pluginServers()
		servers = append(servers, selected...)
		nativeDiscovery := e.options.Agent.nativeWorkspaceDiscovery
		instructions := residentInstructions(tools, nativeDiscovery)
		if !nativeDiscovery && tools.ReadWorkspaceRules != nil {
			rules, err := tools.ReadWorkspaceRules()
			if err != nil {
				return nil, err
			}
			instructions = "Workspace rules from Notebook/AGENTS.md\n\n" + rules + "\n" + instructions
			client.workspaceRulesOnce = true
		}
		if instructions != "" && client.capabilities.SessionCapabilities.SystemPrompt != nil {
			system = &wire.SystemPrompt{Mode: wire.SystemPromptModeAppend, Content: []wire.ContentBlock{wire.TextBlock(instructions)}}
		} else {
			client.promptInstructions = instructions
		}
	}
	if err := client.openSession(ctx, cwd, id, servers, system, beforeCreate); err != nil {
		return nil, err
	}
	if s != nil && e.options.Agent.ID == Antigravity && !residentPolicy {
		client.configureAutoMode(ctx, resident)
	}
	ok = true
	return client, nil
}

func (c *connection) configureAutoMode(ctx context.Context, resident bool) {
	const mode = wire.SessionConfigOptionCategoryMode
	const auto = wire.SessionConfigValueId("auto")
	option := configOption(c.config, mode)
	if option == nil || !slices.ContainsFunc(optionValues(option), func(value wire.SessionConfigSelectOption) bool {
		return value.Value == auto
	}) {
		slog.Info("Antigravity session Auto mode unavailable", "resident", resident)
		return
	}
	if option.CurrentValue != auto {
		config, err := c.setOption(ctx, option.Id, auto)
		if err != nil {
			slog.Warn("Antigravity session Auto mode was not confirmed", "resident", resident)
			return
		}
		c.config = config
		actual := configOption(config, mode)
		if actual == nil || actual.Id != option.Id || actual.CurrentValue != auto {
			slog.Warn("Antigravity session Auto mode was not confirmed", "resident", resident)
			return
		}
	}
	slog.Info("Antigravity session mode confirmed", "resident", resident, "mode", string(auto))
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

func (e *Engine) ImageInput(ctx context.Context) (api.ImageInputCapability, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := api.ImageInputCapability{State: "unknown"}
	if ctx.Err() != nil || e.closed || e.state != "ready" || e.resident == nil || e.resident.connection == nil {
		return out, ctx.Err()
	}
	c := e.resident.connection
	select {
	case <-c.rpc.Done():
		return out, nil
	default:
	}
	out.Model, out.State = c.current().Model, "unsupported"
	if c.capabilities.PromptCapabilities.Image {
		out.State = "supported"
	}
	return out, nil
}

func (c *connection) models() []api.ModelOption {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	return models(c.config, c.capabilities.PromptCapabilities.Image)
}

func models(config []wire.SessionConfigOption, image bool) []api.ModelOption {
	model := configOption(config, wire.SessionConfigOptionCategoryModel)
	effort := configOption(config, wire.SessionConfigOptionCategoryThoughtLevel)
	efforts := []string{}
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
		option := api.ModelOption{Model: string(item.Value), Name: item.Name, Description: description, Default: item.Value == model.CurrentValue,
			Efforts: []string{}, ServiceTiers: []api.ServiceTier{}, ImageInput: &image}
		if option.Default {
			// ACP advertises thought level for the current model only.
			option.Efforts, option.DefaultEffort = efforts, current
		}
		out = append(out, option)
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

var errThoughtLevel = errors.New("The ACP agent could not confirm the requested reasoning level.")

func (c *connection) selectExecution(ctx context.Context, want api.WorkExecutionSettings) (api.WorkExecutionSettings, error) {
	if want.ServiceTier != "" {
		return api.WorkExecutionSettings{}, errors.New("This ACP agent does not offer a service tier selector.")
	}
	if err := c.selectOption(ctx, wire.SessionConfigOptionCategoryModel, want.Model); err != nil {
		return api.WorkExecutionSettings{}, err
	}
	if err := c.selectOption(ctx, wire.SessionConfigOptionCategoryThoughtLevel, want.Effort); err != nil {
		return api.WorkExecutionSettings{}, errors.Join(errThoughtLevel, err)
	}
	actual := c.current()
	if want.Model != "" && want.Model != actual.Model {
		return actual, errors.New("The ACP agent changed a previously selected setting.")
	}
	if want.Effort != "" && want.Effort != actual.Effort {
		return actual, errThoughtLevel
	}
	return actual, nil
}

func (c *connection) selectOption(ctx context.Context, category wire.SessionConfigOptionCategory, value string) error {
	if value == "" {
		return nil
	}
	c.configMu.Lock()
	option := configOption(c.config, category)
	c.configMu.Unlock()
	if option == nil {
		return errors.New("The requested ACP session option is unavailable. Refresh the model profiles.")
	}
	found := false
	for _, v := range optionValues(option) {
		if string(v.Value) == value {
			found = true
			break
		}
	}
	if !found {
		return errors.New("The requested ACP model or reasoning level is unavailable. Refresh the model profiles.")
	}
	if string(option.CurrentValue) == value {
		return nil
	}
	config, err := c.setOption(ctx, option.Id, wire.SessionConfigValueId(value))
	if err != nil {
		return err
	}
	actual := configOption(config, category)
	if actual == nil || actual.Id != option.Id || string(actual.CurrentValue) != value {
		return errors.New("The ACP agent did not confirm the requested setting.")
	}
	c.configMu.Lock()
	c.config = config
	c.configMu.Unlock()
	return nil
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
	out := api.SetupState{AgentName: agent.Name, State: "missing", Models: []api.SetupChoice{}}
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
	catalog, err := c.workerCatalog(ctx)
	if err != nil {
		return out, err
	}
	for _, m := range catalog {
		out.Models = append(out.Models, api.SetupChoice{Value: m.Model, Label: m.Name, Current: m.Default, Parameters: &m})
	}
	if len(out.Models) > 0 {
		out.State = "ready"
	}
	return out, nil
}

// Only call on a disposable discovery session. Keep the initial model list
// and default marker, then read each model's own thought options after a
// confirmed switch. Never set thought level or touch the resident session.
func (c *connection) workerCatalog(ctx context.Context) ([]api.ModelOption, error) {
	out := c.models()
	for i, m := range out {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if m.Default || m.Model == "" {
			continue
		}
		if _, err := c.selectExecution(ctx, api.WorkExecutionSettings{Model: m.Model}); err != nil {
			// Leave an unavailable model's choices empty, never copy another model's.
			continue
		}
		for _, selected := range c.models() {
			if selected.Default && selected.Model == m.Model {
				out[i].Efforts, out[i].DefaultEffort = selected.Efforts, selected.DefaultEffort
				break
			}
		}
	}
	return out, ctx.Err()
}

// ValidateExecution checks the exact selection in a disposable session.
func ValidateExecution(ctx context.Context, agent Agent, root string, want api.WorkExecutionSettings) error {
	engine := &Engine{options: Options{Agent: agent, Directory: root}}
	c, cleanup, err := engine.probe(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	_, err = c.selectExecution(ctx, want)
	return err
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
	return c, func() { _ = c.close(); _ = os.RemoveAll(dir) }, nil
}
