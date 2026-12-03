package websurface

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type drawerEngine struct {
	testEngine
	mu        sync.Mutex
	snapshot  api.Snapshot
	decisions []api.Decision
}

func (e *drawerEngine) Snapshot() api.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.snapshot
	v.Approvals = slices.Clone(v.Approvals)
	return v
}

func (e *drawerEngine) Decide(_ context.Context, d api.Decision) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.snapshot.Approvals {
		a := &e.snapshot.Approvals[i]
		if a.ID == d.ID && a.Status == "pending" && a.Choices[0].ID == d.Choice {
			a.Status = "resolved"
			e.snapshot.Revision++
			e.decisions = append(e.decisions, d)
			return nil
		}
	}
	return api.DecisionValidationError{Message: "original request is no longer pending"}
}

func TestNativeAndWebDrawerObserveSameApprovalSettlement(t *testing.T) {
	const nativeID, webID, choice = "native-original", "web-original", "original-deny"
	approval := func(id string) api.Approval {
		return api.Approval{ID: id, Status: "pending", Choices: []api.Choice{{ID: choice, Label: "Reject"}}}
	}
	e := &drawerEngine{snapshot: api.Snapshot{Revision: 1, Connection: "ready", Approvals: []api.Approval{approval(nativeID), approval(webID)}}}
	s := testServer(t, e)
	client := pairClient(t, s)
	native := s.services.Backend
	if err := native.Decide(t.Context(), api.Decision{ID: nativeID, Choice: choice}); err != nil {
		t.Fatal(err)
	}
	readWeb := func() api.Snapshot {
		t.Helper()
		w := client.request("/api/v1/conversation/chat-snapshot", map[string]any{"args": []any{0, "", ""}})
		var response struct{ Value api.ChatUpdate }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK {
			t.Fatalf("read original chat snapshot: %d %s (%v)", w.Code, w.Body.String(), err)
		}
		return response.Value.Snapshot
	}
	assertState := func(v api.Snapshot, id, state string) {
		t.Helper()
		if !slices.ContainsFunc(v.Approvals, func(a api.Approval) bool { return a.ID == id && a.Status == state }) {
			t.Fatalf("%s did not carry original state %s: %+v", id, state, v.Approvals)
		}
	}
	assertState(readWeb(), nativeID, "resolved")
	assertState(readWeb(), webID, "pending")
	w := client.request("/api/v1/conversation/decide", map[string]any{"id": "web-acceptance-operation", "args": []any{api.Decision{ID: webID, Choice: choice}}})
	if w.Code != http.StatusOK {
		t.Fatalf("Web could not decide the original request: %d %s", w.Code, w.Body.String())
	}
	assertState(native.ChatSnapshot(0, "", "").Snapshot, webID, "resolved")
	if err := native.Decide(t.Context(), api.Decision{ID: webID, Choice: choice}); err == nil {
		t.Fatal("stale native action replayed a request already handled on Web")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.decisions) != 2 || e.decisions[0].ID != nativeID || e.decisions[1].ID != webID {
		t.Fatalf("original approval operations changed: %+v", e.decisions)
	}
}
