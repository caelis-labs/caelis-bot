package bot

import (
	"context"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

// Register human ingress before waiting for files, native admission or an idle
// renewal. Worker observations use SubmitSystem and do not delay human input.
func (r *Runtime) BeginUserActivity() (func(), error) {
	r.userWaiting.Add(1)
	return func() {
		if r.userWaiting.Add(-1) == 0 {
			r.RequestTick()
		}
	}, nil
}

// SubmitUser shares admission with schedule, idle renewal and report delivery.
func (r *Runtime) SubmitUser(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	done, _ := r.BeginUserActivity()
	defer done()
	// Direct callers also need admission before step. Service calls already
	// carry the decision made before resolving the user's attachments.
	if queue, ok := r.engine.(api.SteerQueue); ok {
		var slot api.SteerReservation
		var prior api.Receipt
		ctx, slot, prior = api.AwaitSteer(ctx, queue, in)
		if slot != nil {
			defer slot.Release()
		}
		if prior.ID != "" {
			return prior, nil
		}
	}
	// A user-selected upload can add a model envelope to ordinary input.
	// Original question replies and quotes carry their native owner.
	ordinary := !in.HostNotice && !in.Scheduled && in.SystemSource == "" && in.SystemOwner == "" && in.ID != ""
	var duplicate bool
	r.step.Lock()
	if r.idle != nil && !r.paused && !r.remoteRecoveryPending(in) {
		r.step.Unlock()
		if ordinary {
			duplicate = r.checkRenewal(ctx, in.ID)
		} else if !in.HostNotice && !in.Scheduled {
			r.RecordInteraction()
		}
		r.step.Lock()
	}
	defer r.step.Unlock()
	if r.remoteRecoveryPending(in) {
		return api.Receipt{}, api.ErrRecoveryPending
	}
	if r.paused {
		// Resident pause and backend restart admission are separate gates.
		// Neither has dispatched this input. A paired inbox can still keep it.
		queued := ordinary && (in.ModelInputOverride == "" || in.UploadOnlyOverride) && replyroute.HasChannelSource(ctx)
		if queued || r.remoteRecoveryPending(in) {
			return api.Receipt{}, api.ErrRecoveryPending
		}
		return api.Receipt{ID: in.ID, Outcome: "rejected", Message: "应用正在更新，请稍后发送"}, nil
	}
	out, err := r.replyRoutes.Submit(ctx, r.engine, in, files)
	if r.idle != nil && ordinary && !out.Replayed && !duplicate && out.ID == in.ID && (out.Outcome == "accepted" || out.Outcome == "unknown") {
		r.recordHuman(true)
	}
	return out, err
}

func (r *Runtime) remoteRecoveryPending(in api.Submission) bool {
	if in.NativeIngressFence == "" {
		return false
	}
	source, ok := r.engine.(api.RecoverySource)
	if !ok {
		return false
	}
	state := source.RecoveryState()
	return state.Automatic || state.InProgress || state.Fence != in.NativeIngressFence
}
