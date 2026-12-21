package caelis

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

const atomicCapabilities = "session-atomic-capabilities-v1"

// Called with s.mu. A lost plugin result stays fenced across reconnects.
func (s *Session) pluginConfigurationUnknownLocked() bool {
	sid := s.state.Session.SessionId
	for op, record := range s.state.Typed {
		if strings.HasPrefix(op, "plugin-") && record.Path == "/sessions/"+idPath(sid)+"/configuration" && record.Outcome == "unknown" {
			return true
		}
	}
	return false
}

// BotPluginRecoveryPending is a read-only signal for the host. It becomes
// clear only after the original configuration receipt and its public readback
// have been saved; it never submits another configuration operation.
func (s *Session) BotPluginRecoveryPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sid := s.state.Session.SessionId
	for op, record := range s.state.Typed {
		if !strings.HasPrefix(op, "plugin-") || record.Path != "/sessions/"+idPath(sid)+"/configuration" {
			continue
		}
		if record.Outcome == "unknown" || record.Outcome == "committed" && s.state.Configurations[sid].Revision == "" {
			return true
		}
	}
	return false
}

// BotPluginProjectionPending distinguishes local tool binding from a
// committed selection on the retained Session, including after a restart.
func (s *Session) BotPluginProjectionPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pluginProjectionPendingLocked()
}

func (s *Session) pluginProjectionPendingLocked() bool {
	return s.tools != nil && s.state.Session.SessionId != "" &&
		s.tools.Plugins.ExplicitRevision > s.state.AppliedPluginRevision
}

func (s *Session) pluginConfigurationUnconfirmedLocked() bool {
	if s.pluginProjectionPendingLocked() {
		return true
	}
	sid := s.state.Session.SessionId
	seen := false
	for op, record := range s.state.Typed {
		if !strings.HasPrefix(op, "plugin-") || record.Path != "/sessions/"+idPath(sid)+"/configuration" || record.Outcome == "rejected" {
			continue
		}
		seen = true
		if record.Outcome != "committed" {
			return true
		}
	}
	if !seen {
		return false
	}
	actual := s.state.Configurations[sid]
	if actual.Revision == "" || actual.Profile == nil {
		return true
	}
	// A settled selection is not authority to enforce a permanent profile
	// fingerprint. The shared Host can change capabilities independently.
	if s.tools != nil && s.tools.Plugins.Revision != 0 && s.tools.Plugins.ExplicitRevision == s.state.AppliedPluginRevision {
		return false
	}
	servers := s.profile.McpServers
	return !slices.EqualFunc(actual.Profile.McpServers, servers, sameMCPServer) ||
		!slices.Equal(actual.Profile.SkillRoots, s.profile.SkillRoots) || !slices.Equal(actual.Profile.SkillDirs, s.profile.SkillDirs)
}

func sameMCPServer(a, b wire.SessionMCPServer) bool {
	// Consent is verified separately for the resident on idle admission.
	// A rule update does not change the private service launch or plugin selection.
	if a.Name == privateBotService && b.Name == privateBotService {
		a.SourceConsents, b.SourceConsents = nil, nil
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func corePlugins(selection plugins.Selection, binary string, builtins []string) ([]wire.SessionMCPServer, []string, []plugins.Issue) {
	servers := []wire.SessionMCPServer{}
	roots := append([]string{}, builtins...)
	roots = append(roots, selection.SkillRoots...)
	issues := append([]plugins.Issue{}, selection.Issues...)
	for _, p := range selection.Servers {
		name := plugins.RuntimeName(p.PackageID, p.Name)
		s := p.Server
		if p.Connection != nil || s.Type == "streamable-http" && len(s.Headers) > 0 {
			if binary == "" {
				issues = append(issues, plugins.Issue{Component: "server", Name: name, Message: "Bot executable unavailable"})
				continue
			}
			store := filepath.Dir(filepath.Dir(p.Data))
			args := []string{"--plugin-mcp", store, p.PackageID, p.Name, filepath.Base(p.Root)}
			if p.Connection != nil {
				args = append(args, strconv.FormatUint(p.ConnectionRevision, 10))
			}
			servers = append(servers, wire.SessionMCPServer{Name: name, Transport: "stdio", Command: &binary, Args: args, WorkDir: &p.Root})
			continue
		}
		switch s.Type {
		case "stdio":
			if binary == "" {
				issues = append(issues, plugins.Issue{Component: "server", Name: name, Message: "Bot executable unavailable"})
				continue
			}
			store := filepath.Dir(filepath.Dir(p.Data))
			servers = append(servers, wire.SessionMCPServer{Name: name, Transport: "stdio", Command: &binary, Args: []string{"--plugin-mcp", store, p.PackageID, p.Name, filepath.Base(p.Root)}, WorkDir: &p.Root})
		case "streamable-http", "sse":
			if len(s.Headers) > 0 {
				issues = append(issues, plugins.Issue{Component: "server", Name: name, Message: "Remote headers need a Bot local connection proxy"})
				continue
			}
			transport := strings.ReplaceAll(s.Type, "-", "_")
			servers = append(servers, wire.SessionMCPServer{Name: name, Transport: transport, Url: &s.URL})
		}
	}
	slices.Sort(roots)
	return servers, roots, issues
}

func (s *Session) UpdateBotPlugins(ctx context.Context, selection plugins.Selection) error {
	if err := lockwait.WriteLock(ctx, &s.step); err != nil {
		return err
	}
	defer s.step.Unlock()
	return s.updateBotPluginsLocked(ctx, selection)
}

func (s *Session) WithBotPluginAdmission(ctx context.Context, mutate func(func(context.Context, plugins.Selection) error) error) error {
	if err := lockwait.WriteLock(ctx, &s.step); err != nil {
		return err
	}
	defer s.step.Unlock()
	return mutate(s.updateBotPluginsLocked)
}

func (s *Session) updateBotPluginsLocked(ctx context.Context, selection plugins.Selection) error {
	s.mu.Lock()
	if s.tools == nil {
		s.mu.Unlock()
		return errors.New("Bot tools not configured")
	}
	binary := s.tools.Command
	builtins := append([]string(nil), s.tools.BuiltinSkillRoots...)
	workspace := s.tools.NotebookDirectory
	residentServers := s.profile.McpServers
	sid := s.state.Session.SessionId
	connected := s.connected
	alreadyApplied := selection.ExplicitRevision != 0 && selection.ExplicitRevision == s.state.AppliedPluginRevision
	capable := slices.Contains(s.info.Capabilities, atomicCapabilities)
	for _, record := range s.state.Typed {
		if record.Outcome == "unknown" && record.Path == "/sessions/"+idPath(sid)+"/configuration" {
			s.mu.Unlock()
			return errors.New("original plugin configuration update is unresolved; reconnect and read its receipt")
		}
	}
	s.mu.Unlock()
	servers, roots, _ := corePlugins(selection, binary, builtins)
	servers, err := withResidentMCP(servers, residentServers)
	if err != nil {
		return err
	}
	skillDirs, err := notebookSkillDirs(workspace)
	if err != nil {
		return err
	}
	if workspace != "" {
		if err := botworkspace.ValidateSkillLinks(workspace, nil, selection.SkillRoots); err != nil {
			return err
		}
	}
	if connected && !capable && (len(servers) > 0 || len(roots) > 0 || len(skillDirs) > 0) {
		return errors.New("Caelis Core requires session-atomic-capabilities-v1")
	}
	if connected && sid != "" && !alreadyApplied {
		current, err := s.configuration(ctx, sid)
		if err != nil {
			return err
		}
		if err := checkResidentMCP(current.Profile.McpServers, residentServers); err != nil {
			return err
		}
		// A new user action gets a fresh journaled ID. Unknown actions are
		// recovered above by their original ID, never submitted again.
		operation := "plugin-" + rand.Text()
		patch := map[string]any{"mcp_servers": servers, "skill_roots": roots, "skill_dirs": skillDirs}
		_, err = s.updateConfigurationWithRevision(ctx, sid, operation, string(current.Revision), patch, selection.ExplicitRevision)
		if err != nil {
			var remote *remoteError
			if !errors.As(err, &remote) || remote.Status >= 500 {
				s.mu.Lock()
				s.connected = false
				s.issue = "Plugin configuration receipt unresolved; reconnect before new work"
				s.bumpLocked()
				s.mu.Unlock()
			}
			return err
		}
	}
	if workspace != "" {
		if err := botworkspace.SyncSkillLinks(workspace, nil, selection.SkillRoots); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.tools != nil {
		s.tools.Plugins = selection.Clone()
	}
	s.profile.McpServers = servers
	s.profile.SkillRoots = roots
	s.profile.SkillDirs = skillDirs
	s.bumpLocked()
	s.mu.Unlock()
	return nil
}

func (s *Session) BotPluginHealth(ctx context.Context) []plugins.Issue {
	s.mu.Lock()
	selection := plugins.Selection{}
	if s.tools != nil {
		selection = s.tools.Plugins.Clone()
	}
	c := s.client
	sid := s.state.Session.SessionId
	capable := slices.Contains(s.info.Capabilities, atomicCapabilities)
	s.mu.Unlock()
	_, _, issues := corePlugins(selection, s.profileBinary(), s.builtinSkillRoots())
	if !capable || c == nil || sid == "" {
		return issues
	}
	var status wire.SessionMCPStatus
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/mcp-status", nil, &status, "", ""); err != nil {
		return append(issues, plugins.Issue{Component: "runtime", Message: err.Error()})
	}
	for _, server := range status.Servers {
		if server.Status == "failed" {
			message := "MCP failed"
			if server.Warning != nil {
				message = *server.Warning
			}
			issues = append(issues, plugins.Issue{Component: "server", Name: server.Name, Message: message})
		}
	}
	for _, skill := range status.Skills {
		if skill.Status == "failed" {
			message := "Skill failed"
			if skill.Warning != nil {
				message = *skill.Warning
			}
			issues = append(issues, plugins.Issue{Component: "skill", Name: skill.Path, Message: message})
		}
	}
	return issues
}

// The public status extension is optional: released Core versions report only
// tools, while newer Core also reports descriptions for the same ready tools.
type mcpToolStatus struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type mcpServerStatus struct {
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	Ready       *bool           `json:"ready"`
	ListFailed  bool            `json:"refresh_failed"`
	Tools       []string        `json:"tools"`
	ToolDetails []mcpToolStatus `json:"tool_details"`
}

func (s *Session) BotPluginServer(ctx context.Context, name string) (plugins.ServerDetail, error) {
	empty := plugins.ServerDetail{State: "not_configured", Tools: []plugins.Tool{}}
	s.mu.Lock()
	selected := false
	if s.tools != nil {
		for _, server := range s.tools.Plugins.Servers {
			if plugins.RuntimeName(server.PackageID, server.Name) == name {
				selected = true
				break
			}
		}
	}
	c := s.client
	sid := s.state.Session.SessionId
	capable := slices.Contains(s.info.Capabilities, atomicCapabilities)
	s.mu.Unlock()
	if !selected {
		return empty, nil
	}
	if !capable || c == nil || sid == "" {
		empty.State = "not_started"
		return empty, nil
	}
	var status struct {
		Servers []mcpServerStatus `json:"servers"`
	}
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/mcp-status", nil, &status, "", ""); err != nil {
		return plugins.ServerDetail{State: "failed", Tools: []plugins.Tool{}}, err
	}
	for _, server := range status.Servers {
		if server.Name != name {
			continue
		}
		out := plugins.ServerDetail{State: "unknown", Tools: []plugins.Tool{}}
		switch {
		case server.Status == "failed" || server.ListFailed:
			out.State = "failed"
		case server.Status == "running" && (server.Ready == nil || *server.Ready):
			out.State = "connected"
		case server.Status == "inactive":
			out.State = "not_started"
		case server.Status == "running" || server.Status == "connecting":
			out.State = "pending"
		}
		if out.State == "connected" {
			descriptions := make(map[string]string, len(server.ToolDetails))
			for _, tool := range server.ToolDetails {
				if _, exists := descriptions[tool.Name]; !exists {
					descriptions[tool.Name] = plugins.SafeDisplayDescription(tool.Description)
				}
			}
			for _, tool := range server.Tools {
				if label := plugins.SafeDisplayToolName(tool); label != "" {
					out.Tools = append(out.Tools, plugins.Tool{Name: label, Description: descriptions[tool]})
				}
			}
		}
		return out, nil
	}
	return empty, nil
}
func (s *Session) BotPluginGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return plugins.RuntimeDirectoryGeneration(s.generation, s.state.Session.SessionId)
}
func (s *Session) profileBinary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tools == nil {
		return ""
	}
	return s.tools.Command
}
func (s *Session) builtinSkillRoots() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tools == nil {
		return nil
	}
	return append([]string(nil), s.tools.BuiltinSkillRoots...)
}
