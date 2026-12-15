package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestContextLostReceiptRecoversWithoutResending(t *testing.T) {
	var consumed atomic.Bool
	var posts atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			var in wire.PromptRequest
			json.NewDecoder(r.Body).Decode(&in)
			if !strings.Contains(value(in.Input), "handoff fixture") || !strings.HasSuffix(value(in.Input), "new topic") {
				t.Error("missing context")
			}
			drop(w)
			return
		}
		writeFixture(w, &wire.CommandResult{OperationId: "first-user", Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("turn")}})
	})
	s.tools = &api.ToolConnection{PrepareContext: func(context.Context) (api.ContextSeed, error) {
		return api.ContextSeed{Text: "[private handoff] handoff fixture\n", HandoffDigest: "original-digest"}, nil
	}, ConsumeContext: func(api.ContextSeed) error { consumed.Store(true); return nil }}
	in := api.Submission{ID: "first-user", Text: "new topic"}
	r, err := s.Submit(t.Context(), in, nil)
	if err != nil || r.Outcome != "unknown" {
		t.Fatal(r, err)
	}
	if consumed.Load() {
		t.Fatal("consumed uncertain handoff")
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	restored.client, restored.connected, restored.tools = s.client, true, s.tools
	if err = restored.recoverOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !consumed.Load() {
		t.Fatal("accepted handoff not consumed", err)
	}
	r, err = restored.Submit(t.Context(), in, nil)
	if err != nil || r.Outcome != "accepted" || posts.Load() != 1 {
		t.Fatal(r, err, posts.Load())
	}
	in.Text = "different"
	r, err = restored.Submit(t.Context(), in, nil)
	if err != nil || r.Outcome != "rejected" {
		t.Fatal("changed replay accepted", r, err)
	}
}

func TestDreamRenewalKeepsHistoryAndRebindsExistingGrant(t *testing.T) {
	for _, toolCall := range []bool{false, true} {
		name := "legacy"
		if toolCall {
			name = "terminal-tool"
		}
		t.Run(name, func(t *testing.T) {
			var creates, grants atomic.Int32
			var created wire.SessionProfile
			const version = "caelis-bot-application-v1/new-version"
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
				case "/sessions/main/configuration":
					writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: "1", Profile: &wire.SessionProfile{
						Model: "retained-model", Execution: "workspace-write",
						Permissions: &wire.SessionPermissions{Mode: pointer("read-only"), ApprovalMode: pointer("manual")},
						McpServers: []wire.SessionMCPServer{{
							Name: "notes", Transport: "stdio", Command: pointer("/fixture/mcp"),
							SourceConsents: []wire.SessionMCPSourceConsent{{Tool: "notes", Scope: "tool", SourceFingerprint: strings.Repeat("a", 64)}},
						}},
					}})
				case "/sessions":
					creates.Add(1)
					var in wire.CreateSessionRequest
					json.NewDecoder(r.Body).Decode(&in)
					if in.Profile.Version != version || in.Profile.ExecutionConfig == nil || !value(in.Profile.ExecutionConfig.Environment.Inherit) || in.Profile.Model != "retained-model" || in.Profile.Reviewer != nil || value(in.Profile.Permissions.Mode) != "read-only" || value(in.Profile.Permissions.ApprovalMode) != "auto-review" || len(in.Profile.McpServers) != 1 || in.Profile.McpServers[0].Name != "notes" {
						t.Error("handoff lost model, sandbox or Guardian assembly")
					}
					if len(in.Profile.McpServers) == 1 && len(in.Profile.McpServers[0].SourceConsents) != 0 {
						t.Error("new session inherited source consent from its predecessor")
					}
					created = *in.Profile
					writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "committed", SessionId: pointer("next")})
				case "/sessions/next/profile":
					writeFixture(w, wire.SessionBinding{SessionId: "next", PrincipalId: "owner", Profile: created})
				case "/sessions/next/reviewer-state":
					writeFixture(w, wire.SessionReviewerState{SessionId: "next", ApprovalMode: "auto-review", Reviewer: &wire.SessionReviewer{Kind: "guardian", Model: "runtime/luna"}, Status: "ready"})
				case "/sessions/next/state":
					writeFixture(w, wire.SessionState{SessionId: "next"})
				case "/sessions/next/background-grants":
					grants.Add(1)
					var in wire.CreateSessionBackgroundGrantRequest
					json.NewDecoder(r.Body).Decode(&in)
					if in.AuthorizationOperationId != "original-user" || in.Source != "schedule-source" {
						t.Error("new authority invented")
					}
					writeFixture(w, wire.CommandResult{OperationId: in.OperationId, Outcome: "committed", BackgroundGrant: &wire.SessionBackgroundGrant{Id: "new-grant", SessionId: "next", Source: in.Source, AuthorizationOperationId: in.AuthorizationOperationId}})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			s.profile.Version = version
			s.profile.ExecutionConfig = &wire.ExecutionConfig{Environment: &wire.EnvironmentConfig{Inherit: pointer(true)}}
			s.tools = &api.ToolConnection{RuntimeVersion: "new-version"}
			if toolCall {
				s.state.Calls["original-tool-call"] = callRecord{Phase: "completed", Call: wire.SessionToolCall{Name: "bot_dream", Id: "original-tool-call", SessionId: "main", TurnId: "turn"}, Receipt: &wire.SessionToolCallResult{Outcome: "succeeded"}}
			} else {
				s.state.Operations["dream"] = journal{Path: "/sessions/main/prompt", Dream: true, Scheduled: true, Outcome: "accepted", TurnID: "turn"}
			}
			v := s.state.Views["main"]
			v.CommandCaughtUp = true
			v.State.Run.Status = pointer("completed")
			v.State.Run.TurnId = pointer("turn")
			v.Turns = map[string]string{"turn": "completed"}
			v.Items = []api.Item{{ID: "old", Kind: "user", TurnKey: "user-turn", Text: "old topic"}, {ID: "recap", Kind: "assistant", TurnKey: "turn", Text: "All done."}}
			s.state.Grants["reminder"] = grantRecord{Fingerprint: "same", Grant: wire.SessionBackgroundGrant{Id: "old-grant", SessionId: "main", Source: "schedule-source", AuthorizationOperationId: "original-user"}}
			beforeGeneration := s.BotPluginGeneration()
			if toolCall {
				invocation := api.ToolInvocation{Provider: "caelis", CallID: "original-tool-call", Session: "main", Turn: "turn"}
				if session, err := s.RenewAfterTool(t.Context(), invocation); err != nil || session != "next" {
					t.Fatal(session, err)
				}
				if session, err := s.RenewAfterTool(t.Context(), invocation); err != nil || session != "next" {
					t.Fatal("duplicate terminal callback renewed twice", session, err)
				}
			} else {
				if err := s.RenewConversation(t.Context(), "dream", "main"); err != nil {
					t.Fatal(err)
				}
				if err := s.RenewConversation(t.Context(), "dream", "main"); err != nil {
					t.Fatal(err)
				}
			}
			if s.BotPluginGeneration() == beforeGeneration {
				t.Fatal("fresh application session retained the old MCP directory generation")
			}
			if s.ConversationState().RuntimeVersion != "new-version" || creates.Load() != 1 || grants.Load() != 1 || s.state.Grants["reminder"].Grant.Id != "new-grant" || len(s.Snapshot().Items) != 2 || len(s.state.Views["next"].Items) != 0 {
				t.Fatal("lost continuity")
			}
		})
	}
}

func TestDreamRenewalRejectedAndUnknownRecovery(t *testing.T) {
	for _, outcome := range []string{"rejected", "conflicted", "http-rejected", "unknown", "recovered-rejected"} {
		t.Run(outcome, func(t *testing.T) {
			var creates atomic.Int32
			op := "dream-renew-" + digest([]byte("dream"))
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
				case "/sessions/main/configuration":
					writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: "1", Profile: &wire.SessionProfile{Execution: "workspace-write"}})
				case "/sessions":
					creates.Add(1)
					if outcome == "unknown" || outcome == "recovered-rejected" {
						drop(w)
					} else if outcome == "http-rejected" {
						http.Error(w, "synthetic rejection", http.StatusBadRequest)
					} else {
						writeFixture(w, wire.CommandResult{OperationId: op, Outcome: wire.Outcome(outcome)})
					}
				case "/operations/" + op:
					recovered := wire.Outcome("unknown")
					if outcome == "recovered-rejected" {
						recovered = "rejected"
					}
					writeFixture(w, &wire.CommandResult{OperationId: op, Outcome: recovered})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			s.state.Operations["dream"] = journal{Path: "/sessions/main/prompt", Dream: true, Outcome: "accepted", TurnID: "turn"}
			v := s.state.Views["main"]
			v.CommandCaughtUp = true
			v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer("turn")
			v.Turns = map[string]string{"turn": "completed"}
			for i := range 3 {
				err := s.RenewConversation(t.Context(), "dream", "main")
				known := outcome != "unknown" && (outcome != "recovered-rejected" || i > 0)
				if err == nil || errors.Is(err, api.ErrConversationRenewalRejected) != known {
					t.Fatalf("attempt %d: rejection=%v err=%v", i, known, err)
				}
				if s.state.Session.SessionId != "main" || creates.Load() != 1 || s.Snapshot().CanSend != known {
					t.Fatal("lost source binding, repeated creation, or incorrect send gate", creates.Load(), s.Snapshot().CanSend)
				}
				// Both a known rejection and an unknown receipt survive process restart.
				restored := New(Options{Directory: filepath.Dir(s.path)})
				restored.client, restored.connected = s.client, true
				restored.state.Views["main"].CommandCaughtUp = true
				s = restored
			}
		})
	}
}

func TestConversationObservedOnlyAfterNativeCatchup(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	v := s.state.Views["main"]
	v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer("dream-turn")
	if s.ConversationState().Observed {
		t.Fatal("unrestored projection was authoritative")
	}
	v.CommandCaughtUp = true
	v.State.Run.Active, v.State.Run.Status = pointer(true), pointer("running")
	if got := s.ConversationState(); !got.Observed || got.Idle || got.TurnKey != "dream-turn" {
		t.Fatal("observed activity confused with idle", got)
	}
}

func TestDreamRenewalRejectionRequiresDurableReceipt(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) { t.Error("repeated native create") })
	s.state.Operations["dream"] = journal{Dream: true, Outcome: "accepted", TurnID: "turn"}
	s.state.Operations["dream-renew-"+digest([]byte("dream"))] = journal{Path: "/sessions", Outcome: "rejected"}
	v := s.state.Views["main"]
	v.CommandCaughtUp = true
	v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer("turn")
	s.path = filepath.Join(t.TempDir(), "blocked")
	if err := os.Mkdir(s.path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.RenewConversation(t.Context(), "dream", "main"); err == nil || errors.Is(err, api.ErrConversationRenewalRejected) {
		t.Fatal("persistence failure permitted fallback", err)
	}
}
