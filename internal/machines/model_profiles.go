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
	// Use a distinct action so an old peer cannot ignore the scope and
	// start full discovery. No task ID is sent to the old action router.
	request := workerpeer.Request{Action: workerpeer.ScopedModelProfiles, ProfileQuery: &query}
	response, err := s.peerCall(ctx, p.Peer, request)
	if err != nil && response.Contract == api.WorkerContract && response.Peer == p.Peer.Peer &&
		(response.Error == "invalid_worker_id" || response.Error == "worker_operation_unsupported") {
		return api.ModelProfileListing{}, api.ErrScopedModelProfilesUnsupported
	}
	if err != nil || !response.ProfileSupport || query.Source != "" && len(response.ProfileSources) != 1 {
		return api.ModelProfileListing{}, profileRejected()
	}
	return api.ModelProfileListing{Profiles: response.Profiles, Sources: response.ProfileSources}, nil
}
