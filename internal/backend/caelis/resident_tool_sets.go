package caelis

import (
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const residentToolSetsCapability = "session-profile-tool-sets-v1"

// Called under step, which also serializes capability negotiation and binding.
func (s *Session) residentToolSets() []wire.SessionProfileToolSet {
	if s.retainedWorkers || s.executionMode != "workspace-write" || s.tools == nil ||
		s.tools.PublishCaelisMCP == nil || !slices.Contains(s.info.Capabilities, residentToolSetsCapability) {
		return nil
	}
	return []wire.SessionProfileToolSet{
		wire.SessionProfileToolSetFs,
		wire.SessionProfileToolSetWeb,
		wire.SessionProfileToolSetShell,
		wire.SessionProfileToolSetArtifacts,
	}
}

func (s *Session) residentToolSetsDiffer(current *wire.SessionProfile) bool {
	sets := s.residentToolSets()
	return sets != nil && !slices.Equal(sets, current.ToolSets)
}

func (s *Session) applyResidentToolSets(patch map[string]any) {
	if sets := s.residentToolSets(); sets != nil {
		patch["tool_sets"] = sets
	}
}
