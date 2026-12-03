package machines

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestPeerTemporaryNativeFailurePreservesOriginalAndAllowsIndependentStarts(t *testing.T) {
	target := newDualPeerTarget(t)
	s, m, _, machine, _ := dualPeerConnect(t, target)
	first, err := m.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: "first-capacity", Title: "first", Prompt: "run"})
	if err != nil {
		t.Fatal(err)
	}
	owner := target.ownerFor(s, "codex")
	owner.connectFailure.Store(true)
	for _, poll := range s.workPolls() {
		s.pollWork(t.Context(), poll)
	}
	if _, err = m.ReadTask(t.Context(), first.ID); err == nil {
		t.Fatal("temporary failure was hidden")
	}
	owner.connectFailure.Store(false)
	for i := range 8 {
		request := api.TaskStart{Machine: machine, RequestID: fmt.Sprintf("independent-%d", i), Title: "Peer Worker", Prompt: "run"}
		task, err := m.StartTask(t.Context(), request)
		if err != nil || task.ID == first.ID || task.Machine != machine {
			t.Fatal("independent peer start failed or changed owner", task, err)
		}
		again, err := m.StartTask(t.Context(), request)
		if err != nil || again.ID != task.ID {
			t.Fatal("duplicate request changed the original task", again, err)
		}
	}
	if original, err := m.ReadTask(t.Context(), first.ID); err != nil || original.ID != first.ID || original.Status != "working" {
		t.Fatal("original working thread was lost", original, err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.starts != 9 {
		t.Fatal("peer dispatch count or deduplication changed", owner.starts)
	}
}

func TestPeerFailedPreparationDoesNotStrandPairingProof(t *testing.T) {
	target := newDualPeerTarget(t)
	s, m, _, machine, _ := dualPeerConnect(t, target)
	_, err := m.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: "bad-workspace", Title: "bad", Prompt: "run", Workspace: "relative/path"})
	if err == nil {
		t.Fatal("relative workspace accepted")
	}
	if len(s.state.Routes) != 0 {
		t.Fatal("A retained preparation")
	}
	if err = s.RemoveMachine(t.Context(), machine); err != nil {
		t.Fatal("undispatched preparation stranded source", err)
	}
	if len(target.peer.Status().Sources) != 1 {
		t.Fatal("local removal revoked the independent remote grant")
	}
	if _, err = s.ConnectBot(t.Context(), api.BotConnectionInput{Name: "restored", Address: target.http.URL}); err != nil {
		t.Fatal("normal re-pair cannot recover", err)
	}
}

func TestPeerRemovalDiscardsLocalProofWithoutContactingOfflinePeer(t *testing.T) {
	target := newDualPeerTarget(t)
	s, _, _, machine, _ := dualPeerConnect(t, target)
	target.offline.Store(true)
	if err := s.RemoveMachine(t.Context(), machine); err != nil {
		t.Fatal("local removal depended on an offline peer", err)
	}
	if _, exists := s.state.Profiles[machine]; exists {
		t.Fatal("deleted credential retained")
	}
}

func TestPeerStreamsFollowRepairedAddressAndFenceOldErrors(t *testing.T) {
	target := newDualPeerTarget(t)
	s, m, _, machine, _ := dualPeerConnect(t, target)
	task, err := m.StartTask(t.Context(), api.TaskStart{Machine: machine, RequestID: "stream-original", Title: "stream", Prompt: "run"})
	if err != nil {
		t.Fatal(err)
	}
	var oldRequests, newRequests atomic.Int32
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oldRequests.Add(1)
		// Complete the incoming body so net/http can observe client cancellation
		// for both SSE GET and the bounded full-observation POST fallback.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer old.Close()
	s.mu.Lock()
	p := s.state.Profiles[machine]
	p.Peer.Address = old.URL
	s.state.Profiles[machine] = p
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.peerStreams(ctx) }()
	defer func() { cancel(); <-done }()
	waitPeerTest(t, func() bool { return oldRequests.Load() > 0 })
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { newRequests.Add(1); target.peer.ServeHTTP(w, r) }))
	t.Cleanup(next.Close)
	if _, err = s.ConnectBot(t.Context(), api.BotConnectionInput{ID: machine, Name: "same B", Address: next.URL}); err != nil {
		t.Fatal(err)
	}
	waitPeerTest(t, func() bool { return newRequests.Load() > 1 })
	waitPeerTest(t, func() bool {
		for _, state := range s.WorkStates() {
			if state.Task.ID == task.ID {
				return state.Task.Status == "working"
			}
		}
		return false
	})
	// Changing address preserves the paired identity and original native owner.
	if s.state.Profiles[machine].Peer.Peer != target.peer.Status().Peer {
		t.Fatal("address repair changed target identity")
	}
}

func waitPeerTest(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("peer behavior did not converge before bounded deadline")
}
