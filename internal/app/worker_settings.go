package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"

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
	if w.catalogDefault != nil {
		v.Models, err = w.modelsFromCatalog(ctx, runtime)
	} else {
		v.Models, err = workerModels(ctx, owner)
	}
	if err != nil {
		return v, &workerModelCatalogError{err}
	}
	v.Work, err = w.savedWorkExecution(runtime)
	if err != nil {
		return v, &workerSettingsLoadError{err}
	}
	if w.catalogDefault != nil {
		v.RuntimeDefault = w.catalogDefault(ctx, runtime, v.Models)
	} else if defaults, ok := owner.(interface {
		RuntimeDefault(context.Context) (api.WorkExecutionSettings, error)
	}); ok {
		if model, err := defaults.RuntimeDefault(ctx); err == nil {
			v.RuntimeDefault = &model
		}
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
	ctx, order, done := w.beginWorkerSelection(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	w.mu.Lock()
	current, active := w.defaultRuntime, w.active
	w.mu.Unlock()
	if runtime == "" {
		runtime = current
	}
	source := runtime
	if source == "conversation" {
		source = active
	}
	v := api.LocalWorkerSettings{Runtime: runtime, Models: []api.ModelOption{}}
	if w.catalogModels == nil {
		inspected, err := w.inspect(ctx, source)
		if err != nil {
			return inspected, err
		}
		v = inspected
		v.Runtime = runtime
	} else {
		models, err := w.modelsFromCatalog(ctx, source)
		if err != nil {
			return v, err
		}
		v.Models, v.Ready = models, len(models) > 0
		if w.catalogDefault != nil {
			v.RuntimeDefault = w.catalogDefault(ctx, source, models)
		}
	}
	if runtime == "conversation" {
		v.Work = api.WorkExecutionSettings{}
	} else {
		var err error
		v.Work, err = w.savedWorkExecution(source)
		if err != nil {
			return v, err
		}
	}
	if runtime != current {
		if !v.Ready {
			return v, errors.New("worker_not_ready")
		}
		if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
			return v, err
		}
		defer w.settingsMu.Unlock()
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.defaultRuntime != current || w.active != active {
			return v, errors.New("worker_configuration_changed")
		}
		if err := w.commitWorkerSelection(ctx, order, runtime, w.choices); err != nil {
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
	w.mu.Lock()
	runtime, active, resident, loadErr := w.defaultRuntime, w.active, w.resident, w.loadErr
	w.mu.Unlock()
	w.settingsMu.Unlock()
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
	err = api.ValidateWorkExecution(execution, v.Models)
	// ACP discovery advertises effort for the currently selected model.
	// Pairing can verify an absent combination using the same target as Save.
	if api.WorkerReadinessCode(err) == "worker_effort_unsupported" && w.validateModel != nil {
		if handled, verified := w.validateModel(ctx, selected, execution); handled {
			err = verified
		}
	}
	if err != nil {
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
	ctx, order, done := w.beginWorkerSelection(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	runtime := w.DefaultRuntime()
	if runtime == "conversation" {
		return api.LocalWorkerSettings{}, errors.New("select an explicit worker runtime before changing its model")
	}
	var models []api.ModelOption
	var err error
	if w.catalogModels == nil {
		var view api.LocalWorkerSettings
		view, err = w.inspect(ctx, runtime)
		models = view.Models
	} else {
		models, err = w.modelsFromCatalog(ctx, runtime)
	}
	if value != (api.WorkExecutionSettings{}) {
		if err != nil {
			return api.LocalWorkerSettings{}, err
		}
		value, err = w.validateSelectedModel(ctx, runtime, value, models)
		if err != nil {
			return api.LocalWorkerSettings{}, err
		}
	}
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	defer w.settingsMu.Unlock()
	if w.DefaultRuntime() != runtime {
		return api.LocalWorkerSettings{}, errors.New("worker_configuration_changed")
	}
	if err := w.persistModelChoice(ctx, order, runtime, value); err != nil {
		return api.LocalWorkerSettings{}, err
	}
	selection, err := w.selectionLocked()
	selection.Models, selection.Ready = models, len(models) > 0
	return selection, err
}

func (w *localWorkers) saveSelectedModel(ctx context.Context, runtime string, value api.WorkExecutionSettings) error {
	ctx, order, done := w.beginWorkerSelection(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return err
	}
	models, err := w.modelsFromCatalog(ctx, runtime)
	if err != nil {
		return err
	}
	value, err = w.validateSelectedModel(ctx, runtime, value, models)
	if err != nil {
		return err
	}
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return err
	}
	defer w.settingsMu.Unlock()
	return w.persistModelChoice(ctx, order, runtime, value)
}

func (w *localWorkers) validateSelectedModel(ctx context.Context, runtime string, value api.WorkExecutionSettings, models []api.ModelOption) (api.WorkExecutionSettings, error) {
	if value.Model == "" && value.Profile != "" {
		selected, resolved, err := w.ResolveWorkerProfile(ctx, value.Profile)
		if err != nil || selected != runtime {
			return value, profileUnavailable()
		}
		value.Model = resolved.Model
	}
	if value.Model == "" || value.Profile != "" && !api.WorkerProfileMatches(value.Profile, runtime, value.Model) {
		return value, profileUnavailable()
	}
	value.Profile = api.WorkerProfileID(runtime, value.Model)
	if err := api.ValidateExecutionSettings(value.Execution()); err != nil {
		return value, err
	}
	if w.validateModel != nil {
		if handled, err := w.validateModel(ctx, runtime, value); handled {
			return value, err
		}
	}
	return value, api.ValidateWorkExecution(value, models)
}

func (w *localWorkers) persistModelChoice(ctx context.Context, order uint64, runtime string, value api.WorkExecutionSettings) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	choices := make(map[string]api.WorkExecutionSettings, len(w.choices)+1)
	maps.Copy(choices, w.choices)
	choices[runtime] = value
	return w.commitWorkerSelection(ctx, order, runtime, choices)
}

// Selection order is assigned before discovery or target validation. Only a
// successful write advances the committed order.
func (w *localWorkers) beginWorkerSelection(ctx context.Context) (context.Context, uint64, func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	if w.selectionsClosed {
		cancel()
		return ctx, 0, cancel
	}
	if w.selectionCtx == nil {
		w.selectionCtx, w.stopSelectionCtx = context.WithCancel(context.Background())
	}
	stop := context.AfterFunc(w.selectionCtx, cancel)
	w.selectionStarted++
	w.selectionAttempts.Add(1)
	return ctx, w.selectionStarted, func() {
		stop()
		cancel()
		w.selectionAttempts.Done()
	}
}

func (w *localWorkers) stopWorkerSelections() {
	w.mu.Lock()
	w.selectionsClosed = true
	if w.stopSelectionCtx != nil {
		w.stopSelectionCtx()
	}
	w.mu.Unlock()
	w.selectionAttempts.Wait()
}

// Caller holds settingsMu and mu. The file and in-memory choice advance as one
// local commit, with no provider calls in this section.
func (w *localWorkers) commitWorkerSelection(ctx context.Context, order uint64, runtime string, choices map[string]api.WorkExecutionSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.selectionsClosed {
		return context.Canceled
	}
	if order < w.selectionCommitted {
		return &api.SetupBlockedError{Code: "worker_configuration_changed", Message: "A newer Worker choice was already saved."}
	}
	if err := w.persistSelectionLocked(runtime, choices); err != nil {
		return &api.SetupBlockedError{Code: "worker_selection_persistence_failed", Message: "Could not save the Worker model settings. Check that the Bot data directory is writable."}
	}
	w.selectionCommitted = order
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
	if selection.Work.Profile != "" && !api.WorkerProfileMatches(selection.Work.Profile, runtime, selection.Work.Model) {
		return selection, profileUnavailable()
	}
	if selection.Work.Model != "" {
		selection.Work.Profile = api.WorkerProfileID(runtime, selection.Work.Model)
	}
	return selection, err
}

// Bind the saved choice without contacting discovery. The actual Worker
// adapter confirms the selector and supported settings before dispatch.
func (w *localWorkers) defaultWorkModel() (api.WorkExecutionSettings, error) {
	selection, err := w.selectionLocked()
	return selection.Work, err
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
