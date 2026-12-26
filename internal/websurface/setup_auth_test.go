package websurface

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestSetupChallengeIsSessionBoundAndNeverPersistedInReceipts(t *testing.T) {
	s := testServer(t)
	a, b := pairClient(t, s), pairClient(t, s)
	var calls atomic.Int32
	owner := ""
	s.register(action{Path: "/api/test/device", Function: func(ctx context.Context) (api.SetupState, error) {
		calls.Add(1)
		owner = api.SetupAccess(ctx)
		return api.SetupState{LoginPending: true, Login: &api.SetupLogin{ID: "attempt", State: "pending", UserCode: "PRIVATE_USER_CODE", VerificationURL: "https://auth.openai.com/codex/device"}}, nil
	}})
	body := map[string]any{"id": "original-device-operation", "args": []any{}}
	if w := (&client{s: s}).request("/api/test/device", body); w.Code != 401 {
		t.Fatal("unauthenticated login accepted")
	}
	w := a.request("/api/test/device", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "PRIVATE_USER_CODE") || owner == "native" || owner == "web:" {
		t.Fatal("authenticated owner not injected")
	}
	disk, e := os.ReadFile(filepath.Join(s.config.Directory, "operations.json"))
	if e != nil || strings.Contains(string(disk), "PRIVATE_USER_CODE") {
		t.Fatal("challenge persisted")
	}
	repeated := a.request("/api/test/device", body)
	if repeated.Code != 200 || strings.Contains(repeated.Body.String(), "PRIVATE_USER_CODE") || calls.Load() != 1 {
		t.Fatal("receipt replayed ephemeral authority or dispatched twice")
	}
	if w := b.request("/api/test/device", body); w.Code != 409 {
		t.Fatal("receipt crossed session")
	}
	var receipt map[string]any
	if json.Unmarshal(repeated.Body.Bytes(), &receipt) != nil {
		t.Fatal("invalid receipt")
	}
}

func TestKnownSetupRefusalHasDurableReceiptWithoutReplaying(t *testing.T) {
	for _, code := range []string{"runtime_recovery_required", "runtime_not_ready", "worker_runtime_unavailable"} {
		t.Run(code, func(t *testing.T) {
			s := testServer(t)
			c := pairClient(t, s)
			calls := 0
			s.register(action{Path: "/api/test/activate", Function: func(context.Context) error {
				calls++
				return &api.SetupBlockedError{Code: code, Message: "private internal message"}
			}})
			body := map[string]any{"id": "original-activate", "args": []any{}}
			for range 2 {
				w := c.request("/api/test/activate", body)
				if w.Code != 409 || !strings.Contains(w.Body.String(), "setup_blocked_"+code) || strings.Contains(w.Body.String(), "private") {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			receipt := operationResponse(t, s, c, "original-activate")
			if receipt["error"] != "setup_blocked_"+code || calls != 1 || !s.UpdateQuiescent() {
				t.Fatal("original setup refusal was not terminal or replayed", calls)
			}
		})
	}
}

func TestUnclassifiedSetupErrorRetainsOriginalUncertainty(t *testing.T) {
	for _, failure := range []error{
		errors.New("worker_runtime_unavailable"),
		&api.SetupBlockedError{Code: "unclassified", Message: "private internal message"},
	} {
		s := testServer(t)
		c := pairClient(t, s)
		calls := 0
		s.register(action{Path: "/api/test/activate", Function: func() error {
			calls++
			return failure
		}})
		body := map[string]any{"id": "unconfirmed-activate", "args": []any{}}
		for range 2 {
			w := c.request("/api/test/activate", body)
			if w.Code != 409 || !strings.Contains(w.Body.String(), "operation_unconfirmed") || strings.Contains(w.Body.String(), "private") {
				t.Fatal("unclassified setup failure was exposed or settled")
			}
		}
		if calls != 1 || s.UpdateQuiescent() {
			t.Fatal("an unconfirmed setup operation must remain outstanding and never replay")
		}
	}
}
