package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/updates"
)

type residentRuntime struct {
	settings       api.RuntimeSettings
	engine         api.Engine
	bot            *bot.Runtime
	bridge         *bot.Bridge
	pluginRevision uint64
}

// Called with the application lifecycle locked. Both residents use the same
// Notebook, the same task manager, and provider-specific native bindings.
func (a *Application) bindResident(engine api.Engine, settings api.RuntimeSettings, resident *bot.Runtime) (*residentRuntime, error) {
	resident.ConfigureRenewalGuards(func() bool { return a.currentEngine() == engine }, func() bool {
		if a.textControl != nil {
			for _, q := range a.textControl.ActiveChatQuestions() {
				if !q.WorkerSource && q.InInteractionQueue(time.Now().Unix()) {
					return true
				}
			}
		}
		return false
	})
	resident.ConfigureNotebook(a.notebook)
	resident.ConfigureReplyRoutes(a.replyRoutes)
	resident.BindEngine(engine)

	notebookDir := filepath.Join(a.root, notebook.DirectoryName)
	if err := botworkspace.EnsureNotebookRules(notebookDir); err != nil {
		return nil, fmt.Errorf("prepare Notebook rules: %w", err)
	}
	skillPath, err := botskills.InstallProject(notebookDir, a.host.SkillAuthoring)
	if err != nil {
		return nil, err
	}
	configuredPluginRevision := uint64(0)
	bridge, err := bot.Serve(resident)
	if err == nil {
		var executable string
		executable, err = os.Executable()
		if err == nil {
			config := bridge.Config(executable)
			config.DeliverSystem = resident.SubmitSystem
			config.NotebookDirectory = notebookDir
			_, nativeApplication := engine.(*caelis.Session)
			_, directACP := engine.(api.ResidentMCPInvocation)
			if nativeApplication || directACP {
				config.ReadWorkspaceRules = func() (string, error) {
					return botworkspace.ReadNotebookRules(notebookDir)
				}
			}
			if directACP {
				// Available to ACP peers that need explicit workspace guidance.
				config.SkillInstructions = botskills.Instructions(skillPath)
			}
			if a.plugins != nil {
				config.Plugins = a.plugins.Selection()
			}
			configuredPluginRevision = config.Plugins.Revision
			config.RuntimeVersion = updates.Version
			config.PrepareContext = func(ctx context.Context) (api.ContextSeed, error) {
				a.mu.Lock()
				vault := a.notebook
				a.mu.Unlock()
				var seed api.ContextSeed
				if vault == nil {
					seed = api.ContextSeed{}
				} else {
					var err error
					seed, err = vault.PrepareContext(ctx)
					if err != nil {
						if a.host.ReportError != nil {
							a.host.ReportError(err)
						}
						return api.ContextSeed{}, err
					}
				}
				var handoff api.ContextSeed
				if session, renewedBy := api.ContextSession(ctx); session != "" {
					handoff = resident.PrepareHandoffContextFor(session, renewedBy)
				} else {
					handoff = resident.PrepareHandoffContext()
				}
				seed.Text += handoff.Text
				seed.HandoffDigest = handoff.HandoffDigest
				return seed, nil
			}
			config.ConsumeContext = func(seed api.ContextSeed) error {
				return resident.ConsumeHandoffContext(seed)
			}
			config.PrepareTurn = func(ctx context.Context) error {
				if err := a.syncPluginIndex(ctx); err != nil && a.host.ReportError != nil {
					a.host.ReportError(err)
				}
				a.mu.Lock()
				vault := a.notebook
				a.mu.Unlock()
				if vault != nil {
					if err := vault.Refresh(ctx, time.Now()); err != nil && a.host.ReportError != nil {
						a.host.ReportError(err)
					}
				}
				return nil
			}
			config.FinishTurn = func() {
				a.queueWorkspaceExtensions()
				// Core can assemble a fresh MCP manager during this turn. Refresh
				// the host index after readiness without delaying the Runtime's
				// completion notification or replaying any tool operation.
				if a.plugins != nil && len(a.plugins.Selection().Servers) != 0 {
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						if err := a.syncPluginIndex(ctx); err != nil && a.host.ReportError != nil {
							a.host.ReportError(err)
						}
					}()
				}
				a.mu.Lock()
				vault := a.notebook
				a.mu.Unlock()
				if vault != nil {
					if e := vault.Refresh(context.Background(), time.Now()); e != nil && a.host.ReportError != nil {
						a.host.ReportError(e)
					}
				}
			}
			err = engine.(api.BotToolBinder).ConfigureBotTools(config)
		}
	}
	if err != nil {
		if bridge != nil {
			bridge.Close()
		}
		return nil, err
	}
	if a.eventCallbacks != nil {
		resident.ConfigureEventCallbacks(a.eventCallbacks)
	}
	return &residentRuntime{settings: settings, engine: engine, bot: resident, bridge: bridge, pluginRevision: configuredPluginRevision}, nil
}

// Pinned previews cannot tell a resting character whether an unpinned
// Worker is still running. Reuse the existing in-memory activity projection.
func (a *Application) watchTaskPresentation(manager *tasks.Manager) {
	if a.host.ObserveTasks != nil {
		manager.ObserveWatchlist(func(previews []api.TaskPreview) {
			a.host.ObserveTasks(previews, manager.RunningCount() > 0)
		})
	}
}

func (a *Application) observeResident(ctx context.Context, entry *residentRuntime) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		observer := backend.NotificationObserver{Notify: a.host.Notify, Dismiss: a.host.DismissNotification, Locale: a.host.Locale}
		var revision uint64
		var priorConnection string
		var priorPluginRecoveryPending bool
		var historyRepairOwner string
		type admissionState struct {
			owner, turn, connection, phase, receipt, outcome string
			canSend, renewalReady                            bool
		}
		var priorAdmission admissionState
		for {
			snapshot, err := entry.engine.(api.SnapshotObserver).WaitSnapshot(ctx, revision)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if a.host.ReportError != nil {
					a.host.ReportError(err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				continue
			}
			revision = snapshot.Revision
			admission := admissionState{
				owner: snapshot.RuntimeOwner, turn: snapshot.CurrentTurn, connection: snapshot.Connection,
				phase: snapshot.Phase, receipt: snapshot.LastReceipt.ID, outcome: snapshot.LastReceipt.Outcome,
				canSend: snapshot.CanSend,
			}
			// Native feed sync can complete after CanSend without a new turn,
			// phase change or input receipt.
			if snapshot.CanSend {
				switch source := entry.engine.(type) {
				case interface{ ResidentRenewalReady() bool }:
					admission.renewalReady = source.ResidentRenewalReady()
				case api.ConversationStateSource:
					admission.renewalReady = source.ConversationState().Observed
				}
			}
			for i, item := range snapshot.Items {
				if len(item.AsyncQuestions) == 0 {
					continue
				}
				owner := item.ChatOwner
				if owner == "" {
					owner = snapshot.RuntimeOwner
				}
				card, cardErr := a.textControl.AsyncCard(item, owner)
				if cardErr != nil {
					if a.host.ReportError != nil {
						a.host.ReportError(cardErr)
					}
					continue
				}
				snapshot.Items[i] = card
			}
			if a.Weixin != nil {
				a.Weixin.ObserveTurn(a.approvalsForNotifications(snapshot))
			}
			a.replyRoutes.Observe(snapshot)
			a.Backend.ObserveChat(snapshot)
			// Register pending answers and the latest IM rows before the ready
			// edge wakes a resident that can now inspect conversation activity.
			if admission != priorAdmission {
				priorAdmission = admission
				entry.bot.RequestTick()
			}
			if snapshot.Connection == "ready" && snapshot.ChatOwner != "" && snapshot.RuntimeOwner != historyRepairOwner {
				historyRepairOwner = snapshot.RuntimeOwner
				a.workers.Go(func() { a.Backend.RepairCaelisChatHistory(ctx, entry.engine) })
			} else if snapshot.Connection != "ready" {
				historyRepairOwner = ""
			}
			if entry.engine != a.currentEngine() {
				continue
			}
			a.observePluginReadiness(snapshot.Connection, &priorConnection, &priorPluginRecoveryPending)
			snapshot.Approvals = append(snapshot.Approvals, a.retainedWorkerApprovals()...)
			// Notification suppression cannot retire a live native reference.
			if err := a.textControl.Reconcile(snapshot); err != nil && a.host.ReportError != nil {
				a.host.ReportError(err)
			}
			snapshot = a.approvalsForNotifications(snapshot)
			observer.Observe(snapshot)
			if a.host.Observe != nil {
				a.host.Observe(snapshot)
			}
			if a.host.ObserveTasks != nil {
				a.mu.Lock()
				manager := a.tasks
				a.mu.Unlock()
				if manager != nil {
					a.host.ObserveTasks(manager.TaskPreviews(), manager.RunningCount() > 0)
				}
			}
		}
	}()
}

func (a *Application) preparePeer(engine api.Engine, settings api.RuntimeSettings) (*residentRuntime, error) {
	if err := requireAssistant(engine, settings.Runtime, a.locale()); err != nil {
		return nil, err
	}
	a.mu.Lock()
	active, manager, vault, skills, personal := a.companion, a.tasks, a.notebook, a.skillPath, a.personal
	a.mu.Unlock()
	resident := active.ForProvider(settings.Runtime)
	resident.ConfigureDiagnostics(a.host.Diagnostics)
	resident.ConfigureWorkerInteractions(residentInteractions{a, resident})
	if personal != nil {
		if err := resident.ConfigurePersonal(personal); err != nil {
			return nil, err
		}
	}
	if _, ok := engine.(api.IdleConversationRenewal); ok {
		resident.ConfigureIdleConversation(a.Backend.BotConversationActivity)
	}
	if vault != nil && skills != "" {
		if err := resident.ConfigureDream(vault, skills); err != nil {
			return nil, err
		}
	}
	if manager != nil {
		if err := resident.ConfigureTasks(manager, residentReports{a, engine, manager}); err != nil {
			return nil, err
		}
	}
	entry, err := a.bindResident(engine, settings, resident)
	if err != nil {
		resident.Close()
	}
	return entry, err
}

// The manager has one producer loop, on the selected resident. Receipt reads
// are resolved through the shared delivery log and the original native owner.
type residentReports struct {
	app     *Application
	engine  api.Engine
	manager *tasks.Manager
}

func (r residentReports) ReportWork() (bool, bool) {
	if r.app.currentEngine() != r.engine {
		return false, false
	}
	return r.manager.ReportWork()
}
func (r residentReports) DeliverTaskReport(ctx context.Context) error {
	if r.app.currentEngine() != r.engine {
		return nil
	}
	return r.manager.DeliverTaskReport(ctx)
}
func (r residentReports) SetReportWake(func()) {
	r.manager.SetReportWake(r.app.requestResidentTick)
}

func (a *Application) requestResidentTick() {
	engine := a.currentEngine()
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	for _, entry := range a.residents {
		if entry.engine == engine {
			entry.bot.RequestTick()
			return
		}
	}
}

func (a *Application) ReportRuntime(ctx context.Context) string {
	a.localWork.mu.Lock()
	defer a.localWork.mu.Unlock()
	id, _ := a.localWork.admissionOwnerLocked(ctx)
	return id
}

func (a *Application) ReportReady(runtime string) bool {
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	entry := a.residents[runtime]
	return entry != nil && entry.engine.Snapshot().CanSend
}

func (a *Application) SubmitSystem(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	a.residentMu.RLock()
	entry := a.residents[message.ReportRuntime]
	a.residentMu.RUnlock()
	if entry == nil {
		return api.Receipt{ID: message.ID, Outcome: "rejected", Deferred: true}, nil
	}
	return entry.bot.SubmitSystem(ctx, message)
}

func (a *Application) SystemReceipt(id string) api.Receipt {
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	for _, entry := range a.residents {
		if receipt := entry.bot.SystemReceipt(id); receipt.Outcome == "accepted" || receipt.Outcome == "rejected" {
			return receipt
		}
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}

func (a *Application) residentEngines() []api.Engine {
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	engines := make([]api.Engine, 0, len(a.residents))
	for _, entry := range a.residents {
		engines = append(engines, entry.engine)
	}
	return engines
}

func (a *Application) residentSnapshot(owner string) (api.Snapshot, bool) {
	if owner != "" {
		for _, engine := range a.residentEngines() {
			if snapshot := engine.Snapshot(); snapshot.RuntimeOwner == owner {
				return snapshot, true
			}
		}
	}
	return api.Snapshot{}, false
}

func (a *Application) residentSubmitter(engine api.Engine) func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	for _, entry := range a.residents {
		if entry.engine == engine {
			return entry.bot.SubmitUser
		}
	}
	return nil
}
