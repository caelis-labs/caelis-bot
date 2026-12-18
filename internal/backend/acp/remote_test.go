package acp

import (
	"context"
	"crypto/rand"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

func TestACPDraftRemoteWorkerDecisionsReturnToOriginalStdio(t *testing.T) {
	options := fixtureOptions(t, "")
	options.Agent.Args = []string{"--acp-draft-fixture"}
	engine := fixtureEngine(t, options, true)
	server, err := workerpeer.Open(t.TempDir(), func(context.Context, string, string, string) (workerpeer.Owner, string, *api.WorkExecutionSettings, error) {
		return engine, Antigravity, nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	http := httptest.NewServer(server)
	defer http.Close()
	const source = "source-bot"
	pair, proof := workerpeer.NewPairingID(), rand.Text()+rand.Text()
	r, err := workerpeer.RequestPairing(t.Context(), http.URL, pair, source, "ACP fixture Bot", proof, server.Status().Peer)
	if err != nil || r.Status != "pending" {
		t.Fatalf("pairing status=%s error=%v", r.Status, err)
	}
	if err := server.DecidePairing(t.Context(), api.WorkerPairingDecision{ID: pair, Allow: true}); err != nil {
		t.Fatal(err)
	}
	r, err = workerpeer.ReadPairing(t.Context(), http.URL, pair, source, proof)
	if err != nil || r.Status != "approved" {
		t.Fatalf("pairing status=%s error=%v", r.Status, err)
	}
	conn := workerpeer.Connection{Address: http.URL, Peer: r.Peer, Token: proof}
	const task = "task-original"
	req := workerpeer.Request{Action: "start", Start: api.WorkStart{
		ID: task, Workspace: filepath.Join(options.Directory, "Worker"),
		TaskStart: api.TaskStart{RequestID: "original-start", Title: "Synthetic ACP interaction", Prompt: "requires-input"},
	}}
	if _, err := workerpeer.Call(t.Context(), conn, req); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action, choice string
		answers        map[string][]string
	}{
		{action: "permission", choice: "original-once"},
		{action: "question", choice: "accept", answers: map[string][]string{"answer": {"two"}}},
	} {
		waitFor(t, engine, func(v api.Snapshot) bool {
			return slices.ContainsFunc(v.Approvals, func(a api.Approval) bool { return a.Action == tc.action && a.Status == "pending" })
		})
		out, err := workerpeer.Call(t.Context(), conn, workerpeer.Request{Action: "observe", ID: task})
		if err != nil {
			t.Fatal(err)
		}
		observation := workerpeer.DecodeObservation(out.Observation)
		index := slices.IndexFunc(observation.Approvals, func(a api.Approval) bool { return a.Status == "pending" && a.Action == tc.action })
		if index < 0 || observation.Approvals[index].TaskID != task {
			t.Fatalf("original pending owner was not projected: %+v", observation.Approvals)
		}
		card := observation.Approvals[index]
		if !card.GuardianEligible() || tc.action == "permission" && (card.Command == nil || card.Command.BypassSandbox != nil || card.Command.Line != "printf fixture" || card.Command.Directory != "/fixture") {
			t.Fatalf("lost original v2 subject or implied a sandbox: %+v", card)
		}
		d := api.WorkDecision{TaskID: task, RequestID: "original-" + tc.action, Decision: api.Decision{
			ID: observation.Approvals[index].ID, Choice: tc.choice, Answers: tc.answers,
		}}
		if _, err := workerpeer.Call(t.Context(), conn, workerpeer.Request{Action: "decision", Decision: d}); err != nil {
			t.Fatal(err)
		}
		q := api.WorkOperationQuery{TaskID: task, RequestID: d.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(d)}
		proof, err := workerpeer.Call(t.Context(), conn, workerpeer.Request{Action: "operation", Query: q})
		if err != nil || proof.Operation.Outcome != "accepted" {
			t.Fatalf("decision receipt = %+v, %v", proof.Operation, err)
		}
	}
	waitFor(t, engine, func(api.Snapshot) bool {
		got, _ := engine.ReadWork(t.Context(), task)
		return got.Status == "completed"
	})
}
