package workerpeer

import (
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type profileHarnessKey struct{}

func (s *Server) ConfigureModelProfiles(port interface {
	api.WorkerModelProfileCatalog
	api.WorkerProfileResolver
}) {
	s.profiles = port
}
func profileUnavailable() error {
	return &api.WorkMessageRejection{Code: "profile_unavailable", Cause: errors.New("The requested model profile is unavailable on this Worker host.")}
}
func (s *Server) savePreparedProfile(peer, id string, execution api.WorkExecutionSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, ok := s.state.Profiles[peer][id]; ok {
		if prior != execution {
			return profileUnavailable()
		}
		return nil
	}
	if !s.state.Preparations[peer][id] {
		return profileUnavailable()
	}
	if s.state.Profiles[peer] == nil {
		s.state.Profiles[peer] = map[string]api.WorkExecutionSettings{}
	}
	s.state.Profiles[peer][id] = execution
	if err := s.save(); err != nil {
		delete(s.state.Profiles[peer], id)
		return err
	}
	return nil
}
