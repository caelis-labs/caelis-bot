package machines

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

const fixtureSubscriptionLimit = 8

func TestReceiptRetainsOriginalPeerLookupFailure(t *testing.T) {
	s := &Service{state: disk{Routes: map[string]string{"fixture-task": "original-machine"}}}
	q := api.WorkOperationQuery{TaskID: "fixture-task", RequestID: "original-request", Kind: "send", Fingerprint: "fixture-digest"}
	if receipt, err := s.ReadWorkOperation(t.Context(), q); err == nil || errors.Is(err, api.ErrWorkOperationUnsupported) || receipt.Outcome != "" {
		t.Fatalf("owner lookup became an unsupported receipt: %+v %v", receipt, err)
	}
	q.TaskID = "fixture-local"
	if _, err := s.ReadWorkOperation(t.Context(), q); !errors.Is(err, api.ErrWorkOperationUnsupported) {
		t.Fatalf("missing local reader did not report its capability: %v", err)
	}
}

type subscriptionPeerOwner struct {
	*dualPeerNative
}

func (owner subscriptionPeerOwner) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	owner.mu.Lock()
	full := len(owner.states) >= fixtureSubscriptionLimit
	owner.mu.Unlock()
	if full {
		return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{
			Code: "capacity_full", Cause: errors.New("fixture native subscription limit"),
		}
	}
	return owner.dualPeerNative.StartWork(ctx, in)
}

func TestPeerStartCapacityRefusalSurvivesOriginalReceiptRead(t *testing.T) {
	owner := subscriptionPeerOwner{newDualNative("isolated-source", "codex")}
	peer, err := workerpeer.Open(t.TempDir(), func(context.Context, string, string, string) (workerpeer.Owner, string, *api.WorkExecutionSettings, error) {
		return owner, "codex", &api.WorkExecutionSettings{Model: "B-codex"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close(context.Background()) })
	target := &dualPeerTarget{peer: peer, http: httptest.NewServer(peer)}
	t.Cleanup(target.http.Close)
	service, manager, local, machine, ledger := dualPeerConnect(t, target)
	active := make([]api.Task, fixtureSubscriptionLimit)
	for i := range active {
		active[i], err = manager.StartTask(t.Context(), api.TaskStart{
			Machine: machine, RequestID: fmt.Sprintf("peer-active-%d", i), Prompt: "Occupy a fixture subscription.",
		})
		if err != nil || active[i].Outcome != "accepted" {
			t.Fatal("could not fill peer subscriptions", active[i], err)
		}
	}
	in := api.TaskStart{Machine: machine, RequestID: "peer-capacity-refusal", Prompt: "Exercise the original refusal receipt."}
	first, err := manager.StartTask(t.Context(), in)
	assertRefusal := func(task api.Task, err error) {
		t.Helper()
		var rejection *api.WorkMessageRejection
		if task.ID == "" || task.Machine != machine || task.Status != "failed" || task.Outcome != "rejected" ||
			!errors.As(err, &rejection) || rejection.Code != "capacity_full" {
			t.Fatalf("authenticated peer refusal did not settle the original start: %+v, %v", task, err)
		}
	}
	assertRefusal(first, err)
	manager, err = tasks.Open(ledger, filepath.Join(filepath.Dir(ledger), "Tasks"), "codex", service, reviewReports{}, func() api.Snapshot { return api.Snapshot{} })
	if err != nil {
		t.Fatal(err)
	}
	read, err := manager.ReadTaskRequest(t.Context(), in.RequestID)
	if err != nil || read.ID != first.ID || read.Outcome != "rejected" {
		t.Fatal("reopen lost the definitive Peer receipt", read, err)
	}
	operation, err := manager.ReconcileTaskRequest(t.Context(), first.ID, in.RequestID)
	if err != nil || operation.TaskID != first.ID || operation.RequestID != in.RequestID ||
		operation.Kind != "start" || operation.Fingerprint == "" || operation.Outcome != "rejected" {
		t.Fatal("exact reconciliation lost the original Peer operation", operation, err)
	}
	owner.mu.Lock()
	delete(owner.states, active[0].ID)
	owner.mu.Unlock()
	replayed, err := manager.StartTask(t.Context(), in)
	assertRefusal(replayed, err)
	if replayed.ID != first.ID {
		t.Fatal("replay replaced the original Peer request", replayed, err)
	}
	owner.mu.Lock()
	starts := owner.starts
	_, bound := owner.states[first.ID]
	owner.mu.Unlock()
	if starts != fixtureSubscriptionLimit || bound || local.mutations.Load() != 0 {
		t.Fatal("rejected start reached a native owner", starts, bound, local.mutations.Load())
	}
}

func TestPeerLostStartStaysUnknownUntilOriginalReceiptRead(t *testing.T) {
	target := newDualPeerTarget(t)
	service, manager, local, machine, _ := dualPeerConnect(t, target)
	target.disconnectAfterStartLoss.Store(true)
	target.dropStart.Store(true)
	in := api.TaskStart{Machine: machine, RequestID: "peer-start-lost-response", Title: "Synthetic", Prompt: "Keep the original submission."}
	first, err := manager.StartTask(t.Context(), in)
	var rejection *api.WorkMessageRejection
	if err == nil || errors.As(err, &rejection) || first.ID == "" || first.Outcome != "unknown" {
		t.Fatal("lost HTTP response was not retained as an uncertain submission", first, err)
	}
	if retry, err := manager.StartTask(t.Context(), in); err != nil || retry.ID != first.ID || retry.Outcome != "unknown" {
		t.Fatal("original submission changed before readback was available", retry, err)
	}
	target.offline.Store(false)
	receipt, err := manager.ReconcileTaskRequest(t.Context(), first.ID, in.RequestID)
	if err != nil || receipt.Outcome != "accepted" || receipt.TaskID != first.ID ||
		receipt.RequestID != in.RequestID || receipt.Kind != "start" {
		t.Fatal("original operation was not reconciled through the target", receipt, err)
	}
	// After exact readback, the same submission can use its settled receipt
	// even when the target becomes unavailable again.
	target.offline.Store(true)
	if retry, err := manager.StartTask(t.Context(), in); err != nil || retry.ID != first.ID || retry.Outcome != "accepted" {
		t.Fatal("duplicate did not reuse the settled original receipt", retry, err)
	}
	owner := target.ownerFor(service, "codex")
	owner.mu.Lock()
	starts := owner.starts
	owner.mu.Unlock()
	if starts != 1 || local.mutations.Load() != 0 {
		t.Fatal("lost response replayed native creation", starts, local.mutations.Load())
	}
}
