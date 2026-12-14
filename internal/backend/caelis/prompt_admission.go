package caelis

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type pollingKey struct{}

var errObservationYielded = errors.New("background observation yielded to user input")

// lockPrompt preserves the mutation queue. Only a passive poll GET, never a
// command, connection recovery or foreground observation, may be interrupted.
func (s *Session) lockPrompt(ctx context.Context) (func(), error) {
	started := time.Now()
	s.mu.Lock()
	s.promptWaiters++
	if s.yieldRead != nil {
		s.yieldRead(errObservationYielded)
	}
	s.mu.Unlock()
	unlock, err := s.lockNativeStep(ctx, "resident")
	s.mu.Lock()
	s.promptWaiters--
	s.mu.Unlock()
	if err != nil || time.Since(started) >= time.Second {
		s.diagnostics.Write(diagnosticlog.Record{Level: "warning", Component: "caelis", Code: "prompt_admission", Phase: "wait", ProcessingMS: time.Since(started).Milliseconds()})
	}
	return unlock, err
}

// Serialize mutations on the same target without holding a binding-wide
// mutex during another Session's HTTP request. A cancelled waiter never
// acquires the gate later. Connection changes still exclude all native work.
func (s *Session) lockNativeStep(ctx context.Context, key string) (func(), error) {
	for {
		release, waiting := s.claimTarget(key)
		if release != nil {
			if err := lockwait.RLock(ctx, &s.step); err != nil {
				release()
				return nil, err
			}
			return func() { s.step.RUnlock(); release() }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-waiting:
		}
	}
}

func (s *Session) claimTarget(key string) (func(), <-chan struct{}) {
	done := make(chan struct{})
	if waiter, held := s.activeSteps.LoadOrStore(key, done); held {
		return nil, waiter.(chan struct{})
	}
	return func() { s.activeSteps.Delete(key); close(done) }, nil
}

// A connected poll holds a shared connection lease. Reserve only the target
// being observed. A busy target keeps its retry budget for the next pass.
func (s *Session) pollTarget(ctx context.Context, key, target string, observe func() error) error {
	selected, _ := ctx.Value(pollingKey{}).(observationPlan)
	if selected == nil {
		return observe()
	}
	if ctx.Err() != nil {
		s.mu.Lock()
		s.yieldObservationsLocked(selected)
		s.mu.Unlock()
		return errObservationYielded
	}
	defer delete(selected, key)
	release, _ := s.claimTarget(target)
	if release == nil {
		s.mu.Lock()
		if budget := s.observationBudgets[key]; budget != nil {
			budget.Yield()
		}
		s.mu.Unlock()
		return nil
	}
	defer release()
	return observe()
}

// Completed targets remove their own keys. An exhausted pass or a foreground
// interruption must not consume the remaining sessions' observation budgets.
func (s *Session) yieldObservationsLocked(selected observationPlan) {
	for name := range selected {
		if budget := s.observationBudgets[name]; budget != nil {
			budget.Yield()
		}
	}
	clear(selected)
}

// Yield passive reads only. An interrupted GET cannot supply evidence,
// spend a retry, clear an idle proof or disconnect the Host. Completed
// requests in the same pass keep their own receipts.
func (s *Session) pollRead(ctx context.Context, key string, read func(context.Context) error) error {
	selected, _ := ctx.Value(pollingKey{}).(observationPlan)
	if selected == nil || key != "" && !selected[key] {
		return read(ctx)
	}
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	s.mu.Lock()
	if s.promptWaiters != 0 || work.Err() != nil {
		s.yieldObservationsLocked(selected)
		s.mu.Unlock()
		return errObservationYielded
	}
	s.yieldRead = cancel
	s.mu.Unlock()
	err := work.Err()
	if err == nil {
		err = read(work)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.yieldRead = nil
	if context.Cause(work) == errObservationYielded {
		s.yieldObservationsLocked(selected)
		return errObservationYielded
	}
	delete(selected, key)
	return err
}
