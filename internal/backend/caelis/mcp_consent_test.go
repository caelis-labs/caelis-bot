package caelis

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func TestSourcePinMatchesPublicCoreBinding(t *testing.T) {
	server := wire.SessionMCPServer{Name: "caelis_bot", Transport: "stdio", Command: pointer("/bot"), WorkDir: pointer("/book"), Args: []string{"--bot-tools", "/book/.bot-runtime/resident-mcp-v2.json"}}
	d := api.ToolDefinition{Name: "tasks", Description: "Test", InputSchema: json.RawMessage(`{"type":"object"}`)}
	const want = "b1efb93f1ba08f730096d4a9050e4011de131703f095cedeed3c428aa23a5480"
	if got := sourcePin(server, strings.Repeat("1", 64), d); got != want {
		t.Fatalf("source hash drift %s", got)
	}
	d.InputSchema = json.RawMessage(`{"type":"object","additionalProperties":false}`)
	if sourcePin(server, strings.Repeat("1", 64), d) == want {
		t.Fatal("schema was not pinned")
	}
}

func TestResidentSourceConsentRemovedOnACPSwitch(t *testing.T) {
	for _, mode := range []string{"owned", "different-source", "changed-revision", "old-core", "no-service"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			own := wire.SessionMCPServer{Name: privateBotService, Transport: "stdio", Command: pointer(filepath.Join(root, "bot")), WorkDir: &root,
				Args: []string{"--bot-tools", filepath.Join(root, ".bot-runtime", "resident-mcp-v2.json")}}
			server := own
			if mode != "old-core" {
				server.SourceConsents = []wire.SessionMCPSourceConsent{{Tool: "tasks", SourceFingerprint: strings.Repeat("1", 64), Scope: "operations", OperationPath: new("request.type"), Operations: []string{"read"}}}
			}
			if mode == "different-source" {
				server.Command = pointer(filepath.Join(root, "another"))
			}
			var reads, writes atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/main/configuration") {
					t.Error("unexpected route", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				cfg := map[string]any{"session_id": "main", "revision": "12", "profile": map[string]any{"model": residentACPFixture, "mcp_servers": []wire.SessionMCPServer{own}}}
				if r.Method == "GET" {
					reads.Add(1)
					if writes.Load() == 0 {
						cfg["revision"] = "11"
						if mode == "changed-revision" {
							cfg["revision"] = "13"
						}
						cfg["profile"] = map[string]any{"model": "native", "mcp_servers": []wire.SessionMCPServer{server}}
					}
					writeFixture(w, cfg)
					return
				}
				writes.Add(1)
				var body struct {
					Revision string `json:"expected_configuration_revision"`
					Patch    struct {
						Model   string                  `json:"model"`
						Servers []wire.SessionMCPServer `json:"mcp_servers"`
					} `json:"patch"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Revision != "11" || body.Patch.Model != residentACPFixture {
					t.Error("lost original model switch CAS")
				}
				if mode == "owned" {
					if !reflect.DeepEqual(body.Patch.Servers, []wire.SessionMCPServer{own}) {
						t.Error("ACP inherited consent or lost the owned service")
					}
				} else if body.Patch.Servers != nil || reads.Load() != 0 {
					t.Error("changed the old model switch path")
				}
				writeFixture(w, map[string]any{"operation_id": r.Header.Get("Idempotency-Key"), "outcome": "committed", "configuration": cfg})
			})
			s.info.Capabilities = []string{mcpConsentCapability}
			s.profile.McpServers = []wire.SessionMCPServer{own}
			current := wire.SessionConfiguration{SessionId: "main", Revision: "11", Profile: &wire.SessionProfile{Model: "native", McpServers: []wire.SessionMCPServer{server}}}
			if mode == "old-core" {
				s.info.Capabilities = nil
			}
			if mode == "no-service" {
				current.Profile.McpServers = nil
			}
			err := s.updateResidentModel(t.Context(), current, api.WorkExecutionSettings{Model: residentACPFixture})
			if mode == "different-source" || mode == "changed-revision" {
				if err == nil || writes.Load() != 0 {
					t.Fatal("rewrote an unverified service")
				}
			} else if err != nil || writes.Load() != 1 {
				t.Fatal("expected one model switch", err)
			}
		})
	}
}

// The real local bridge handles only initialize and tools/list. The Control
// peer below owns temporary configuration and synthetic status and receipts.
func TestResidentSourceConsent(t *testing.T) {
	root := t.TempDir()
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	b, err := bot.Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := b.Config(exe)
	c.NotebookDirectory = filepath.Join(root, "Notebook")
	path, err := c.PublishCaelisMCP(c.NotebookDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if launch, _ := c.CaelisMCPSource(path); launch != "" {
		t.Fatal("a declaration alone granted consent")
	}
	var out bytes.Buffer
	if err := bot.RunStdioArgs([]string{path}, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
`), &out); err != nil {
		t.Fatal(err)
	}
	launch, defs := c.CaelisMCPSource(path)
	if len(launch) != 64 || len(defs) != 6 {
		t.Fatal("missing local launch or catalog")
	}
	var init struct {
		Result struct {
			ProtocolVersion string
			ServerInfo      struct{ Name, Version string }
		}
	}
	var listing struct {
		Result struct{ Tools []api.ToolDefinition }
	}
	decoder := json.NewDecoder(&out)
	if decoder.Decode(&init) != nil || decoder.Decode(&listing) != nil || init.Result.ProtocolVersion != "2025-06-18" ||
		init.Result.ServerInfo.Name != "caelis_bot" || init.Result.ServerInfo.Version != "0.1.0" || !reflect.DeepEqual(listing.Result.Tools, defs) {
		t.Fatal("trusted bridge evidence differs from the initialized MCP catalog")
	}
	owned := wire.SessionMCPServer{Name: "caelis_bot", Transport: "stdio", Command: &exe, WorkDir: &c.NotebookDirectory, Args: []string{"--bot-tools", path}}
	other := wire.SessionMCPServer{Name: "other", Transport: "stdio", Command: pointer(filepath.Join(root, "unrelated")), WorkDir: &root}
	for _, mode := range []string{
		"valid", "old-core", "manual", "acp", "plugin", "stale", "missing-freshness", "not-ready", "wrong-revision",
		"other-session", "other-principal", "retained-worker", "foreign-path", "legacy", "duplicate", "different-pin",
		"different-launch", "different-description", "legacy-tool", "missing-tool", "duplicate-tool", "conflict", "lost-receipt", "missing-readback",
	} {
		t.Run(mode, func(t *testing.T) {
			active := owned
			switch mode {
			case "foreign-path":
				active.Command = pointer(filepath.Join(root, "other"))
			case "legacy":
				active.Name = "caelis_tasks"
			}
			unrelated := other
			if mode == "valid" {
				unrelated.SourceConsents = []wire.SessionMCPSourceConsent{{Tool: "external", Scope: "tool", SourceFingerprint: strings.Repeat("a", 64)}}
			}
			cols := []wire.SessionMCPServer{unrelated, active}
			revision := "11"
			model := "fixture"
			if mode == "acp" {
				model = "acp:fixture"
			}
			config := func() any {
				return map[string]any{"session_id": "main", "revision": revision, "profile": map[string]any{"model": model, "permissions": map[string]any{"approval_mode": "auto-review"}, "mcp_servers": cols}}
			}
			var names []string
			var details []map[string]string
			observedLaunch := launch
			if mode == "different-launch" {
				observedLaunch = strings.Repeat("b", 64)
			}
			pins := map[string]string{}
			for _, def := range listing.Result.Tools {
				if mode == "legacy-tool" && def.Name == "tasks" {
					def.Name = "bot_tasks"
				}
				names = append(names, def.Name)
				pins[def.Name] = sourcePin(owned, observedLaunch, def)
				details = append(details, map[string]string{"name": def.Name, "description": def.Description, "source_fingerprint": pins[def.Name]})
			}
			if mode == "different-pin" {
				details[0]["source_fingerprint"] = strings.Repeat("a", 64)
			}
			if mode == "different-description" {
				details[0]["description"] = "other"
			}
			if mode == "missing-tool" {
				details = details[1:]
			}
			svc := map[string]any{"name": "caelis_bot", "status": "running", "ready": mode != "not-ready", "stale": mode == "stale", "tools": names, "tool_details": details}
			if mode == "missing-freshness" {
				delete(svc, "stale")
			}
			if mode == "duplicate-tool" {
				details[1] = details[0]
			}
			if mode == "plugin" {
				svc["plugin_id"] = "unrelated"
			}
			services := []any{svc}
			if mode == "duplicate" {
				services = append(services, svc)
			}
			status := map[string]any{"session_id": "main", "configuration_revision": revision, "servers": services}
			if mode == "wrong-revision" {
				status["configuration_revision"] = "10"
			}
			if mode == "other-session" {
				status["session_id"] = "different"
			}
			var requests, posts, lookups atomic.Int32
			var operation string
			s := fixtureSession(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/main/prompt") {
					if mode == "valid" && posts.Load() != 1 {
						t.Error("prompt preceded source verification")
					}
					writeFixture(w, wire.CommandResult{OperationId: "fixture-input", Outcome: "accepted"})
					return
				}
				requests.Add(1)
				switch {
				case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/main/mcp-status"):
					writeFixture(w, status)
				case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/main/configuration"):
					writeFixture(w, config())
				case req.Method == "GET" && operation != "" && strings.HasSuffix(req.URL.Path, "/operations/"+operation):
					lookups.Add(1)
					writeFixture(w, map[string]any{"operation_id": operation, "outcome": "committed", "configuration": config()})
				case req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/main/configuration"):
					posts.Add(1)
					var in struct {
						ID       string                     `json:"operation_id"`
						Revision string                     `json:"expected_configuration_revision"`
						Patch    map[string]json.RawMessage `json:"patch"`
					}
					if json.NewDecoder(req.Body).Decode(&in) != nil || in.Revision != "11" || in.ID == "" || req.Header.Get("Idempotency-Key") != in.ID || len(in.Patch) != 1 {
						t.Error("lost revision or operation identity")
					}
					operation = in.ID
					if mode == "conflict" {
						w.WriteHeader(409)
						writeFixture(w, map[string]any{"operation_id": operation, "outcome": "conflicted"})
						return
					}
					var applied []wire.SessionMCPServer
					if json.Unmarshal(in.Patch["mcp_servers"], &applied) != nil || len(applied) != 2 || !reflect.DeepEqual(applied[0], unrelated) || !sameMCPServer(applied[1], owned) {
						t.Error("changed server selection")
						return
					}
					want := map[string][]string{"tasks": {"list", "read", "stop"}, "models": {"list", "environments"}, "interactions": {"list", "read"}, "schedule": {"context", "list", "read", "inbox"}}
					for _, rule := range applied[1].SourceConsents {
						if rule.Scope != "operations" || value(rule.OperationPath) != "request.type" || !reflect.DeepEqual(want[rule.Tool], rule.Operations) || rule.SourceFingerprint != pins[rule.Tool] {
							t.Error("unexpected source consent", rule.Tool)
						}
						delete(want, rule.Tool)
					}
					if len(want) != 0 {
						t.Error("missing grants", want)
					}
					revision = "12"
					status["configuration_revision"] = revision
					if mode != "missing-readback" {
						cols = applied
					}
					if mode == "lost-receipt" {
						drop(w)
						return
					}
					writeFixture(w, map[string]any{"operation_id": operation, "outcome": "committed", "configuration": config()})
				default:
					t.Error("unexpected route", req.URL.Path)
					http.NotFound(w, req)
				}
			})
			if err := s.ConfigureBotTools(c); err != nil {
				t.Fatal(err)
			}
			if mode == "other-principal" {
				s.state.Session.PrincipalId = "other"
			}
			s.retainedWorkers = mode == "retained-worker"
			if mode != "old-core" {
				s.info.Capabilities = []string{mcpConsentCapability}
			}
			s.requireApproval = mode == "manual"
			if mode == "valid" || mode == "old-core" {
				got, err := s.submit(t.Context(), api.Submission{ID: "fixture-input", Text: "fixture"}, nil, "user")
				if err != nil || got.Outcome != "accepted" {
					t.Fatal("idle prompt did not proceed", got.Outcome, err)
				}
			} else {
				s.syncSourceConsent(t.Context(), "main")
			}
			if mode == "lost-receipt" {
				reopened := New(Options{Directory: filepath.Dir(s.path)})
				if reopened.loadErr != nil || !reopened.configurationRecoveryPendingLocked() {
					t.Fatal("lost original CAS journal at restart", reopened.loadErr)
				}
				reopened.client, reopened.connected, reopened.info = s.client, true, s.info
				if err := reopened.ConfigureBotTools(c); err != nil {
					t.Fatal(err)
				}
				s = reopened
				s.syncSourceConsent(t.Context(), "main")
				if err := s.recoverConfigurations(t.Context()); err != nil || lookups.Load() != 1 {
					t.Fatal("missing original operation lookup", err)
				}
			}
			if mode != "missing-readback" {
				s.syncSourceConsent(t.Context(), "main")
			}
			var want int32
			switch mode {
			case "valid", "conflict", "lost-receipt", "missing-readback":
				want = 1
			}
			if posts.Load() != want || (mode == "old-core" || mode == "manual") && requests.Load() != 0 {
				t.Fatalf("requests=%d writes=%d", requests.Load(), posts.Load())
			}
			if (s.confirmedSource.session == "main") != (mode == "valid" || mode == "lost-receipt") {
				t.Fatal("incorrect verified binding")
			}
		})
	}
}

func TestResidentSourceConsentKeepsConfirmedPluginSelection(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected HTTP", r.URL.Path) })
	server := wire.SessionMCPServer{Name: privateBotService, Transport: "stdio", Command: new("/bot")}
	s.profile.McpServers = []wire.SessionMCPServer{server}
	s.state.Typed["plugin-original"] = typedRecord{Path: "/sessions/main/configuration", Outcome: "committed"}
	server.SourceConsents = []wire.SessionMCPSourceConsent{{
		Tool: "tasks", Scope: "operations", OperationPath: new("request.type"),
		Operations: []string{"read"}, SourceFingerprint: strings.Repeat("a", 64),
	}}
	actual := s.profile
	actual.McpServers = []wire.SessionMCPServer{server}
	s.state.Configurations["main"] = wire.SessionConfiguration{SessionId: "main", Revision: "2", Profile: &actual}
	if !s.Snapshot().CanSend {
		t.Error("a consent-only update blocked the next prompt after plugin selection")
	}
	actual.McpServers[0].Command = new("/other")
	if s.Snapshot().CanSend {
		t.Error("a different executable bypassed plugin confirmation")
	}
}
