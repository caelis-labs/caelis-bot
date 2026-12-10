package acp

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

// PrepareDetachForUpdate retains saved ACP Sessions. An active stdio
// child still needs this observer to complete its turn.
func (e *Engine) PrepareDetachForUpdate(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	if s := e.resident; s != nil && s.active != nil && s.active.stopSent {
		done := s.active.done
		e.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		e.mu.Lock()
	}
	defer e.mu.Unlock()
	return e.checkUpdateDetachLocked()
}

func (e *Engine) checkUpdateDetachLocked() error {
	for _, worker := range e.workers {
		c := worker.connection
		if c != nil && (worker.active != nil || worker.Task.Status == "sending" || len(worker.draftPrompts) != 0 ||
			len(worker.recoveryInputs) != 0 || worker.recovering || (c.draftState != "" && c.draftState != "idle")) {
			return errors.New("an active ACP Worker still uses this process's stdio transport")
		}
	}
	for _, resident := range e.residents() {
		if resident.active != nil {
			return errors.New("an ACP conversation still uses this process's stdio transport")
		}
	}
	return nil
}

func (e *Engine) DetachForUpdate(ctx context.Context) error { return e.close(ctx, true) }
