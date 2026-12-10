package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
)

func catalogIdentity(profile api.RuntimeSettings) string {
	identity := []string{profile.CLIPath, profile.CaelisStore}
	switch profile.Runtime {
	case "codex":
		identity = append(identity, codex.CatalogIdentity())
	case acp.Antigravity:
		identity = append(identity, acp.AntigravityAgent(profile.CLIPath).CatalogIdentity())
	case "caelis":
		identity = append(identity, caelis.CatalogIdentity(profile))
	}
	return strings.Join(identity, "\x00")
}

func (s *runtimeSetup) invalidateModelCatalog(runtime string) {
	s.catalogs.Invalidate(runtime)
	if s.app.localWork != nil {
		s.app.localWork.catalogs.Invalidate(runtime)
	}
}

func (s *runtimeSetup) savedCatalog(ctx context.Context, profile api.RuntimeSettings, force bool, contains func(api.SetupState) bool, budget time.Duration) (api.SetupState, error) {
	return s.catalogs.Read(ctx, profile.Runtime, catalogIdentity(profile), force, contains, budget, func(ctx context.Context) (api.SetupState, error) {
		state, err := s.inspectState(ctx, profile)
		if err == nil && state.State == "unavailable" {
			// Worker discovery can use its last observation when the agent
			// cannot answer. A confirmed missing executable or login is a
			// separate authoritative state.
			err = errors.New("model catalog unavailable")
		}
		return state, err
	})
}

func (s *runtimeSetup) antigravityWorkerModels(ctx context.Context, contains func([]api.ModelOption) bool) ([]api.ModelOption, error) {
	profile, err := s.Profile(acp.Antigravity)
	if err != nil {
		return nil, err
	}
	state, err := s.savedCatalog(ctx, profile, false, func(s api.SetupState) bool {
		if contains == nil {
			return true
		}
		options, _ := setupModelOptions(s.Models)
		return contains(options)
	}, workerCatalogBudget)
	if state.State != "ready" {
		return nil, errors.Join(errors.New("Antigravity model catalog unavailable"), err)
	}
	models, _ := setupModelOptions(state.Models)
	return models, err
}

func (w *localWorkers) catalogModels(ctx context.Context, runtime string, contains func([]api.ModelOption) bool) ([]api.ModelOption, error) {
	if runtime == acp.Antigravity && w.antigravityModels != nil {
		return w.antigravityModels(ctx, contains)
	}
	var identity string
	if w.modelProfile != nil {
		profile, err := w.modelProfile(runtime)
		if err != nil {
			return nil, err
		}
		identity = catalogIdentity(profile)
	}
	models, err := w.catalogs.Read(ctx, runtime, identity, false, contains, workerCatalogBudget, func(ctx context.Context) ([]api.ModelOption, error) {
		return w.localWorkerModels(ctx, runtime)
	})
	// Some adapter results are annotated by callers. Keep the snapshot immutable.
	return slices.Clone(models), err
}

const workerCatalogBudget = 8 * time.Second
