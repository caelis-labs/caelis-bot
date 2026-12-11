package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

func (w *localWorkers) settingsOwner(ctx context.Context, runtime string) (api.WorkRuntime, error) {
	w.mu.Lock()
	if runtime == w.switching && runtime != w.active {
		w.mu.Unlock()
		return nil, errors.New("worker observer handoff in progress")
	}
	if runtime == w.active {
		owner := w.resident
		w.mu.Unlock()
		if native, ok := owner.(retainedWorker); ok {
			if err := connectWorkerOwner(ctx, native); err != nil {
				return nil, err
			}
		}
		return owner, nil
	}
	owner := w.owners[runtime]
	if owner == nil {
		var err error
		owner, err = w.open(runtime)
		if err != nil {
			w.mu.Unlock()
			return nil, err
		}
		w.owners[runtime] = owner
	}
	w.mu.Unlock()
	if err := connectWorkerOwner(ctx, owner); err != nil {
		return nil, err
	}
	return owner, nil
}
func (w *localWorkers) inspect(ctx context.Context, runtime string) (api.LocalWorkerSettings, error) {
	v := api.LocalWorkerSettings{Runtime: runtime, Models: []api.ModelOption{}}
	if !api.SupportedWorkerHarness(runtime) {
		return v, errors.New("unsupported_runtime")
	}
	owner, err := w.settingsOwner(ctx, runtime)
	if err != nil {
		return v, err
	}
	catalog, ok := owner.(interface {
		RuntimeDefault(context.Context) (api.WorkExecutionSettings, error)
	})
	if !ok {
		return v, errors.New("worker models unavailable")
	}
	v.Models, err = workerModels(ctx, owner)
	if err != nil {
		return v, &workerModelCatalogError{err}
	}
	v.Work, err = w.savedWorkExecution(runtime)
	if err != nil {
		return v, &workerSettingsLoadError{err}
	}
	if d, e := catalog.RuntimeDefault(ctx); e == nil {
		v.RuntimeDefault = &d
	}
	for i := range v.Models {
		v.Models[i].Profile = api.WorkerProfileID(runtime, v.Models[i].Model)
	}
	v.Ready = len(v.Models) > 0
	if s, ok := owner.(api.Engine); ok {
		v.Ready = v.Ready && s.Snapshot().Connection == "ready"
	} else if err = owner.WorkAdmission(ctx); err != nil {
		v.Ready = false
	}
	return v, nil
}
func (w *localWorkers) InspectLocalWorker(ctx context.Context, runtime string) (api.LocalWorkerSettings, error) {
	w.settingsMu.Lock()
	defer w.settingsMu.Unlock()
	w.mu.Lock()
	current := w.defaultRuntime
	w.mu.Unlock()
	if runtime == "" {
		runtime = current
	}
	inspectionRuntime := runtime
	if runtime == "conversation" {
		w.mu.Lock()
		inspectionRuntime = w.active
		w.mu.Unlock()
	}
	v, err := w.inspect(ctx, inspectionRuntime)
	if runtime == "conversation" {
		v.Runtime = runtime
		v.Work = api.WorkExecutionSettings{}
	}
	if err != nil {
		return v, err
	}
	if runtime != current {
		if !v.Ready {
			return v, errors.New("worker_not_ready")
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if err := w.persistSelectionLocked(runtime, w.choices); err != nil {
			return v, err
		}
	}
	return v, nil
}

// Pairing inspects the configured local Worker. It neither selects a different
// runtime/model nor creates a separate, empty foreign execution owner.
func (w *localWorkers) workerReadiness(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return err
	}
	defer w.settingsMu.Unlock()
	w.mu.Lock()
	runtime, active, resident, loadErr := w.defaultRuntime, w.active, w.resident, w.loadErr
	w.mu.Unlock()
	if loadErr != nil {
		return readinessProblem("worker_configuration_invalid", loadErr)
	}
	selected := runtime
	if selected == "conversation" {
		selected = active
	}
	if selected == active {
		if code := workerConnectionIssue(resident); code != "" {
			return readinessProblem(code, nil)
		}
	}
	v, err := w.inspect(ctx, selected)
	if err != nil {
		code := api.WorkerReadinessCode(err)
		if ctx.Err() != nil {
			code = api.WorkerReadinessCode(ctx.Err())
		}
		if code == "" {
			w.mu.Lock()
			owner := w.owners[selected]
			w.mu.Unlock()
			code = workerConnectionIssue(owner)
		}
		var settings *workerSettingsLoadError
		var catalog *workerModelCatalogError
		if code == "" && errors.As(err, &catalog) {
			code = "worker_model_catalog_unavailable"
		}
		if errors.As(err, &settings) {
			code = "worker_configuration_invalid"
		}
		if code == "" {
			code = "worker_runtime_unavailable"
		}
		return readinessProblem(code, err)
	}
	if !v.Ready {
		if len(v.Models) == 0 {
			return readinessProblem("worker_model_required", nil)
		}
		return readinessProblem("worker_runtime_unavailable", nil)
	}
	execution := v.Work
	if runtime == "conversation" {
		provider, ok := resident.(interface {
			ConversationExecution(context.Context) (api.WorkExecutionSettings, error)
		})
		if !ok {
			return readinessProblem("worker_runtime_incompatible", nil)
		}
		execution, err = provider.ConversationExecution(ctx)
		if err != nil {
			code := api.WorkerReadinessCode(err)
			if code == "" {
				code = "worker_runtime_unavailable"
			}
			return readinessProblem(code, err)
		}
	} else if execution.Model == "" && v.RuntimeDefault != nil {
		execution = *v.RuntimeDefault
	}
	if err := api.ValidateWorkExecution(execution, v.Models); err != nil {
		code := api.WorkerReadinessCode(err)
		if code == "" {
			code = "worker_configuration_invalid"
		}
		return readinessProblem(code, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.defaultRuntime != runtime || w.active != active {
		return readinessProblem("worker_configuration_changed", nil)
	}
	return nil
}

type workerSettingsLoadError struct{ error }

func (e *workerSettingsLoadError) Unwrap() error { return e.error }

type workerModelCatalogError struct{ error }

func (e *workerModelCatalogError) Unwrap() error { return e.error }

func readinessProblem(code string, cause error) error {
	return errors.Join(&api.SetupBlockedError{Code: code, Message: code}, cause)
}
func workerConnectionIssue(owner any) string {
	p, ok := owner.(interface{ Snapshot() api.Snapshot })
	if !ok {
		return ""
	}
	v := p.Snapshot()
	if v.Connection == "" || v.Connection == "ready" {
		return ""
	}
	switch v.ConnectionIssue {
	case "authentication":
		return "worker_login_required"
	case "runtime_missing":
		return "worker_runtime_missing"
	case "runtime_protocol":
		return "worker_runtime_incompatible"
	default:
		return "worker_runtime_unavailable"
	}
}
func (w *localWorkers) SaveLocalWorkerModel(ctx context.Context, value api.WorkExecutionSettings) (api.LocalWorkerSettings, error) {
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	defer w.settingsMu.Unlock()
	runtime := w.DefaultRuntime()
	if runtime == "conversation" {
		return api.LocalWorkerSettings{}, errors.New("select an explicit worker runtime before changing its model")
	}
	if value == (api.WorkExecutionSettings{}) {
		if err := w.persistModelChoice(runtime, value); err != nil {
			return api.LocalWorkerSettings{}, err
		}
	} else if err := w.saveSelectedModelLocked(ctx, runtime, value); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	selection, err := w.selectionLocked()
	selection.Models, _ = w.modelsFromCatalog(ctx, runtime)
	for i := range selection.Models {
		selection.Models[i].Profile = api.WorkerProfileID(runtime, selection.Models[i].Model)
	}
	selection.Ready = len(selection.Models) > 0
	return selection, err
}

func (w *localWorkers) saveSelectedModel(ctx context.Context, runtime string, value api.WorkExecutionSettings) error {
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return err
	}
	defer w.settingsMu.Unlock()
	return w.saveSelectedModelLocked(ctx, runtime, value)
}

func (w *localWorkers) saveSelectedModelLocked(ctx context.Context, runtime string, value api.WorkExecutionSettings) error {
	if value.Model == "" && value.Profile != "" {
		selected, resolved, err := w.ResolveWorkerProfile(ctx, value.Profile)
		if err != nil {
			return err
		}
		if selected != runtime {
			return profileUnavailable()
		}
		value.Model = resolved.Model
	}
	expected := api.WorkerProfileID(runtime, value.Model)
	if value.Model == "" || value.Profile != "" && value.Profile != expected {
		return profileUnavailable()
	}
	value.Profile = expected
	models, err := w.modelsFromCatalog(ctx, runtime)
	if err != nil {
		return err
	}
	if err := api.ValidateWorkExecution(value, models); err != nil {
		return err
	}
	return w.persistModelChoice(runtime, value)
}

func (w *localWorkers) persistModelChoice(runtime string, value api.WorkExecutionSettings) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	choices := make(map[string]api.WorkExecutionSettings, len(w.choices)+1)
	maps.Copy(choices, w.choices)
	choices[runtime] = value
	if err := w.persistSelectionLocked(runtime, choices); err != nil {
		return &api.SetupBlockedError{Code: "worker_selection_persistence_failed", Message: "Could not save the Worker model settings. Check that the Bot data directory is writable."}
	}
	return nil
}

func (w *localWorkers) savedWorkExecution(runtime string) (api.WorkExecutionSettings, error) {
	w.mu.Lock()
	v, ok := w.choices[runtime]
	w.mu.Unlock()
	if ok {
		return v, nil
	}
	dir, err := providerDirectory(w.root, runtime)
	if err != nil {
		return v, err
	}
	return backend.LoadWorkExecutionSettings(filepath.Join(dir, "work-execution.json"))
}

// LocalWorkerSelection reads the saved choice even when its Runtime is offline.
func (w *localWorkers) LocalWorkerSelection() (api.LocalWorkerSettings, error) {
	w.settingsMu.Lock()
	defer w.settingsMu.Unlock()
	return w.selectionLocked()
}

// Read the configured provider without probing it or modifying preferences.
func (w *localWorkers) selectionLocked() (api.LocalWorkerSettings, error) {
	w.mu.Lock()
	runtime, loadErr := w.defaultRuntime, w.loadErr
	w.mu.Unlock()
	selection := api.LocalWorkerSettings{Runtime: runtime, Models: []api.ModelOption{}}
	if loadErr != nil || runtime == "conversation" {
		return selection, loadErr
	}
	var err error
	selection.Work, err = w.savedWorkExecution(runtime)
	if selection.Work.Profile == "" && selection.Work.Model != "" {
		selection.Work.Profile = api.WorkerProfileID(runtime, selection.Work.Model)
	}
	if selection.Work.Profile != "" && selection.Work.Profile != api.WorkerProfileID(runtime, selection.Work.Model) {
		return selection, profileUnavailable()
	}
	return selection, err
}

// Validate the explicit model before binding a task. A legacy provider-only
// choice still uses that provider's native default.
func (w *localWorkers) validateDefaultModel(ctx context.Context) (boundWorkModel, error) {
	selection, err := w.selectionLocked()
	if err != nil || selection.Work.Model == "" {
		return boundWorkModel{}, err
	}
	models, err := w.modelsFromCatalog(ctx, selection.Runtime)
	if err == nil {
		err = api.ValidateWorkExecution(selection.Work, models)
	}
	if err != nil {
		return boundWorkModel{}, modelSelectionRejection(err)
	}
	i := slices.IndexFunc(models, func(m api.ModelOption) bool { return m.Model == selection.Work.Model })
	return boundWorkModel{execution: selection.Work, option: &models[i]}, nil
}

func modelSelectionRejection(err error) error {
	if err == nil {
		return nil
	}
	var problem *api.SetupBlockedError
	if errors.As(err, &problem) {
		return &api.WorkMessageRejection{Code: problem.Code, Cause: problem}
	}
	return profileUnavailable()
}

// A native Worker catalog can differ from an already configured conversation.
func workerModels(ctx context.Context, owner api.WorkRuntime) ([]api.ModelOption, error) {
	if catalog, ok := owner.(interface {
		WorkerModels(context.Context) ([]api.ModelOption, error)
	}); ok {
		return catalog.WorkerModels(ctx)
	}
	if catalog, ok := owner.(interface {
		Models(context.Context) ([]api.ModelOption, error)
	}); ok {
		return catalog.Models(ctx)
	}
	return nil, errors.New("worker models unavailable")
}
