package app

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func (a *Application) queuePluginIndex() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	// Disabling a package can also invalidate a previously saved index
	// before the Runtime has started.
	parent := cmp.Or(a.runtimeCtx, context.Background())
	a.workers.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		if err := a.syncPluginIndex(ctx); err != nil && parent.Err() == nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
	})
}

func (a *Application) workspaceMCPChanged() bool {
	adapter, ok := a.currentEngine().(interface{ BotWorkspaceMCPChanged() bool })
	return ok && adapter.BotWorkspaceMCPChanged()
}

func (a *Application) queueWorkspaceExtensions() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started || a.closed {
		return
	}
	parent := cmp.Or(a.runtimeCtx, context.Background())
	a.workers.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		if err := a.consumeWorkspacePluginRequest(ctx); err != nil && parent.Err() == nil && a.host.ReportError != nil {
			a.host.ReportError(err)
		}
		if parent.Err() == nil && a.workspaceMCPChanged() {
			a.queuePluginReconcile()
		}
	})
}

func (a *Application) pluginSelection() plugins.Selection {
	if a.plugins == nil {
		return plugins.Selection{}
	}
	return a.plugins.Selection()
}

func pluginProjectionPending(engine api.Engine) bool {
	tracker, ok := engine.(interface{ BotPluginProjectionPending() bool })
	return ok && tracker.BotPluginProjectionPending()
}

// Package and credential writes confirm first. Runtime assembly follows on a
// separate worker and never changes the original management result.
func (a *Application) queuePluginReconcile() {
	a.schedulePluginReconcile(true)
}

// Cancelling a handoff is not a new management or recovery signal. Only
// wake work that was queued before or during the pause.
func (a *Application) resumePluginReconcile() {
	a.schedulePluginReconcile(false)
}

func (a *Application) schedulePluginReconcile(newSignal bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started || a.closed {
		return // Start reads the latest confirmed selection before connecting.
	}
	a.pluginSyncMu.Lock()
	defer a.pluginSyncMu.Unlock()
	if newSignal {
		a.pluginSyncPending = true
		a.pluginSyncError = false
	}
	if a.updatePrepared || !a.pluginSyncPending || a.pluginSyncRunning {
		return
	}
	a.pluginSyncRunning = true
	parent := cmp.Or(a.runtimeCtx, context.Background())
	a.workers.Go(func() { a.reconcilePlugins(parent) })
}

func (a *Application) observePluginReadiness(connection string, priorConnection *string, priorRecoveryPending *bool) {
	pending := false
	if recovery, ok := a.currentEngine().(interface{ BotPluginRecoveryPending() bool }); ok {
		pending = recovery.BotPluginRecoveryPending()
	}
	if connection == "ready" && (*priorConnection != "ready" || *priorRecoveryPending && !pending) {
		// Ready owners can resolve the original receipt without disconnecting.
		// The adapter retains the unknown-operation fence until readback ends.
		a.queuePluginReconcile()
	}
	*priorConnection, *priorRecoveryPending = connection, pending
}

// A new management or recovery signal may arrive while the previous Runtime
// attempt is finishing. Consume only that queued signal; an unresolved native
// receipt is still fenced by the adapter and is never redispatched here.
func (a *Application) finishFailedPluginReconcile() bool {
	a.pluginSyncMu.Lock()
	defer a.pluginSyncMu.Unlock()
	a.pluginSyncError = true
	if a.pluginSyncPending {
		return true
	}
	a.pluginSyncRunning = false
	return false
}

// A queued worker can lose pluginAdmission to update preflight. Put the
// signal back under the same locks as resume so cancellation cannot miss it.
func (a *Application) pausePluginReconcile() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.updatePrepared {
		return false
	}
	a.pluginSyncMu.Lock()
	a.pluginSyncPending = true
	a.pluginSyncRunning = false
	a.pluginSyncMu.Unlock()
	return true
}

func (a *Application) reconcilePlugins(parent context.Context) {
	for {
		a.pluginSyncMu.Lock()
		if !a.pluginSyncPending || parent.Err() != nil {
			a.pluginSyncRunning = false
			a.pluginSyncMu.Unlock()
			return
		}
		a.pluginSyncPending = false
		a.pluginSyncMu.Unlock()

		if lockwait.Lock(parent, &a.pluginAdmission) != nil {
			continue
		}
		if a.pausePluginReconcile() {
			a.pluginAdmission.Unlock()
			return
		}
		engine := a.currentEngine()
		selection := a.pluginSelection()
		a.pluginSyncMu.Lock()
		alreadyProjected := selection.Revision == a.pluginSyncRevision
		a.pluginSyncMu.Unlock()
		if alreadyProjected && !a.workspaceMCPChanged() && !pluginProjectionPending(engine) {
			a.pluginAdmission.Unlock()
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		adapter, ok := engine.(api.PluginConfigurator)
		if !ok {
			a.pluginAdmission.Unlock()
			cancel()
			if a.finishFailedPluginReconcile() {
				continue
			}
			return
		}
		a.mu.Lock()
		closed := a.closed
		a.mu.Unlock()
		var err error
		projectedRevision := uint64(0)
		dispatched := false
		if !closed {
			err = adapter.WithBotPluginAdmission(ctx, func(apply func(context.Context, plugins.Selection) error) error {
				// Actions may have changed while waiting for the Runtime lock.
				// Publish the newest confirmed selection once that lock is ours.
				latest := a.pluginSelection()
				projectedRevision = latest.Revision
				dispatched = true
				return apply(ctx, latest)
			})
		}
		if err == nil && dispatched && pluginProjectionPending(engine) {
			// A disconnected adapter can stage tools for creation. Wait for
			// readiness before acknowledging a retained Session's projection.
			a.pluginAdmission.Unlock()
			cancel()
			continue
		}
		a.pluginAdmission.Unlock()
		cancel()
		if closed {
			a.pluginSyncMu.Lock()
			a.pluginSyncRunning = false
			a.pluginSyncMu.Unlock()
			return
		}
		if !dispatched && errors.Is(err, context.DeadlineExceeded) {
			// The Runtime lock was never acquired, so no native update was
			// dispatched. Wait for a free turn and retry the latest selection.
			a.pluginSyncMu.Lock()
			a.pluginSyncPending = true
			a.pluginSyncMu.Unlock()
			select {
			case <-parent.Done():
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if err == nil && !dispatched {
			err = errors.New("plugin Runtime admission returned without applying a selection")
		}
		if err != nil {
			// An unknown native result retains its original receipt in the
			// adapter. No automatic redispatch follows this error.
			if a.finishFailedPluginReconcile() {
				continue
			}
			return
		}
		latestRevision := a.pluginSelection().Revision
		a.residentMu.Lock()
		for _, entry := range a.residents {
			if entry.engine == engine {
				a.pluginSyncMu.Lock()
				entry.pluginRevision = projectedRevision
				a.pluginSyncMu.Unlock()
				break
			}
		}
		a.residentMu.Unlock()
		a.pluginSyncMu.Lock()
		if engine == a.currentEngine() {
			a.pluginSyncRevision = projectedRevision
			a.pluginSyncError = false
		}
		if latestRevision != projectedRevision {
			a.pluginSyncPending = true
		}
		a.pluginSyncMu.Unlock()
		if a.plugins != nil {
			if cleanupErr := a.plugins.ConfirmOAuthProjection(projectedRevision); cleanupErr != nil && a.host.ReportError != nil {
				a.host.ReportError(cleanupErr)
			}
		}
		a.pluginDetailMu.Lock()
		a.pluginDetailCache = nil
		a.pluginDetailMu.Unlock()
		indexCtx, indexCancel := context.WithTimeout(parent, 5*time.Second)
		if err := a.syncPluginIndex(indexCtx); err != nil && a.host.ReportError != nil &&
			!(parent.Err() == context.Canceled && errors.Is(err, context.Canceled)) {
			a.host.ReportError(err)
		}
		indexCancel()
	}
}
