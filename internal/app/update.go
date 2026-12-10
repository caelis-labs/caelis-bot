package app

import (
	"context"
	"errors"
	"time"
)

type updateMode uint8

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
	a.mu.Lock()
	resident, tasks, closed, prepared := a.companion, a.tasks, a.closed, a.updatePrepared
	a.mu.Unlock()
	if closed {
		return errors.New(a.text("host.appStopped"))
	}
	if prepared {
		return errors.New("正在重新启动")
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
	guard := func() error {
		a.mu.Lock()
		closed := a.closed
		a.mu.Unlock()
		if closed {
			return errors.New(a.text("host.appStopped"))
		}
		if idleOnly {
			if err := a.guardManagedUpdate(); err != nil {
				return err
			}
		}
		if !manual {
			if err := a.Backend.CanDetachForUpdate(); err != nil {
				return err
			}
		}
		if a.localWork != nil {
			return a.localWork.CanDetachForUpdate()
		}
		return nil
	}
	pauseTasks := func() error {
		if tasks != nil {
			if idleOnly {
				return tasks.PauseIfIdle(guard)
			}
			return tasks.PauseForUpdate(guard)
		}
		return guard()
	}
	// Do not hold Backend admission while waiting for a running scheduled Tick:
	// Tick can itself be waiting for that admission lock to submit.
	var err error
	if resident != nil {
		err = resident.PauseIfIdle(pauseTasks)
	} else {
		err = pauseTasks()
	}
	if err != nil {
		return err
	}
	// Any user input that raced with the pause has now drained through this
	// admission lock. Recheck detach readiness against its latest native state.
	defer func() {
		if committed {
			return
		}
		if tasks != nil {
			tasks.ResumeAfterUpdate()
		}
		if resident != nil {
			resident.ResumeAfterUpdate()
		}
	}()
	if err = a.Backend.PrepareRestart(guard); err != nil {
		return err
	}
	if manual {
		defer func() {
			if !committed {
				a.Backend.CancelRestart()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = a.Backend.InterruptForUpdate(ctx)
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

func (a *Application) CancelUpdate() {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	a.mu.Lock()
	resident, tasks := a.companion, a.tasks
	a.updatePrepared = false
	a.mu.Unlock()
	if tasks != nil {
		tasks.ResumeAfterUpdate()
	}
	if resident != nil {
		resident.ResumeAfterUpdate()
	}
	a.Backend.CancelRestart()
	a.resumeUpdateChannels()
}

func (a *Application) resumeUpdateChannels() {
	if a.Telegram != nil {
		a.Telegram.ResumeAfterUpdate()
	}
	if a.Weixin != nil {
		a.Weixin.ResumeAfterUpdate()
	}
}
