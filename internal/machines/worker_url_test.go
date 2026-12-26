package machines

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

type urlReceiptNative struct {
	*dualPeerNative
	writes int
}

func (*urlReceiptNative) ReadWorkURL(context.Context, string, string) (api.WorkURLPage, error) {
	return api.WorkURLPage{}, errors.New("no live page")
}

func (o *urlReceiptNative) SubmitWorkURL(_ context.Context, in api.WorkURLSubmission) (api.WorkOperation, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.writes++
	if in.ApprovalID != "native-"+in.RequestID {
		return api.WorkOperation{}, errors.New("not a native reference")
	}
	q := api.WorkOperationQuery{TaskID: in.TaskID, RequestID: in.RequestID, Kind: api.WorkURLSubmitKind, Fingerprint: api.WorkFingerprint(in)}
	op := api.WorkOperation{WorkOperationQuery: q, Outcome: "accepted"}
	if in.RequestID == "pending-request" {
		op.Outcome, op.Pending = "unknown", true
	}
	o.receipts[in.RequestID] = op
	return op, nil
}

func (o *urlReceiptNative) ReadWorkURLSubmission(_ context.Context, task, id, request string) (api.WorkOperation, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if request == "pending-request" && (id != "native-"+request || task != o.receipts[request].TaskID) {
		return api.WorkOperation{}, errors.New("wrong native receipt target")
	}
	// Return stale receipts even for mismatched references. They must not
	// certify a different task, approval, or submission at the caller.
	if request == "stale-request" {
		return o.receipts["accepted-request"], nil
	}
	return o.receipts[request], nil
}

func TestRestartReadsOriginalRemoteURLSubmissionWithoutReplay(t *testing.T) {
	owner := &urlReceiptNative{dualPeerNative: newDualNative("source", "codex")}
	peer, err := workerpeer.Open(t.TempDir(), func(context.Context, string, string, string) (workerpeer.Owner, string, *api.WorkExecutionSettings, error) {
		return owner, "codex", &api.WorkExecutionSettings{Model: "B-codex"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close(t.Context())
	target := &dualPeerTarget{peer: peer, http: httptest.NewServer(peer)}
	defer target.http.Close()
	service, manager, _, machine, _ := dualPeerConnect(t, target)
	defer service.Close()
	start := func(request string) string {
		t.Helper()
		task, err := manager.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: request, Prompt: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	task, other := start("original-start"), start("different-start")
	back := backend.NewService(&peerUploadResident{}, nil, nil, nil, nil)
	back.ConfigureWorkerInteractions(service)
	ref := func(task, request string) string {
		return scopedRef("worker-approval:", task, "native-"+request)
	}
	values := map[string]string{"choice": "one"}
	receipts := map[string]api.WorkURLReceipt{}
	for request, outcome := range map[string]string{"accepted-request": "accepted", "pending-request": "unknown"} {
		got, err := back.SubmitApprovalPage(t.Context(), ref(task, request), request, "original", values)
		native := api.WorkURLSubmission{TaskID: task, ApprovalID: "native-" + request, RequestID: request, Revision: "original", Values: values}
		if err != nil || got.Outcome != outcome || got.Fingerprint != api.WorkFingerprint(native) {
			t.Fatal("did not receive native submission receipt", err)
		}
		receipts[request] = got
	}
	if err := back.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	owner.connectFailure.Store(true)
	for request, original := range receipts {
		got, err := back.SubmitApprovalPage(t.Context(), ref(task, request), request, "original", values)
		if err != nil || got != original {
			t.Errorf("lost %s receipt during restart: outcome=%s, retained fingerprint=%v, err=%v", original.Outcome, got.Outcome, got.Fingerprint != "", err)
		}
	}
	id := ref(task, "accepted-request")
	for _, changed := range []struct {
		id, request, revision, value string
	}{
		{id, "accepted-request", "new", "one"},
		{id, "accepted-request", "original", "two"},
		{ref(task, "different"), "accepted-request", "original", "one"},
		{ref(other, "accepted-request"), "accepted-request", "original", "one"},
		{id, "stale-request", "original", "one"},
	} {
		got, err := back.SubmitApprovalPage(t.Context(), changed.id, changed.request, changed.revision, map[string]string{"choice": changed.value})
		if err != nil || got != (api.WorkURLReceipt{RequestID: changed.request, Outcome: "unknown"}) {
			t.Error("mismatched remote submission certified", got.Outcome, err)
		}
	}
	owner.mu.Lock()
	conflict := owner.receipts["accepted-request"]
	conflict.Kind = "send"
	owner.receipts["accepted-request"] = conflict
	owner.mu.Unlock()
	if got, err := back.SubmitApprovalPage(t.Context(), id, conflict.RequestID, "original", values); err != nil || got.Outcome != "unknown" || got.Fingerprint != "" {
		t.Error("another operation kind inherited the original result", got.Outcome, err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.writes != len(receipts) {
		t.Fatal("replayed remote form", owner.writes)
	}
}
