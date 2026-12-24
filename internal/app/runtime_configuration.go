package app

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
)

func (s *runtimeSetup) caelisProfile() (api.RuntimeSettings, error) {
	profile := s.app.Backend.RuntimeSettings()
	if profile.Runtime != "caelis" {
		return profile, errors.New(s.app.text("host.switchToCaelisFirst"))
	}
	return profile, validSetup(profile)
}
func (s *runtimeSetup) RuntimeConfiguration(ctx context.Context) (api.RuntimeConfiguration, error) {
	v, e := s.caelisProfile()
	if e != nil {
		return api.RuntimeConfiguration{}, e
	}
	return caelis.ReadRuntimeConfiguration(ctx, v)
}
func (s *runtimeSetup) ChangeRuntimeConfiguration(ctx context.Context, r api.RuntimeConfigurationChange) (api.RuntimeMutationResult, error) {
	v, e := s.caelisProfile()
	if e != nil {
		return api.RuntimeMutationResult{}, e
	}
	return s.changeProfileConfiguration(ctx, v, r)
}
func (s *runtimeSetup) changeProfileConfiguration(ctx context.Context, v api.RuntimeSettings, r api.RuntimeConfigurationChange) (api.RuntimeMutationResult, error) {
	// Destructive connection changes retain the existing Bot admission guard.
	if r.Action == "remove-profiles" || r.Action == "remove-model" || r.Action == "disconnect-agent" {
		if e := s.app.guardRuntimeChange(); e != nil {
			return api.RuntimeMutationResult{}, e
		}
		dir, _ := providerDirectory(s.app.root, "caelis")
		prefs, err := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), api.ExecutionSettings{})
		if err != nil {
			return api.RuntimeMutationResult{}, err
		}
		worker, err := s.app.localWork.savedWorkExecution("caelis")
		if err != nil {
			return api.RuntimeMutationResult{}, err
		}
		configuration, err := caelis.ReadRuntimeConfiguration(ctx, v)
		if err != nil {
			return api.RuntimeMutationResult{}, err
		}
		blocked, err := removalUsesPreferences(configuration, r, prefs, worker)
		if err != nil {
			return api.RuntimeMutationResult{Outcome: "conflicted", Message: s.app.text("host.profileListChanged")}, nil
		}
		if blocked {
			return api.RuntimeMutationResult{}, errors.New(s.app.text("host.changeBotModelBeforeDisconnect"))
		}
	}
	defer s.invalidateNative("caelis")
	return caelis.ChangeRuntimeConfiguration(ctx, v, r)
}
func (s *runtimeSetup) connectionProfile(settings *api.RuntimeSettings) (api.RuntimeSettings, error) {
	if settings == nil {
		return s.caelisProfile()
	}
	if settings.Runtime != "caelis" {
		return api.RuntimeSettings{}, errors.New(s.app.text("host.connectionRequiresCaelis"))
	}
	return *settings, validSetup(*settings)
}
func (s *runtimeSetup) RuntimeConnectionCatalog(ctx context.Context, kind string, settings *api.RuntimeSettings) (api.RuntimeConnectionCatalog, error) {
	v, e := s.connectionProfile(settings)
	if e != nil {
		return api.RuntimeConnectionCatalog{}, e
	}
	return caelis.ConnectionCatalog(ctx, v, kind)
}
func (s *runtimeSetup) StartRuntimeConnection(ctx context.Context, r api.RuntimeConnectionInput) (api.RuntimeFlow, error) {
	s.mu.Lock()
	s.prepared = nil
	s.mu.Unlock()
	v, e := s.connectionProfile(r.Settings)
	if e != nil {
		return api.RuntimeFlow{}, e
	}
	return s.connectionResult(s.connections.Start(ctx, v, r))
}
func (s *runtimeSetup) AdvanceRuntimeConnection(ctx context.Context, r api.RuntimeFlowAction) (api.RuntimeFlow, error) {
	s.mu.Lock()
	s.prepared = nil
	s.mu.Unlock()
	// A flow pins the explicitly chosen Host, including setup before activation.
	return s.connectionResult(s.connections.Advance(ctx, r))
}
func (s *runtimeSetup) WaitRuntimeConnection(ctx context.Context, id string, after int) (api.RuntimeFlow, error) {
	return s.connectionResult(s.connections.Wait(ctx, id, after))
}

// A fast operation may return its terminal receipt without a Wait.
func (s *runtimeSetup) connectionResult(v api.RuntimeFlow, err error) (api.RuntimeFlow, error) {
	if v.Stage == "complete" {
		s.invalidateNative("caelis")
	}
	return v, err
}
func (s *runtimeSetup) CancelRuntimeConnection(ctx context.Context, id string) error {
	return s.connections.Cancel(ctx, id)
}

func removalUsesPreferences(configuration api.RuntimeConfiguration, r api.RuntimeConfigurationChange, prefs api.ExecutionSettings, worker api.WorkExecutionSettings) (bool, error) {
	harness, selector := api.WorkerProfileTarget(worker.Profile)
	used := func(id string) bool {
		return id != "" && (id == prefs.Model || id == worker.Model || id == worker.Profile || harness == "caelis" && id == selector)
	}
	targets := map[string]bool{}
	if r.Action == "remove-profiles" {
		if len(r.Profiles) == 0 || configuration.Revision != r.ExpectedRevision {
			return false, errors.New("invalid model selection")
		}
		for _, id := range r.Profiles {
			if id == "" || targets[id] {
				return false, errors.New("invalid model selection")
			}
			targets[id] = true
		}
	}
	for _, group := range configuration.Connections {
		for _, model := range group.Models {
			match := targets[model.Profile] || r.Action == "remove-model" && model.ID == r.ID || r.Action == "disconnect-agent" && group.Kind == "agent" && group.ID == r.ID
			delete(targets, model.Profile)
			if match && (used(model.ID) || used(model.Profile)) {
				return true, nil
			}
		}
	}
	if len(targets) > 0 {
		return false, errors.New("unknown model profile")
	}
	return false, nil
}
