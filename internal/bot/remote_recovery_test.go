package bot

import (
	"context"
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type movingRecoveryEngine struct {
	calls int
	input int
}

func (e *movingRecoveryEngine) RecoveryState() api.RecoveryState {
	e.calls++
	return api.RecoveryState{Fence: "owner:9", Automatic: e.calls > 1}
}
func (*movingRecoveryEngine) Snapshot() api.Snapshot { return api.Snapshot{Connection: "ready"} }
func (e *movingRecoveryEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	e.input++
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestPausedResidentKeepsQueuedChannelInput(t *testing.T) {
	for _, channel := range []string{"telegram", "weixin"} {
		t.Run(channel, func(t *testing.T) {
			e := &movingRecoveryEngine{}
			r := &Runtime{residentState: &residentState{}, engine: e, paused: true}
			ctx := replyroute.WithSource(t.Context(), replyroute.Endpoint{Channel: channel, Binding: "paired"})
			in := api.Submission{ID: "original-request", Text: "queued"}
			// A resident pauses before the backend fence is installed. The
			// source is host-owned, even when an adapter has no native fence.
			if got, err := r.SubmitUser(ctx, in, nil); got != (api.Receipt{}) || !errors.Is(err, api.ErrRecoveryPending) || e.input != 0 {
				t.Fatal("paused resident consumed queued input", got, err)
			}
			if got, err := r.SubmitUser(replyroute.FromLocal(ctx), in, nil); err != nil || got.Outcome != "rejected" || e.input != 0 {
				t.Fatal("local composer acquired channel queue semantics", got, err)
			}
			for _, private := range []api.Submission{
				{ID: "private-answer", ModelInputOverride: "synthetic"},
				{ID: "owner-bound", SystemOwner: "original"},
				{ID: "system-notice", HostNotice: true},
				{ID: "scheduled", Scheduled: true},
			} {
				if got, err := r.SubmitUser(ctx, private, nil); err != nil || got.Outcome != "rejected" || e.input != 0 {
					t.Fatal("private or system input entered the ordinary channel queue", err)
				}
			}
			r.ResumeAfterUpdate()
			if got, err := r.SubmitUser(ctx, in, nil); err != nil || got.ID != in.ID || got.Outcome != "accepted" || e.input != 1 {
				t.Fatal("did not submit the original queued input exactly once", got, err)
			}
		})
	}
}

func TestRemoteIngressRecoveryDuringPredispatchRejectionRemainsDeferred(t *testing.T) {
	e := &movingRecoveryEngine{}
	r := &Runtime{residentState: &residentState{}, engine: e, paused: true}
	_, err := r.SubmitUser(t.Context(), api.Submission{ID: "telegram:123:1", Text: "queued", NativeIngressFence: "owner:9"}, nil)
	if !errors.Is(err, api.ErrRecoveryPending) || e.calls != 2 || e.input != 0 {
		t.Fatal("handoff rejection consumed the original queued input after recovery began", err, e.calls, e.input)
	}
}
