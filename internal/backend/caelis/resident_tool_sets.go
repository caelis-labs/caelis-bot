package caelis

import (
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const (
	residentToolSetsCapability   = "session-profile-tool-sets-v1"
	computerUseToolSetCapability = "session-profile-computer-use-v1"
	// The bundled v0.90.0 schema predates this enum. Use the generated
	// constant once the released Core and protocol pin includes it.
	computerUseToolSet wire.SessionProfileToolSet = "computer_use"
)

// Called under step, which also serializes capability negotiation and binding.
func (s *Session) residentToolSets() []wire.SessionProfileToolSet {
	if s.retainedWorkers || s.executionMode != "workspace-write" || s.tools == nil ||
		s.tools.PublishCaelisMCP == nil || !slices.Contains(s.info.Capabilities, residentToolSetsCapability) {
		return nil
	}
	sets := []wire.SessionProfileToolSet{
		wire.SessionProfileToolSetFs,
		wire.SessionProfileToolSetWeb,
		wire.SessionProfileToolSetShell,
		wire.SessionProfileToolSetArtifacts,
	}
	if slices.Contains(s.info.Capabilities, computerUseToolSetCapability) {
		sets = append(sets, computerUseToolSet)
	}
	return sets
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
