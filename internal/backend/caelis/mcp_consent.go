package caelis

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// Optional public contract from Core #412, a83aee414c192b29208325481ad95a469cd9aa05.
// Keep the shipped runtime and generated wire pinned together until a unified
// release includes these additive fields.
const mcpConsentCapability = "session-mcp-source-consent-v1"

type sourceConsent struct {
	Tool        string   `json:"tool"`
	Fingerprint string   `json:"source_fingerprint"`
	Scope       string   `json:"scope"`
	Path        string   `json:"operation_path,omitempty"`
	Operations  []string `json:"operations,omitempty"`
}

type consentServer struct {
	wire.SessionMCPServer
	Rules []sourceConsent `json:"source_consents,omitempty"`
}

type sourceStatus struct {
	wire.SessionMCPServerStatus
	Details []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Fingerprint string `json:"source_fingerprint"`
	} `json:"tool_details"`
}

// This is a positive list of exact multiplexed operations. Even a new branch
// on a trusted tool needs independent review. The task owner fences stop again.
func consentOperations(name string) []string {
	switch name {
	case "tasks":
		return []string{"list", "read", "stop"}
	case "models":
		return []string{"list", "environments"}
	case "interactions":
		return []string{"list", "read"}
	case "schedule":
		return []string{"context", "list", "read", "inbox"}
	}
	return nil
}

// Reproduce the exact JSON hash inputs of #412's application stdio binding.
// Field order and the SDK's decoded schema are significant. No input to this
// hash comes from mcp-status. An incompatible hash format keeps native review.
func sourcePin(server wire.SessionMCPServer, launch string, def api.ToolDefinition) string {
	var schema map[string]any
	if json.Unmarshal(def.InputSchema, &schema) != nil || schema == nil {
		return ""
	}
	var source struct {
		Server struct {
			PluginID                 string
			ReplaySourceIDs          []string
			Name, Transport, Command string
			Args                     []string
			Env                      map[string]string
			WorkDir, URL             string
			Headers                  map[string]string
			DataDir                  string
			CleanEnvironment         bool
		}
		LaunchIdentity string
		Implementation struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		ProtocolVersion string
		Tool            struct {
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
			Name        string         `json:"name"`
		}
	}
	source.Server.PluginID = "application"
	source.Server.Name, source.Server.Transport = server.Name, server.Transport
	source.Server.Command, source.Server.Args, source.Server.WorkDir = value(server.Command), server.Args, value(server.WorkDir)
	source.LaunchIdentity = launch
	source.Implementation.Name, source.Implementation.Version = privateBotService, "0.1.0"
	source.ProtocolVersion = "2025-06-18"
	source.Tool.Description, source.Tool.InputSchema, source.Tool.Name = def.Description, schema, def.Name
	raw, err := json.Marshal(source)
	if err != nil {
		return ""
	}
	return digest(raw)
}

func verifiedConsent(server wire.SessionMCPServer, launch string, catalog []api.ToolDefinition, status sourceStatus) []sourceConsent {
	if status.Name != privateBotService || status.PluginId != nil || status.Status != "running" || !value(status.Ready) ||
		status.Stale == nil || *status.Stale || value(status.Refreshing) || value(status.RefreshFailed) || value(status.Warning) != "" ||
		len(status.Tools) != len(catalog) || len(status.Details) != len(catalog) {
		return nil
	}
	listed := make(map[string]bool, len(status.Tools))
	for _, name := range status.Tools {
		listed[name] = true
	}
	expected := make(map[string]api.ToolDefinition, len(catalog))
	for _, d := range catalog {
		if !listed[d.Name] {
			return nil
		}
		expected[d.Name] = d
	}
	var rules []sourceConsent
	for _, detail := range status.Details {
		d, ok := expected[detail.Name]
		if !ok || detail.Description != d.Description || detail.Fingerprint == "" || detail.Fingerprint != sourcePin(server, launch, d) {
			return nil
		}
		delete(expected, d.Name)
		if ops := consentOperations(d.Name); len(ops) > 0 {
			rules = append(rules, sourceConsent{Tool: d.Name, Fingerprint: detail.Fingerprint, Scope: "operations", Path: "request.type", Operations: ops})
		}
	}
	return rules
}

// The generated release type deliberately ignores additive fields. Decode the
// complete server selection separately and refuse to rewrite unknown fields.
func consentConfiguration(ctx context.Context, c *client, sid string) (wire.SessionConfiguration, []consentServer, error) {
	var cfg wire.SessionConfiguration
	var body json.RawMessage
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/configuration", nil, &body, "", ""); err != nil {
		return cfg, nil, err
	}
	var extra struct {
		Profile struct {
			Servers json.RawMessage `json:"mcp_servers"`
		} `json:"profile"`
	}
	if json.Unmarshal(body, &cfg) != nil || cfg.SessionId != sid || cfg.Revision == "" || cfg.Profile == nil || json.Unmarshal(body, &extra) != nil {
		return cfg, nil, errors.New("unverified resident configuration")
	}
	var servers []consentServer
	decoder := json.NewDecoder(bytes.NewReader(extra.Profile.Servers))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&servers); err != nil {
		return cfg, nil, err
	}
	return cfg, servers, nil
}

// Called under step, only at an idle resident admission. Status never starts
// MCP. A cold or unavailable source simply retains normal review for this turn.
func (s *Session) syncSourceConsent(parent context.Context, sid string) {
	s.mu.Lock()
	tools, c := s.tools, s.client
	cached := s.state.Configurations[sid].Revision
	eligible := !s.closed && s.connected && !s.retainedWorkers && !s.requireApproval &&
		sid != "" && sid == s.state.Session.SessionId && s.state.PrincipalID != "" && s.state.Session.PrincipalId == s.state.PrincipalID &&
		slices.Contains(s.info.Capabilities, mcpConsentCapability) && !s.configurationRecoveryPendingLocked()
	s.mu.Unlock()
	if !eligible || c == nil || tools == nil || tools.CaelisMCPSource == nil || tools.PublishCaelisMCP == nil {
		return
	}
	root := tools.NotebookDirectory
	exe, err := os.Executable()
	if err != nil || tools.Command != exe || !filepath.IsAbs(exe) || !filepath.IsAbs(root) || !slices.Equal(tools.Args, []string{"--bot-tools"}) {
		return
	}
	path := filepath.Join(root, ".bot-runtime", "resident-mcp-v2.json")
	launch, catalog := tools.CaelisMCPSource(path)
	if b, e := hex.DecodeString(launch); e != nil || len(b) != 32 || len(catalog) == 0 {
		return
	}
	if cached != "" && s.confirmedSource == (consentBinding{sid, cached, launch}) {
		return
	}
	owned := wire.SessionMCPServer{Name: privateBotService, Transport: "stdio", Command: &exe, WorkDir: &root, Args: []string{"--bot-tools", path}}
	if !slices.ContainsFunc(s.profile.McpServers, func(v wire.SessionMCPServer) bool { return sameMCPServer(v, owned) }) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	cfg, servers, err := consentConfiguration(ctx, c, sid)
	if err != nil || cfg.Profile.Model == "" || isACPSelector(cfg.Profile.Model) || len(cfg.Profile.Tools) != 0 || cfg.Profile.Permissions == nil || value(cfg.Profile.Permissions.ApprovalMode) != "auto-review" {
		return
	}
	index := -1
	for i, v := range servers {
		if v.Name == "caelis_tasks" || v.Name == "caelis_schedule" {
			return
		}
		if v.Name == privateBotService {
			if index >= 0 || !sameMCPServer(owned, v.SessionMCPServer) {
				return
			}
			index = i
		}
	}
	if index < 0 {
		return
	}
	var status struct {
		SessionID string             `json:"session_id"`
		Revision  wire.Uint64Decimal `json:"configuration_revision"`
		Servers   []sourceStatus     `json:"servers"`
		Warning   string             `json:"warning"`
	}
	if c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/mcp-status", nil, &status, "", "") != nil || status.SessionID != sid || status.Revision != cfg.Revision || status.Warning != "" {
		return
	}
	var source *sourceStatus
	for i := range status.Servers {
		if status.Servers[i].Name == privateBotService {
			if source != nil {
				return
			}
			source = &status.Servers[i]
		}
	}
	if source == nil {
		return
	}
	rules := verifiedConsent(owned, launch, catalog, *source)
	if len(rules) == 0 {
		return
	}
	if reflect.DeepEqual(servers[index].Rules, rules) {
		s.confirmedSource = consentBinding{sid, cfg.Revision, launch}
		return
	}
	servers[index].Rules = rules
	patch := map[string]any{"mcp_servers": servers}
	intent, _ := json.Marshal([]any{sid, cfg.Revision, patch})
	op := "source-consent-" + digest(intent)
	// Journal and recover this exact CAS. A consent-only patch must not also
	// change the native tool set selector or any other profile settings.
	body := map[string]any{"operation_id": op, "expected_configuration_revision": cfg.Revision, "patch": patch}
	var committed wire.SessionConfiguration
	if err := s.typedMutation(ctx, op, "/sessions/"+idPath(sid)+"/configuration", body, &committed); err != nil {
		return
	}
	actual, applied, err := consentConfiguration(ctx, c, sid)
	if err != nil || s.acceptConfiguration(sid, actual) != nil || actual.Revision != committed.Revision || !reflect.DeepEqual(applied, servers) {
		return
	}
	s.confirmedSource = consentBinding{sid, actual.Revision, launch}
}

type consentBinding struct {
	session  string
	revision wire.Uint64Decimal
	launch   string
}
