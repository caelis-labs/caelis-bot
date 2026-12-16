package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A separate private Codex binding admits new work when the old resident's
// endpoint is unavailable. Product routes and profile IDs remain "codex".
const codexDelegationOwner = "codex-delegation"

type conversationExecutionReader interface {
	ConversationExecution(context.Context) (api.WorkExecutionSettings, error)
}

type retainedWorker interface {
	api.WorkRuntime
	api.WorkTerminalProvider
	Connect(context.Context) error
	Close(context.Context) error
}

// The resident remains the admission authority. Inactive providers expose only
// their owned Workers, with no Bot conversation or tool callbacks.
type localWorkers struct {
	detachMu            sync.Mutex
	settingsMu          sync.Mutex
	selectionCtx        context.Context
	stopSelectionCtx    context.CancelFunc
	selectionAttempts   sync.WaitGroup
	selectionStarted    uint64
	selectionCommitted  uint64
	selectionsClosed    bool
	path, root          string
	defaultRuntime      string
	approvalFingerprint string
	approvalRevision    uint64
	loadErr             error
	mu                  sync.Mutex
	active              string
	initialProvider     string
	switching           string
	resident            api.WorkRuntime
	owners              map[string]retainedWorker
	residentOwners      map[string]bool
	routes              map[string]string
	followRoutes        map[string]bool // frozen when a new request is bound
	workModels          map[string]api.WorkExecutionSettings
	open                func(string) (retainedWorker, error)
	catalogModels       func(context.Context, string) ([]api.ModelOption, error)
	validateModel       func(context.Context, string, api.WorkExecutionSettings) (bool, error)
	queryCatalog        func(context.Context, api.ModelProfileQuery) (api.ModelProfileListing, error)
	catalogDefault      func(context.Context, string, []api.ModelOption) *api.WorkExecutionSettings
	choices             map[string]api.WorkExecutionSettings
}

func (a *Application) configureWorkers() error {
	active := a.currentEngine().(api.Provider).ProviderInfo().ID
	a.localWork = &localWorkers{active: active, initialProvider: active, resident: a.currentEngine().(api.WorkRuntime), routes: map[string]string{}, owners: map[string]retainedWorker{}}
	a.localWork.root = a.root
	a.localWork.path = filepath.Join(a.root, "worker-runtime.json")
	a.localWork.defaultRuntime = "conversation"
	if err := a.localWork.loadSettings(); os.IsNotExist(err) {
		a.localWork.loadErr = a.localWork.persistSelectionLocked("conversation", nil)
	} else {
		a.localWork.loadErr = err
	}
	a.localWork.open = func(id string) (retainedWorker, error) {
		binding := "conversation.json"
		if id == codexDelegationOwner {
			id, binding = "codex", codexDelegationOwner+".json"
		}
		dir, err := providerDirectory(a.root, id)
		if err != nil {
			return nil, err
		}
		settings, err := backend.LoadRuntimeSettings(filepath.Join(a.root, "runtime-profiles", id+".json"), id)
		if err != nil {
			return nil, err
		}
		work, err := backend.LoadWorkExecutionSettings(filepath.Join(dir, "work-execution.json"))
		if err != nil {
			return nil, err
		}
		if agent, ok := registeredACPAgent(id, settings.CLIPath); ok {
			return acp.New(acp.Options{Agent: agent, Directory: dir, Notebook: filepath.Join(a.root, "Notebook"), WorkRoot: filepath.Join(a.root, "Tasks"), WorkExecution: work}, true)
		}
		switch id {
		case "codex":
			return codex.NewRetainedWorkOwner(codex.SessionOptions{Diagnostics: a.host.Diagnostics, Binary: settings.CLIPath, WorkExecution: work, Directory: filepath.Join(dir, "Work"), WorkRoot: filepath.Join(a.root, "Tasks"), StateFile: filepath.Join(dir, binding)})
		case "caelis":
			return caelis.NewRetainedWorkOwner(caelis.Options{Diagnostics: a.host.Diagnostics, Settings: settings, Directory: dir, WorkExecution: work})
		}
		return nil, errors.New("original_task_runtime_unavailable")
	}
	if _, err := os.Lstat(filepath.Join(a.root, codexDelegationOwner+".json")); err == nil {
		if owner, err := a.localWork.open(codexDelegationOwner); err == nil {
			a.localWork.owners[codexDelegationOwner] = owner
		}
	}
	a.localWork.catalogModels = a.setup.workerCatalog
	a.localWork.validateModel = a.setup.validateWorkerSelection
	a.localWork.queryCatalog = a.setup.queryModelProfiles
	a.localWork.catalogDefault = func(ctx context.Context, id string, models []api.ModelOption) *api.WorkExecutionSettings {
		if a.setup.catalogAdapters[id].identity != nil {
			for _, model := range models {
				if model.Default {
					return &api.WorkExecutionSettings{Model: model.Model, Effort: model.DefaultEffort}
				}
			}
			return nil
		}
		owner, err := a.localWork.settingsOwner(ctx, id)
		if err != nil {
			return nil
		}
		if native, ok := owner.(interface {
			RuntimeDefault(context.Context) (api.WorkExecutionSettings, error)
		}); ok {
			if model, err := native.RuntimeDefault(ctx); err == nil {
				return &model
			}
		}
		return nil
	}
	a.Backend.ConfigureLocalWorkers(a.localWork)
	return a.localWork.loadErr
}

func (w *localWorkers) OwnsWork(id string) bool {
	return api.SupportedWorkerHarness(id) || id == w.initialProvider
}

func connectWorkerOwner(ctx context.Context, owner retainedWorker) error {
	if source, ok := owner.(interface{ Snapshot() api.Snapshot }); ok && source.Snapshot().Connection == "ready" {
		return nil
	}
	if source, ok := owner.(api.RecoverySource); ok && source.RecoveryState().Automatic {
		return api.ErrRecoveryPending
	}
	return owner.Connect(ctx)
}

// SwitchResident changes ingress while preserving the outgoing owner and routes.
func (w *localWorkers) SwitchResident(id string, engine api.Engine) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if id != w.active {
		if owner, ok := w.resident.(retainedWorker); ok {
			w.retainResidentLocked(w.active, owner)
		}
	}
	delete(w.owners, id)
	delete(w.residentOwners, id)
	w.active = id
	w.resident = engine.(api.WorkRuntime)
}

func (w *localWorkers) RetainResident(id string, engine api.Engine) {
	if owner, ok := engine.(retainedWorker); ok {
		w.mu.Lock()
		w.retainResidentLocked(id, owner)
		w.mu.Unlock()
	}
}

func (w *localWorkers) retainResidentLocked(id string, owner retainedWorker) {
	if w.residentOwners == nil {
		w.residentOwners = make(map[string]bool)
	}
	w.owners[id] = owner
	w.residentOwners[id] = true
}

// DetachTarget serializes ledger handoffs without holding the UI routing lock
// while an observer flushes its original receipts.
func (w *localWorkers) DetachTarget(ctx context.Context, id string) error {
	if err := lockwait.Lock(ctx, &w.detachMu); err != nil {
		return err
	}
	defer w.detachMu.Unlock()
	w.mu.Lock()
	if id == w.active {
		w.mu.Unlock()
		return nil
	}
	owner := w.owners[id]
	if owner == nil {
		w.mu.Unlock()
		return nil
	}
	w.mu.Unlock()
	if err := detachRuntimeObserver(ctx, owner); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.owners[id] == owner {
		delete(w.owners, id)
		delete(w.residentOwners, id)
	}
	return nil
}

// Reuse an existing ACP owner without fencing its Worker routes. Otherwise
// reserve the namespace so a Worker facade cannot open during the handoff.
func (w *localWorkers) beginResidentSwitch(id string) retainedWorker {
	w.mu.Lock()
	defer w.mu.Unlock()
	owner := w.owners[id]
	if _, adoptable := owner.(*acp.Engine); !adoptable {
		w.switching = id
	}
	return owner
}

func (w *localWorkers) EndResidentSwitch() { w.mu.Lock(); w.switching = ""; w.mu.Unlock() }

func detachRuntimeObserver(ctx context.Context, owner interface{ Close(context.Context) error }) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if detacher, ok := owner.(interface{ DetachForUpdate(context.Context) error }); ok {
		return detacher.DetachForUpdate(ctx)
	}
	if worker, ok := owner.(api.WorkRuntime); ok {
		for _, state := range worker.WorkStates() {
			switch state.Task.Status {
			case "completed", "failed", "cancelled", "interrupted":
			default:
				return errors.New("runtime observer cannot detach active work")
			}
		}
	}
	return owner.Close(ctx)
}

func (w *localWorkers) SelectFirstRuntime(id string) error {
	return w.selectWorkerRuntime(context.Background(), id)
}

func (w *localWorkers) selectWorkerRuntime(ctx context.Context, id string) error {
	ctx, order, done := w.beginWorkerSelection(ctx)
	defer done()
	if err := lockwait.Lock(ctx, &w.settingsMu); err != nil {
		return err
	}
	defer w.settingsMu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.commitWorkerSelection(ctx, order, id, w.choices)
}

func (w *localWorkers) DefaultRuntime() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.defaultRuntime
}
func (w *localWorkers) BindWork(ctx context.Context, in api.TaskStart, id, runtime string) (string, error) {
	w.settingsMu.Lock()
	defer w.settingsMu.Unlock()
	w.mu.Lock()
	w.reloadSettingsLocked()
	if old := w.routes[id]; old != "" {
		profile := w.workModels[id].Profile
		w.mu.Unlock()
		if runtime != "" && old != runtime || in.Profile != "" && profile != in.Profile {
			return "", errors.New("task_target_conflict")
		}
		return old, nil
	}
	newDefault := in.Profile == "" && runtime == "" && w.routes[id] == "" && w.defaultRuntime != "conversation"
	w.mu.Unlock()
	var workModel api.WorkExecutionSettings
	if runtime == "" && in.Profile != "" {
		var err error
		runtime, workModel, err = w.ResolveWorkerProfile(ctx, in.Profile)
		if err != nil {
			return "", err
		}
	}
	if newDefault {
		var err error
		workModel, err = w.defaultWorkModel()
		if err != nil {
			return "", err
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if old := w.routes[id]; old != "" {
		if runtime != "" && old != runtime {
			return "", errors.New("task_target_conflict")
		}
		return old, nil
	}
	if runtime == "" && w.loadErr != nil {
		return "", w.loadErr
	}
	follow := runtime == "" && w.defaultRuntime == "conversation"
	if runtime == "" {
		runtime = w.defaultRuntime
		if runtime == "conversation" {
			runtime, _ = w.admissionOwnerLocked(ctx)
		}
	}
	if !w.OwnsWork(runtime) {
		return "", errors.New("original_task_runtime_unavailable")
	}
	if runtime != w.active && runtime != w.switching && w.owners[runtime] == nil {
		owner, err := w.open(runtime)
		// Missing/corrupt inactive owners cannot hide the ledger or prevent the
		// current Bot from starting. Access retries only this exact owner.
		if err == nil {
			w.owners[runtime] = owner
		}
	}
	w.routes[id] = runtime
	if w.followRoutes == nil {
		w.followRoutes = map[string]bool{}
	}
	w.followRoutes[id] = follow
	_, explicitChoice := w.choices[runtime]
	if workModel.Model != "" || newDefault && explicitChoice {
		if w.workModels == nil {
			w.workModels = make(map[string]api.WorkExecutionSettings)
		}
		w.workModels[id] = workModel
	}
	return runtime, nil
}
func (w *localWorkers) admissionOwnerLocked(ctx context.Context) (string, api.WorkRuntime) {
	call, ok := api.ToolInvocationFromContext(ctx)
	if ok && call.Provider != w.active && w.residentOwners[call.Provider] {
		return call.Provider, w.owners[call.Provider]
	}
	return w.active, w.resident
}

func (w *localWorkers) WorkAdmission(ctx context.Context) error {
	w.mu.Lock()
	_, owner := w.admissionOwnerLocked(ctx)
	w.mu.Unlock()
	return owner.WorkAdmission(ctx)
}

// The source admits the request. A different local target uses the same
// Worker-only entry point as an inactive provider, on its existing adapter.
func (w *localWorkers) executionOwner(ctx context.Context, id string, owner api.WorkRuntime, userMessage bool) api.WorkRuntime {
	w.mu.Lock()
	source, _ := w.admissionOwnerLocked(ctx)
	crossRuntime := w.routes[id] != source
	w.mu.Unlock()
	if crossRuntime || userMessage {
		if port, ok := owner.(interface{ WorkerExecutionOwner() api.WorkRuntime }); ok {
			return port.WorkerExecutionOwner()
		}
	}
	return owner
}
func (w *localWorkers) WorkStates() []api.WorkState {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []api.WorkState{}
	appendStates := func(runtime string, owner api.WorkRuntime) {
		for _, state := range owner.WorkStates() {
			state.Runtime = runtime
			if old := w.routes[state.Task.ID]; old != "" && old != runtime {
				continue
			}
			if w.routes[state.Task.ID] == "" {
				w.routes[state.Task.ID] = runtime
			}
			out = append(out, state)
		}
	}
	appendStates(w.active, w.resident)
	for id, owner := range w.owners {
		if id == codexDelegationOwner {
			id = "codex"
		}
		appendStates(id, owner)
	}
	return out
}

// The task handle selects the alternate owner only after that owner records
// its own durable binding. A previous owner's handles never get redirected.
func (w *localWorkers) codexDelegationForLocked(id, runtime string) retainedWorker {
	if runtime != "codex" {
		return nil
	}
	owner := w.owners[codexDelegationOwner]
	if claims, ok := owner.(interface{ OwnsTask(string) bool }); ok && claims.OwnsTask(id) {
		return owner
	}
	return nil
}

func (w *localWorkers) openCodexDelegation() (retainedWorker, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if owner := w.owners[codexDelegationOwner]; owner != nil {
		return owner, nil
	}
	owner, err := w.open(codexDelegationOwner)
	if err == nil {
		w.owners[codexDelegationOwner] = owner
	}
	return owner, err
}

// boundOwner resolves only the existing product route and original binding.
// Receipt reads may use it without requiring a surviving native connection.
func (w *localWorkers) boundOwner(id string) (api.WorkRuntime, bool, error) {
	w.mu.Lock()
	runtime := w.routes[id]
	if worker := w.codexDelegationForLocked(id, runtime); worker != nil {
		w.mu.Unlock()
		return worker, true, nil
	}
	owner := w.owners[runtime]
	resident := w.resident
	active := w.active
	if runtime == w.switching && runtime != active {
		w.mu.Unlock()
		return nil, false, errors.New("worker observer handoff in progress")
	}
	if runtime != "" && runtime != active && owner == nil {
		var err error
		owner, err = w.open(runtime)
		if err != nil {
			w.mu.Unlock()
			return nil, false, err
		}
		w.owners[runtime] = owner
	}
	w.mu.Unlock()
	if runtime == active {
		return resident, false, nil
	}
	if owner == nil {
		return nil, false, errors.New("original_task_runtime_unavailable")
	}
	return owner, true, nil
}
func (w *localWorkers) target(ctx context.Context, id string) (api.WorkRuntime, error) {
	owner, retained, err := w.boundOwner(id)
	if err != nil {
		return nil, err
	}
	if retained {
		if err := connectWorkerOwner(ctx, owner.(retainedWorker)); err != nil {
			return nil, err
		}
	}
	return owner, nil
}
func (w *localWorkers) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	if err := w.WorkAdmission(ctx); err != nil {
		return rejectLocalStart(api.WorkAdmissionReason(err), err)
	}
	if _, err := w.BindWork(ctx, in.TaskStart, in.ID, ""); err != nil {
		return rejectLocalStart("worker_configuration_invalid", err)
	}
	owner, retained, err := w.boundOwner(in.ID)
	if err != nil {
		return rejectLocalStart("worker_target_unavailable", err)
	}
	if retained {
		retainedOwner := owner.(retainedWorker)
		if err := connectWorkerOwner(ctx, retainedOwner); err != nil {
			var recoverErr error
			switch original := retainedOwner.(type) {
			case *codex.WorkOwner:
				recoverErr = original.RecoverLocalNewWork(ctx, in.ID)
			case *codex.Session:
				recoverErr = original.RecoverLocalNewWorkFromInactiveResident(ctx, in.ID)
			default:
				return rejectLocalStart("worker_target_unavailable", err)
			}
			if recoverErr != nil {
				if !errors.Is(recoverErr, codex.ErrLocalWorkerResidentBinding) {
					return rejectLocalStart("worker_target_unavailable", errors.Join(err, recoverErr))
				}
				delegation, openErr := w.openCodexDelegation()
				if openErr != nil {
					return rejectLocalStart("worker_target_unavailable", openErr)
				}
				if connectErr := connectWorkerOwner(ctx, delegation); connectErr != nil {
					return rejectLocalStart("worker_target_unavailable", connectErr)
				}
				owner = delegation
			}
		}
	}
	w.mu.Lock()
	follow := w.followRoutes[in.ID]
	model, override := w.workModels[in.ID]
	w.mu.Unlock()
	if override {
		in.ExecutionOverride = &model
	}
	if follow {
		source, ok := owner.(conversationExecutionReader)
		if !ok {
			return rejectLocalStart("worker_model_unavailable", errors.New("conversation model unavailable"))
		}
		execution, err := source.ConversationExecution(ctx)
		if err != nil {
			return rejectLocalStart("worker_target_unavailable", err)
		}
		if execution.Model == "" {
			return rejectLocalStart("worker_model_unavailable", errors.New("conversation model unavailable"))
		}
		in.ExecutionOverride = &execution
	}
	return w.executionOwner(ctx, in.ID, owner, false).StartWork(ctx, in)
}
func rejectLocalStart(code string, cause error) (api.Task, error) {
	var refusal *api.WorkMessageRejection
	if !errors.As(cause, &refusal) {
		cause = &api.WorkMessageRejection{Code: code, Cause: cause}
	}
	return api.Task{Outcome: "rejected"}, cause
}

func (w *localWorkers) ReadWork(ctx context.Context, id string) (api.Task, error) {
	owner, err := w.target(ctx, id)
	if err != nil {
		return api.Task{}, err
	}
	return owner.ReadWork(ctx, id)
}
func (w *localWorkers) ReadWorkConversation(ctx context.Context, id string) ([]api.TaskConversationMessage, error) {
	owner, err := w.target(ctx, id)
	if err != nil {
		return nil, err
	}
	reader, ok := owner.(api.WorkConversationReader)
	if !ok {
		return nil, errors.New("native task messages unavailable for original owner")
	}
	return reader.ReadWorkConversation(ctx, id)
}
func (w *localWorkers) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	if api.WorkerQuestionAnswer(ctx) == "" && !api.IsWorkerUserMessage(ctx, in) {
		if err := w.WorkAdmission(ctx); err != nil {
			return api.Task{}, &api.WorkMessageRejection{Code: api.WorkAdmissionReason(err), Cause: err}
		}
	}
	if err := ctx.Err(); err != nil {
		return api.Task{}, &api.WorkMessageRejection{Cause: err}
	}
	owner, err := w.target(ctx, in.ID)
	if err != nil {
		return api.Task{}, &api.WorkMessageRejection{Cause: err}
	}
	return w.executionOwner(ctx, in.ID, owner, api.IsWorkerUserMessage(ctx, in)).SendWork(ctx, in)
}
func (w *localWorkers) StopWork(ctx context.Context, id string) (api.Task, error) {
	w.mu.Lock()
	runtime, active := w.routes[id], w.active
	retained := w.owners[runtime]
	delegation := w.codexDelegationForLocked(id, runtime)
	if delegation != nil {
		retained = delegation
	}
	w.mu.Unlock()
	if runtime == "codex" && (runtime != active || delegation != nil) && retained != nil {
		if connected, ok := retained.(interface{ ConnectedForStop() bool }); ok && connected.ConnectedForStop() {
			// This exact local owner is already connected. StopWork cancels its
			// capacity wait before taking the adapter operation lock; Connect
			// would wait on that lock and prevent the cancellation.
			return retained.StopWork(ctx, id)
		}
	}
	owner, err := w.target(ctx, id)
	if err != nil {
		return api.Task{}, err
	}
	if port, ok := owner.(interface{ WorkerExecutionOwner() api.WorkRuntime }); ok {
		owner = port.WorkerExecutionOwner()
	}
	return owner.StopWork(ctx, id)
}
func (w *localWorkers) WorkTerminal(ctx context.Context, id string) (api.TerminalTarget, error) {
	owner, err := w.target(ctx, id)
	if err != nil {
		return api.TerminalTarget{}, err
	}
	t, ok := owner.(api.WorkTerminalProvider)
	if !ok {
		return api.TerminalTarget{}, errors.New("terminal unavailable")
	}
	return t.WorkTerminal(ctx, id)
}
func (w *localWorkers) WorkMessageRecorded(in api.TaskMessage) bool {
	w.mu.Lock()
	runtime := w.routes[in.ID]
	owner := api.WorkRuntime(w.owners[runtime])
	if runtime == w.active {
		owner = w.resident
	}
	if delegation := w.codexDelegationForLocked(in.ID, runtime); delegation != nil {
		owner = delegation
	}
	w.mu.Unlock()
	p, ok := owner.(api.RecordedWorkMessage)
	return ok && p.WorkMessageRecorded(in)
}
func (w *localWorkers) Observe(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		w.mu.Lock()
		w.reloadSettingsLocked()
		owners := []retainedWorker{}
		for id, owner := range w.owners {
			if w.residentOwners[id] {
				continue
			}
			owners = append(owners, owner)
		}
		w.mu.Unlock()
		var observations sync.WaitGroup
		for _, owner := range owners {
			observations.Go(func() { c, cancel := context.WithTimeout(ctx, 10*time.Second); defer cancel(); _ = owner.Connect(c) })
		}
		observations.Wait()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *localWorkers) reloadSettingsLocked() {
	if w.loadErr == nil {
		return
	}
	w.loadErr = w.loadSettings()
}

type workerSelectionFile struct {
	Version int                                  `json:"version"`
	Runtime string                               `json:"runtime"`
	Choices map[string]api.WorkExecutionSettings `json:"choices,omitempty"`
}

func (w *localWorkers) loadSettings() error {
	b, err := os.ReadFile(w.path)
	if err != nil {
		return err
	}
	var v workerSelectionFile
	if json.Unmarshal(b, &v) != nil || v.Version != 1 || !(v.Runtime == "conversation" || w.OwnsWork(v.Runtime)) {
		return errors.New("worker settings invalid")
	}
	w.defaultRuntime, w.choices = v.Runtime, v.Choices
	return nil
}

func (w *localWorkers) persistSelectionLocked(runtime string, choices map[string]api.WorkExecutionSettings) error {
	v := workerSelectionFile{Version: 1, Runtime: runtime, Choices: choices}
	if err := localstate.WriteConfirmed(w.path, v); err != nil {
		return err
	}
	w.defaultRuntime, w.choices, w.loadErr = runtime, choices, nil
	return nil
}

func (w *localWorkers) Close() error {
	w.stopWorkerSelections()
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	for _, owner := range w.owners {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err = errors.Join(err, owner.Close(ctx))
		cancel()
	}
	return err
}

func (w *localWorkers) CanDetachForUpdate() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, owner := range w.owners {
		if _, ok := owner.(interface{ DetachForUpdate(context.Context) error }); ok {
			if preparer, ok := owner.(interface{ PrepareDetachForUpdate(context.Context) error }); ok {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				err := preparer.PrepareDetachForUpdate(ctx)
				cancel()
				if err != nil {
					return err
				}
			}
			continue
		}
		for _, state := range owner.WorkStates() {
			switch state.Task.Status {
			case "completed", "failed", "cancelled", "interrupted":
			default:
				return errors.New("原任务 Runtime 无法保存活跃工作以完成更新")
			}
		}
	}
	return nil
}

func (w *localWorkers) CloseForUpdate() error {
	w.stopWorkerSelections()
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	for _, owner := range w.owners {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		if detacher, ok := owner.(interface{ DetachForUpdate(context.Context) error }); ok {
			err = errors.Join(err, detacher.DetachForUpdate(ctx))
		} else {
			busy := false
			for _, state := range owner.WorkStates() {
				switch state.Task.Status {
				case "completed", "failed", "cancelled", "interrupted":
				default:
					busy = true
				}
			}
			if busy {
				err = errors.Join(err, errors.New("原任务 Runtime 无法保存活跃工作以完成更新"))
			} else {
				err = errors.Join(err, owner.Close(ctx))
			}
		}
		cancel()
	}
	return err
}
