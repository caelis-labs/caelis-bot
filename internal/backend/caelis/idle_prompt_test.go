package caelis

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

// The route replaces a pending receipt. Observe the adapter result before
// that happens, without modifying the live Host client or its feed transport.
type idlePromptProbe struct {
	*Session
	submitted, unavailable bool
	clientAtSubmit         *client
	sessionID              string
}

func (p *idlePromptProbe) Submit(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	p.submitted = true
	p.mu.Lock()
	p.clientAtSubmit, p.sessionID = p.client, p.state.Session.SessionId
	p.mu.Unlock()
	r, err := p.Session.Submit(ctx, in, files)
	// Match only the known adapter diagnostic. Never print or parse arbitrary
	// receipt messages, and never use this hint to decide admission.
	p.unavailable = r.Message == (&remoteError{Status: http.StatusServiceUnavailable, Code: "unavailable"}).Error()
	return r, err
}

func (p *idlePromptProbe) evidence(ctx context.Context, id string) string {
	if !p.submitted {
		return "stage=route"
	}
	p.mu.Lock()
	c, j, sid := p.client, p.state.Operations[id], p.state.Session.SessionId
	p.mu.Unlock()
	if j.Path != "/sessions/"+idPath(sid)+"/prompt" || j.Source.OperationId != id || j.Source.Kind != "user" {
		return "stage=no_matching_prompt"
	}
	prefix := fmt.Sprintf("stage=prompt adapter_503_unavailable=%t ", p.unavailable)
	if c == nil || c != p.clientAtSubmit || sid != p.sessionID {
		return prefix + "lookup=owner_unconfirmed"
	}
	if j.ReceiptID != "" {
		id = j.ReceiptID
	}
	var op wire.CommandResult
	if err := c.jsonTimeout(ctx, "GET", "/operations/"+idPath(id), nil, &op, "", "", 3*time.Second); err != nil {
		if isRemoteStatus(err, http.StatusNotFound) {
			return prefix + "lookup=missing"
		}
		return prefix + "lookup=failed"
	}
	if op.OperationId != id || value(op.SessionId) != sid {
		return prefix + "lookup=mismatch"
	}
	// The original receipt may carry a revision or a Turn even if the POST
	// did not return a CommandResult. Absence alone proves no failure cause.
	switch op.Outcome {
	case wire.OutcomeAccepted, wire.OutcomeCommitted, wire.OutcomeRejected, wire.OutcomeConflicted, wire.OutcomeUnknown:
	default:
		return prefix + "lookup=invalid"
	}
	return prefix + fmt.Sprintf("lookup=matched outcome=%s unavailable=%t revision=%t turn=%t",
		op.Outcome, op.ErrorCode == wire.ErrorCodeUnavailable,
		op.Revision != nil, op.Target != nil && value(op.Target.TurnId) != "")
}

func TestIdlePromptUnavailable(t *testing.T) {
	const id = "case_idle_old"
	const prefix = "stage=prompt adapter_503_unavailable=true "
	for _, tc := range []struct {
		name string
		op   wire.CommandResult
		want string
	}{
		{"rejected", wire.CommandResult{OperationId: id, SessionId: pointer("main"), Outcome: "rejected", ErrorCode: "unavailable", Detail: pointer("PRIVATE_DETAIL")}, "lookup=matched outcome=rejected unavailable=true revision=false turn=false"},
		{"missing", wire.CommandResult{}, "lookup=missing"},
		{"wrong_operation", wire.CommandResult{OperationId: "other", SessionId: pointer("main"), Outcome: "accepted"}, "lookup=mismatch"},
		{"wrong_session", wire.CommandResult{OperationId: id, SessionId: pointer("other"), Outcome: "accepted"}, "lookup=mismatch"},
		{"committed", wire.CommandResult{OperationId: id, SessionId: pointer("main"), Outcome: "committed",
			Revision: pointer(wire.Uint64Decimal("7")), Target: &wire.CommandTarget{TurnId: pointer("PRIVATE_TURN")}},
			"lookup=matched outcome=committed unavailable=false revision=true turn=true"},
		{"untrusted_fields", wire.CommandResult{OperationId: id, SessionId: pointer("main"), Outcome: "PRIVATE_OUTCOME", ErrorCode: "PRIVATE_CODE"}, "lookup=invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, reads atomic.Int32
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /api/control/v1/sessions/main/prompt":
					posts.Add(1)
					var req wire.PromptRequest
					if json.NewDecoder(r.Body).Decode(&req) != nil || value(req.OperationId) != id ||
						r.Header.Get("Idempotency-Key") != id || value(req.SessionId) != "main" || value(req.SourceKind) != "user" {
						t.Error("wrong initial prompt identity")
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					writeFixture(w, wire.ErrorResponse{Code: "unavailable", Error: "PRIVATE_ERROR"})
				case "GET /api/control/v1/operations/" + id:
					reads.Add(1)
					if tc.op.OperationId == "" {
						http.NotFound(w, r)
						return
					}
					writeFixture(w, tc.op)
				default:
					t.Error("unexpected request")
					http.NotFound(w, r)
				}
			})
			s.state.StoreID = "store"
			routes, err := replyroute.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			ctx := replyroute.FromLocal(t.Context())
			probe := &idlePromptProbe{Session: s}
			in := api.Submission{ID: id, Text: "CASE_IDLE_OLD"}
			r, err := routes.Submit(ctx, probe, in, nil)
			if err != nil || r.ID != id || r.Outcome != "unknown" || r.ChatOwner == "" || s.Snapshot().CanSend {
				t.Fatal("503 did not preserve uncertain admission")
			}
			if probe.evidence(ctx, id) != prefix+tc.want || posts.Load() != 1 || reads.Load() != 1 ||
				s.state.Operations[id].Outcome != "unknown" || s.Snapshot().CanSend {
				t.Fatal("diagnostic lost evidence, disclosed unexpected fields or changed admission")
			}
			if tc.op.Outcome == wire.OutcomeRejected {
				if s.recoverOperation(ctx, id) != nil || s.state.Operations[id].Outcome != "rejected" ||
					!s.Snapshot().CanSend || posts.Load() != 1 || reads.Load() != 2 {
					t.Fatal("original-owner recovery failed to settle without redispatch")
				}
			}
		})
	}
}
