package app

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func (a *Application) activateRuntime(ctx context.Context, settings api.RuntimeSettings, first bool, model ...api.WorkExecutionSettings) error {
	ctx, order, done := a.conversationSelections.begin(ctx)
	defer done()
	return a.activateRuntimeSelection(ctx, order, settings, first, model...)
}

func (a *Application) activateRuntimeSelection(ctx context.Context, order uint64, settings api.RuntimeSettings, first bool, model ...api.WorkExecutionSettings) error {
	selections := &a.conversationSelections
	provider := selections.provider(settings.Runtime)
	if err := lockwait.Lock(ctx, provider); err != nil {
		return err
	}
	defer provider.Unlock()

	entry, target, err := a.beginResidentConnection(ctx, settings, func(prepare func() error) error {
		return a.withRuntimeSelectionLocks(ctx, order, func() error {
			first = first && !a.HasRuntimeChoice()
			if first {
				if err := a.guardRuntimeActivation(settings.Runtime); err != nil {
					return err
				}
			}
			if err := a.startRuntime(); err != nil {
				return err
			}
			return prepare()
		})
	})
	if err != nil {
		return err
	}
	defer a.pendingConnections.Add(-1)

	// Connect and validate on the destination engine without holding the
	// application's update, plugin, or lifecycle locks.
	if entry.engine.Snapshot().Connection != "ready" {
		if source, ok := entry.engine.(api.RecoverySource); ok && source.RecoveryState().Automatic {
			return &api.SetupBlockedError{Code: "runtime_not_ready", Message: a.text("completeRuntimeConnectionFirst")}
		}
		if adapter, ok := entry.engine.(api.PluginConfigurator); ok {
			a.pluginSyncMu.Lock()
			entryRev := entry.pluginRevision
			a.pluginSyncMu.Unlock()
			if a.pluginSelection().Revision != entryRev {
				if err := lockwait.Lock(ctx, &a.pluginAdmission); err != nil {
					return err
				}
				var appliedRev uint64
				syncErr := adapter.WithBotPluginAdmission(ctx, func(apply func(context.Context, plugins.Selection) error) error {
					latest := a.pluginSelection()
					appliedRev = latest.Revision
					return apply(ctx, latest)
				})
				a.pluginAdmission.Unlock()
				if syncErr == nil && !pluginProjectionPending(entry.engine) {
					a.pluginSyncMu.Lock()
					entry.pluginRevision = appliedRev
					a.pluginSyncMu.Unlock()
				}
			}
		}
		connect := entry.engine.Connect
		if resident, ok := entry.engine.(*caelis.Session); ok && len(model) != 0 {
			connect = func(ctx context.Context) error { return resident.ConnectForModelSelection(ctx, model[0]) }
		}
		if err := connect(ctx); err != nil {
			a.host.Diagnostics.Write(diagnosticlog.Record{Component: "runtime_selection", Code: "target_unavailable"})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &api.SetupBlockedError{Code: "worker_runtime_unavailable", Message: a.text("completeRuntimeConnectionFirst")}
		}
		if entry.engine.Snapshot().Connection != "ready" {
			return &api.SetupBlockedError{Code: "worker_runtime_unavailable", Message: a.text("completeRuntimeConnectionFirst")}
		}
	}
	if err := selections.check(ctx, order); err != nil {
		return err
	}
	if len(model) != 0 {
		owner, ok := target.Engine.(api.ExecutionProvider)
		if !ok {
			return errors.New("conversation model unavailable")
		}
		v := target.Execution
		v.Model, v.Effort, v.ServiceTier = model[0].Model, model[0].Effort, model[0].ServiceTier
		if err := owner.ChangeExecution(ctx, v, func() error {
			// The adapter still owns its operation lock here. Only publish
			// local preferences, without taking Runtime admission or waiting
			// for a second adapter.
			selections.publication.Lock()
			defer selections.publication.Unlock()
			if err := selections.check(ctx, order); err != nil {
				return err
			}
			if err := a.runtimeSelectionAvailable(); err != nil {
				return err
			}
			if active, err := a.Backend.CommitExecutionPreference(target.Engine, v); active {
				return err
			}
			return localstate.Write(target.ExecutionFile, v)
		}); err != nil {
			return err
		}
		target.Execution = v
	}
	return a.withRuntimeSelectionLocks(ctx, order, func() error {
		return a.commitResidentSelection(ctx, order, entry, target, first && !a.HasRuntimeChoice())
	})
}

func (a *Application) runtimeSelectionAvailable() error {
	a.mu.Lock()
	stopped := a.closed || a.updatePrepared
	a.mu.Unlock()
	if stopped {
		return errors.New(a.text("appStopped"))
	}
	return nil
}

func (a *Application) withRuntimeSelectionLocks(ctx context.Context, order uint64, fn func() error) error {
	if err := lockwait.Lock(ctx, &a.updateMu); err != nil {
		return err
	}
	defer a.updateMu.Unlock()
	if err := lockwait.Lock(ctx, &a.pluginAdmission); err != nil {
		return err
	}
	defer a.pluginAdmission.Unlock()
	if err := lockwait.Lock(ctx, &a.lifecycleMu); err != nil {
		return err
	}
	defer a.lifecycleMu.Unlock()
	if err := a.conversationSelections.check(ctx, order); err != nil {
		return err
	}
	if err := a.runtimeSelectionAvailable(); err != nil {
		return err
	}
	return fn()
}

func (a *Application) confirmExistingRuntime(ctx context.Context, order uint64, settings api.RuntimeSettings) error {
	return a.withRuntimeSelectionLocks(ctx, order, func() error {
		return a.conversationSelections.publish(ctx, order, func() error {
			if a.Backend.RuntimeSettings() != settings {
				return &api.SetupBlockedError{Code: "runtime_not_ready", Message: a.text("completeRuntimeConnectionFirst")}
			}
			return nil
		})
	})
}

func (a *Application) commitResidentSelection(ctx context.Context, order uint64, entry *residentRuntime, target backend.RuntimeBinding, first bool) error {
	current := a.Backend.CurrentRuntimeBinding()
	if current.Engine == target.Engine && !first {
		return a.conversationSelections.publish(ctx, order, func() error { return nil })
	}
	settings := target.Settings
	// Draft and presentation files can change during the provider operation,
	// including while a previously active destination is being switched away.
	target, err := backend.PrepareRuntimeBinding(a.root, settings, target.Execution, target.Engine)
	if err != nil {
		return err
	}
	dir, _ := providerDirectory(a.root, settings.Runtime)
	commit := func() error {
		if err := backend.SaveRuntimeProfile(a.root, settings); err != nil {
			return err
		}
		if a.host.RuntimeChanged != nil && current.Engine != target.Engine {
			if err := a.host.RuntimeChanged(dir, first); err != nil {
				return err
			}
		}
		if err := backend.SaveActiveRuntimeSettings(a.root, settings); err != nil {
			if a.host.RuntimeChanged != nil && current.Engine != target.Engine {
				previous, _ := providerDirectory(a.root, current.Settings.Runtime)
				err = errors.Join(err, a.host.RuntimeChanged(previous, false))
			}
			return err
		}
		a.localWork.SwitchResident(settings.Runtime, target.Engine)
		a.mu.Lock()
		a.setEngine(target.Engine)
		a.companion, a.bridge = entry.bot, entry.bridge
		a.mu.Unlock()
		a.pluginSyncMu.Lock()
		a.pluginSyncRevision = entry.pluginRevision
		a.pluginSyncMu.Unlock()
		return nil
	}
	if err := a.Backend.CommitRuntime(ctx, target, first, func() error {
		return a.conversationSelections.publish(ctx, order, commit)
	}, entry.bot.Status, entry.bot.SubmitUser); err != nil {
		return err
	}
	entry.bot.Start(entry.engine)
	entry.bot.RequestTick()
	a.queuePluginReconcile()
	a.queuePluginIndex()
	return nil
}

type residentPromotionPending struct{ worker *acp.Engine }

func (*residentPromotionPending) Error() string { return "ACP Worker owner is busy" }

// Register successful preparation before dropping lifecycleMu. This lets
// update preflight see an in-flight handshake without serializing unrelated
// provider selections. The caller releases its slot after publication.
func (a *Application) beginResidentConnection(ctx context.Context, settings api.RuntimeSettings, withLocks func(func() error) error) (*residentRuntime, backend.RuntimeBinding, error) {
	for {
		var entry *residentRuntime
		var target backend.RuntimeBinding
		err := withLocks(func() error {
			var err error
			entry, target, err = a.prepareResident(ctx, settings)
			if err == nil {
				a.pendingConnections.Add(1)
			}
			return err
		})
		pending, ok := errors.AsType[*residentPromotionPending](err)
		if !ok {
			return entry, target, err
		}
		if err := pending.worker.WaitForResidentPromotion(ctx); err != nil {
			return nil, backend.RuntimeBinding{}, err
		}
	}
}

func (a *Application) prepareResident(ctx context.Context, settings api.RuntimeSettings) (*residentRuntime, backend.RuntimeBinding, error) {
	entry := a.residents[settings.Runtime]
	if entry != nil && entry.settings != settings {
		return nil, backend.RuntimeBinding{}, errors.New("the original Runtime uses a different connection")
	}
	factory, err := a.resolve(settings.Runtime)
	if err != nil {
		return nil, backend.RuntimeBinding{}, err
	}
	if factory.ID != settings.Runtime || factory.Open == nil {
		return nil, backend.RuntimeBinding{}, errors.New(a.text("backendFactoryMismatch"))
	}
	target, err := backend.PrepareRuntimeBinding(a.root, settings, factory.Defaults, nil)
	if err != nil {
		return nil, target, err
	}
	if entry == nil {
		var engine api.Engine
		owner := a.localWork.beginResidentSwitch(settings.Runtime)
		defer a.localWork.EndResidentSwitch()
		if adopted, ok := owner.(*acp.Engine); ok {
			agent, ok := registeredACPAgent(settings.Runtime, settings.CLIPath)
			if !ok {
				return nil, target, errors.New("ACP launcher is unavailable")
			}
			enabled, err := adopted.TryEnableResident(ctx, agent, target.Execution, func() error {
				var err error
				entry, err = a.preparePeer(adopted, settings)
				if err == nil && ctx.Err() != nil {
					entry.bot.Close()
					entry.bridge.Close()
					return ctx.Err()
				}
				return err
			})
			if err != nil {
				return nil, target, err
			}
			if !enabled {
				return nil, target, &residentPromotionPending{worker: adopted}
			}
			engine = adopted
		} else {
			// Hand off a Worker-only facade before opening a second ledger writer.
			if err := a.localWork.DetachTarget(ctx, settings.Runtime); err != nil {
				return nil, target, err
			}
			dir, err := providerDirectory(a.root, settings.Runtime)
			if err != nil {
				return nil, target, err
			}
			engine, err = factory.Open(providerConfig{
				Diagnostics: a.host.Diagnostics, Settings: settings, Execution: target.Execution,
				WorkExecution: target.Work, WorkDirectory: filepath.Join(dir, "Work"),
				WorkRoot: filepath.Join(a.root, "Tasks"), ConversationFile: filepath.Join(dir, "conversation.json"),
			})
			if err != nil {
				return nil, target, err
			}
			entry, err = a.preparePeer(engine, settings)
			if err != nil {
				return nil, target, errors.Join(err, closeRuntimeEngine(engine))
			}
		}
		a.residentMu.Lock()
		a.residents[settings.Runtime] = entry
		a.residentMu.Unlock()
		a.localWork.RetainResident(settings.Runtime, engine)
		a.observeResident(a.runtimeCtx, entry)
	}
	target.Engine = entry.engine
	return entry, target, nil
}

// Recover previously bound resident Sessions at process start. Worker-only
// configurations have no resident binding to restore.
func (a *Application) restoreResident(ctx context.Context, runtime string) {
	saved, err := a.setup.Profile(runtime)
	if err != nil {
		return
	}
	dir, err := providerDirectory(a.root, runtime)
	if err != nil {
		return
	}
	_, acpRuntime := registeredACPAgent(runtime, saved.CLIPath)
	if runtime == "codex" && !codex.HasResidentBinding(filepath.Join(dir, "conversation.json")) ||
		runtime == "caelis" && !caelis.HasResidentBinding(dir) || acpRuntime && !acp.HasResidentBinding(dir) {
		return
	}
	entry, _, err := a.beginResidentConnection(ctx, saved, func(prepare func() error) error {
		if err := lockwait.Lock(ctx, &a.lifecycleMu); err != nil {
			return err
		}
		defer a.lifecycleMu.Unlock()
		if a.closed {
			return context.Canceled
		}
		if a.updatePrepared {
			a.deferredRestores = append(a.deferredRestores, runtime)
			return context.Canceled
		}
		return prepare()
	})
	if err != nil {
		return
	}
	defer a.pendingConnections.Add(-1)
	entry.bot.Start(entry.engine)
	connectCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	_ = entry.engine.Connect(connectCtx)
}

func closeRuntimeEngine(engine api.Engine) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return engine.Close(ctx)
}
