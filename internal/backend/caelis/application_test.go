package caelis

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestConfigurationLostResponseKeepsExactReceiptAndExplicitClear(t *testing.T) {
	var posts atomic.Int32
	receipt := wire.SessionConfiguration{SessionId: "main", Revision: "2", Profile: &wire.SessionProfile{ReasoningEffort: pointer("")}}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			var body map[string]json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&body)
			var patch map[string]json.RawMessage
			_ = json.Unmarshal(body["patch"], &patch)
			if string(patch["tools"]) != "[]" || string(patch["native_tools"]) != "[]" || string(patch["reasoning_effort"]) != `""` {
				t.Error("explicit clear omitted")
			}
			drop(w)
			return
		}
		if strings.Contains(r.URL.Path, "/operations/") {
			writeFixture(w, wire.CommandResult{OperationId: "lost-update", Outcome: "committed", Configuration: &receipt})
			return
		}
		latest := receipt
		latest.Revision = "3"
		latest.Profile.ReasoningEffort = pointer("high")
		writeFixture(w, latest)
	})
	patch := map[string]any{"reasoning_effort": "", "tools": []any{}, "native_tools": []string{}}
	if _, e := s.UpdateConfiguration(t.Context(), "lost-update", "1", patch); e == nil {
		t.Fatal("lost response should remain uncertain")
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	restored.client = s.client
	out, e := restored.UpdateConfiguration(t.Context(), "lost-update", "1", patch)
	if e != nil || out.Revision != "2" || posts.Load() != 1 || restored.state.Configurations["main"].Revision != "3" {
		t.Fatal("receipt replay/desired state corrupted", out, e)
	}
	if len(restored.state.Typed["lost-update"].Body) != 0 || restored.state.Typed["lost-update"].Digest == "" {
		t.Fatal("confirmed intent retained payload or lost fingerprint")
	}
	if _, e = restored.UpdateConfiguration(t.Context(), "lost-update", "1", map[string]any{"reasoning_effort": "low"}); e == nil {
		t.Fatal("changed retry accepted")
	}
}
func TestUnknownApplicationPromptIsReadNotRedispatched(t *testing.T) {
	var posts atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			drop(w)
			return
		}
		writeFixture(w, &wire.CommandResult{OperationId: "original", Outcome: "accepted"})
	})
	in := api.Submission{ID: "original", Text: "synthetic message"}
	receipt, e := s.Submit(t.Context(), in, nil)
	if e != nil || receipt.Outcome != "unknown" {
		t.Fatal(receipt, e)
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	restored.client = s.client
	restored.connected = true
	for range 2 {
		r, e := restored.Submit(t.Context(), in, nil)
		if e != nil || r.Outcome != "unknown" {
			t.Fatal(r, e)
		}
	}
	if e = restored.recoverOperations(t.Context()); e != nil {
		t.Fatal(e)
	}
	r, e := restored.Submit(t.Context(), in, nil)
	if e != nil || r.Outcome != "accepted" || posts.Load() != 1 {
		t.Fatal("unknown prompt replayed", r, e)
	}
}
func TestResourceDigestMismatchNeverReturnsBytes(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		writeFixture(w, wire.SessionResourceContent{Data: "eA==", Resource: wire.SessionResource{Id: "r", SessionId: "main", Size: 1, Sha256: "wrong"}})
	})
	b, _, e := s.readResource(t.Context(), "main", "r", "")
	if e == nil || b != nil {
		t.Fatal("unverified bytes exposed")
	}
}
func TestNativeArtifactProjectionAcceptsToolContentUnion(t *testing.T) {
	v := &view{State: wire.SessionState{SessionId: "main"}}
	descriptor := map[string]any{"resource": wire.SessionResource{Id: "artifact", SessionId: "main", Name: "../private/result.txt"}}
	project := func(name string, output any) {
		raw, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call_update", "name": name,
			"toolCallId": "call", "status": "completed", "rawOutput": output})
		update := json.RawMessage(raw)
		applyEnvelope(v, wire.Envelope{TurnId: pointer("turn"), Update: &update})
	}
	project("ReadResource", descriptor)
	project("PublishArtifact", map[string]any{"resource": wire.SessionResource{Id: "other-resource", SessionId: "other-session", Name: "private.txt"}})
	project("PublishArtifact", map[string]string{"result": "malformed legacy text"})
	for _, item := range v.Items {
		if len(item.Artifacts) != 0 {
			t.Fatal("non-publication or wrong-owner resource reached the transcript", item)
		}
	}
	project("PublishArtifact", descriptor)
	project("PublishArtifact", descriptor)
	result, _ := json.Marshal(map[string]any{"resource": wire.SessionResource{Id: "legacy", SessionId: "main", Name: "../private/legacy.sql"}})
	project("PublishArtifact", map[string]string{"result": string(result)})
	want := []api.Artifact{{ID: "resource:main:artifact", Name: "result.txt"}, {ID: "resource:main:legacy", Name: "legacy.sql"}}
	var projected []api.Artifact
	for _, item := range v.Items {
		if len(item.Artifacts) > 0 && item.TurnKey != "turn" {
			t.Fatalf("artifact lost its native turn: %+v", item)
		}
		projected = append(projected, item.Artifacts...)
	}
	if !slices.Equal(projected, want) {
		t.Fatalf("invalid projected resources: %+v", projected)
	}
}

func TestWorkerStartRecoversLostCreateAndPromptWithoutRedispatch(t *testing.T) {
	var creates, prompts, grants atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/control/v1")
		switch {
		case r.Method == "POST" && path == "/sessions":
			creates.Add(1)
			var in wire.CreateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			if value(in.Model) != "fixture-model" || value(in.ReasoningEffort) != "high" || !value(in.FastMode) {
				t.Error("worker lost independent model")
			}
			drop(w)
		case r.Method == "POST" && strings.HasSuffix(path, "/prompt"):
			prompts.Add(1)
			drop(w)
		case r.Method == "POST" && strings.HasSuffix(path, "/background-grants"):
			grants.Add(1)
			var in wire.CreateSessionBackgroundGrantRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			writeFixture(w, wire.SessionBackgroundGrant{Id: "grant", SessionId: "worker", Source: in.Source, AuthorizationOperationId: in.AuthorizationOperationId})
		case strings.Contains(path, "/operations/"):
			op := filepath.Base(path)
			writeFixture(w, &wire.CommandResult{OperationId: op, Outcome: "accepted", SessionId: pointer("worker")})
		case path == "/sessions/worker/state":
			writeFixture(w, wire.SessionState{SessionId: "worker"})
		case r.Method == http.MethodGet && path == "/sessions/worker/configuration":
			// Optional title metadata is missing on this recovery fixture.
			http.NotFound(w, r)
		default:
			t.Error("unexpected worker recovery route", r.Method, path)
			w.WriteHeader(404)
		}
	})
	s.workExecution = api.WorkExecutionSettings{Model: "fixture-model", Effort: "high", ServiceTier: "priority"}
	s.state.PrincipalID = "owner"
	s.state.Configurations["main"] = wire.SessionConfiguration{Profile: &wire.SessionProfile{Model: "bot-luna", Execution: "workspace-write"}}
	ctx := context.WithValue(t.Context(), workOwnerKey{}, s)
	_, _ = s.StartWork(ctx, api.WorkStart{ID: "job", TaskStart: api.TaskStart{RequestID: "request", Title: "Fixture", Prompt: "synthetic"}, Workspace: t.TempDir()})
	for range 2 {
		restored := New(Options{Directory: filepath.Dir(s.path), WorkExecution: api.WorkExecutionSettings{Model: "changed-setting"}})
		if pending := restored.state.Workers["job"].Start; pending != nil && pending.Profile.Model != "fixture-model" {
			t.Fatal("restart changed pending work model")
		}
		restored.client = s.client
		s = restored
		if e := s.recoverOperations(t.Context()); e != nil {
			t.Fatal(e)
		}
		_, _ = s.advanceWorker(t.Context(), s.state.Workers["job"])
	}
	worker := s.state.Workers["job"]
	if creates.Load() != 1 || prompts.Load() != 1 || grants.Load() != 0 || worker.Binding.SessionId != "worker" || worker.Start != nil || worker.Task.Outcome != "accepted" {
		t.Fatal("worker recovery lost identity or repeated dispatch", creates.Load(), prompts.Load(), grants.Load(), worker)
	}
}

// Older Hosts can still return this retired field. Keep it at the JSON
// fixture boundary so the current generated client decodes it as an extension.
type legacyInstructionProfile struct {
	*wire.SessionProfile
	Instructions string `json:"instructions"`
}

type legacyInstructionConfiguration struct {
	wire.SessionConfiguration
	Profile legacyInstructionProfile `json:"profile"`
}

func TestResidentCreateAndReconnectOmitRetiredInstructions(t *testing.T) {
	const sid = "new-resident"
	var saved wire.SessionProfile
	historical := legacyInstructionProfile{SessionProfile: &saved, Instructions: "legacy profile value"}
	revision := wire.Uint64Decimal("1")
	creates, rebinds := 0, 0
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions":
			creates++
			var request struct {
				OperationID string          `json:"operation_id"`
				Profile     json.RawMessage `json:"profile"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(request.Profile, &fields); err != nil || fields["instructions"] != nil {
				t.Errorf("create sent the retired field: %s, %v", request.Profile, err)
			}
			if err := json.Unmarshal(request.Profile, &saved); err != nil {
				t.Error(err)
			}
			writeFixture(w, wire.CommandResult{OperationId: request.OperationID, Outcome: "committed", SessionId: pointer(sid)})
		case "/sessions/" + sid + "/profile":
			writeFixture(w, struct {
				wire.SessionBinding
				Profile legacyInstructionProfile `json:"profile"`
			}{SessionBinding: wire.SessionBinding{SessionId: sid, PrincipalId: "owner"}, Profile: historical})
		case "/sessions/" + sid + "/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: sid, ApprovalMode: "manual", Status: "manual"})
		case "/sessions/" + sid + "/configuration":
			if r.Method == http.MethodGet {
				writeFixture(w, legacyInstructionConfiguration{
					SessionConfiguration: wire.SessionConfiguration{SessionId: sid, Revision: revision},
					Profile:              historical,
				})
				return
			}
			rebinds++
			var request struct {
				OperationID string                     `json:"operation_id"`
				Patch       map[string]json.RawMessage `json:"patch"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Patch["instructions"] != nil {
				t.Errorf("rebind sent the retired field: %v", err)
			}
			if err := json.Unmarshal(request.Patch["skill_roots"], &saved.SkillRoots); err != nil {
				t.Error(err)
			}
			revision = "2"
			writeFixture(w, wire.CommandResult{OperationId: request.OperationID, Outcome: "committed",
				Configuration: &wire.SessionConfiguration{SessionId: sid, Revision: revision, Profile: &saved}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.state.Session = wire.SessionBinding{}
	s.requireApproval = true
	s.execution.Model = "fixture-model"
	tools := &api.ToolConnection{Instructions: "another adapter's guidance"}
	if err := s.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ensureSession(t.Context(), s.client); err != nil {
			t.Fatal(err)
		}
	}
	if creates != 1 || rebinds != 0 {
		t.Fatalf("historical value churned the binding: creates=%d rebinds=%d", creates, rebinds)
	}
	tools.BuiltinSkillRoots = []string{t.TempDir()}
	if err := s.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ensureSession(t.Context(), s.client); err != nil {
			t.Fatal(err)
		}
	}
	if creates != 1 || rebinds != 0 || s.state.Session.SessionId != sid || !slices.Equal(s.profile.SkillRoots, tools.BuiltinSkillRoots) {
		t.Fatalf("reconnect implicitly rebound capability configuration: creates=%d rebinds=%d", creates, rebinds)
	}
}

func TestLegacyCallbackCatalogSessionRetiresAndMigratesOnce(t *testing.T) {
	const sid = "legacy-resident"
	root := t.TempDir()
	revision := wire.Uint64Decimal("1")
	active := true
	legacyTools := []wire.SessionToolDefinition{{
		Name: "bot_schedule", Description: "legacy",
		InputSchema: wire.JSONObject{"type": "object", "properties": map[string]any{}},
	}}
	saved := wire.SessionProfile{Execution: "workspace-write", Model: "fixture-model", Tools: legacyTools}
	cancels, rebinds := 0, 0
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/" + sid + "/profile":
			writeFixture(w, wire.SessionBinding{SessionId: sid, PrincipalId: "owner", Profile: saved})
		case "/sessions/" + sid + "/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: sid, ApprovalMode: "manual", Status: "manual"})
		case "/sessions/" + sid + "/state":
			writeFixture(w, wire.SessionState{
				SessionId: sid,
				Run:       wire.RunState{Active: pointer(active), HandleId: pointer("h1"), RunId: pointer("r1"), TurnId: pointer("t1")},
			})
		case "/sessions/" + sid + "/cancel":
			cancels++
			var req wire.CancelRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if req.Target.TurnId != "t1" {
				t.Errorf("cancelled unexpected turn: %+v", req.Target)
			}
			active = false
			writeFixture(w, wire.CommandResult{OperationId: value(req.OperationId), Outcome: "committed"})
		case "/sessions/" + sid + "/configuration":
			if r.Method == http.MethodGet {
				writeFixture(w, wire.SessionConfiguration{SessionId: sid, Revision: revision, Profile: &saved})
				return
			}
			rebinds++
			var req struct {
				OperationID string                     `json:"operation_id"`
				Patch       map[string]json.RawMessage `json:"patch"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if string(req.Patch["tools"]) != "[]" {
				t.Errorf("legacy migration did not clear tools: %s", req.Patch["tools"])
			}
			if err := json.Unmarshal(req.Patch["mcp_servers"], &saved.McpServers); err != nil {
				t.Error(err)
			}
			if raw, ok := req.Patch["tool_sets"]; ok {
				if err := json.Unmarshal(raw, &saved.ToolSets); err != nil {
					t.Error(err)
				}
			}
			saved.Tools = nil
			revision = "2"
			writeFixture(w, wire.CommandResult{
				OperationId:   req.OperationID,
				Outcome:       "committed",
				Configuration: &wire.SessionConfiguration{SessionId: sid, Revision: revision, Profile: &saved},
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.state.Session = wire.SessionBinding{SessionId: sid, PrincipalId: "owner", Profile: saved}
	s.execution.Model = "fixture-model"
	tools := &api.ToolConnection{
		NotebookDirectory: root,
		Command:           "bot-fixture",
		Args:              []string{"--bot-tools"},
		PublishCaelisMCP:  func(dir string) (string, error) { return filepath.Join(dir, "resident-mcp-v2.json"), nil },
	}
	if err := s.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	if s.profile.Inherit == nil || !value(s.profile.Inherit.CwdInstructions) {
		t.Fatalf("expected inherit.cwd_instructions=true on current Bot profile: %+v", s.profile.Inherit)
	}
	for range 2 {
		if err := s.ensureSession(t.Context(), s.client); err != nil {
			t.Fatal(err)
		}
	}
	if cancels != 1 || rebinds != 1 || len(saved.Tools) != 0 || !hasNativeTaskMCP(&saved) {
		t.Fatalf("unexpected legacy migration result: cancels=%d rebinds=%d tools=%d mcp=%+v", cancels, rebinds, len(saved.Tools), saved.McpServers)
	}
}
