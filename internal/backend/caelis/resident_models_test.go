package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	if supportsResidentACP(info) {
		t.Fatal("unverified pre-release profile was accepted")
	}
	info.DistributionVersion = pointer("dev")
	info.Capabilities = append(info.Capabilities, sessionAssemblyCapability)
	if !supportsResidentACP(info) {
		t.Fatal("capability-complete source build was rejected")
	}
	info.Capabilities = []string{atomicCapabilities}
	if supportsResidentACP(info) {
		t.Fatal("ACP was allowed without the capability to exclude Thread tools")
	}
}

func TestLegacyResidentACPSelectionUsesIdleHandoffAndKeepsOriginalReceipt(t *testing.T) {
	for _, scenario := range []string{"ready", "cold", "lost_response", "previously_deferred"} {
		t.Run(scenario, func(t *testing.T) { testLegacyResidentACPSelection(t, scenario) })
	}
}

func testLegacyResidentACPSelection(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	const originalID = "previous-user-request"
	original := wire.SessionProfile{Version: "caelis-bot-application-v1", Model: "native", Execution: "workspace-write",
		Workspace:       &wire.SessionWorkspace{Cwd: pointer(t.TempDir())},
		Permissions:     &wire.SessionPermissions{Mode: pointer("workspace-write"), ApprovalMode: pointer("manual")},
		ExecutionConfig: &wire.ExecutionConfig{Environment: &wire.EnvironmentConfig{Inherit: pointer(true)}, Shell: &wire.ShellConfig{Login: pointer(false)}}}
	var created wire.SessionProfile
	var createID string
	var creates, receiptReads atomic.Int32
	var receiptVisible atomic.Bool
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/configuration":
			writeFixture(w, legacyInstructionConfiguration{
				SessionConfiguration: wire.SessionConfiguration{SessionId: "main", Revision: "1"},
				Profile:              legacyInstructionProfile{SessionProfile: &original, Instructions: "retired value from the old Host"},
			})
		case "/sessions":
			if creates.Add(1) != 1 || r.Method != http.MethodPost {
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
			if scenario == "lost_response" {
				drop(w)
				return
			}
			writeFixture(w, wire.CommandResult{OperationId: createID, Outcome: "committed", SessionId: pointer("next")})
		case "/operations/" + createID:
			receiptReads.Add(1)
			if !receiptVisible.Load() {
				http.NotFound(w, r)
				return
			}
			writeFixture(w, wire.CommandResult{OperationId: createID, Outcome: "committed", SessionId: pointer("next")})
		case "/sessions/main/reconnect", "/sessions/next/reconnect":
			sid := strings.Split(r.URL.Path, "/")[5]
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(kind string, frame any) {
				data, _ := json.Marshal(frame)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
			}
			send("caelis.control.bootstrap", wire.SessionState{SessionId: sid, ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
			send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
			w.(http.Flusher).Flush()
			<-r.Context().Done()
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
	s.state.Views["main"].CommandCaughtUp = scenario != "cold"
	s.state.Views["main"].Items = []api.Item{{ID: "original", Kind: "assistant", Text: "retained"}}
	receipt := journal{Path: "/sessions/main/prompt", Outcome: "accepted", TurnID: "original-turn"}
	s.state.Operations[originalID] = receipt
	v := api.ExecutionSettings{Model: residentACPFixture, Effort: "medium", ApprovalMode: "workspace-write"}
	saves := 0
	persist := func() error { saves++; return nil }
	if scenario == "cold" {
		s.ctx = ctx
		refreshed := make(chan error, 1)
		go func() {
			select {
			case <-ctx.Done():
				refreshed <- ctx.Err()
			case <-s.wake:
				// This is the poll loop's ownership order, followed by the real
				// reconnect parser and its sync checkpoint.
				s.step.Lock()
				refreshed <- s.refreshMain(ctx, s.client, "main")
				s.step.Unlock()
			}
		}()
		if err := s.ChangeExecution(ctx, v, persist); err != nil {
			t.Fatal("cold selection failed before feed sync", err)
		}
		if err := <-refreshed; err != nil {
			t.Fatal(err)
		}
		saves--
	}
	if scenario == "lost_response" {
		for range 2 {
			if err := s.ChangeExecution(ctx, v, persist); !errors.Is(err, api.ErrConversationRenewalUnknown) {
				t.Fatalf("expected the original unresolved receipt, got %v", err)
			}
		}
		if saves != 0 || s.state.Session.SessionId != "main" || s.state.Operations[createID].RenewalDeferred {
			t.Fatal("explicit selection was persisted or deferred")
		}
		restarted := New(Options{Directory: filepath.Dir(s.path)})
		restarted.client, restarted.info, restarted.connected = s.client, s.info, true
		restarted.profile, restarted.tools = s.profile, s.tools
		restarted.state.Views["main"].CommandCaughtUp = true
		s = restarted
		receiptVisible.Store(true)
	}
	if scenario == "previously_deferred" {
		intent, _ := json.Marshal(struct {
			Session, Turn, Revision string
			Model                   api.ExecutionSettings
		}{"main", "", "1", v})
		createID = "idle-renew-" + digest([]byte("acp-"+digest(intent)))
		created = original
		created.Model, created.ReasoningEffort, created.ExecutionConfig = v.Model, &v.Effort, nil
		created.ToolSets = s.residentToolSets()
		s.state.Operations[createID] = journal{Path: "/sessions", Outcome: "unknown", RenewalDeferred: true}
		receiptVisible.Store(true)
	}
	for range 2 {
		if err := s.ChangeExecution(ctx, v, persist); err != nil {
			t.Fatal(err)
		}
	}
	if created.Model != v.Model || value(created.ReasoningEffort) != v.Effort || created.ExecutionConfig != nil ||
		value(created.Workspace.Cwd) != value(original.Workspace.Cwd) || value(created.Permissions.ApprovalMode) != "manual" ||
		slices.Contains(created.ToolSets, "collaboration") {
		t.Fatal("incorrect successor profile")
	}
	wantCreates := int32(1)
	if scenario == "previously_deferred" {
		wantCreates = 0
	}
	if creates.Load() != wantCreates || (scenario == "lost_response" || scenario == "previously_deferred") && receiptReads.Load() == 0 {
		t.Fatal("did not reconcile the original create", creates.Load(), receiptReads.Load())
	}
	if saves != 2 || createID == "" || s.state.Session.SessionId != "next" ||
		s.state.Operations[originalID].TurnID != receipt.TurnID || len(s.Snapshot().Items) != 1 ||
		s.state.Operations[createID].Resource != "next" {
		t.Fatal("migration lost original owner, history, or receipt")
	}
}

func TestUnsupportedSavedResidentACPCanExplicitlyReturnToNative(t *testing.T) {
	profile := wire.SessionProfile{Model: residentACPFixture, Execution: "workspace-write"}
	revision := wire.Uint64Decimal("1")
	var patches atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/profile":
			writeFixture(w, wire.SessionBinding{SessionId: "main", PrincipalId: "owner", Profile: profile})
		case "/sessions/main/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: "main", ApprovalMode: "manual", Status: "manual"})
		case "/sessions/main/configuration":
			if r.Method == http.MethodPost {
				patches.Add(1)
				var request struct {
					ID       string         `json:"operation_id"`
					Revision string         `json:"expected_configuration_revision"`
					Patch    map[string]any `json:"patch"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Revision != "1" ||
					request.Patch["model"] != "native" || request.Patch["reasoning_effort"] != "low" {
					t.Errorf("unexpected native recovery request: %+v, %v", request, err)
				}
				profile.Model, profile.ReasoningEffort, revision = "native", pointer("low"), "2"
				writeFixture(w, wire.CommandResult{OperationId: request.ID, Outcome: "committed",
					Configuration: &wire.SessionConfiguration{SessionId: "main", Revision: revision, Profile: &profile}})
				return
			}
			writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: revision, Profile: &profile})
		default:
			t.Errorf("unexpected attachment request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.state.Views["main"].Items = []api.Item{{Kind: "user", Text: "original history"}}
	if err := s.ensureSession(t.Context(), s.client); !errors.Is(err, errResidentACPUnavailable) || patches.Load() != 0 {
		t.Fatal("automatic attachment changed an unsupported selection", err)
	}
	explicit := api.WorkExecutionSettings{Model: "native", Effort: "low"}
	if err := s.ensureSession(t.Context(), s.client, explicit); err != nil {
		t.Fatal(err)
	}
	persisted := false
	settings := explicit.Execution()
	settings.ApprovalMode = "workspace-write"
	if err := s.ChangeExecution(t.Context(), settings, func() error { persisted = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !persisted || patches.Load() != 1 || s.state.Session.SessionId != "main" ||
		len(s.state.Views["main"].Items) != 1 {
		t.Fatal("native selection duplicated a write or lost the original binding")
	}
}
