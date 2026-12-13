package caelis

import (
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestResidentToolSetsNegotiateComputerUse(t *testing.T) {
	original := []wire.SessionProfileToolSet{"fs", "web", "shell"}
	for _, c := range []struct {
		name   string
		caps   []string
		mode   string
		worker bool
		want   []wire.SessionProfileToolSet
	}{
		{name: "current bundled Core", mode: "workspace-write", caps: []string{"session-profile-tool-sets-v1"}, want: original},
		{name: "computer use Core", mode: "workspace-write", caps: []string{"session-profile-tool-sets-v1", "session-profile-computer-use-v1"}, want: append(slices.Clone(original), "computer_use")},
		{name: "older Core", mode: "workspace-write"},
		{name: "missing base capability", mode: "workspace-write", caps: []string{"session-profile-computer-use-v1"}},
		{name: "tools only", mode: "tools-only", caps: []string{"session-profile-tool-sets-v1", "session-profile-computer-use-v1"}},
		{name: "retained Worker", mode: "workspace-write", worker: true, caps: []string{"session-profile-tool-sets-v1", "session-profile-computer-use-v1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			session := &Session{
				executionMode: c.mode, retainedWorkers: c.worker, info: wire.ServerInfo{Capabilities: c.caps},
				tools: &api.ToolConnection{PublishCaelisMCP: func(string) (string, error) { return "", nil }},
			}
			if got := session.residentToolSets(); !slices.Equal(got, c.want) || (got == nil) != (c.want == nil) {
				t.Fatalf("resident tool sets = %v, want %v", got, c.want)
			}
			legacy := &wire.SessionProfile{ToolSets: []wire.SessionProfileToolSet{"fs", "web", "shell", "artifacts"}}
			if session.residentToolSetsDiffer(legacy) != slices.Contains(c.want, computerUseToolSet) {
				t.Fatal("only a negotiated computer-use addition should change this legacy profile")
			}
			patch := map[string]any{}
			session.applyResidentToolSets(patch, nil)
			sets, present := patch["tool_sets"].([]wire.SessionProfileToolSet)
			if present != (c.want != nil) || !slices.Equal(sets, c.want) {
				t.Fatalf("resident configuration patch = %v, want %v", patch, c.want)
			}
			for _, existing := range []*wire.SessionProfile{legacy, {}} {
				session.applyResidentToolSets(patch, existing)
				got, _ := patch["tool_sets"].([]wire.SessionProfileToolSet)
				if slices.Contains(got, wire.SessionProfileToolSetArtifacts) != (c.want != nil) {
					t.Fatal("legacy resource reader lost on rebind")
				}
			}
		})
	}
}
