package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// Catalog inspection does not change either selection.
func (s *runtimeSetup) SetupModels(ctx context.Context, id string) ([]api.ModelOption, error) {
	ctx, cancel := context.WithTimeout(ctx, setupReadBudget)
	defer cancel()
	p, e := s.Profile(id)
	if e != nil {
		return nil, e
	}
	return s.profileModels(ctx, p)
}

// ModelSourceQuota reads optional cached quota for a single model source without
// affecting model selection or surfacing technical errors to Settings.
func (s *runtimeSetup) ModelSourceQuota(ctx context.Context, id string) (api.ModelSourceQuota, error) {
	empty := api.ModelSourceQuota{Source: id, Groups: []api.QuotaGroup{}}
	adapter, ok := s.catalogAdapters[id]
	if !ok || adapter.quota == nil || adapter.quotaIdentity == nil {
		return empty, nil
	}
	p, err := s.Profile(id)
	if err != nil || p.Runtime != id || validSetup(p) != nil {
		return empty, nil
	}
	q := s.readSourceQuota(ctx, p, adapter, adapter.quotaTimeout, false)
	if q == nil {
		return empty, nil
	}
	return *q, nil
}

func setupModelOptions(choices []api.SetupChoice) ([]api.ModelOption, bool) {
	models := make([]api.ModelOption, 0, len(choices))
	for _, choice := range choices {
		if choice.NoAuth {
			continue
		}
		if choice.Parameters == nil {
			return nil, false
		}
		models = append(models, *choice.Parameters)
	}
	return models, true
}

func (s *runtimeSetup) profileModels(ctx context.Context, p api.RuntimeSettings) ([]api.ModelOption, error) {
	state, e := s.modelCatalog(ctx, p, catalogRead)
	if e != nil {
		return nil, e
	}
	if state.State != "ready" {
		return []api.ModelOption{}, nil
	}
	models, _ := setupModelOptions(state.Models)
	return models, nil
}

func (s *runtimeSetup) SaveSelectedModel(ctx context.Context, scope, id string, v api.WorkExecutionSettings) (err error) {
	defer func() {
		if err == nil {
			return
		}
		code := "model_selection_unconfirmed"
		var blocked *api.SetupBlockedError
		if errors.As(err, &blocked) {
			code = blocked.Code
			err = &api.SetupBlockedError{Code: code, Message: "setup_blocked_" + code}
		} else {
			err = errors.New(code)
		}
		s.app.host.Diagnostics.Write(diagnosticlog.Record{Component: "runtime_selection", Code: code})
	}()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	switch scope {
	case "work":
		if id != "conversation" && !api.SupportedWorkerHarness(id) {
			return errors.New("invalid worker runtime")
		}
		if id == "conversation" {
			if v != (api.WorkExecutionSettings{}) {
				return errors.New("follow conversation requires empty model parameters")
			}
			return s.app.localWork.selectWorkerRuntime(ctx, id)
		}
		if err := s.app.localWork.saveSelectedModel(ctx, id, v); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var blocked *api.SetupBlockedError
			if !errors.As(err, &blocked) {
				blocked = &api.SetupBlockedError{Code: "worker_model_unavailable", Message: s.app.text("selectAvailableModel")}
			}
			return blocked
		}
		return nil
	case "conversation":
		return s.applySelectedModel(ctx, nil, id, v)
	default:
		return errors.New("invalid model scope")
	}
}

func (s *runtimeSetup) applySelectedModel(ctx context.Context, original *textchannel.ResidentSelection, id string, v api.WorkExecutionSettings) error {
	if v.Model == "" {
		return errors.New("select a model")
	}
	ctx, order, done := s.app.conversationSelections.begin(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := s.Profile(id)
	if err != nil {
		return err
	}
	state, err := s.modelCatalog(ctx, p, catalogRead)
	if err != nil {
		return err
	}
	options, _ := setupModelOptions(state.Models)
	if state.State == "catalog_pending" || state.State == "unavailable" {
		return &api.SetupBlockedError{Code: "worker_catalog_unavailable", Message: s.app.text("workerCatalogUnavailable")}
	}
	if id == "caelis" && strings.HasPrefix(v.Model, "acp:") && !state.ResidentACP {
		return &api.SetupBlockedError{Code: "worker_model_unavailable", Message: s.app.text("selectAvailableModel")}
	}
	if err := api.ValidateWorkExecution(v, options); err != nil {
		return err
	}
	if original != nil {
		current, err := s.app.channelSelection(ctx)
		if err != nil || current != *original || current.Runtime != id || !s.app.HasRuntimeChoice() {
			return errors.New("resident selection changed")
		}
		matches := 0
		for _, m := range options {
			if m.Model == v.Model {
				matches++
			}
		}
		if state.State != "ready" || matches != 1 {
			return errors.New("ambiguous model")
		}
	}
	if err := s.app.activateRuntimeSelection(ctx, order, p, !s.app.HasRuntimeChoice(), v); err != nil {
		return err
	}
	s.metadataMu.Lock()
	s.pending, s.fresh = "", false
	s.metadataMu.Unlock()
	return nil
}
func (s *runtimeSetup) ProfileConfiguration(ctx context.Context, id string) (api.RuntimeConfiguration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.Profile(id)
	if e != nil {
		return api.RuntimeConfiguration{}, e
	}
	if id != "caelis" {
		return api.RuntimeConfiguration{}, errors.New("provider configuration unavailable")
	}
	config, e := caelis.ReadRuntimeConfiguration(ctx, p)
	if e != nil {
		return config, e
	}
	dir, _ := providerDirectory(s.app.root, id)
	prefs, e := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), api.ExecutionSettings{})
	if e != nil {
		return config, e
	}
	work, e := s.app.localWork.savedWorkExecution("caelis")
	if e != nil {
		return config, e
	}
	for i := range config.Connections {
		for j := range config.Connections[i].Models {
			model := &config.Connections[i].Models[j]
			if model.ID == prefs.Model {
				model.Uses = append(model.Uses, "bot_conversation")
			}
			if model.ID == work.Model {
				model.Uses = append(model.Uses, "dedicated_work")
			}
		}
	}
	return config, nil
}
func (s *runtimeSetup) ChangeProfileConfiguration(ctx context.Context, id string, v api.RuntimeConfigurationChange) (api.RuntimeMutationResult, error) {
	// Only Team actions are available through the profile-scoped surface.
	switch v.Action {
	case "bind", "reset", "delete-role", "create-role", "save-set", "apply-set", "delete-set", "remove-model", "remove-profiles", "disconnect-agent":
	default:
		return api.RuntimeMutationResult{}, errors.New("unsupported profile change")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.Profile(id)
	if e != nil {
		return api.RuntimeMutationResult{}, e
	}
	if id != "caelis" {
		return api.RuntimeMutationResult{}, errors.New("team unavailable")
	}
	return s.changeProfileConfiguration(ctx, p, v)
}

func (s *runtimeSetup) RuntimeReviewMode(id string) (string, error) {
	dir, e := providerDirectory(s.app.root, id)
	if e != nil {
		return "", e
	}
	mode := "workspace-write"
	if id == "codex" {
		mode = "auto"
	}
	v, e := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), api.ExecutionSettings{ApprovalMode: mode})
	return v.ApprovalMode, e
}
func (s *runtimeSetup) EnableRuntimeAutoReview(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, e := providerDirectory(s.app.root, id)
	if e != nil {
		return e
	}
	mode := "workspace-write"
	if id == "codex" {
		mode = "auto"
	}
	if s.app.Backend.RuntimeSettings().Runtime == id {
		v, e := s.app.Backend.ExecutionSettings()
		if e != nil {
			return e
		}
		v.ApprovalMode = mode
		return s.app.Backend.SaveExecutionSettings(ctx, v)
	}
	path := filepath.Join(dir, "execution.json")
	v, e := backend.LoadExecutionSettings(path, api.ExecutionSettings{ApprovalMode: mode})
	if e != nil {
		return e
	}
	v.ApprovalMode = mode
	return localstate.Write(path, v)
}
