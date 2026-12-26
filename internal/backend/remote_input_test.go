package backend

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type remoteRecoveryEngine struct {
	api.Engine
	mu    sync.Mutex
	state api.RecoveryState
}

func (e *remoteRecoveryEngine) RecoveryState() api.RecoveryState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}
func (*remoteRecoveryEngine) Snapshot() api.Snapshot {
	return api.Snapshot{Connection: "ready", CanSend: true}
}

func TestRemoteRecoveryFenceRefusesBeforeDispatchAndDiscardsStagedInput(t *testing.T) {
	e := &remoteRecoveryEngine{state: api.RecoveryState{Fence: "native:9", Automatic: true}}
	s := NewService(e, nil, nil, nil, nil)
	called := 0
	s.SetUserSubmitter(func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		called++
		if called == 1 {
			return api.Receipt{}, api.ErrRecoveryPending // adapter observed a later generation
		}
		if in.NativeIngressFence != "native:9" {
			t.Fatal("native owner fence was lost")
		}
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	})
	in := api.Submission{ID: "telegram:123:1", Text: "queued"}
	if _, err := SubmitRemote(t.Context(), s, in, nil); !errors.Is(err, api.ErrRecoveryPending) || called != 0 || len(s.outbox) != 0 {
		t.Fatal("automatic recovery crossed Control preflight")
	}
	e.mu.Lock()
	e.state.Automatic = false
	e.mu.Unlock()
	in.IngressFence = s.RecoveryState().Fence
	if _, err := SubmitRemote(t.Context(), s, in, nil); !errors.Is(err, api.ErrRecoveryPending) || called != 1 || len(s.outbox) != 0 {
		t.Fatal("native generation refusal left a sending bubble or ambiguous receipt")
	}
	if receipt, err := SubmitRemote(t.Context(), s, in, nil); err != nil || receipt.Outcome != "accepted" || called != 2 {
		t.Fatal("same original request did not submit once after proven predispatch refusal", receipt, err)
	}
	if _, err := SubmitRemote(t.Context(), s, api.Submission{ID: "telegram:123:2", Text: "stale", IngressFence: in.IngressFence + ":stale"}, nil); !errors.Is(err, api.ErrRecoveryPending) || called != 2 {
		t.Fatal("changed Control generation crossed ingress fence")
	}
}

func TestRemoteRestartDefersQueuedInputUntilAdmissionReopens(t *testing.T) {
	for _, outcome := range []string{"accepted", "unknown", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			s := NewService(&remoteRecoveryEngine{state: api.RecoveryState{Fence: "owner:9"}}, nil, nil, nil, nil)
			in := api.Submission{ID: "weixin:bot:12", Text: "queued", IngressFence: s.RecoveryState().Fence}
			calls := 0
			s.SetUserSubmitter(func(_ context.Context, got api.Submission, _ []api.InputFile) (api.Receipt, error) {
				calls++
				if got.ID != in.ID || got.Text != in.Text || got.NativeIngressFence != "owner:9" {
					t.Fatal("queued input lost its identity or native owner")
				}
				return api.Receipt{ID: got.ID, Outcome: outcome}, nil
			})
			if err := s.PrepareRestart(func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			// Both channels keep the original queue entry only on a proven
			// pre-dispatch refusal. A terminal rejection consumes the input.
			for range 2 {
				receipt, err := SubmitRemote(t.Context(), s, in, nil)
				if !errors.Is(err, api.ErrRecoveryPending) || receipt != (api.Receipt{}) || calls != 0 || len(s.outbox) != 0 {
					t.Fatalf("restart consumed or staged queued input: receipt=%+v err=%v calls=%d", receipt, err, calls)
				}
			}
			s.CancelRestart()
			receipt, err := SubmitRemote(t.Context(), s, in, nil)
			if err != nil || receipt.ID != in.ID || receipt.Outcome != outcome || calls != 1 {
				t.Fatalf("original result after cancellation: receipt=%+v err=%v calls=%d", receipt, err, calls)
			}
		})
	}
}

func TestRemoteRestartKeepsSetupAndQuestionRejections(t *testing.T) {
	s := NewService(&remoteRecoveryEngine{}, nil, nil, nil, nil)
	if err := s.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	checkRejected := func(in api.Submission) {
		t.Helper()
		receipt, err := SubmitRemote(t.Context(), s, in, nil)
		if err == nil || errors.Is(err, api.ErrRecoveryPending) || receipt.ID != in.ID || receipt.Outcome != "rejected" {
			t.Fatalf("unexpectedly deferred explicit rejection: receipt=%+v err=%v", receipt, err)
		}
	}
	checkRejected(api.Submission{ID: "question-answer", SystemOwner: "original", ModelInputOverride: "answer"})
	checkRejected(api.Submission{ID: "legacy-answer", ModelInputOverride: "answer"})
	checkRejected(api.Submission{Text: "missing request identity"})
	s.RequireSetup(true)
	checkRejected(api.Submission{ID: "telegram:123:1", Text: "setup required"})
}

func TestRemoteInputUsesResidentAdmissionAndPreservesDesktopDraft(t *testing.T) {
	consumed := 0
	calls, active := 0, 0
	s := NewService(snapshotEngine{}, func([]string) ([]api.InputFile, error) { t.Fatal("remote accessed desktop selection"); return nil, nil }, func([]string) error { consumed++; return nil }, nil, nil)
	s.SetUserActivityObserver(func() func() { active++; return func() { active-- } })
	s.SaveDraft(api.Draft{Text: "unfinished desktop draft"})
	s.SetUserSubmitter(func(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		calls++
		if active != 1 {
			t.Fatal("remote input missed human priority")
		}
		if in.Text != "phone input" || len(files) != 1 {
			t.Fatal("remote submission changed")
		}
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	})
	receipt, e := SubmitRemote(t.Context(), s, api.Submission{ID: "phone-1", Text: "phone input"}, []api.InputFile{{Name: "photo.jpg", Path: "native-owned-path"}})
	if e != nil || receipt.Outcome != "accepted" || calls != 1 || active != 0 || consumed != 0 || s.Draft().Text != "unfinished desktop draft" || s.pendingDraft != nil {
		t.Fatal("second client altered composer or bypassed resident")
	}
	s.restarting = true
	if _, e = SubmitRemote(t.Context(), s, api.Submission{ID: "phone-2"}, nil); e == nil || calls != 1 {
		t.Fatal("remote bypassed runtime restart fence")
	}
}

func TestRemoteSubmissionPreservesChannelNeutralQuoteButNotDesktopReferenceIDs(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	var submitted api.Submission
	s.SetUserSubmitter(func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		submitted = in
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	})
	in := api.Submission{ID: "remote-quote", Text: "new body", ReferenceIDs: []string{"desktop-only"}, Quoted: &api.QuotedMessage{Role: "user", Text: "quoted body", Excerpt: true}}
	if receipt, err := SubmitRemote(t.Context(), s, in, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	if submitted.Text != "new body" || submitted.Quoted == nil || submitted.Quoted.Text != "quoted body" || len(submitted.ReferenceIDs) != 0 {
		t.Fatalf("remote projection: %#v", submitted)
	}
}
