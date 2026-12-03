package machines

import (
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

func TestRemoteApprovalRevisionIsMonotonicForRendererObservation(t *testing.T) {
	const id = "original-remote-task"
	s := &Service{cache: map[string][]api.WorkState{"machine": {{Task: api.Task{ID: id}}}}, observations: map[string]api.WorkObservation{}}
	first := api.Approval{ID: "worker-approval:original", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "answer"}}}
	s.observations[id] = api.WorkObservation{Revision: "z", Approvals: []api.Approval{first}}
	_, before := s.RetainedApprovalState()
	first.Status = "resolved"
	next := api.Approval{ID: "worker-approval:next", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "opaque", Details: "native opaque offer"}}}
	s.observations[id] = api.WorkObservation{Revision: "a", Approvals: []api.Approval{first, next}}
	views, after := s.RetainedApprovalState()
	if len(views) != 2 || after <= before || after >= 1<<53 {
		t.Fatalf("renderer would discard later original approval: before=%d after=%d views=%d", before, after, len(views))
	}
	// Native output revision changes do not invent an approval change.
	v := s.observations[id]
	v.Revision = "output-only"
	s.observations[id] = v
	if _, stable := s.RetainedApprovalState(); stable != after {
		t.Fatal("unchanged approval view changed its revision", after, stable)
	}
	delete(s.cache, "machine")
	if views, closed := s.RetainedApprovalState(); len(views) != 0 || closed <= after {
		t.Fatal("removing last approval did not advance projection", views, closed, after)
	}
}

func TestRetainedPeerApprovalTracksOriginalOwnerAvailability(t *testing.T) {
	const id, machine, runtime = "original-task", "peer", "fixture-runtime"
	peer := workerpeer.Connection{Address: "http://fixture", Peer: "original-peer"}
	s := &Service{
		state: disk{
			Routes: map[string]string{id: machine}, Runtimes: map[string]string{id: runtime},
			Profiles: map[string]profile{machine: {Peer: peer}},
		},
		cache: map[string][]api.WorkState{machine: {{Task: api.Task{ID: id}}}},
	}
	native := api.WorkObservation{Approvals: []api.Approval{{ID: "original-choice-set", Status: "pending"}}}
	s.storeObservation(id, native)
	wantID := scopedRef("worker-approval:", id, native.Approvals[0].ID)
	assertAvailable := func(want bool) uint64 {
		t.Helper()
		approvals, revision := s.RetainedApprovalState()
		if len(approvals) != 1 || approvals[0].ID != wantID || approvals[0].Available == nil || *approvals[0].Available != want {
			t.Fatalf("original request availability = %+v; want %t", approvals, want)
		}
		return revision
	}
	online := assertAvailable(true)
	s.markPeerApprovalUnavailable(id, peer, runtime, s.observationAt[id].Add(-time.Nanosecond))
	if assertAvailable(true) != online {
		t.Fatal("stale transport failure changed the current approval")
	}
	s.markPeerApprovalUnavailable(id, workerpeer.Connection{Peer: "other"}, runtime, s.observationAt[id])
	if assertAvailable(true) != online {
		t.Fatal("a different route changed the current approval")
	}
	s.markPeerApprovalUnavailable(id, peer, runtime, s.observationAt[id])
	lost := assertAvailable(false)
	s.storeObservation(id, native)
	if recovered := assertAvailable(true); !(online < lost && lost < recovered) {
		t.Fatalf("availability observations did not reach the original projection: %d %d %d", online, lost, recovered)
	}
}
