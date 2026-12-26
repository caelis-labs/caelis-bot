package backend

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// CanDetachForUpdate checks whether this adapter can hand off its native state.
func (s *Service) CanDetachForUpdate() error {
	return PrepareRuntimeDetach(s.currentEngine())
}

// PrepareRuntimeDetach checks an active or retained native owner without
// releasing it. Detachable adapters checkpoint their own outstanding work.
func PrepareRuntimeDetach(engine api.Engine) error {
	if _, ok := engine.(interface{ DetachForUpdate(context.Context) error }); ok {
		if preparer, ok := engine.(interface{ PrepareDetachForUpdate(context.Context) error }); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			return preparer.PrepareDetachForUpdate(ctx)
		}
		return nil
	}
	return CheckSessionIdle(engine.Snapshot())
}

// CheckSessionIdle rejects activity that a legacy owner cannot hand off.
// Scheduled restarts require the same proof, even for detachable owners.
func CheckSessionIdle(v api.Snapshot) error {
	if v.CanInterrupt || v.Phase == "working" || v.Phase == "starting" ||
		v.Phase == "sending" || v.Phase == "unknown" || v.LastReceipt.Outcome == "unknown" {
		return errors.New("work pending")
	}
	if v.LoginPending {
		return errors.New("authorization pending")
	}
	for _, approval := range v.Approvals {
		if !approval.HistoryOnly && approval.Status != "resolved" {
			return errors.New("decision pending")
		}
	}
	for _, item := range v.Items {
		for _, q := range item.QuestionCards {
			switch q.State {
			case "answered", "dismissed", "expired", "cancelled", "completed":
			default:
				return errors.New("question pending")
			}
		}
	}
	return nil
}

// InterruptForUpdate runs after PrepareRestart freezes resident admission.
// It targets only the active conversation. The adapter owns its native receipt.
func (s *Service) InterruptForUpdate(ctx context.Context) error {
	engine := s.currentEngine()
	if !engine.Snapshot().CanInterrupt {
		return nil
	}
	err := engine.Interrupt(ctx)
	if err != nil && engine.Snapshot().CanInterrupt {
		return err
	}
	return nil
}

// ShutdownForUpdate releases this app's observation without converting active
// work or an unanswered decision into a user Stop. Both shutdown modes own
// the same recovery loop and both IM logs.
func (s *Service) ShutdownForUpdate() error {
	return s.shutdown(true)
}

func (s *Service) shutdown(updating bool) error {
	defer s.chat.Close()
	defer s.workerInteractionLog.Close()
	s.recoveryMu.Lock()
	for _, flight := range s.recoveries {
		flight.cancel()
	}
	s.recoveries = nil
	s.recoveryMu.Unlock()
	engine := s.currentEngine()
	if updating {
		if err := PrepareRuntimeDetach(engine); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if updating {
		if detacher, ok := engine.(interface{ DetachForUpdate(context.Context) error }); ok {
			return detacher.DetachForUpdate(ctx)
		}
	}
	return engine.Close(ctx)
}
