package app

import (
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend"
)

var ErrManagedChannelHandoff = errors.New("channel handoff pending")

// PrepareIdleUpdate waits for the resident and task ledger to settle before
// admitting scheduled installation. Failed preflight leaves admission open.
func (a *Application) PrepareIdleUpdate() error {
	return a.prepareManagedUpdate(updateManagedIdle)
}

// PrepareManualUpdate handles the explicit managed Web install action.
func (a *Application) PrepareManualUpdate() error {
	return a.prepareManagedUpdate(updateManagedManual)
}

func (a *Application) prepareManagedUpdate(mode updateMode) error {
	if a.setup != nil {
		if !a.setup.mu.TryLock() {
			return errUpdateAdmissionBusy
		}
		defer a.setup.mu.Unlock()
		if p := a.setup.InstallProgress(); p.State == "running" || p.State == "unknown" {
			return errors.New("runtime installation pending")
		}
	}
	return a.prepareUpdate(mode)
}

func (a *Application) guardManagedUpdate() error {
	// Do not call guardRuntimeChange here: task admission already holds its
	// owner lock, and the scheduler holds its step lock.
	// Original async questions can outlive their native transcript page.
	// The interaction ledger owns their current state, including dismissal.
	if a.textControl != nil && !a.textControl.ChatQuestionsIdle() {
		return errors.New("question pending")
	}
	// PrepareRestart holds backend admission. Read the engines directly,
	// including the selected engine before the first resident has started.
	engines := a.residentEngines()
	if len(engines) == 0 {
		engines = append(engines, a.currentEngine())
	}
	for _, engine := range engines {
		if err := backend.CheckSessionIdle(engine.Snapshot()); err != nil {
			return err
		}
	}
	return nil
}

func (a *Application) updateInProgress() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.updatePrepared || a.closed
}
