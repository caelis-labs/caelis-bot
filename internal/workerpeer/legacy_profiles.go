package workerpeer

import (
	"context"
	"errors"
	"maps"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Older callers validate opaque IDs locally. Persist the translation for the
// authenticated source at list time so preparation never enumerates models.
func (s *Server) legacyProfiles(ctx context.Context, peer string, profiles []api.ModelProfile) ([]api.ModelProfile, error) {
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
	proof, ok := ctx.Value(authenticatedGrantKey{}).(authenticatedGrant)
	grant := s.state.Grants[peer]
	if !ok || proof.Peer != peer || grant.Revoked || grant.Hash != proof.Hash {
		return nil, errors.New("peer_authorization_revoked")
	}
	prev := s.state.LegacyProfiles[peer]
	// Discovery is partial and may fail after an ID has been advertised.
	// Only loss of authorization clears a peer's previously issued IDs.
	next := make(map[string]string, len(prev)+len(aliases))
	maps.Copy(next, prev)
	maps.Copy(next, aliases)
	if maps.Equal(prev, next) {
		return out, nil
	}
	if s.state.LegacyProfiles == nil {
		s.state.LegacyProfiles = make(map[string]map[string]string)
	}
	s.state.LegacyProfiles[peer] = next
	if err := s.save(); err != nil {
		s.state.LegacyProfiles[peer] = prev
		return nil, err
	}
	return out, nil
}
