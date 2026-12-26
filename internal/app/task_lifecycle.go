package app

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// Startup and recovery use the same manager and observers. lifecycleMu
// stabilizes the resident set, mu protects publication to app readers.
// An unavailable ledger must not prevent chat or a resident switch.
func (a *Application) prepareTasksLocked() {
	if a.tasks != nil {
		return
	}
	if err := a.openTasksLocked(); err != nil && a.host.ReportError != nil {
		a.host.ReportError(err)
	}
}

func (a *Application) openTasksLocked() error {
	manager, err := tasks.Open(filepath.Join(a.root, "tasks.json"), filepath.Join(a.root, "Tasks"),
		a.currentEngine().(api.Provider).ProviderInfo().ID, a.machines, a, func() api.Snapshot { return a.currentEngine().Snapshot() })
	if err != nil {
		return err
	}
	// The task ledger retains dispatching IDs until their original receipt
	// settles. Failure to copy them into a second store must not hide tasks
	// or change their state. System delivery has its own admission guard.
	if receipts := manager.LegacySystemReceipts(); len(receipts) != 0 {
		if err := a.companion.ImportSystemReceipts(receipts); err != nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
		for _, entry := range a.residents {
			a.importHostReports(entry.engine, manager)
		}
	}
	manager.SetLocale(a.locale)
	manager.ConfigureDiagnostics(a.host.Diagnostics)
	a.watchTaskPresentation(manager)
	manager.ObserveStartsWithContext(a.observeTaskStart)
	a.configureInteractionLifecycle(manager)
	a.configureTaskFiles(manager)
	for _, entry := range a.residents {
		if err := entry.bot.ConfigureTasks(manager, residentReports{a, entry.engine, manager}); err != nil {
			return err
		}
	}
	a.tasks = manager
	a.Backend.ConfigureWorkerFiles(filepath.Join(a.root, "WorkerFiles"), manager)
	a.Backend.ConfigureWorkerTaskView(manager)
	return nil
}

func (a *Application) importHostReports(engine api.Engine, manager *tasks.Manager) {
	if importer, ok := engine.(interface{ ImportHostReportIDs([]string) error }); ok {
		if err := importer.ImportHostReportIDs(manager.HostReportIDs()); err != nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
	}
}

func (a *Application) observeTaskStart(ctx context.Context, task api.Task) {
	if task.Outcome != "accepted" && task.Outcome != "sent" && !task.InputPending {
		return
	}
	status := task.Status
	if status == "unknown" {
		status = "pending"
	}
	turnKey := ""
	if invocation, ok := api.ToolInvocationFromContext(ctx); ok {
		turnKey = invocation.TurnKey
	}
	a.Backend.ObserveChat(api.Snapshot{Items: []api.Item{{
		ID: "task-start:" + task.ID, TurnKey: turnKey, Kind: "assistant", Text: task.Title,
		Status: "completed", Task: &api.TaskPresentation{ID: task.ID, Title: task.Title, Status: status},
	}}})
}

func (a *Application) runWorkerQuestions(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		a.observeWorkerQuestions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *Application) runTaskWatchlist(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		a.mu.Lock()
		manager := a.tasks
		a.mu.Unlock()
		if manager == nil {
			continue
		}
		if err := manager.RefreshWatchlist(); err != nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
		recovery := a.Backend.RecoveryState()
		if recovery.Automatic || recovery.InProgress {
			continue
		}
		ids, err := manager.ClaimUnknownNotices()
		if a.host.ReportError != nil {
			if err != nil {
				a.host.ReportError(err)
			} else if len(ids) > 0 {
				// Uncertainty is diagnostic state. Keep the original receipts.
				a.host.ReportError(errors.New("warning: task outcome remains unconfirmed; original receipts retained"))
			}
		}
	}
}

func (a *Application) notebookMaintenanceIdle() bool {
	a.mu.Lock()
	manager, available := a.tasks, a.notebook != nil && !a.closed && !a.updatePrepared
	a.mu.Unlock()
	if !available || !manager.NotebookIdle() || a.guardConversationChange() != nil || a.currentEngine().Snapshot().Connection != "ready" {
		return false
	}
	for _, e := range a.residentEngines() {
		v := e.Snapshot()
		if v.CanInterrupt || v.Phase == "working" || v.Phase == "starting" || v.Phase == "sending" || v.Phase == "unknown" || v.LastReceipt.Outcome == "unknown" {
			return false
		}
	}
	return true
}
