package bot

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// RenewPendingToolHandoff reconciles a persisted request from before tool
// retirement without redispatching the original effect.
func (r *Runtime) RenewPendingToolHandoff(ctx context.Context) error {
	r.handoffRenewal.Lock()
	defer r.handoffRenewal.Unlock()
	if !r.legacyHandoff() || r.handoff == nil {
		return nil
	}
	pending := r.handoff.pending()
	if pending.CallID == "" || pending.NewSession != "" || pending.Turn == "" {
		return nil
	}
	renewer, ok := r.engine.(api.ToolContextRenewer)
	if !ok {
		return errors.New("native context renewal is unavailable")
	}
	session, err := renewer.RenewAfterTool(r.guardRenewal(ctx, pending), api.ToolInvocation{Provider: r.provider, CallID: pending.CallID, Session: pending.Source, Turn: pending.Turn})
	if err != nil {
		if errors.Is(err, api.ErrConversationRenewalDeferred) {
			return r.handoff.record(pending.CallID, "", "fallback")
		}
		if errors.Is(err, api.ErrConversationRenewalRejected) {
			return r.handoff.record(pending.CallID, "", "rejected")
		}
		if errors.Is(err, api.ErrConversationRenewalUnknown) {
			// The adapter has retained the original unknown create receipt.
			// Archive its summary without fencing unrelated old-session tools.
			if saveErr := r.handoff.record(pending.CallID, "", "unknown_fallback"); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	if current := r.handoff.pending(); current.CallID == pending.CallID && current.NewSession == "" {
		// Recover a native binding committed before a failed host receipt write.
		return r.handoff.record(pending.CallID, session, "committed")
	}
	return nil
}
