package caelis

import (
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const residentToolSetsCapability = "session-profile-tool-sets-v1"

// The shipped generated client tracks the bundled Core release. Extend just
// the profile envelope until that pin includes SessionProfileToolSet.
type profileWithToolSets struct {
	wire.SessionProfile
	ToolSets []string `json:"tool_sets,omitzero"`
}

type configurationWithToolSets struct {
	wire.SessionConfiguration
	Profile *profileWithToolSets `json:"profile,omitempty"`
}

// Called under step, which also serializes capability negotiation and binding.
func (s *Session) residentToolSets() []string {
	if s.retainedWorkers || s.executionMode != "workspace-write" || s.tools == nil ||
		s.tools.PublishCaelisMCP == nil || !slices.Contains(s.info.Capabilities, residentToolSetsCapability) {
		return nil
	}
	return []string{"fs", "web", "shell", "artifacts"}
}

func (s *Session) residentCreateRequest(op string, profile wire.SessionProfile) any {
	req := wire.CreateSessionRequest{OperationId: &op, Profile: &profile}
	if sets := s.residentToolSets(); sets != nil {
		return struct {
			wire.CreateSessionRequest
			Profile profileWithToolSets `json:"profile"`
		}{req, profileWithToolSets{profile, sets}}
	}
	return req
}

func (s *Session) residentToolSetsDiffer(current configurationWithToolSets) bool {
	sets := s.residentToolSets()
	return sets != nil && !slices.Equal(sets, current.Profile.ToolSets)
}

func (s *Session) applyResidentToolSets(patch map[string]any) {
	if sets := s.residentToolSets(); sets != nil {
		patch["tool_sets"] = sets
	}
}
