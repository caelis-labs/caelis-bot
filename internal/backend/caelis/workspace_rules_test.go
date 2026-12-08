package caelis

import (
	"strings"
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
