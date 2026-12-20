package caelis

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestCaelisConfigureCreateRenewAndRebuildSetNativeCwdInstructions(t *testing.T) {
	notebookDir := t.TempDir()

	// 1. ConfigureBotTools sets inherit.cwd_instructions=true only when bound to Notebook.
	s := New(Options{Directory: t.TempDir()})
	if err := s.ConfigureBotTools(&api.ToolConnection{}); err != nil {
		t.Fatal(err)
	}
	if s.profile.Inherit != nil {
		t.Fatalf("unbound session unexpectedly set Inherit: %+v", s.profile.Inherit)
	}
	if err := s.ConfigureBotTools(&api.ToolConnection{NotebookDirectory: notebookDir}); err != nil {
		t.Fatal(err)
	}
	if s.profile.Inherit == nil || !value(s.profile.Inherit.CwdInstructions) ||
		s.profile.Inherit.WorkspaceMemory != nil || s.profile.Inherit.Mcp != nil || s.profile.Inherit.Skills != nil {
		t.Fatalf("unexpected Caelis profile.Inherit: %+v", s.profile.Inherit)
	}

	// 2. Idle renewal from a legacy session (Inherit == nil) adopts inherit.cwd_instructions=true.
	var renewedProfile wire.SessionProfile
	renewSession := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/configuration":
			writeFixture(w, wire.SessionConfiguration{
				SessionId: "main", Revision: "1",
				Profile: &wire.SessionProfile{Execution: "workspace-write", Model: "native-model"},
			})
		case "/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn-1"), Status: pointer("completed")}})
		case "/sessions":
			var in wire.CreateSessionRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			renewedProfile = *in.Profile
			writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "committed", SessionId: pointer("renewed")})
		case "/sessions/renewed/profile":
			writeFixture(w, wire.SessionBinding{SessionId: "renewed", PrincipalId: "owner", Profile: renewedProfile})
		case "/sessions/renewed/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: "renewed", ApprovalMode: "auto-review", Reviewer: &wire.SessionReviewer{Kind: "guardian", Model: "runtime/luna"}, Status: "ready"})
		case "/sessions/renewed/state":
			writeFixture(w, wire.SessionState{SessionId: "renewed"})
		default:
			t.Errorf("unexpected renew request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	if err := renewSession.ConfigureBotTools(&api.ToolConnection{NotebookDirectory: notebookDir}); err != nil {
		t.Fatal(err)
	}
	v := renewSession.state.Views["main"]
	v.CommandCaughtUp = true
	v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer("turn-1")
	v.Turns = map[string]string{"turn-1": "completed"}
	if err := renewSession.RenewIdleConversation(t.Context(), "idle-inherit", renewSession.ConversationState()); err != nil {
		t.Fatal(err)
	}
	if renewedProfile.Inherit == nil || !value(renewedProfile.Inherit.CwdInstructions) {
		t.Fatalf("RenewIdleConversation dropped inherit.cwd_instructions: %+v", renewedProfile.Inherit)
	}

	// 3. Rebuilding a lost/archived legacy session also adopts inherit.cwd_instructions=true.
	var rebuiltProfile wire.SessionProfile
	rebuildSession := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions":
			var in wire.CreateSessionRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			rebuiltProfile = *in.Profile
			writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "committed", SessionId: pointer("rebuilt")})
		case "/sessions/rebuilt/profile":
			writeFixture(w, wire.SessionBinding{SessionId: "rebuilt", PrincipalId: "owner", Profile: rebuiltProfile})
		case "/sessions/rebuilt/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: "rebuilt", ApprovalMode: "auto-review", Reviewer: &wire.SessionReviewer{Kind: "guardian", Model: "runtime/luna"}, Status: "ready"})
		case "/sessions/rebuilt/state":
			writeFixture(w, wire.SessionState{SessionId: "rebuilt"})
		default:
			t.Errorf("unexpected rebuild request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	if err := rebuildSession.ConfigureBotTools(&api.ToolConnection{NotebookDirectory: notebookDir}); err != nil {
		t.Fatal(err)
	}
	oldBinding := wire.SessionBinding{
		SessionId:   "main",
		PrincipalId: "owner",
		Profile:     wire.SessionProfile{Execution: "workspace-write", Model: "native-model"},
	}
	rebuildSession.state.Session = oldBinding
	if _, err := rebuildSession.rebuildResident(t.Context(), rebuildSession.client, oldBinding); err != nil {
		t.Fatal(err)
	}
	if rebuiltProfile.Inherit == nil || !value(rebuiltProfile.Inherit.CwdInstructions) {
		t.Fatalf("rebuildResident dropped inherit.cwd_instructions: %+v", rebuiltProfile.Inherit)
	}

	// 4. First user prompt stays clean without manual Workspace rules prefix.
	var sentInput atomic.Value
	promptSession := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/prompt":
			var in wire.PromptRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			sentInput.Store(value(in.Input))
			writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("t1")}})
		default:
			t.Errorf("unexpected prompt request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	reads := 0
	promptSession.tools = &api.ToolConnection{
		NotebookDirectory: notebookDir,
		ReadWorkspaceRules: func() (string, error) {
			reads++
			return "# Personal Agent\nShould never be read by Caelis.\n", nil
		},
	}
	const userText = "Hello native Caelis"
	receipt, err := promptSession.Submit(t.Context(), api.Submission{ID: "first-clean-prompt", Text: userText}, nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatalf("Submit failed: %+v %v", receipt, err)
	}
	got, _ := sentInput.Load().(string)
	if got != userText || reads != 0 {
		t.Fatalf("first Caelis prompt polluted: got=%q reads=%d", got, reads)
	}
}

func TestCaelisLegacyBindingWithWorkspaceRulesReceiptLoadsWithoutBlocking(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "caelis-state")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "application.json")
	legacy := `{
  "version": 2,
  "projectionVersion": 10,
  "instanceID": "inst-1",
  "principalID": "owner",
  "session": {"session_id": "main", "principal_id": "owner", "profile": {"execution": "workspace-write", "model": "native-model"}},
  "calls": {},
  "operations": {
    "old-first-turn": {"path": "/sessions/main/prompt", "outcome": "accepted", "digest": "abc", "workspaceRules": true, "source": {"kind": "user"}},
    "dream-renew-legacy": {"path": "/sessions", "outcome": "unknown", "digest": "def", "source": {"kind": "user"}},
    "tool-renew-legacy": {"path": "/sessions", "outcome": "unknown", "digest": "ghi", "source": {"kind": "user"}}
  },
  "views": {
    "main": {"state": {"session_id": "main", "run": {"turn_id": "t1", "status": "completed"}}, "turns": {"t1": "completed"}}
  }
}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Directory: dir})
	if s.loadErr != nil {
		t.Fatalf("legacy binding failed to load: %v", s.loadErr)
	}
	s.mu.Lock()
	s.connected = true
	if s.state.Views["main"] == nil {
		s.mu.Unlock()
		t.Fatalf("legacy view missing after load: %+v", s.state.Views)
	}
	s.state.Views["main"].CommandCaughtUp = true
	head := s.conversationLocked()
	op, hasOld := s.state.Operations["old-first-turn"]
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("resave failed: %v", err)
	}
	if !hasOld || op.Outcome != "accepted" {
		t.Fatalf("legacy accepted operation lost: %+v", op)
	}
	if !head.Idle || !head.Observed || head.Session != "main" {
		t.Fatalf("legacy workspaceRules/dream receipts blocked idle state: %+v", head)
	}
	saved, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(saved), `"workspaceRules"`) {
		t.Fatalf("retired workspaceRules persisted after resave: %v %s", err, saved)
	}
}
