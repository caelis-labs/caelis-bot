package caelis

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const residentACPFixture = "acp:antigravity:fixture"

func TestOlderHostRejectsExplicitResidentACPBeforeConfigurationWrites(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("selection contacted older Host: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	if err := s.ChangeExecution(t.Context(), api.ExecutionSettings{Model: residentACPFixture, ApprovalMode: "workspace-write"}, func() error {
		t.Error("unsupported selection was persisted")
		return nil
	}); !errors.Is(err, errResidentACPUnavailable) {
		t.Fatal(err)
	}
	info := wire.ServerInfo{Capabilities: []string{atomicCapabilities, residentToolSetsCapability}, DistributionVersion: pointer("0.91.1")}
	if supportsResidentACP(info) {
		t.Fatal("shipped provider-only profile was accepted")
	}
	info.DistributionVersion = pointer("0.91.2-dev.341")
	if !supportsResidentACP(info) {
		t.Fatal("candidate public Session contract was rejected")
	}
	info.Capabilities = []string{atomicCapabilities}
	if supportsResidentACP(info) {
		t.Fatal("ACP was allowed without the capability to exclude Thread tools")
	}
}

func TestLegacyResidentACPSelectionUsesIdleHandoffAndKeepsOriginalReceipt(t *testing.T) {
	const originalID = "previous-user-request"
	original := wire.SessionProfile{Version: "caelis-bot-application-v1", Model: "native", Execution: "workspace-write",
		Workspace:       &wire.SessionWorkspace{Cwd: pointer(t.TempDir())},
		Permissions:     &wire.SessionPermissions{Mode: pointer("workspace-write"), ApprovalMode: pointer("manual")},
		ExecutionConfig: &wire.ExecutionConfig{Environment: &wire.EnvironmentConfig{Inherit: pointer(true)}, Shell: &wire.ShellConfig{Login: pointer(false)}}}
	var created wire.SessionProfile
	var createID string
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/configuration":
			writeFixture(w, legacyInstructionConfiguration{
				SessionConfiguration: wire.SessionConfiguration{SessionId: "main", Revision: "1"},
				Profile:              legacyInstructionProfile{SessionProfile: &original, Instructions: "retired value from the old Host"},
			})
		case "/sessions":
			if createID != "" || r.Method != http.MethodPost {
				t.Error("duplicate or invalid migration create")
			}
			var in struct {
				OperationID string          `json:"operation_id"`
				Profile     json.RawMessage `json:"profile"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(in.Profile, &fields); err != nil || fields["instructions"] != nil {
				t.Errorf("handoff sent the retired field: %s, %v", in.Profile, err)
			}
			if err := json.Unmarshal(in.Profile, &created); err != nil {
				t.Error(err)
			}
			createID = in.OperationID
			writeFixture(w, wire.CommandResult{OperationId: createID, Outcome: "committed", SessionId: pointer("next")})
		case "/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main"})
		case "/sessions/next/state":
			writeFixture(w, wire.SessionState{SessionId: "next"})
		case "/sessions/next/profile":
			writeFixture(w, wire.SessionBinding{SessionId: "next", Profile: created, PrincipalId: "owner"})
		case "/sessions/next/configuration":
			writeFixture(w, wire.SessionConfiguration{SessionId: "next", Revision: "1", Profile: &created})
		case "/sessions/next/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: "next", ApprovalMode: "manual", Status: "manual"})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.info.Capabilities = []string{residentToolSetsCapability}
	s.client.residentACP = true
	s.profile.Version = original.Version
	s.tools = &api.ToolConnection{PublishCaelisMCP: func(string) (string, error) { return "", nil }}
	s.state.Views["main"].CommandCaughtUp = true
	s.state.Views["main"].Items = []api.Item{{ID: "original", Kind: "assistant", Text: "retained"}}
	receipt := journal{Path: "/sessions/main/prompt", Outcome: "accepted", TurnID: "original-turn"}
	s.state.Operations[originalID] = receipt
	v := api.ExecutionSettings{Model: residentACPFixture, Effort: "medium", ApprovalMode: "workspace-write"}
	saves := 0
	persist := func() error { saves++; return nil }
	for range 2 {
		if err := s.ChangeExecution(t.Context(), v, persist); err != nil {
			t.Fatal(err)
		}
	}
	if created.Model != v.Model || value(created.ReasoningEffort) != v.Effort || created.ExecutionConfig != nil ||
		value(created.Workspace.Cwd) != value(original.Workspace.Cwd) || value(created.Permissions.ApprovalMode) != "manual" ||
		slices.Contains(created.ToolSets, "collaboration") {
		t.Fatal("incorrect successor profile")
	}
	if saves != 2 || createID == "" || s.state.Session.SessionId != "next" ||
		s.state.Operations[originalID].TurnID != receipt.TurnID || len(s.Snapshot().Items) != 1 ||
		s.state.Operations[createID].Resource != "next" {
		t.Fatal("migration lost original owner, history, or receipt")
	}
}
