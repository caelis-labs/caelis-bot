package acp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

// ACP has no standard session reconfiguration operation for MCP or Skills.
// The selected Bot configuration is captured when the next resident opens.
func (e *Engine) WithBotPluginAdmission(ctx context.Context, apply func(func(context.Context, plugins.Selection) error) error) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	return apply(e.updateBotPlugins)
}

func (e *Engine) UpdateBotPlugins(ctx context.Context, selection plugins.Selection) error {
	return e.WithBotPluginAdmission(ctx, func(update func(context.Context, plugins.Selection) error) error {
		return update(ctx, selection)
	})
}

func (e *Engine) updateBotPlugins(ctx context.Context, selection plugins.Selection) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	if e.retained || e.closed || e.tools == nil {
		e.mu.Unlock()
		return errors.New("ACP resident configuration is unavailable")
	}
	next := e.tools.Clone()
	next.Plugins = selection.Clone()
	dir := next.NotebookDirectory
	nativeDiscovery := e.options.Agent.nativeWorkspaceDiscovery
	e.mu.Unlock()
	if nativeDiscovery && dir != "" {
		if err := botworkspace.SyncSkillLinks(dir, next.BuiltinSkillRoots, next.Plugins.SkillRoots); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.retained || e.closed || e.tools == nil {
		return errors.New("ACP resident configuration is unavailable")
	}
	e.tools = next
	return nil
}

func (e *Engine) BotPluginHealth(context.Context) []plugins.Issue {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.resident == nil || e.resident.connection == nil || e.resident.connection.tools == nil {
		return nil
	}
	c := e.resident.connection
	_, issues := c.pluginServers()
	return issues
}

func (c *connection) pluginServers() ([]wire.McpServer, []plugins.Issue) {
	var servers []wire.McpServer
	var issues []plugins.Issue
	for _, p := range c.tools.Plugins.Servers {
		name := plugins.RuntimeName(p.PackageID, p.Name)
		switch {
		case p.Server.Type == "stdio" || p.Connection != nil || p.Server.Type == "streamable-http" && len(p.Server.Headers) > 0:
			store := filepath.Dir(filepath.Dir(p.Data))
			args := []string{"--plugin-mcp", store, p.PackageID, p.Name, filepath.Base(p.Root)}
			if p.Connection != nil {
				args = append(args, strconv.FormatUint(p.ConnectionRevision, 10))
			}
			servers = append(servers, wire.McpServer{Stdio: &wire.McpServerStdio{
				Name: name, Command: c.tools.Command, Args: args, Env: []wire.EnvVariable{},
			}})
		case p.Server.Type == "streamable-http" && c.capabilities.McpCapabilities.Http:
			servers = append(servers, wire.McpServer{Http: &wire.McpServerHttpInline{
				Type: "http", Name: name, Url: p.Server.URL, Headers: []wire.HttpHeader{},
			}})
		case p.Server.Type == "sse" && c.capabilities.McpCapabilities.Sse && len(p.Server.Headers) == 0:
			servers = append(servers, wire.McpServer{Sse: &wire.McpServerSseInline{
				Type: "sse", Name: name, Url: p.Server.URL, Headers: []wire.HttpHeader{},
			}})
		default:
			issues = append(issues, plugins.Issue{Component: "server", Name: name, Message: "The Agent does not advertise this MCP transport."})
		}
	}
	return servers, issues
}

func residentInstructions(tools *api.ToolConnection, nativeDiscovery bool) string {
	var out strings.Builder
	out.WriteString(tools.Instructions)
	if !nativeDiscovery {
		if tools.SkillInstructions != "" {
			out.WriteString(tools.SkillInstructions)
		}
		if len(tools.Plugins.SkillRoots) > 0 {
			out.WriteString("\nSelected Bot skills. Read the named SKILL.md only when relevant.\n")
			for _, root := range tools.Plugins.SkillRoots {
				fmt.Fprintf(&out, "- %s: %s\n", filepath.Base(root), filepath.Join(root, "SKILL.md"))
			}
		}
	}
	return out.String()
}
