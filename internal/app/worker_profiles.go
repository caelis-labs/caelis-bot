package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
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
func (w *localWorkers) profiles(ctx context.Context, runtime string) ([]api.ModelProfile, error) {
	models, err := w.localWorkerModels(ctx, runtime)
	return profilesFor(runtime, models), err
}

func (w *localWorkers) localWorkerModels(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	if runtime == "codex" && w.codexModels != nil {
		return w.codexModels(ctx)
	}
	owner, err := w.settingsOwner(ctx, runtime)
	if err != nil {
		return nil, err
	}
	return workerModels(ctx, owner)
}
func (w *localWorkers) WorkerModelProfiles(ctx context.Context, _ string) ([]api.ModelProfile, error) {
	var results [len(api.WorkerHarnesses)][]api.ModelProfile
	var calls sync.WaitGroup
	for i, runtime := range api.WorkerHarnesses {
		calls.Go(func() {
			probe, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			results[i], _ = w.profiles(probe, runtime)
		})
	}
	calls.Wait()
	out := []api.ModelProfile{}
	for _, profiles := range results {
		out = append(out, profiles...)
	}
	return out, ctx.Err()
}
func (w *localWorkers) ResolveWorkerProfile(ctx context.Context, id string) (string, api.WorkExecutionSettings, error) {
	runtime := api.WorkerProfileHarness(id)
	if runtime == "" {
		return "", api.WorkExecutionSettings{}, profileUnavailable()
	}
	profiles, err := w.profiles(ctx, runtime)
	if err != nil {
		return "", api.WorkExecutionSettings{}, profileUnavailable()
	}
	for _, p := range profiles {
		if p.ID != id {
			continue
		}
		execution := api.WorkExecutionSettings{Profile: id, Model: p.Model.Model, Effort: p.Model.DefaultEffort}
		dir, _ := providerDirectory(w.root, runtime)
		settings, err := backend.LoadWorkExecutionSettings(filepath.Join(dir, "work-execution.json"))
		if err != nil {
			return "", api.WorkExecutionSettings{}, profileUnavailable()
		}
		if settings.Model == execution.Model {
			execution.Effort, execution.ServiceTier = settings.Effort, settings.ServiceTier
		}
		if err := api.ValidateWorkExecution(execution, []api.ModelOption{p.Model}); err != nil {
			return "", api.WorkExecutionSettings{}, profileUnavailable()
		}
		return runtime, execution, nil
	}
	return "", api.WorkExecutionSettings{}, profileUnavailable()
}
