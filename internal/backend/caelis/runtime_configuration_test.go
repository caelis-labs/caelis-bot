package caelis

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func runtimeFixtureHandshake(w http.ResponseWriter, r *http.Request) bool {
	switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
	case "/initialize":
		writeFixture(w, wire.ServerInfo{ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", StoreId: pointer("store"), InstanceId: pointer("setup-instance"), Capabilities: append(append([]string{}, required...), "model-auth-stream-v1")})
	case "/status":
		writeFixture(w, map[string]any{"configuration": map[string]string{"revision": "9007199254740993"}})
	default:
		return false
	}
	return true
}
func TestRuntimeConfigurationSelectorsAndRevision(t *testing.T) {
	var status wire.AgentBindingStatus
	raw := `{"targets":[{"id":"profile-provider","display_name":"Provider model","speed":{"choices":[{"canonical":"standard"},{"canonical":"fast"}]},"effort":{"choices":[]},"backend":{"provider":{"model_config_id":"stored-model"}}},{"id":"acp-profile","display_name":"Agent model","effort":{"choices":[]},"backend":{"acp":{"agent_id":"agent-native"}}}],"handles":[{"eligible_profile_ids":["profile-provider"],"definition":{"handle":"orbit","configurable":true},"binding":{"profile_id":"profile-provider","speed":"fast"}},{"definition":{"handle":"self","configurable":true},"binding":{"profile_id":"profile-provider"}},{"definition":{"handle":"memory","class":"system","configurable":true},"binding":{}}]}`
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatal(err)
	}
	settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer HOST_SETUP_TOKEN" {
			t.Error("settings lost user Host authority")
		}
		if runtimeFixtureHandshake(w, r) {
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/agents/binding-status":
			if r.URL.Query().Get("include") != "eligible_profile_ids" {
				t.Error("settings must explicitly request the eligibility extension")
			}
			writeFixture(w, status)
		case "/completion/slash-arguments":
			writeFixture(w, []wire.SlashArgCandidate{{Value: "provider/vendor/model", ModelConfigId: pointer("stored-model"), ModelSelection: &wire.ModelSelection{Current: pointer(true), Effort: "high", Fast: pointer(true)}}, {Value: "acp-profile"}})
		case "/agents/disconnect-candidates":
			writeFixture(w, map[string]any{"revision": "9007199254740993", "candidates": []any{map[string]string{"agent_id": "agent-native", "name": "Native Agent"}}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	view, err := ReadRuntimeConfiguration(t.Context(), settings)
	if err != nil {
		t.Fatal(err)
	}
	if view.Revision != "9007199254740993" || view.Main.Model != "provider/vendor/model" || view.Main.ServiceTier != "priority" || !view.OAuthAvailable {
		t.Fatalf("lost native revision/selection: %+v", view)
	}
	if len(view.Team.Models) != 2 || len(view.Team.Models[0].ServiceTiers) != 2 || view.Team.Models[0].ServiceTiers[1].ID != "fast" || view.Team.Models[0].ServiceTiers[1].Name != "Fast" || len(view.Team.Models[1].ServiceTiers) != 0 {
		t.Fatalf("team must project only advertised speed capabilities: %+v", view.Team.Models)
	}
	if len(view.Team.Roles) != 2 || len(view.Team.Roles[0].ModelIDs) != 1 || view.Team.Roles[0].ModelIDs[0] != "profile-provider" || view.Team.Roles[0].Selection.Model != "profile-provider" || view.Team.Roles[0].Selection.ServiceTier != "fast" || !view.Team.Roles[1].Inherited {
		t.Fatalf("team must retain native profile IDs, no writable self: %+v", view.Team)
	}
	if len(view.Connections) != 2 || view.Connections[1].ID != "agent-native" || view.Connections[1].Kind != "agent" || len(view.Connections[0].Models[0].Uses) != 2 {
		t.Fatalf("incorrect connection ownership: %+v", view.Connections)
	}
}
func TestRuntimeMutationCASAndAmbiguousEffects(t *testing.T) {
	for _, outcome := range []string{"committed", "conflicted", "drop", "wrong-receipt"} {
		t.Run(outcome, func(t *testing.T) {
			var posts atomic.Int32
			settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if runtimeFixtureHandshake(w, r) {
					return
				}
				if r.URL.Path != "/api/control/v1/agents/bind" {
					t.Errorf("unexpected %s", r.URL.Path)
					return
				}
				posts.Add(1)
				var body wire.BindAgentBindingRequest
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				op := value(body.OperationId)
				if value(body.Binding.ProfileId) != "profile/exact" || value(body.Binding.Speed) != "fast" || r.Header.Get("If-Match") != `"9007199254740993"` || r.Header.Get("Idempotency-Key") != op {
					t.Error("native selector or fencing lost")
				}
				if outcome == "drop" {
					drop(w)
					return
				}
				if outcome == "wrong-receipt" {
					op = "other-operation"
				}
				result := wire.CommandResult{OperationId: op, Outcome: wire.Outcome(outcome), Detail: pointer("private-sentinel"), Revision: pointer(wire.Uint64Decimal("9007199254740994"))}
				if outcome == "wrong-receipt" {
					result.Outcome = "committed"
				}
				if outcome == "conflicted" {
					w.WriteHeader(409)
				}
				writeFixture(w, result)
			})
			result, err := ChangeRuntimeConfiguration(t.Context(), settings, api.RuntimeConfigurationChange{Action: "bind", ID: "orbit", ExpectedRevision: "9007199254740993", Selection: api.WorkExecutionSettings{Model: "profile/exact", ServiceTier: "fast"}})
			want := outcome
			if outcome == "drop" || outcome == "wrong-receipt" {
				want = "unknown"
			}
			if err != nil || result.Outcome != want || posts.Load() != 1 || strings.Contains(result.Message, "private-sentinel") {
				t.Fatalf("receipt = %+v, %v, posts=%d", result, err, posts.Load())
			}
		})
	}
}

func TestRuntimeModelRouteDescriptionsKeepSelectorAndProfileIdentities(t *testing.T) {
	var status wire.AgentBindingStatus
	raw := `{"targets":[{"id":"direct-profile","display_name":"deepseek/deepseek-flash","effort":{"choices":[]},"backend":{"provider":{"model_config_id":"direct-id"}}},{"id":"gateway-profile","display_name":"deepseek/deepseek-flash","effort":{"choices":[]},"backend":{"provider":{"model_config_id":"gateway-id"}}}]}`
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatal(err)
	}
	candidates := []wire.SlashArgCandidate{
		{Value: "deepseek/deepseek-flash", Display: pointer("deepseek/deepseek-flash"), Detail: pointer("direct"), ModelConfigId: pointer("direct-id")},
		{Value: "magpie@local/deepseek/deepseek-flash", Display: pointer("deepseek/deepseek-flash"), Detail: pointer("magpie"), ModelConfigId: pointer("gateway-id")},
	}
	view := projectRuntimeConfiguration(status, candidates, wire.DisconnectCandidatesSnapshot{}, wire.StatusSnapshot{})
	if len(view.Connections) != 2 || view.Connections[0].Models[0].Profile != "direct-profile" || view.Connections[1].Models[0].Profile != "gateway-profile" || view.Connections[1].ID != "magpie@local" {
		t.Fatalf("different endpoints merged: %+v", view.Connections)
	}
	if len(view.Models) != 2 || view.Models[1].Model != candidates[1].Value || view.Models[1].Description != "magpie" {
		t.Fatalf("main model identity or route changed: %#v", view.Models)
	}
	if len(view.Team.Models) != 2 || view.Team.Models[0].Model != "direct-profile" || view.Team.Models[1].Model != "gateway-profile" || view.Team.Models[0].Description != "direct" || view.Team.Models[1].Description != "magpie" {
		t.Fatalf("team route projection: %#v", view.Team.Models)
	}
	if view.Team.Models[0].Name != view.Team.Models[1].Name {
		t.Fatal("route annotation changed the primary model name")
	}
}

func TestInstalledOptionsAndAtomicProfileRemoval(t *testing.T) {
	var posts atomic.Int32
	settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if runtimeFixtureHandshake(w, r) {
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/completion/slash-arguments":
			var q wire.CompletionRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || value(q.Command) != "connect-options" {
				t.Error("not a presence query")
			}
			writeFixture(w, []wire.SlashArgCandidate{{Value: "codex"}, {Value: "acp:codex:hosted"}, {Value: "acp:gemini:installed"}, {Value: "acp:custom:command"}, {Value: "acp:test:npx"}})
		case "/configuration/delete-models":
			posts.Add(1)
			var q wire.DeleteModelsRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || strings.Join(q.ProfileIds, ",") != "provider:a,acp:b" || r.Header.Get("If-Match") != `"9007199254740993"` || value(q.OperationId) == "" || r.Header.Get("Idempotency-Key") != value(q.OperationId) {
				t.Error("lost fenced profile selection")
			}
			writeFixture(w, wire.CommandResult{Outcome: "committed", OperationId: value(q.OperationId)})
		default:
			t.Errorf("unexpected operation %s", r.URL.Path)
		}
	})
	c, err := ConnectionCatalog(t.Context(), settings, "installed-agent")
	if err != nil || len(c.Choices) != 2 || c.Choices[0].ID != "codex" || c.Choices[1].ID != "gemini" {
		t.Fatalf("%v %+v", err, c)
	}
	result, err := ChangeRuntimeConfiguration(t.Context(), settings, api.RuntimeConfigurationChange{Action: "remove-profiles", Profiles: []string{"provider:a", "acp:b"}, ExpectedRevision: "9007199254740993"})
	if err != nil || result.Outcome != "committed" || posts.Load() != 1 {
		t.Fatalf("%v %+v", err, result)
	}
}
