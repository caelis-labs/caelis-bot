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
			for _, profile := range []*wire.SessionProfile{legacy, {}} {
				if session.residentToolSetsDiffer(profile) != (c.want != nil) {
					t.Fatal("existing profile did not converge on the negotiated selection")
				}
			}
			patch := map[string]any{}
			session.applyResidentToolSets(patch)
			sets, present := patch["tool_sets"].([]wire.SessionProfileToolSet)
			if present != (c.want != nil) || !slices.Equal(sets, c.want) {
				t.Fatalf("resident configuration patch = %v, want %v", patch, c.want)
			}
		})
	}
}
