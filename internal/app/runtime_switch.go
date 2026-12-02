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
)

// Prepare the destination in its own provider namespace. The selected route
// remains usable during the handshake. Commit only changes future admission.
func (a *Application) activateRuntime(ctx context.Context, settings api.RuntimeSettings, first bool, model ...api.WorkExecutionSettings) error {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.pluginAdmission.Lock()
	defer a.pluginAdmission.Unlock()
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()

	a.mu.Lock()
	stopped := a.closed || a.updatePrepared
	a.mu.Unlock()
	if stopped {
		return errors.New(a.text("appStopped"))
	}
	if first {
		if err := a.guardRuntimeActivation(settings.Runtime); err != nil {
			return err
		}
	}
	if err := a.startRuntime(); err != nil {
		return err
	}

	current := a.Backend.CurrentRuntimeBinding()
	entry, target, err := a.prepareResident(ctx, settings)
	if err != nil {
		return err
	}
	if entry.engine.Snapshot().Connection != "ready" {
		if source, ok := entry.engine.(api.RecoverySource); ok && source.RecoveryState().Automatic {
			return errors.New(a.text("completeRuntimeConnectionFirst"))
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
			return errors.New(a.text("completeRuntimeConnectionFirst"))
		}
		if entry.engine.Snapshot().Connection != "ready" {
			return errors.New(a.text("completeRuntimeConnectionFirst"))
		}
	}
	if len(model) != 0 {
		if current.Engine == target.Engine && !first {
			v := current.Execution
			v.Model, v.Effort, v.ServiceTier = model[0].Model, model[0].Effort, model[0].ServiceTier
			return a.Backend.SaveExecutionSettings(ctx, v)
		}
		if err := changeResidentModel(ctx, &target, model[0]); err != nil {
			return err
		}
	}
	if current.Engine == target.Engine && !first {
		return nil
	}
	if err := backend.SaveRuntimeProfile(a.root, settings); err != nil {
		return err
	}
	dir, _ := providerDirectory(a.root, settings.Runtime)
	if err := a.Backend.CommitRuntime(ctx, target, first, func() error {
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
	}, entry.bot.Status, entry.bot.SubmitUser); err != nil {
		return err
	}
	entry.bot.Start(entry.engine)
	entry.bot.RequestTick()
	a.queuePluginReconcile()
	return nil
}

func changeResidentModel(ctx context.Context, binding *backend.RuntimeBinding, model api.WorkExecutionSettings) error {
	owner, ok := binding.Engine.(api.ExecutionProvider)
	if !ok {
		return errors.New("conversation model unavailable")
	}
	v := binding.Execution
	v.Model, v.Effort, v.ServiceTier = model.Model, model.Effort, model.ServiceTier
	if err := owner.ChangeExecution(ctx, v, func() error { return localstate.Write(binding.ExecutionFile, v) }); err != nil {
		return err
	}
	binding.Execution = v
	return nil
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
		var adopted *acp.Engine
		if settings.Runtime == acp.Antigravity {
			a.localWork.mu.Lock()
			adopted, _ = a.localWork.owners[settings.Runtime].(*acp.Engine)
			a.localWork.mu.Unlock()
		}
		if adopted != nil {
			if err := adopted.EnableResident(ctx, acp.AntigravityAgent(settings.CLIPath), target.Execution); err != nil {
				return nil, target, err
			}
			engine = adopted
		} else {
			// Hand off a Worker-only facade before opening a second ledger writer.
			if err := a.localWork.BeginResidentSwitch(ctx, settings.Runtime); err != nil {
				return nil, target, err
			}
			defer a.localWork.EndResidentSwitch()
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
		}
		entry, err = a.preparePeer(engine, settings)
		if err != nil {
			if adopted != nil {
				adopted.DiscardResident()
			} else {
				closeRuntimeEngine(engine)
			}
			return nil, target, err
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
	if runtime == "codex" && !codex.HasResidentBinding(filepath.Join(dir, "conversation.json")) ||
		runtime == "caelis" && !caelis.HasResidentBinding(dir) || runtime == acp.Antigravity && !acp.HasResidentBinding(dir) {
		return
	}
	a.lifecycleMu.Lock()
	a.mu.Lock()
	stopped := a.closed
	a.mu.Unlock()
	if stopped || ctx.Err() != nil {
		a.lifecycleMu.Unlock()
		return
	}
	entry, _, err := a.prepareResident(ctx, saved)
	a.lifecycleMu.Unlock()
	if err != nil {
		return
	}
	entry.bot.Start(entry.engine)
	connectCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	_ = entry.engine.Connect(connectCtx)
}

func closeRuntimeEngine(engine api.Engine) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = engine.Close(ctx)
}
