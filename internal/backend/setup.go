package backend

import (
	"context"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (s *Service) ConfigureSetup(v api.SetupController) { s.setup = v }
func (s *Service) SetupOverview() api.SetupOverview {
	if s.setup == nil {
		return api.SetupOverview{}
	}
	return s.setup.Overview()
}
func (s *Service) SetupProfile(id string) (api.RuntimeSettings, error) {
	if s.setup == nil {
		return api.RuntimeSettings{}, errors.New("运行时管理不可用")
	}
	return s.setup.Profile(id)
}
func (s *Service) InspectSetup(ctx context.Context, v api.RuntimeSettings) (api.SetupState, error) {
	if s.setup == nil {
		return api.SetupState{}, errors.New("运行时管理不可用")
	}
	return s.setup.Inspect(ctx, v)
}

// InspectSavedSetup is a read-only status probe of the current saved profile.
func (s *Service) InspectSavedSetup(ctx context.Context, runtime string) (api.SetupState, error) {
	if s.setup == nil {
		return api.SetupState{}, errors.New("运行时管理不可用")
	}
	return s.setup.InspectSaved(ctx, runtime)
}

// RefreshSavedSetup re-observes only the requested saved source.
func (s *Service) RefreshSavedSetup(ctx context.Context, runtime string) (api.SetupState, error) {
	if port, ok := s.setup.(interface {
		RefreshSaved(context.Context, string) (api.SetupState, error)
	}); ok {
		return port.RefreshSaved(ctx, runtime)
	}
	return s.InspectSavedSetup(ctx, runtime)
}

func (s *Service) SetupCatalog(ctx context.Context, v api.SetupRequest) ([]api.SetupChoice, error) {
	if s.setup == nil {
		return nil, errors.New("运行时管理不可用")
	}
	return s.setup.Catalog(ctx, v)
}
func (s *Service) ApplySetup(ctx context.Context, v api.SetupRequest) (api.SetupState, error) {
	if s.setup == nil {
		return api.SetupState{}, errors.New("运行时管理不可用")
	}
	return s.setup.Apply(ctx, v)
}
func (s *Service) ActivateRuntime(ctx context.Context, v api.RuntimeSettings) error {
	if s.setup == nil {
		return errors.New("运行时管理不可用")
	}
	return s.setup.Activate(ctx, v)
}
func (s *Service) DismissSetup() error {
	if s.setup == nil {
		return nil
	}
	return s.setup.Dismiss()
}

// Freeze new conversation admission before the native host begins relaunch.
func (s *Service) PrepareRestart(guard func() error) error {
	s.admission.Lock()
	defer s.admission.Unlock()
	if s.restarting {
		return errors.New("正在重新启动")
	}
	if e := guard(); e != nil {
		return e
	}
	s.restarting = true
	return nil
}
func (s *Service) CancelRestart() { s.admission.Lock(); s.restarting = false; s.admission.Unlock() }
func (s *Service) RequireSetup(v bool) {
	s.admission.Lock()
	if s.setupRequired != v {
		s.mu.Lock()
		s.setupRequired = v
		s.presentationRevision++
		s.mu.Unlock()
	}
	s.admission.Unlock()
}

// SetupRequired reads the live admission gate without taking admission under
// application lifecycle locks. RequireSetup and CommitRuntime write under both
// admission and mu.
func SetupRequired(s *Service) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setupRequired
}

func (s *Service) SetupInstallProgress() api.SetupInstallProgress {
	if v, ok := s.setup.(interface {
		InstallProgress() api.SetupInstallProgress
	}); ok {
		return v.InstallProgress()
	}
	return api.SetupInstallProgress{}
}
func (s *Service) CancelSetupOperation() bool {
	if v, ok := s.setup.(interface{ CancelOperation() bool }); ok {
		return v.CancelOperation()
	}
	return false
}
