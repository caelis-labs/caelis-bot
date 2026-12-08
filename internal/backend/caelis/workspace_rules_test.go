package caelis

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestWorkspaceRulesFollowCoreSessionAndDriver(t *testing.T) {
	read := 0
	s := &Session{
		tools: &api.ToolConnection{ReadWorkspaceRules: func() (string, error) {
			read++
			return "Managed role and local rules.", nil
		}},
		state: binding{
			Configurations: map[string]wire.SessionConfiguration{
				"original": {Profile: &wire.SessionProfile{Model: "acp:antigravity:fixture"}},
				"fresh":    {Profile: &wire.SessionProfile{Model: "native-fixture"}},
			},
			Operations: map[string]journal{},
		},
	}
	check := func(sid string, expected bool) {
		t.Helper()
		result, err := s.workspaceRules(t.Context(), sid)
		if err != nil || strings.Contains(result, "Managed role and local rules.") != expected {
			t.Fatalf("rules for %s = %q, %v", sid, result, err)
		}
	}
	check("original", false)
	if read != 0 {
		t.Fatal("Core-managed Antigravity received an extra copy")
	}
	s.state.Configurations["original"].Profile.Model = "native-fixture"
	check("original", true)
	record := journal{Path: "/sessions/original/prompt", WorkspaceRules: true, Outcome: "rejected"}
	s.state.Operations["first"] = record
	check("original", true)
	for _, disposition := range []string{"unknown", "committed"} {
		record.Outcome = disposition
		s.state.Operations["first"] = record
		check("original", false)
	}
	check("fresh", true)
}

func TestMissingWorkspaceProfileDoesNotDispatchOrMarkRules(t *testing.T) {
	var validProfile atomic.Bool
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/control/v1/sessions/main/configuration" {
			t.Errorf("unexpected request while confirming profile: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		config := wire.SessionConfiguration{SessionId: "main", Revision: "1"}
		if validProfile.Load() {
			config.Profile = &wire.SessionProfile{Model: "native-fixture"}
		}
		writeFixture(w, config)
	})
	reads := 0
	s.tools = &api.ToolConnection{ReadWorkspaceRules: func() (string, error) {
		reads++
		return "Synthetic Notebook rules.", nil
	}}
	in := api.Submission{ID: "profile-unavailable", Text: "Synthetic input"}
	receipt, err := s.Submit(t.Context(), in, nil)
	if err == nil || !strings.Contains(err.Error(), "reconnect Caelis") || receipt.Outcome != "rejected" {
		t.Fatalf("missing profile returned %+v, %v", receipt, err)
	}
	if len(s.state.Operations) != 0 || len(s.state.ContextRequests) != 0 || reads != 0 {
		t.Fatal("missing profile staged input or read Notebook rules")
	}
	validProfile.Store(true)
	rules, err := s.workspaceRules(t.Context(), "main")
	if err != nil || !strings.Contains(rules, "Synthetic Notebook rules.") || reads != 1 {
		t.Fatalf("confirmed profile should leave rules eligible: %q, %v", rules, err)
	}
}
