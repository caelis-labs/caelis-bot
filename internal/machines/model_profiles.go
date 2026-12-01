package machines

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

func profileRejected() error {
	return &api.WorkMessageRejection{Code: "profile_unavailable", Cause: errors.New("The target could not verify the profile. Check the target catalog and update the peer if it does not support profiles.")}
}

func (s *Service) WorkerModelProfiles(ctx context.Context, machine string) ([]api.ModelProfile, error) {
	if machine == "" {
		if catalog, ok := s.local.(api.WorkerModelProfileCatalog); ok {
			return catalog.WorkerModelProfiles(ctx, "")
		}
		return nil, profileRejected()
	}
	s.mu.Lock()
	p, ok := s.state.Profiles[machine]
	s.mu.Unlock()
	if !ok || p.View.PairingStatus != "approved" || !botProfileReady(p.View) {
		return nil, profileRejected()
	}
	response, err := s.peerCall(ctx, p.Peer, workerpeer.Request{Action: workerpeer.ModelProfiles})
	if err != nil || !response.ProfileSupport {
		return nil, profileRejected()
	}
	return response.Profiles, nil
}
