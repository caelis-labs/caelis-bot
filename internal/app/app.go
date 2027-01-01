// Package app composes product services without a desktop toolkit or OS APIs.
// Native entry points provide effects; adapters retain execution authority.
package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botmemory"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/machines"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	"github.com/caelis-labs/caelis-bot/internal/weixin"
)

// Host provides native effects. None of these callbacks select a backend or own
// a conversation. Closing a window must not call Application.Close.
type Host struct {
	SkillAuthoring fs.FS
	ProductAssets  fs.FS
	// Locale is read when presenting host-generated UI, never during model execution.
	Locale              func() i18n.Locale
	Diagnostics         *diagnosticlog.Logger
	ResolveFiles        func([]string) ([]api.InputFile, error)
	ConsumeFiles        func([]string) error
	OpenURL             func(string) error
	RevealFile          func(string) error
	TrashFile           func(string) error
	Gesture             func(string) error
	Notify              func(id, title, body string, reminder bool)
	DismissNotification func(id string)
	Observe             func(api.Snapshot)
	ObserveTasks        func([]api.TaskPreview, bool)
	ReportError         func(error)
	RuntimeChanged      func(string, bool) error
}

type Application struct {
	questionReceiptAttempts map[string]int
	localWork               *localWorkers
	peer                    *peerHost
	machines                *machines.Service
	setup                   *runtimeSetup
	Backend                 *backend.Service
	Telegram                *telegram.Bridge
	Weixin                  *weixin.Bridge
	textControl             *textchannel.Store
	replyRoutes             *replyroute.Store
	engine                  api.Engine
	engineMu                sync.RWMutex
	resolve                 factoryResolver
	lifecycleMu             sync.Mutex
	host                    Host
	root                    string
	mu                      sync.Mutex
	pluginAdmission         sync.Mutex
	pluginSyncMu            sync.Mutex
	pluginSyncRunning       bool
	pluginSyncPending       bool
	pluginSyncRevision      uint64
	pluginSyncError         bool
	pluginChanges           map[string]uint64 // Package-local desired revisions awaiting projection.
	updateMu                sync.Mutex
	started, closed         bool
	updatePrepared          bool
	pendingConnections      atomic.Int32 // admitted under lifecycleMu, native I/O runs unlocked
	deferredRestores        []string     // one-shot startup restores blocked by a prepared update
	cancel                  context.CancelFunc
	runtimeCtx              context.Context
	conversationSelections  conversationSelections
	startupCancel           context.CancelFunc
	workers                 sync.WaitGroup
	companion               *bot.Runtime
	bridge                  *bot.Bridge
	eventCallbacks          *eventcallback.Service
	residentMu              sync.RWMutex
	residents               map[string]*residentRuntime
	tasks                   *tasks.Manager
	personal                *botmemory.Store
	notebook                *notebook.Vault
	skillPath               string
	plugins                 *plugins.Manager
	workspacePluginMu       sync.Mutex
	pluginDetailMu          sync.Mutex
	pluginIndexMu           sync.Mutex
	pluginDetailCache       map[pluginDetailKey]pluginDetailCacheEntry
	closeOnce               sync.Once
	closeErr                error
}

func New(root string, host Host) (*Application, error) {
	return newApplication(root, host, resolveProvider)
}

func (a *Application) currentEngine() api.Engine {
	a.engineMu.RLock()
	defer a.engineMu.RUnlock()
	return a.engine
}

func (a *Application) setEngine(engine api.Engine) {
	a.engineMu.Lock()
	a.engine = engine
	a.engineMu.Unlock()
}

func newApplication(root string, host Host, resolve factoryResolver) (application *Application, err error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New(i18n.Text(i18n.DefaultLocale, "host.appDataDirMustBeFullPath", nil))
	}
	if host.Diagnostics == nil {
		host.Diagnostics = diagnosticlog.NewAsync(filepath.Join(root, "Logs"))
		defer func() {
			if application == nil {
				host.Diagnostics.Close()
			}
		}()
	}
	settingsFile := filepath.Join(root, "runtime.json")
	settings, err := backend.LoadRuntimeSettings(settingsFile, "codex")
	runtimeReadErr := err
	if err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	factory, err := resolve(settings.Runtime)
	if err != nil {
		runtimeReadErr = errors.Join(runtimeReadErr, err)
		settings = api.RuntimeSettings{Runtime: "codex"}
		factory, err = resolve("codex")
		if err != nil {
			return nil, err
		}
	}
	if factory.ID != settings.Runtime || factory.Open == nil {
		return nil, errors.New(i18n.Text(i18n.DefaultLocale, "host.backendFactoryMismatch", nil))
	}
	directory, err := providerDirectory(root, factory.ID)
	if err != nil {
		return nil, err
	}
	executionFile := filepath.Join(directory, "execution.json")
	execution, err := backend.LoadExecutionSettings(executionFile, factory.Defaults)
	if err != nil {
		execution = factory.Defaults
		if factory.ID == "codex" {
			execution.ApprovalMode = "ask"
		}
		if host.ReportError != nil {
			host.ReportError(err)
		}
	}
	workExecutionFile := filepath.Join(directory, "work-execution.json")
	workExecution, err := backend.LoadWorkExecutionSettings(workExecutionFile)
	if err != nil {
		workExecution = api.WorkExecutionSettings{}
		if host.ReportError != nil {
			host.ReportError(err)
		}
	}
	engine, err := factory.Open(providerConfig{Diagnostics: host.Diagnostics, Settings: settings, Execution: execution, WorkExecution: workExecution,
		WorkDirectory: filepath.Join(directory, "Work"), WorkRoot: filepath.Join(root, "Tasks"), ConversationFile: filepath.Join(directory, "conversation.json")})
	if err != nil {
		runtimeReadErr = errors.Join(runtimeReadErr, err)
		settings = api.RuntimeSettings{Runtime: factory.ID}
		engine, err = factory.Open(providerConfig{Diagnostics: host.Diagnostics, Settings: settings, Execution: execution, WorkExecution: workExecution,
			WorkDirectory: filepath.Join(directory, "Work"), WorkRoot: filepath.Join(root, "Tasks"), ConversationFile: filepath.Join(directory, "conversation.json")})
		if err != nil {
			return nil, err
		}
	}
	if err = requireAssistant(engine, factory.ID); err != nil {
		if engine != nil {
			err = errors.Join(err, closeRuntimeEngine(engine))
		}
		return nil, err
	}
	if runtimeReadErr == nil {
		if err = backend.SaveRuntimeProfile(root, settings); err != nil && host.ReportError != nil {
			host.ReportError(err)
		}
	}
	service := backend.NewService(engine, host.ResolveFiles, host.ConsumeFiles, host.OpenURL, host.RevealFile)
	// An unreadable decision ledger cannot authorize replay. Check it before
	// launching IM writers or acquiring optional service resources.
	control, err := textchannel.Open(root, service.Decide)
	if err != nil {
		return nil, errors.Join(err, service.Shutdown())
	}
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	if err := backend.ConfigureScreenMedia(service, filepath.Join(root, "ScreenMedia")); err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	if err := backend.ConfigureMessageMedia(service, filepath.Join(root, "MessageMedia")); err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	app := &Application{Backend: service, engine: engine, resolve: resolve, root: root, host: host, textControl: control, residents: make(map[string]*residentRuntime)}
	service.SetResidentEngines(app.residentEngines)
	service.SetResidentSubmitter(app.residentSubmitter)
	service.ConfigureWorkerQuestions(control.WorkerQuestionCards, control.WorkerPendingInputTasks)
	service.ConfigureWorkerTaskApprovals(func() []api.Approval { return app.allApprovalSnapshot().Approvals })
	app.plugins, err = plugins.OpenWorkspace(root)
	if err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	service.SetBotPluginSource(app.PluginSnapshot)
	for _, err := range []error{
		service.ConfigurePredictions(filepath.Join(root, "composer-predictions.json")),
		service.ConfigurePresentation(filepath.Join(directory, "preview.json")),
		service.ConfigureDraft(filepath.Join(directory, "draft.json")),
	} {
		if err != nil && host.ReportError != nil {
			host.ReportError(err)
		}
	}
	service.ConfigureRuntime(settingsFile, settings)
	service.ConfigureRuntimeReadError(runtimeReadErr)
	service.ConfigureExecution(executionFile, execution)
	service.ConfigureWorkExecution(workExecutionFile, workExecution)
	app.configureRuntimeManagement()
	app.configureSetup()
	if err = app.configureWorkers(); err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	app.machines, err = machines.OpenWithCredentialCleanup(filepath.Join(root, "Machines"), app.localWork, machines.DeleteLegacyCredential)
	app.machines.SetDiagnostics(host.Diagnostics.Write)
	if err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	service.ConfigureMachines(app.machines)
	if err = app.configureWorkerPeer(); err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	app.replyRoutes, err = replyroute.Open(root)
	service.SetReplyRoutes(app.replyRoutes)
	if err != nil && host.ReportError != nil {
		host.ReportError(err)
	}
	service.ConfigureLegacyRemoteCommand(app.legacyRemoteCommand)
	showNotice := func(notice textchannel.Notice) {
		service.ObserveChat(api.Snapshot{Items: []api.Item{{ID: "control:" + notice.ID, Kind: "controlNotice", Text: notice.Text, Status: "completed", SeenAt: notice.SeenAt}}})
	}
	app.textControl.SetNoticeObserver(showNotice)
	app.textControl.SetQuestionReplyOutcomeObserver(service.ResolveQuestionReply)
	app.textControl.SetQuestionReplyObserver(func(item api.Item) {
		service.ObserveChat(api.Snapshot{Items: []api.Item{item}})
	})
	app.textControl.SetAsyncUpdateObserver(func(item api.Item) {
		if !strings.HasPrefix(item.ID, "worker-question:") || app.textControl.PresentedQuestion(item.ID) {
			service.ObserveChat(api.Snapshot{Items: []api.Item{item}})
		}
	})
	app.textControl.SetResidentSnapshot(app.residentSnapshot)
	app.textControl.SetAsyncAnswerer(func(ctx context.Context, in textchannel.Inbound, modelInput string) (api.Receipt, error) {
		return backend.SubmitRemote(ctx, service, api.Submission{ID: in.ID, Text: in.Text, ModelInputOverride: modelInput, SystemOwner: in.RuntimeOwner}, nil)
	})
	app.textControl.SetAsyncWorkAnswerer(app.answerWorkerQuestion)
	service.SetQuestionLifecycle(app.textControl.ProjectQuestions, app.textControl.Revision, app.textControl.DismissQuestion)
	service.SetChatQuestions(app.textControl.ActiveChatQuestions)
	service.SetQuestionReceiptReader(app.textControl.ReadQuestionReceipt)
	service.SetCommandHandler(func(ctx context.Context, input api.Submission) (api.Receipt, bool, error) {
		if !textchannel.RecognizedCommand(input.Text) {
			return api.Receipt{}, false, nil
		}
		feedback := app.textControl.Handle(ctx, textchannel.Inbound{Channel: "desktop", Conversation: "local", ID: input.ID, Text: input.Text}, service.Snapshot())
		return api.Receipt{ID: input.ID, Outcome: "accepted", Message: feedback}, true, nil
	})
	service.SetQuestionAnswerer(func(ctx context.Context, shortID, binding, value, requestID string) string {
		return app.textControl.HandleDesktopQuestion(ctx, requestID, shortID, binding, value, service.Snapshot())
	})
	app.textControl.SetInboundObserver(func(in textchannel.Inbound) {
		if origin, ok := app.textControl.OriginOf(in.ID); ok {
			if origin.Channel != in.Channel {
				return
			}
		} else {
			if err := app.textControl.RecordOrigin(in.ID, textchannel.Origin{Channel: in.Channel, Conversation: in.Conversation}); err != nil {
				return
			}
		}
		app.recordInteraction()
		body := app.textControl.DisplayInput(in, false)
		item := api.Item{ID: "control-input:" + in.ID, RequestID: in.ID, Kind: "user", Text: body, Status: "accepted"}
		if in.Channel == "telegram" || in.Channel == "weixin" {
			command := body == in.Text && textchannel.RecognizedCommand(in.Text)
			item.RemoteCommand = &command
		}
		service.ObserveChat(api.Snapshot{Items: []api.Item{item}})
	})
	recordInput := func(in textchannel.Inbound, secret bool) {
		if in.ID == "" || app.textControl.RecordOrigin(in.ID, textchannel.Origin{Channel: in.Channel, Conversation: in.Conversation}) != nil {
			return
		}
		body := app.textControl.DisplayInput(in, secret)
		command := body == in.Text && in.ControlCommand
		status := in.InputStatus
		if status == "" {
			status = "received"
		}
		service.ObserveChat(api.Snapshot{Items: []api.Item{{ID: "channel-input:" + in.ID, RequestID: in.ID, Kind: "user", Text: body, Status: status, RemoteCommand: &command}}})
	}
	// Import only the previous visible window into the local IM transcript.
	// Delivery ledgers still prevent any channel from replaying old notices.
	notices := app.textControl.Notices()
	if len(notices) > 32 {
		notices = notices[len(notices)-32:]
	}
	for _, notice := range notices {
		showNotice(notice)
	}
	if app.Telegram == nil {
		remote, remoteErr := telegram.Open(app.root, telegram.Host{
			Snapshot:    app.Backend.Snapshot,
			ReplyRoutes: app.replyRoutes,
			Resident:    app.channelControls(),
			Cards:       textchannel.NewCardProjector(app.host.ProductAssets),
			Diagnostics: app.host.Diagnostics.Write,
			Recovery:    app.Backend.RecoveryState,
			Recover:     app.Backend.RecoverIfCurrent,
			Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
				return backend.SubmitRemote(ctx, app.Backend, in, files)
			},
			Interrupt: app.Backend.Interrupt, Decide: app.Backend.Decide,
			Artifact:    func(id string) (string, error) { return backend.ResolveRemoteArtifact(app.Backend, id) },
			ScreenImage: func(id string) ([]byte, error) { return backend.ScreenImageBytes(app.Backend, id) },
			Chinese:     func() bool { return app.locale() == i18n.Chinese },
			TextControl: app.textControl,
			RecordInput: recordInput,

			ApprovalSnapshot: func() api.Snapshot {
				// Refresh after Telegram's edit lock without rebuilding chat history.
				return app.allApprovalSnapshot().WithoutWorkerApprovals()
			},
		})
		if remoteErr != nil {
			if app.host.ReportError != nil {
				app.host.ReportError(remoteErr)
			}
		}
		if remote != nil {
			app.Telegram = remote
			backend.ObserveSubmissions(app.Backend, remote.Accepted)
		}
	}
	if app.Weixin == nil {
		remote, remoteErr := weixin.Open(app.root, weixin.Host{
			Diagnostics: app.host.Diagnostics,
			Snapshot:    app.channelSnapshot,
			ReplyRoutes: app.replyRoutes,
			Resident:    app.channelControls(),
			Cards:       textchannel.NewCardProjector(app.host.ProductAssets),
			WorkStates:  app.workerStates,
			Recovery:    app.Backend.RecoveryState,
			Interrupt:   app.Backend.Interrupt,
			Artifact:    func(id string) (string, error) { return backend.ResolveRemoteArtifact(app.Backend, id) },
			Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
				return backend.SubmitRemote(ctx, app.Backend, in, files)
			},
			TextControl: app.textControl,
			RecordInput: recordInput,
		})
		if remoteErr != nil && app.host.ReportError != nil {
			app.host.ReportError(remoteErr)
		}
		app.Weixin = remote
	}
	return app, nil
}

// The current product promises a resident secretary with owned work delegation.
// A chat-only adapter can be tested independently, but must not silently replace it.
func requireAssistant(engine api.Engine, id string, loc ...i18n.Locale) error {
	l := i18n.DefaultLocale
	if len(loc) > 0 && loc[0] != "" {
		l = loc[0]
	}
	provider, ok := engine.(api.Provider)
	if !ok || provider.ProviderInfo().ID != id {
		return errors.New(i18n.Text(l, "host.backendIdentityMismatch", nil))
	}
	if _, ok := engine.(api.SnapshotObserver); !ok {
		return errors.New(i18n.Text(l, "host.backendMissingObservation", nil))
	}
	if _, ok := engine.(api.BotToolBinder); !ok {
		return errors.New(i18n.Text(l, "host.backendMissingBotTools", nil))
	}
	if _, ok := engine.(api.WorkRuntime); !ok {
		return errors.New(i18n.Text(l, "host.backendMissingDelegation", nil))
	}
	if _, ok := engine.(api.SystemDelivery); !ok {
		return errors.New(i18n.Text(l, "host.backendMissingReporting", nil))
	}
	return nil
}

// PreparePersonal makes local data available even before selecting/logging into
// a Runtime. It starts no model, scheduler, tool transport or execution session.
func (a *Application) PreparePersonal() error {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.preparePersonalLocked()
}
func (a *Application) preparePersonalLocked() error {
	if a.closed || a.updatePrepared {
		return errors.New(a.text("host.appStopped"))
	}
	if a.companion == nil {
		// Preserve a legacy choice before upgrading the offline identity.
		if a.HasRuntimeChoice() {
			if _, e := os.Stat(filepath.Join(a.root, "runtime.json")); errors.Is(e, os.ErrNotExist) {
				if e = localstate.Write(filepath.Join(a.root, "runtime.json"), a.Backend.RuntimeSettings()); e != nil {
					return e
				}
			}
		}
		resident, err := bot.NewForRuntime(filepath.Join(a.root, "bot.json"), a.currentEngine().(api.Provider).ProviderInfo().ID, a.host.Gesture)
		if err != nil {
			return err
		}
		if _, ok := a.currentEngine().(api.IdleConversationRenewal); ok {
			resident.ConfigureIdleConversation(a.Backend.BotConversationActivity)
		}
		a.companion = resident
		resident.ConfigureDiagnostics(a.host.Diagnostics)
		if a.personal != nil {
			if err := resident.ConfigurePersonal(a.personal); err != nil {
				return err
			}
		}
	}
	resident := a.companion
	report := func(err error) {
		if err != nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
	}
	if a.personal == nil {
		personal, err := botmemory.Open(context.Background(), filepath.Join(a.root, "personal"), resident.State().ID)
		if err == nil {
			err = resident.ConfigurePersonal(personal)
		}
		if err != nil {
			if personal != nil {
				personal.Close()
			}
			report(err)
		} else {
			a.personal = personal
		}
	}
	if a.notebook == nil {
		vault, err := notebook.OpenVault(filepath.Join(a.root, notebook.DirectoryName))
		if err == nil {
			a.Backend.StartBotHistoryArchive(a.root)
			marker := filepath.Join(a.root, "notebook-migration.json")
			if _, e := os.Stat(marker); errors.Is(e, os.ErrNotExist) && a.personal != nil {
				profile, e := a.personal.LegacyProfile(context.Background())
				err = e
				if err == nil {
					err = vault.Migrate(filepath.Join(a.root, "personal", "notebook"), marker, profile, time.Now())
				}
			} else if e == nil {
				err = vault.Migrate("", marker, "", time.Now())
			} else if e != nil && !errors.Is(e, os.ErrNotExist) {
				err = e
			}
			if err == nil {
				err = vault.Refresh(context.Background(), time.Now())
			}
		}
		if err != nil {
			if vault != nil {
				vault.Close()
			}
			report(err)
		} else {
			a.notebook = vault
			resident.ConfigureNotebook(vault)
		}
	}
	if a.skillPath == "" {
		path, err := botskills.InstallWithAuthoring(a.root, a.host.SkillAuthoring)
		if err != nil {
			report(err)
		} else {
			a.skillPath = path
		}
	}

	return nil
}

func (a *Application) recordInteraction() {
	a.mu.Lock()
	resident := a.companion
	a.mu.Unlock()
	if resident != nil {
		resident.RecordInteraction()
	}
}

func (a *Application) beginUserActivity() func() {
	a.mu.Lock()
	resident := a.companion
	a.mu.Unlock()
	if resident == nil {
		return func() {}
	}
	done, err := resident.BeginUserActivity()
	if err != nil && a.host.ReportError != nil {
		a.host.ReportError(err)
	}
	return done
}

// Start runs only after native surfaces are ready. It binds the private tools
// before connecting, then starts bounded observation and resident scheduling.
func (a *Application) Start() error {
	a.pluginAdmission.Lock()
	defer a.pluginAdmission.Unlock()
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	if err := a.startRuntime(); err != nil {
		return err
	}
	a.queueWorkspaceExtensions()
	return nil
}

func (a *Application) startRuntime() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.preparePersonalLocked(); err != nil {
		return err
	}
	if a.started {
		a.prepareTasksLocked()
		return nil
	}
	resident := a.companion
	resident.ConfigureWorkerInteractions(residentInteractions{a, resident})
	if a.eventCallbacks == nil {
		if svc, cbErr := eventcallback.Start(a.root, eventcallback.Options{Warn: a.host.ReportError}); cbErr != nil {
			if a.host.ReportError != nil {
				a.host.ReportError(cbErr)
			}
		} else {
			a.eventCallbacks = svc
		}
	}
	engine := a.currentEngine()
	entry, err := a.bindResident(engine, a.Backend.RuntimeSettings(), resident)
	if err != nil {
		return err
	}
	a.residentMu.Lock()
	a.residents[entry.settings.Runtime] = entry
	a.residentMu.Unlock()
	a.pluginSyncMu.Lock()
	a.pluginSyncRevision = entry.pluginRevision
	a.pluginSyncMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel, a.runtimeCtx, a.bridge, a.started = cancel, ctx, entry.bridge, true
	a.prepareTasksLocked()
	a.Backend.SetBotStatus(resident.Status)
	a.Backend.SetUserActivityObserver(a.beginUserActivity)
	a.Backend.SetInteractionObserver(a.recordInteraction)
	resident.Start(engine)
	a.Backend.SetUserSubmitter(resident.SubmitUser)
	if a.Telegram != nil {
		a.Telegram.Start()
	}
	if a.Weixin != nil {
		a.Weixin.Start()
	}
	a.workers.Go(func() { a.localWork.Observe(ctx) })
	a.workers.Go(func() { a.machines.Observe(ctx) })
	a.workers.Go(func() { a.runWorkerQuestions(ctx) })
	a.workers.Go(func() { a.runTaskWatchlist(ctx) })
	a.workers.Go(func() {
		if err := a.Backend.Connect(ctx); err == nil {
			a.queuePluginReconcile()
		}
		a.Backend.RunNotebookMaintenance(ctx, filepath.Join(a.root, notebook.DirectoryName), func() bool {
			return ctx.Err() == nil && a.notebookMaintenanceIdle()
		})
	})
	a.observeResident(ctx, entry)
	if a.HasRuntimeChoice() {
		for _, other := range api.WorkerHarnesses {
			if other == entry.settings.Runtime {
				continue
			}
			a.workers.Go(func() { a.restoreResident(ctx, other) })
		}
	}
	return nil
}

func (a *Application) locale() i18n.Locale {
	if a != nil && a.host.Locale != nil {
		return a.host.Locale()
	}
	return i18n.English
}
func (a *Application) text(key string, args ...map[string]any) string {
	if !strings.HasPrefix(key, "host.") {
		key = "host." + key
	}
	var m map[string]any
	if len(args) > 0 {
		m = args[0]
	}
	return i18n.Text(a.locale(), key, m)
}

func (a *Application) WorkTerminal(ctx context.Context, id string) (api.TerminalTarget, error) {
	a.mu.Lock()
	m, stopped := a.tasks, a.closed
	a.mu.Unlock()
	if m == nil || stopped {
		return api.TerminalTarget{}, errors.New(a.text("taskNotConnected", nil))
	}
	return m.WorkTerminal(ctx, id)
}

// Close is the explicit application-exit boundary. Cancellation stops wakeups
// before the adapter cleans only owned work; shared servers remain alive.
func (a *Application) Close() error {
	a.conversationSelections.stop()
	if a.setup != nil && a.setup.codexInstallation != nil {
		a.setup.codexInstallation.close()
	}
	// Setup actions acquire updateMu before changing the resident binding.
	// Drain them before taking the shutdown locks, never in the opposite order.
	if a.setup != nil {
		a.setup.mu.Lock()
		defer a.setup.mu.Unlock()
	}
	defer a.host.Diagnostics.Close()
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closed = true
		if a.startupCancel != nil {
			a.startupCancel()
		}
		if a.cancel != nil {
			a.cancel()
		}
		resident := a.companion
		entries := a.residents
		updating := a.updatePrepared
		a.mu.Unlock()
		// Owners can block on I/O or call back into the app during teardown.
		// Admission is closed and lifecycleMu still fences resident changes.
		a.closeErr = errors.Join(a.closeErr, a.closeWorkerPeer())
		if a.machines != nil {
			a.machines.Close()
		}
		if resident != nil && len(entries) == 0 {
			resident.Stop()
		}
		for _, entry := range entries {
			entry.bot.Stop()
		}
		if a.localWork != nil {
			a.localWork.stopWorkerSelections()
		}
		if a.Telegram != nil {
			if updating {
				a.closeErr = errors.Join(a.closeErr, a.Telegram.CloseForUpdate())
			} else {
				a.Telegram.Close()
			}
		}
		if a.Weixin != nil {
			if updating {
				a.closeErr = errors.Join(a.closeErr, a.Weixin.CloseForUpdate())
			} else {
				a.Weixin.Close()
			}
		}
		if a.setup != nil {
			a.setup.quotas.Close()
			if a.setup.nativeCatalogs != nil {
				a.closeErr = errors.Join(a.closeErr, a.setup.nativeCatalogs.Close())
			}
			if a.setup.catalogs != nil {
				a.closeErr = errors.Join(a.closeErr, a.setup.catalogs.Close())
			}
			a.setup.codex.Close()
			a.setup.connections.Close()
		}
		if updating {
			a.closeErr = errors.Join(a.closeErr, a.Backend.ShutdownForUpdate())
		} else {
			a.closeErr = errors.Join(a.closeErr, a.Backend.Shutdown())
		}
		if resident != nil && len(entries) == 0 {
			resident.Close()
		}
		active := a.currentEngine()
		for _, entry := range entries {
			entry.bot.Close()
			entry.bridge.Close()
			if entry.engine == active {
				continue
			}
			if _, owned := entry.engine.(retainedWorker); owned {
				continue
			}
			if updating {
				a.closeErr = errors.Join(a.closeErr, detachRuntimeObserver(context.Background(), entry.engine))
			} else {
				a.closeErr = errors.Join(a.closeErr, closeRuntimeEngine(entry.engine))
			}
		}
		// A startup worker may still be waiting to enter PreparePersonal or
		// Start. It must acquire lifecycleMu to observe closed and exit.
		a.lifecycleMu.Unlock()
		a.workers.Wait()
		a.lifecycleMu.Lock()
		if a.localWork != nil {
			if updating {
				a.closeErr = errors.Join(a.closeErr, a.localWork.CloseForUpdate())
			} else {
				a.closeErr = errors.Join(a.closeErr, a.localWork.Close())
			}
		}
		if a.eventCallbacks != nil {
			a.closeErr = errors.Join(a.closeErr, a.eventCallbacks.Close())
		}
		if a.notebook != nil {
			a.closeErr = errors.Join(a.closeErr, a.notebook.Close())
		}
		if a.personal != nil {
			a.closeErr = errors.Join(a.closeErr, a.personal.Close())
		}
	})
	return a.closeErr
}

func (a *Application) AttachmentStorage() (api.AttachmentStorage, error) {
	media, err := backend.ScreenMediaStorage(a.Backend, false, nil)
	if err != nil {
		return media, err
	}
	worker, err := a.workerFileStorage(context.Background(), false, nil)
	media = addAttachmentStorage(media, worker)
	if err != nil {
		return media, err
	}
	if source, ok := a.currentEngine().(api.AttachmentProvider); ok {
		info, err := source.AttachmentStorage()
		if err != nil {
			return info, err
		}
		info = addAttachmentStorage(info, media)
		info.CanClean = (info.CanClean || media.CanClean) && info.Notice == "" && a.guardRuntimeChange() == nil
		return info, nil
	}
	media.CanClean = media.CanClean && a.guardRuntimeChange() == nil
	return media, nil
}
func (a *Application) CleanAttachments(ctx context.Context) (api.AttachmentStorage, error) {
	if err := a.guardRuntimeChange(); err != nil {
		return api.AttachmentStorage{}, err
	}
	if _, err := a.workerFileStorage(ctx, false, nil); err != nil {
		return api.AttachmentStorage{}, err
	}
	if source, ok := a.currentEngine().(api.AttachmentProvider); ok && a.host.TrashFile != nil {
		if _, err := source.TrashOldAttachments(ctx, a.host.TrashFile); err != nil {
			return api.AttachmentStorage{}, err
		}
	}
	if a.host.TrashFile == nil {
		return api.AttachmentStorage{}, errors.New(a.text("backendNoAttachmentClean", nil))
	}
	if _, err := backend.ScreenMediaStorage(a.Backend, true, a.host.TrashFile); err != nil {
		return api.AttachmentStorage{}, err
	}
	if _, err := a.workerFileStorage(ctx, true, a.host.TrashFile); err != nil {
		return api.AttachmentStorage{}, err
	}
	return a.AttachmentStorage()
}
