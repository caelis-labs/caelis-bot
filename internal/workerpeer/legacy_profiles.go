package workerpeer

import (
	"maps"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Older callers validate opaque IDs locally. Persist the translation for the
// authenticated source at list time so preparation never enumerates models.
func (s *Server) legacyProfiles(peer string, profiles []api.ModelProfile) ([]api.ModelProfile, error) {
	aliases := make(map[string]string, len(profiles))
	out := make([]api.ModelProfile, 0, len(profiles))
	for _, profile := range profiles {
		if !api.SupportedWorkerHarness(profile.Harness) || !api.WorkerProfileMatches(profile.ID, profile.Harness, profile.Model.Model) {
			continue
		}
		old := api.LegacyWorkerProfileID(profile.Harness, profile.Model.Model)
		if old != profile.ID {
			aliases[old] = profile.ID
		}
		profile.ID, profile.Model.Profile = old, old
		out = append(out, profile)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.state.LegacyProfiles[peer]
	if maps.Equal(prev, aliases) {
		return out, nil
	}
	if s.state.LegacyProfiles == nil {
		s.state.LegacyProfiles = make(map[string]map[string]string)
	}
	s.state.LegacyProfiles[peer] = aliases
	if err := s.save(); err != nil {
		s.state.LegacyProfiles[peer] = prev
		return nil, err
	}
	return out, nil
}
