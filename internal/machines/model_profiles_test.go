package machines

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

func TestScopedProfileQueryCannotTriggerLegacyDirectory(t *testing.T) {
	target := newDualPeerTarget(t)
	s, _, _, machine, _ := dualPeerConnect(t, target)
	var enumerated, scoped atomic.Int32
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case workerpeer.Prefix + "call":
			// Decode the request shape supported by 11ff8d32. It ignores new fields.
			var request struct{ Action string }
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			state := target.peer.Status()
			response := workerpeer.Response{Contract: api.WorkerContract, Peer: state.Peer}
			if request.Action == workerpeer.ModelProfiles {
				enumerated.Add(1)
				response.ProfileSupport = true
			} else {
				scoped.Add(1)
				response.Error = "invalid_worker_id"
			}
			_ = json.NewEncoder(w).Encode(response)
		default:
			target.peer.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(old.Close)
	s.mu.Lock()
	p := s.state.Profiles[machine]
	p.Peer.Address, p.View.Address = old.URL, old.URL
	s.state.Profiles[machine] = p
	s.mu.Unlock()
	_, err := s.QueryWorkerModelProfiles(t.Context(), machine, api.ModelProfileQuery{Source: "codex"})
	if !errors.Is(err, api.ErrScopedModelProfilesUnsupported) || enumerated.Load() != 0 || scoped.Load() != 1 {
		t.Fatalf("older server ran %d full catalogs and received %d bounded requests, err=%v", enumerated.Load(), scoped.Load(), err)
	}
}
