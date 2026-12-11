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
	listing, err := s.QueryWorkerModelProfiles(ctx, machine, api.ModelProfileQuery{})
	return listing.Profiles, err
}

func (s *Service) QueryWorkerModelProfiles(ctx context.Context, machine string, query api.ModelProfileQuery) (api.ModelProfileListing, error) {
	if query.Refresh && query.Source == "" {
		return api.ModelProfileListing{}, errors.New("choose a single model catalog source to refresh")
	}
	if machine == "" {
		if catalog, ok := s.local.(api.WorkerModelProfileQuery); ok {
			return catalog.QueryWorkerModelProfiles(ctx, "", query)
		}
		if catalog, ok := s.local.(api.WorkerModelProfileCatalog); ok && query == (api.ModelProfileQuery{}) {
			profiles, err := catalog.WorkerModelProfiles(ctx, "")
			return api.ModelProfileListing{Profiles: profiles}, err
		}
		return api.ModelProfileListing{}, profileRejected()
	}
	s.mu.Lock()
	p, ok := s.state.Profiles[machine]
	s.mu.Unlock()
	if !ok || p.View.PairingStatus != "approved" || !botProfileReady(p.View) {
		return api.ModelProfileListing{}, profileRejected()
	}
	// An empty query still signals that the caller accepts v2 profile IDs.
	request := workerpeer.Request{Action: workerpeer.ModelProfiles, ProfileQuery: &query}
	response, err := s.peerCall(ctx, p.Peer, request)
	if err != nil || !response.ProfileSupport || query.Source != "" && len(response.ProfileSources) != 1 {
		return api.ModelProfileListing{}, profileRejected()
	}
	return api.ModelProfileListing{Profiles: response.Profiles, Sources: response.ProfileSources}, nil
}
