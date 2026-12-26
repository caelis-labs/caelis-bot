package app

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
)

type updateMode uint8

// Returned only before pausing a channel, checkpointing an owner or
// interrupting work. No handoff has begun while runtime admission is busy.
var errUpdateAdmissionBusy = errors.New("runtime operation pending")

const (
	updateDesktop updateMode = iota
	updateManagedIdle
	updateManagedManual
)

// PrepareUpdate freezes new user, task and scheduled admission. Native owners
// retain unresolved work and original receipts across the update handoff; an
// explicit install request must not wait for an approval or Worker to finish.
// The caller must Close or CancelUpdate on success.
func (a *Application) PrepareUpdate() error {
	return a.prepareUpdate(updateDesktop)
}

func (a *Application) prepareUpdate(mode updateMode) error {
	idleOnly := mode == updateManagedIdle
	manual := mode == updateManagedManual
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	// A Runtime projection can still be changing the workspace or waiting
	// for a native reload receipt. Do not race it with a restart.
	if !a.pluginAdmission.TryLock() {
		return errUpdateAdmissionBusy
	}
	defer a.pluginAdmission.Unlock()
	// Startup, ledger repair and restoreResident can also publish owners.
	// Freeze that set before checking and pausing it.
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	a.mu.Lock()
	tasks, started, closed, prepared := a.tasks, a.started, a.closed, a.updatePrepared
	a.mu.Unlock()
	if closed {
		return errors.New(a.text("host.appStopped"))
	}
	if prepared {
		return errors.New("正在重新启动")
	}
	if a.pendingConnections.Load() != 0 {
		return errUpdateAdmissionBusy
	}
	if idleOnly && started && tasks == nil {
		return errors.New("task state unavailable")
	}
	committed := false
	if mode != updateDesktop {
		defer func() {
			if !committed {
				a.resumeUpdateChannels()
			}
		}()
		if idleOnly {
			if err := a.guardManagedUpdate(); err != nil {
				return err
			}
		}
		if a.Telegram != nil {
			if err := a.Telegram.PrepareUpdate(); err != nil {
				return ErrManagedChannelHandoff
			}
		}
		if a.Weixin != nil {
			if err := a.Weixin.PrepareUpdate(); err != nil {
				return ErrManagedChannelHandoff
			}
		}
	}
	guard := func() error { return a.guardUpdateOwners(mode) }
	// Drain each scheduler separately before taking task or backend admission.
	// A running Tick may itself need either lock to submit a report.
	for _, entry := range a.residents {
		if err := entry.bot.PauseIfIdle(func() error {
			if idleOnly {
				return backend.CheckSessionIdle(entry.engine.Snapshot())
			}
			return nil
		}); err != nil {
			return err
		}
		defer func() {
			if !committed {
				entry.bot.ResumeAfterUpdate()
			}
		}()
	}
	if tasks != nil {
		pause := tasks.PauseForUpdate
		if idleOnly {
			pause = tasks.PauseIfIdle
		}
		if err := pause(guard); err != nil {
			return err
		}
		defer func() {
			if !committed {
				tasks.ResumeAfterUpdate()
			}
		}()
	} else if err := guard(); err != nil {
		return err
	}
	// Any user input that raced with the pause has now drained through this
	// admission lock. Recheck detach readiness against its latest native state.
	if err := a.Backend.PrepareRestart(guard); err != nil {
		return err
	}
	if manual {
		defer func() {
			if !committed {
				a.Backend.CancelRestart()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := a.Backend.InterruptForUpdate(ctx)
		cancel()
		if err != nil {
			return err
		}
		if err := a.Backend.CanDetachForUpdate(); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.updatePrepared = true
	a.mu.Unlock()
	committed = true
	return nil
}

// Recheck under both task and resident admission. The manual path interrupts
// only the current conversation before its final detach preflight.
func (a *Application) guardUpdateOwners(mode updateMode) error {
	if mode == updateManagedIdle {
		if err := a.guardManagedUpdate(); err != nil {
			return err
		}
	}
	active := a.currentEngine()
	for _, entry := range a.residents {
		if entry.engine == active {
			continue
		}
		if _, owned := entry.engine.(retainedWorker); owned {
			// The Worker pool checks native detach support. Its legacy
			// fallback only sees tasks, so also check the conversation.
			if _, ok := entry.engine.(interface{ DetachForUpdate(context.Context) error }); !ok {
				if err := backend.CheckSessionIdle(entry.engine.Snapshot()); err != nil {
					return err
				}
			}
			continue
		}
		if err := backend.PrepareRuntimeDetach(entry.engine); err != nil {
			return err
		}
	}
	if mode != updateManagedManual {
		if err := a.Backend.CanDetachForUpdate(); err != nil {
			return err
		}
	}
	if a.localWork != nil {
		return a.localWork.CanDetachForUpdate()
	}
	return nil
}

func (a *Application) CancelUpdate() {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	a.mu.Lock()
	if !a.updatePrepared || a.closed {
		a.mu.Unlock()
		return
	}
	tasks := a.tasks
	a.updatePrepared = false
	a.mu.Unlock()
	a.resumePluginReconcile()
	if tasks != nil {
		tasks.ResumeAfterUpdate()
	}
	a.Backend.CancelRestart()
	for _, entry := range a.residents {
		entry.bot.ResumeAfterUpdate()
	}
	a.resumeUpdateChannels()
	for _, runtime := range a.deferredRestores {
		a.workers.Go(func() { a.restoreResident(a.runtimeCtx, runtime) })
	}
	a.deferredRestores = nil
}

func (a *Application) resumeUpdateChannels() {
	if a.Telegram != nil {
		a.Telegram.ResumeAfterUpdate()
	}
	if a.Weixin != nil {
		a.Weixin.ResumeAfterUpdate()
	}
}
