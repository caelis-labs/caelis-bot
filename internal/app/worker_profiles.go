package app

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func profilesFor(harness string, models []api.ModelOption) []api.ModelProfile {
	label := map[string]string{"codex": "Codex", "caelis": "Caelis", "antigravity": "Antigravity"}[harness]
	out := make([]api.ModelProfile, 0, len(models))
	for _, model := range models {
		model.Profile = api.WorkerProfileID(harness, model.Model)
		name := model.Name
		if name == "" {
			name = model.Model
		}
		out = append(out, api.ModelProfile{ID: model.Profile, DisplayName: name + " (" + label + ")", Harness: harness, Model: model})
	}
	return out
}
func profileUnavailable() error {
	return &api.WorkMessageRejection{Code: "profile_unavailable", Cause: errors.New("The selected model profile is unavailable. Refresh the target environment's Worker model profiles.")}
}

func (w *localWorkers) modelsFromCatalog(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	if w.catalogModels == nil {
		return nil, errors.New("model catalog unavailable")
	}
	return w.catalogModels(ctx, runtime)
}

func (w *localWorkers) WorkerModelProfiles(ctx context.Context, _ string) ([]api.ModelProfile, error) {
	profiles := []api.ModelProfile{}
	var unavailable error
	for _, runtime := range api.WorkerHarnesses {
		models, err := w.modelsFromCatalog(ctx, runtime)
		unavailable = errors.Join(unavailable, err)
		profiles = append(profiles, profilesFor(runtime, models)...)
	}
	if len(profiles) == 0 && unavailable != nil {
		return nil, &api.WorkMessageRejection{Code: "worker_catalog_unavailable", Cause: errors.New("The model catalog is not available yet. Check the execution environment's connection or wait for its background refresh.")}
	}
	return profiles, ctx.Err()
}
func (w *localWorkers) ResolveWorkerProfile(ctx context.Context, id string) (string, api.WorkExecutionSettings, error) {
	runtime, selected, err := w.resolveWorkerProfile(ctx, id)
	return runtime, selected.execution, err
}

type boundWorkModel struct {
	execution api.WorkExecutionSettings
	option    *api.ModelOption
}

func (w *localWorkers) resolveWorkerProfile(ctx context.Context, id string) (string, boundWorkModel, error) {
	runtime := api.WorkerProfileHarness(id)
	if runtime == "" {
		return "", boundWorkModel{}, profileUnavailable()
	}
	models, err := w.modelsFromCatalog(ctx, runtime)
	if err != nil {
		return "", boundWorkModel{}, modelSelectionRejection(err)
	}
	for _, model := range models {
		if api.WorkerProfileID(runtime, model.Model) != id {
			continue
		}
		execution := api.WorkExecutionSettings{Profile: id, Model: model.Model, Effort: model.DefaultEffort}
		settings, err := w.savedWorkExecution(runtime)
		if err != nil {
			return "", boundWorkModel{}, profileUnavailable()
		}
		if settings.Model == execution.Model {
			execution.Effort, execution.ServiceTier = settings.Effort, settings.ServiceTier
		}
		if err := api.ValidateWorkExecution(execution, []api.ModelOption{model}); err != nil {
			return "", boundWorkModel{}, modelSelectionRejection(err)
		}
		return runtime, boundWorkModel{execution: execution, option: &model}, nil
	}
	return "", boundWorkModel{}, profileUnavailable()
}
