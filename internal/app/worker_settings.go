package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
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
	dir, _ := providerDirectory(w.root, runtime)
	v.Work, err = backend.LoadWorkExecutionSettings(filepath.Join(dir, "work-execution.json"))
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
		if err := localstate.Write(w.path, struct {
			Version int    `json:"version"`
			Runtime string `json:"runtime"`
		}{1, runtime}); err != nil {
			return v, err
		}
		w.defaultRuntime = runtime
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
	w.settingsMu.Lock()
	defer w.settingsMu.Unlock()
	w.mu.Lock()
	runtime := w.defaultRuntime
	if runtime == "conversation" {
		w.mu.Unlock()
		return api.LocalWorkerSettings{}, errors.New("select an explicit worker runtime before changing its model")
	}
	w.mu.Unlock()
	if err := w.saveModel(ctx, runtime, value); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	return w.inspect(ctx, runtime)
}
func (w *localWorkers) saveModel(ctx context.Context, runtime string, value api.WorkExecutionSettings) error {
	if value.Model != "" {
		expected := api.WorkerProfileID(runtime, value.Model)
		if value.Profile != "" && value.Profile != expected {
			return profileUnavailable()
		}
		value.Profile = expected
	} else if value.Profile != "" {
		selected, resolved, err := w.ResolveWorkerProfile(ctx, value.Profile)
		if err != nil {
			return err
		}
		if selected != runtime {
			return profileUnavailable()
		}
		resolved.Effort, resolved.ServiceTier = value.Effort, value.ServiceTier
		value = resolved
	}
	owner, err := w.settingsOwner(ctx, runtime)
	if err != nil {
		return err
	}
	dir, _ := providerDirectory(w.root, runtime)
	persist := func() error { return localstate.Write(filepath.Join(dir, "work-execution.json"), value) }
	if model, ok := owner.(interface {
		ChangeWorkExecution(context.Context, api.WorkExecutionSettings, func() error) error
	}); ok {
		err = model.ChangeWorkExecution(ctx, value, persist)
	} else if model, ok := owner.(interface {
		SetModel(context.Context, api.WorkExecutionSettings, func() error) error
	}); ok {
		err = model.SetModel(ctx, value, persist)
	} else {
		err = errors.New("worker models unavailable")
	}
	return err
}

// Save the model before committing the default Runtime. Existing tasks retain their owners.
func (w *localWorkers) saveSelectedModel(ctx context.Context, runtime string, value api.WorkExecutionSettings) error {
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return err
	}
	defer w.settingsMu.Unlock()
	if value.Model == "" && value.Profile == "" {
		return errors.New("select a worker model")
	}
	if err := w.saveModel(ctx, runtime, value); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if runtime == w.defaultRuntime && w.loadErr == nil {
		return nil
	}
	if e := localstate.Write(w.path, struct {
		Version int    `json:"version"`
		Runtime string `json:"runtime"`
	}{1, runtime}); e != nil {
		return e
	}
	w.defaultRuntime, w.loadErr = runtime, nil
	return nil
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
	dir, err := providerDirectory(w.root, runtime)
	if err != nil {
		return selection, err
	}
	selection.Work, err = backend.LoadWorkExecutionSettings(filepath.Join(dir, "work-execution.json"))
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
func (w *localWorkers) validateDefaultModel(ctx context.Context) (api.WorkExecutionSettings, error) {
	selection, err := w.selectionLocked()
	if err != nil || selection.Work.Model == "" {
		return api.WorkExecutionSettings{}, err
	}
	models, err := w.catalogModels(ctx, selection.Runtime, func(options []api.ModelOption) bool {
		return slices.ContainsFunc(options, func(m api.ModelOption) bool { return m.Model == selection.Work.Model })
	})
	if err != nil {
		return api.WorkExecutionSettings{}, err
	}
	return selection.Work, api.ValidateWorkExecution(selection.Work, models)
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
