package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/caelisruntime"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/modelcatalog"
	"github.com/caelis-labs/caelis-bot/internal/updates"
)

type runtimeSetup struct {
	nativeCatalogs    *modelcatalog.Store[api.SetupState]
	catalogs          *modelcatalog.Store[api.SetupState]
	catalogAdapters   map[string]catalogAdapter
	quotas            *sourceQuotaCache
	codexInstallation *codexInstallation
	progressMu        sync.Mutex
	progress          api.SetupInstallProgress
	operationMu       sync.Mutex
	operationCancel   context.CancelFunc
	metadataMu        sync.Mutex // Short local reads never wait for Runtime inspection.
	mu                sync.Mutex
	app               *Application
	codex             *codex.Setup
	connections       caelis.Connections
	pending           string
	fresh             bool
	prepared          map[string]*setupPreparation
	activePreparation *setupPreparation
	activeEngine      api.Engine
	reconnectRequired bool
}

func (s *runtimeSetup) InstallProgress() api.SetupInstallProgress {
	s.progressMu.Lock()
	progress := s.progress
	s.progressMu.Unlock()
	if progress.State == "running" {
		return progress
	}
	if s.codexInstallation != nil {
		if p := s.codexInstallation.snapshot(); p.State != "" {
			return p
		}
	}
	return progress
}
func (s *runtimeSetup) setInstallProgress(p caelisruntime.InstallProgress) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.progress.Phase, s.progress.Downloaded, s.progress.Total, s.progress.BytesPerSecond = p.Phase, p.Downloaded, p.Total, p.BytesPerSecond
}
func (s *runtimeSetup) CancelOperation() bool {
	if s.codexInstallation != nil && s.codexInstallation.stop() {
		return true
	}
	s.operationMu.Lock()
	defer s.operationMu.Unlock()
	if s.operationCancel == nil {
		return false
	}
	s.operationCancel()
	return true
}

func (a *Application) configureSetup() {
	required := !a.hasSavedRuntimeChoice()
	fresh := required
	if _, e := os.Stat(filepath.Join(a.root, "setup.json")); !os.IsNotExist(e) {
		fresh = false
	}
	a.setup = &runtimeSetup{app: a, fresh: fresh, codex: &codex.Setup{}, quotas: newSourceQuotaCache(), codexInstallation: newCodexInstallation(a.root)}
	a.setup.nativeCatalogs = modelcatalog.Memory[api.SetupState]()
	a.setup.catalogAdapters = a.setup.modelCatalogAdapters()
	store, err := modelcatalog.Open[api.SetupState](filepath.Join(a.root, "model-catalog.sqlite"))
	if err != nil && a.host.ReportError != nil {
		a.host.ReportError(errors.New("model catalog storage unavailable"))
	}
	if err != nil {
		store = modelcatalog.Memory[api.SetupState]()
	}
	a.setup.catalogs = store
	a.setup.codexInstallation.log = a.host.Diagnostics
	a.Backend.ConfigureSetup(a.setup)
	a.Backend.RequireSetup(required)
}
func (a *Application) NeedsSetup() bool {
	return !a.HasRuntimeChoice()
}
func (a *Application) ProviderDirectory() string {
	p, _ := providerDirectory(a.root, a.currentEngine().(api.Provider).ProviderInfo().ID)
	return p
}
func (s *runtimeSetup) Overview() api.SetupOverview {
	s.metadataMu.Lock()
	defer s.metadataMu.Unlock()
	return api.SetupOverview{Active: s.app.currentEngine().(api.Provider).ProviderInfo().ID, HasRuntimeChoice: s.app.HasRuntimeChoice(), Pending: s.pending, Onboarding: s.fresh}
}
func (s *runtimeSetup) Profile(id string) (api.RuntimeSettings, error) {
	if _, ok := s.catalogAdapters[id]; !ok {
		return api.RuntimeSettings{}, errors.New(s.app.text("unsupportedRuntime", nil))
	}
	path := filepath.Join(s.app.root, "runtime-profiles", id+".json")
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		return backend.LoadRuntimeSettings(path, id)
	}
	active := s.app.Backend.RuntimeSettings()
	if active.Runtime == id {
		return active, nil
	}
	return api.RuntimeSettings{Runtime: id}, nil
}
func (s *runtimeSetup) saveProfile(v api.RuntimeSettings) error {
	return localstate.Write(filepath.Join(s.app.root, "runtime-profiles", v.Runtime+".json"), struct {
		Version int `json:"version"`
		api.RuntimeSettings
	}{1, v})
}
func validSetup(v api.RuntimeSettings, locale ...i18n.Locale) error {
	loc := i18n.English
	if len(locale) > 0 {
		loc = locale[0]
	}
	if !api.SupportedWorkerHarness(v.Runtime) {
		return errors.New(i18n.Text(loc, "host.unsupportedRuntime", nil))
	}
	if v.CLIPath != "" && !filepath.IsAbs(v.CLIPath) {
		return errors.New(i18n.Text(loc, "host.programLocationRequiresFullPath", nil))
	}
	if v.CaelisStore != "" && (v.Runtime != "caelis" || !filepath.IsAbs(v.CaelisStore)) {
		return errors.New(i18n.Text(loc, "host.dataDirectoryRequiresFullPath", nil))
	}
	return nil
}

const setupReadBudget = 40 * time.Second

func (s *runtimeSetup) Inspect(ctx context.Context, v api.RuntimeSettings) (api.SetupState, error) {
	if s.codexInstallation != nil {
		if state, running := s.codexInstallation.runningState(v); running {
			return state, nil
		}
	}
	if err := validSetup(v, s.app.locale()); err != nil {
		return api.SetupState{}, err
	}
	return s.modelCatalog(ctx, v, catalogRead)
}

func (s *runtimeSetup) InspectSaved(ctx context.Context, runtime string) (api.SetupState, error) {
	p, err := s.Profile(runtime)
	if err != nil {
		return api.SetupState{}, err
	}
	if state, running := s.codexInstallation.runningState(p); running {
		return state, nil
	}
	return s.modelCatalog(ctx, p, catalogOverview)
}

func (s *runtimeSetup) RefreshSaved(ctx context.Context, runtime string) (api.SetupState, error) {
	p, err := s.Profile(runtime)
	if err != nil {
		return api.SetupState{}, err
	}
	return s.modelCatalog(ctx, p, catalogRefresh)
}

func (s *runtimeSetup) inspectNative(ctx context.Context, v api.RuntimeSettings, codexAdapter bool) (api.SetupState, error) {
	var out api.SetupState
	var installation api.RuntimeStatus
	var err error
	if codexAdapter {
		// The standard socket can be healthy while a CLI is missing or being
		// replaced. The adapter only needs the executable to start a daemon.
		out, err = s.codex.Inspect(ctx, v.CLIPath)
		var installErr error
		installation, installErr = codex.InspectRuntime(ctx, v.CLIPath)
		if out.State == "unavailable" && !installation.Installed {
			out.State, out.Message = "missing", installation.Message
			err = errors.Join(err, installErr)
		}
	} else {
		st, inspectErr := caelisruntime.Inspect(ctx, v.CLIPath, s.app.locale())
		installation = runtimeInstallation(st)
		if inspectErr != nil || !installation.Installed {
			return api.SetupState{Settings: v, State: "missing", Models: []api.SetupChoice{}, Installation: installation, Message: installation.Message}, inspectErr
		}
		out, err = caelis.InspectSetup(ctx, v)
	}
	out.Settings = v
	out.Installation = installation
	if order, err := updates.CompareVersions(installation.Version, out.ServiceVersion); err == nil {
		out.ServiceUpdateAvailable = order > 0
	}
	return out, err
}
func applySetupSelection(out *api.SetupState, prefs api.ExecutionSettings) {
	out.SelectedModel = prefs.Model
	if prefs.Model != "" {
		v := api.WorkModel(prefs)
		out.SelectedExecution = &v
		return
	}
	for _, model := range out.Models {
		if model.Current {
			out.SelectedModel = model.Value
			return
		}
	}
}

func (s *runtimeSetup) Catalog(ctx context.Context, r api.SetupRequest) ([]api.SetupChoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := validSetup(r.Settings, s.app.locale()); e != nil {
		return nil, e
	}
	if r.Settings.Runtime != "caelis" {
		return nil, errors.New(s.app.text("noModelServiceDirectory", nil))
	}
	return caelis.SetupCatalog(ctx, r)
}
func (s *runtimeSetup) Apply(ctx context.Context, r api.SetupRequest) (api.SetupState, error) {
	if r.Action == "detect" {
		if err := validSetup(r.Settings, s.app.locale()); err != nil {
			return api.SetupState{}, err
		}
		if state, running := s.codexInstallation.runningState(r.Settings); running {
			return state, nil
		}
		return s.modelCatalog(ctx, r.Settings, catalogRefresh)
	}
	if r.Settings.Runtime == "codex" && s.codexInstallation != nil {
		if r.Action == "install" || r.Action == "update" {
			if err := validSetup(r.Settings, s.app.locale()); err != nil {
				return api.SetupState{}, err
			}
			return s.codexInstallation.start(ctx, r, s.applySetup)
		}
		if r.Action == "prepare" {
			if state, running := s.codexInstallation.runningState(r.Settings); running {
				return state, nil
			}
		}
	}
	return s.applySetup(ctx, r)
}

func (s *runtimeSetup) applySetup(ctx context.Context, r api.SetupRequest) (api.SetupState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.updateInProgress() {
		return api.SetupState{}, errors.New("application update in progress")
	}
	if r.Action == "install" || r.Action == "update" {
		if r.Settings.Runtime != "codex" {
			s.progressMu.Lock()
			s.progress = api.SetupInstallProgress{Runtime: r.Settings.Runtime, State: "running"}
			s.progressMu.Unlock()
			defer func() {
				s.progressMu.Lock()
				s.progress.State = "complete"
				s.progressMu.Unlock()
			}()
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		s.operationMu.Lock()
		s.operationCancel = cancel
		s.operationMu.Unlock()
		defer func() { s.operationMu.Lock(); s.operationCancel = nil; s.operationMu.Unlock(); cancel() }()
		s.setInstallProgress(caelisruntime.InstallProgress{Phase: "checking"})
		ctx = caelisruntime.WithInstallProgress(ctx, s.setInstallProgress)
	}

	if e := validSetup(r.Settings, s.app.locale()); e != nil {
		return api.SetupState{}, e
	}
	if r.Action == "prepare" {
		return s.prepare(ctx, r.Settings)
	}
	if s.catalogAdapters[r.Settings.Runtime].identity != nil && r.Action != "use-model" {
		return api.SetupState{}, errors.New("Manage installation and sign-in through the agent CLI.")
	}
	// Installation and credentials may affect an active shared runtime. Do not
	// discard work or unresolved receipts merely because settings is open.
	// Restoring a missing Codex executable does not replace the active process,
	// connect it, or reconcile/replay any of its work.
	restoreMissing := false
	if r.Action == "install" && r.Settings.Runtime == "codex" && r.Settings.CLIPath == "" {
		status, err := codex.InspectRuntime(ctx, "")
		restoreMissing = err == nil && !status.Installed
	}
	if !restoreMissing && r.Action != "use-model" && r.Action != "cancel-login" && r.Action != "check-update" && r.Settings.Runtime == s.app.currentEngine().(api.Provider).ProviderInfo().ID {
		if e := s.app.guardRuntimeChange(); e != nil {
			return api.SetupState{}, &api.SetupBlockedError{Code: "runtime_recovery_required", Message: "原连接尚有工作需要核对，请先恢复连接；本次操作尚未开始"}
		}
	}
	if r.Action == "use-model" {
		return s.selectModel(ctx, r)
	}
	delete(s.prepared, r.Settings.Runtime)
	if r.Settings == s.app.Backend.RuntimeSettings() && r.Action != "check-update" && r.Action != "cancel-login" {
		s.reconnectRequired = true
	}
	var e error
	message := ""
	var managed *api.RuntimeStatus
	switch r.Action {
	case "install", "update", "check-update", "start", "apply-update":
		if r.Settings.Runtime == "caelis" {
			st, err := s.app.manageCaelis(ctx, r.Action, r.Settings)
			managed = &st
			e = err
			message = st.Message
		} else {
			if r.Action != "check-update" {
				s.invalidateNative("codex")
			}
			st, err := codex.ManageRuntime(ctx, r.Action, r.Settings.CLIPath)
			managed = &st
			e = err
			message = st.Message
		}
	case "login", "cancel-login", "api-key", "logout":
		if r.Settings.Runtime != "codex" {
			return api.SetupState{}, errors.New(s.app.text("loginOnlyForCodex", nil))
		}
		if r.Action != "cancel-login" {
			s.invalidateNative("codex")
		}
		// Authentication uses the standard control socket. The adapter needs
		// a usable CLI only to start the service when no socket is available.
		var u string
		u, e = s.codex.Apply(ctx, r.Settings.CLIPath, r.Action, r.APIKey, r.LoginID)
		if e == nil && u != "" {
			if s.app.host.OpenURL == nil {
				e = errors.New(s.app.text("cannotOpenBrowser", nil))
			} else {
				e = s.app.host.OpenURL(u)
			}
		}
	case "connect-model", "remove-model":
		if r.Settings.Runtime != "caelis" {
			return api.SetupState{}, errors.New(s.app.text("modelManagementOnlyForCaelis", nil))
		}
		if r.Action == "remove-model" {
			dir, _ := providerDirectory(s.app.root, "caelis")
			preferences, err := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), api.ExecutionSettings{})
			if err != nil {
				return api.SetupState{}, err
			}
			if preferences.Model == r.Model {
				return api.SetupState{}, errors.New(s.app.text("changeBotModelBeforeRemove", nil))
			}
		}
		e = caelis.ApplySetup(ctx, r)
		if e == nil {
			message = s.app.text("configSavedToCaelisNoCalls", nil)
		}
	default:
		e = errors.New(s.app.text("unsupportedRuntimeOperation", nil))
	}
	r.APIKey = ""
	if e != nil {
		return api.SetupState{}, e
	}
	s.invalidateNative(r.Settings.Runtime)
	out, e := s.modelCatalog(ctx, r.Settings, catalogRead)
	if managed != nil {
		out.Installation = *managed
	}
	if message != "" {
		out.Message = message
	}
	return out, e
}
func (s *runtimeSetup) selectModel(ctx context.Context, r api.SetupRequest) (api.SetupState, error) {
	out, e := s.modelCatalog(ctx, r.Settings, catalogRead)
	if e != nil {
		return out, e
	}
	found := false
	var effort string
	var capability *api.ModelOption
	for _, m := range out.Models {
		if m.Value == r.Model && !m.NoAuth {
			found = true
			if m.Parameters != nil {
				capability = m.Parameters
				effort = capability.DefaultEffort
			}
		}
	}
	if !found {
		return out, errors.New(s.app.text("selectAvailableModel", nil))
	}
	if r.Parameters != nil {
		v := *r.Parameters
		if capability == nil || v.Model != r.Model || v.Profile != "" ||
			api.ValidateWorkExecution(v, []api.ModelOption{*capability}) != nil {
			return out, errors.New(s.app.text("selectAvailableModel", nil))
		}
	}
	delete(s.prepared, r.Settings.Runtime)
	dir, _ := providerDirectory(s.app.root, r.Settings.Runtime)
	defaults := api.ExecutionSettings{ApprovalMode: "workspace-write"}
	if r.Settings.Runtime == "codex" {
		defaults.ApprovalMode = "auto"
	}
	preferences, e := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), defaults)
	if e != nil {
		return out, e
	}
	preferences.Model = r.Model
	preferences.ServiceTier = ""
	preferences.Effort = ""
	if r.Settings.Runtime == "codex" {
		preferences.Effort = effort
	}
	if r.Parameters != nil {
		preferences.Effort, preferences.ServiceTier = r.Parameters.Effort, r.Parameters.ServiceTier
	}
	if s.app.Backend.RuntimeSettings() == r.Settings && s.app.currentEngine().Snapshot().Connection == "ready" {
		e = s.app.Backend.SaveExecutionSettings(ctx, preferences)
	} else {
		e = localstate.Write(filepath.Join(dir, "execution.json"), preferences)
	}
	if e == nil {
		applySetupSelection(&out, preferences)
	}
	return out, e
}
func (s *runtimeSetup) Activate(ctx context.Context, v api.RuntimeSettings) error {
	ctx, order, done := s.app.conversationSelections.begin(ctx)
	defer done()
	if err := lockwait.Lock(ctx, &s.mu); err != nil {
		return err
	}
	defer s.mu.Unlock()
	out, e := s.preparedState(ctx, v)
	if e != nil {
		return e
	}
	if out.State != "ready" {
		return &api.SetupBlockedError{Code: "runtime_not_ready", Message: s.app.text("completeRuntimeConnectionFirst", nil)}
	}

	if !s.reconnectRequired && s.canReuseRuntime(v) {
		if err := s.app.confirmExistingRuntime(ctx, order, v); err != nil {
			return err
		}
		s.metadataMu.Lock()
		s.pending, s.fresh = "", false
		s.metadataMu.Unlock()
		return nil
	}
	first := !s.app.HasRuntimeChoice()
	var selection []api.WorkExecutionSettings
	if first && out.SelectedExecution != nil {
		// The initial Engine can predate this preference file. Apply and
		// confirm the chosen parameters before publishing the Runtime binding.
		selection = append(selection, *out.SelectedExecution)
	}
	if e = s.app.activateRuntimeSelection(ctx, order, v, first, selection...); e != nil {
		delete(s.prepared, v.Runtime)
		return e
	}
	s.reconnectRequired = false
	s.rememberPreparation(ctx, out)
	s.activePreparation = s.prepared[v.Runtime]
	s.activeEngine = s.app.currentEngine()
	s.metadataMu.Lock()
	s.pending = ""
	s.fresh = false
	s.metadataMu.Unlock()
	return nil
}
func (s *runtimeSetup) Dismiss() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := localstate.Write(filepath.Join(s.app.root, "setup.json"), struct {
		Dismissed bool `json:"dismissed"`
	}{true}); e != nil {
		return e
	}
	s.metadataMu.Lock()
	s.fresh = false
	s.metadataMu.Unlock()
	return nil
}

func (a *Application) HasRuntimeChoice() bool {
	return !backend.SetupRequired(a.Backend)
}

// Only infer legacy choices at startup. Connect can persist a new thread
// before model validation or the active Runtime commit has succeeded.
func (a *Application) hasSavedRuntimeChoice() bool {
	if _, err := os.Stat(filepath.Join(a.root, "runtime.json")); !os.IsNotExist(err) {
		return true
	}
	if codex.HasLegacyRuntimeChoice(filepath.Join(a.root, "conversation.json")) {
		return true
	}
	// Only pre-Notebook identities imply the historical Codex default. Creating
	// personal data offline must not silently choose a Runtime on next launch.
	var legacy struct {
		Version         int `json:"version"`
		PersonalVersion int `json:"personalVersion"`
	}
	b, e := os.ReadFile(filepath.Join(a.root, "bot.json"))
	return e == nil && json.Unmarshal(b, &legacy) == nil && legacy.Version == 1 && legacy.PersonalVersion == 0
}
func (a *Application) PrepareRestart() error { return a.Backend.PrepareRestart(a.guardRuntimeChange) }
