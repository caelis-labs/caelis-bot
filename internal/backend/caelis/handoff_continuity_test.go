package caelis

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func continuityFixture(t *testing.T, onCreate func(), extra ...http.HandlerFunc) (*Session, *atomic.Int32, api.ToolInvocation) {
	t.Helper()
	var creates atomic.Int32
	var profile wire.SessionProfile
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/configuration":
			writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: "1", Profile: &wire.SessionProfile{Execution: "workspace-write", Model: "original-model"}})
		case "/sessions":
			creates.Add(1)
			var in wire.CreateSessionRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			profile = *in.Profile
			if profile.Reviewer != nil || profile.Permissions == nil || value(profile.Permissions.ApprovalMode) != "auto-review" {
				t.Error("renewal replaced Runtime Guardian ownership")
			}
			if onCreate != nil {
				onCreate()
			}
			writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "committed", SessionId: pointer("next")})
		case "/sessions/next/profile":
			writeFixture(w, wire.SessionBinding{SessionId: "next", PrincipalId: "owner", Profile: profile})
		case "/sessions/next/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{SessionId: "next", ApprovalMode: "auto-review", Reviewer: &wire.SessionReviewer{Kind: "guardian", Model: "runtime/luna"}, Status: "ready"})
		case "/sessions/next/state":
			writeFixture(w, wire.SessionState{SessionId: "next"})
		default:
			if len(extra) != 0 {
				extra[0](w, r)
				return
			}
			if r.Method == "GET" && r.URL.Path == "/api/control/v1/sessions/main/state" {
				writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
				return
			}
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	call := api.ToolInvocation{Provider: "caelis", CallID: "original", Session: "main", Turn: "turn"}
	v := s.state.Views[call.Session]
	v.CommandCaughtUp = true
	v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer(call.Turn)
	v.Turns = map[string]string{call.Turn: "completed"}
	s.state.Context.Injected = true
	return s, &creates, call
}

func TestGrantRevocationSharesRenewalAdmissionAndKeepsOriginalAuthority(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var revoked atomic.Bool
	var call api.ToolInvocation
	s, _, call := continuityFixture(t, func() { close(entered); <-release }, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer(call.Turn), Status: pointer("completed")}})
		case "/sessions/next/background-grants":
			var in wire.CreateSessionBackgroundGrantRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in.AuthorizationOperationId != "original-user-operation" || in.Source != "original-source" {
				t.Error("renewal invented authorization")
			}
			writeFixture(w, wire.CommandResult{OperationId: in.OperationId, Outcome: "committed", BackgroundGrant: &wire.SessionBackgroundGrant{Id: "rebound-grant", SessionId: "next", Source: in.Source, AuthorizationOperationId: in.AuthorizationOperationId}})
		case "/sessions/next/background-grants/rebound-grant/revoke":
			var in wire.RevokeSessionBackgroundGrantRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			revoked.Store(true)
			writeFixture(w, wire.CommandResult{OperationId: in.OperationId, Outcome: "committed", BackgroundGrant: &wire.SessionBackgroundGrant{Id: "rebound-grant", SessionId: "next", Revoked: true}})
		default:
			t.Errorf("revocation used stale target: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	s.state.Grants["original-schedule"] = grantRecord{Fingerprint: "original", Grant: wire.SessionBackgroundGrant{Id: "old-grant", SessionId: "main", Source: "original-source", AuthorizationOperationId: "original-user-operation"}}
	head := s.ConversationState()
	renewed := make(chan error, 1)
	go func() { renewed <- s.RenewIdleConversation(t.Context(), "idle-grant", head) }()
	<-entered
	finished := make(chan error, 1)
	go func() { finished <- s.RevokeBackground(t.Context(), "original-schedule") }()
	close(release)
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	grant := s.state.Grants["original-schedule"].Grant
	if !revoked.Load() || !grant.Revoked || grant.Id != "rebound-grant" || grant.AuthorizationOperationId != "original-user-operation" {
		t.Fatal("revocation was resurrected or rebound to new authority", grant)
	}
}

func TestRenewalDeferralRetainsSourceAndUnusedNativeReceipt(t *testing.T) {
	for _, duringCreate := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-create", true: "during-create"}[duringCreate], func(t *testing.T) {
			var allowed atomic.Bool
			allowed.Store(duringCreate)
			s, creates, call := continuityFixture(t, func() { allowed.Store(false) })
			head := s.ConversationState()
			ctx := api.WithRenewalGuard(t.Context(), func() error {
				if !allowed.Load() {
					return api.ErrConversationRenewalDeferred
				}
				return nil
			})
			if err := s.RenewIdleConversation(ctx, call.CallID, head); !errors.Is(err, api.ErrConversationRenewalDeferred) {
				t.Fatal(err)
			}
			if s.state.Session.SessionId != call.Session || !s.state.Context.Injected || !s.Snapshot().CanSend {
				t.Fatal("lost usable source binding")
			}
			if !duringCreate {
				if creates.Load() != 0 {
					t.Fatal("created despite initial refusal")
				}
				return
			}
			op := "idle-renew-" + digest([]byte(call.CallID))
			restored := New(Options{Directory: filepath.Dir(s.path)})
			if j := restored.state.Operations[op]; j.Resource != "next" || !j.RenewalDeferred || j.Outcome != "committed" {
				t.Fatal("original native receipt lost", j)
			}
			allowed.Store(true)
			if err := s.RenewIdleConversation(ctx, call.CallID, head); !errors.Is(err, api.ErrConversationRenewalDeferred) || creates.Load() != 1 {
				t.Fatal("adopted or replayed superseded creation", err)
			}
		})
	}
}

func TestRenewalKeepsPendingWorkerInteractionsAndOperations(t *testing.T) {
	s, creates, call := continuityFixture(t, nil)
	workerView := &view{State: wire.SessionState{SessionId: "worker", Approval: wire.ApprovalState{Active: &wire.ActiveApproval{RequestId: "original-worker-approval"}}}}
	s.state.Views["worker"] = workerView
	s.state.Workers["original-task"] = worker{Binding: wire.SessionBinding{SessionId: "worker"}, Task: api.Task{ID: "original-task"}}
	s.state.Operations["original-worker-operation"] = journal{Path: "/sessions/worker/prompt", Outcome: "unknown", TurnID: "original-worker-turn", Digest: "original-bytes"}
	if err := s.RenewIdleConversation(t.Context(), call.CallID, s.ConversationState()); err != nil || s.ConversationState().Session != "next" || creates.Load() != 1 {
		t.Fatal("unrelated durable work blocked renewal", s.ConversationState().Session, err)
	}
	if s.state.Views["worker"] != workerView || workerView.State.Approval.Active.RequestId != "original-worker-approval" || s.state.Operations["original-worker-operation"].Digest != "original-bytes" || s.state.Operations["original-worker-operation"].Outcome != "unknown" || !s.Snapshot().CanSend {
		t.Fatal("renewal answered, replayed or rebound original Worker records")
	}
}

func TestIdleRenewalRechecksOriginalNativeHeadBeforePublishing(t *testing.T) {
	var reads atomic.Int32
	s, creates, call := continuityFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/main/state" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		reads.Add(1)
		writeFixture(w, wire.SessionState{SessionId: "main", Approval: wire.ApprovalState{
			Active: &wire.ActiveApproval{RequestId: "received-after-cached-idle"},
		}})
	})
	head := s.ConversationState()
	if !head.Observed || head.Session != call.Session {
		t.Fatal("fixture has no observed idle resident", head)
	}
	if err := s.RenewIdleConversation(t.Context(), "idle-with-late-native-approval", head); !errors.Is(err, api.ErrConversationRenewalRejected) ||
		creates.Load() != 1 || reads.Load() != 1 || s.ConversationState().Session != call.Session {
		t.Fatal("late native approval did not retain the original resident", err)
	}
}

func TestIdleRenewalResumesOriginalPreparedBindingAfterStartupReadFails(t *testing.T) {
	s, creates, call := continuityFixture(t, nil)
	head := s.ConversationState()
	transport := s.client.http.Transport
	s.client.http.Transport = unavailableHandoffState{transport}
	err := s.RenewIdleConversation(t.Context(), call.CallID, head)
	if err == nil || creates.Load() != 1 || s.ConversationState().Session != call.Session {
		t.Fatal("incomplete preparation changed the original binding", err)
	}
	s.client.http.Transport = transport
	restored := New(Options{Directory: filepath.Dir(s.path)})
	restored.client, restored.connected = s.client, true
	restored.state.Views[call.Session].CommandCaughtUp = true
	for range 2 {
		if err := restored.RenewIdleConversation(t.Context(), call.CallID, head); err != nil || restored.ConversationState().Session != "next" || creates.Load() != 1 {
			t.Fatal("reattachment did not use the original create receipt", restored.ConversationState().Session, err, creates.Load())
		}
	}
}

type unavailableHandoffState struct{ http.RoundTripper }

func (tr unavailableHandoffState) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/next/state") {
		return nil, errors.New("destination startup read unavailable")
	}
	return tr.RoundTripper.RoundTrip(req)
}

func TestRenewalStillBlocksUnresolvedResidentAndUnownedEffects(t *testing.T) {
	for _, path := range []string{"/sessions/main/prompt", "/plugins/example"} {
		t.Run(path, func(t *testing.T) {
			s, creates, call := continuityFixture(t, nil)
			head := s.ConversationState()
			s.state.Operations["original-effect"] = journal{Path: path, Outcome: "unknown"}
			if err := s.RenewIdleConversation(t.Context(), call.CallID, head); err == nil || creates.Load() != 0 || s.state.Session.SessionId != "main" {
				t.Fatal("unresolved effect lost its admission fence", err)
			}
		})
	}
}

func TestUnknownIdleCreationKeepsOldChatWithoutReplayingOrAdoptingLateResult(t *testing.T) {
	var creates atomic.Int32
	var known atomic.Bool
	call := api.ToolInvocation{Provider: "caelis", CallID: "original", Session: "main", Turn: "turn"}
	op := "idle-renew-" + digest([]byte(call.CallID))
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/sessions/main/configuration":
			writeFixture(w, wire.SessionConfiguration{SessionId: "main", Revision: "1", Profile: &wire.SessionProfile{Execution: "workspace-write"}})
		case "/sessions":
			creates.Add(1)
			drop(w)
		case "/operations/" + op:
			if known.Load() {
				writeFixture(w, wire.CommandResult{OperationId: op, Outcome: "committed", SessionId: pointer("unused-original-destination")})
			} else {
				writeFixture(w, wire.CommandResult{OperationId: op, Outcome: "unknown"})
			}
		case "/sessions/main/prompt":
			var in wire.PromptRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if value(in.OperationId) != "user-correction" {
				t.Error("changed original user input identity")
			}
			writeFixture(w, wire.CommandResult{OperationId: value(in.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("correction-turn")}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	v := s.state.Views[call.Session]
	v.CommandCaughtUp = true
	v.State.Run.Status, v.State.Run.TurnId = pointer("completed"), pointer(call.Turn)
	v.Turns = map[string]string{call.Turn: "completed"}
	s.state.Context.Injected = true
	head := s.ConversationState()
	if err := s.RenewIdleConversation(t.Context(), call.CallID, head); !errors.Is(err, api.ErrConversationRenewalUnknown) || creates.Load() != 1 || !s.Snapshot().CanSend {
		t.Fatal("unknown empty creation disabled the source", err, creates.Load(), s.Snapshot().CanSend)
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	if j := restored.state.Operations[op]; j.Outcome != "unknown" || !j.RenewalDeferred || restored.state.Session.SessionId != "main" {
		t.Fatal("lost original unknown receipt", j)
	}
	if err := s.RenewIdleConversation(t.Context(), "different-idle", head); err == nil || creates.Load() != 1 {
		t.Fatal("new ID bypassed unresolved original creation", err)
	}
	if receipt, err := s.Submit(t.Context(), api.Submission{ID: "user-correction", Text: "Cancel the original goal."}, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("old conversation cannot accept correction", receipt, err)
	}
	known.Store(true)
	if err := s.recoverOperation(t.Context(), op); err != nil {
		t.Fatal(err)
	}
	if j := s.state.Operations[op]; j.Outcome != "committed" || j.Resource != "unused-original-destination" || !j.RenewalDeferred || creates.Load() != 1 || s.state.Session.SessionId != "main" {
		t.Fatal("late original receipt was lost, replayed or adopted", j)
	}
}

func TestOriginalRenewalSettlesBeforeNewTurnAdmission(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprint("restart=", restart), func(t *testing.T) {
			var s *Session
			var creates *atomic.Int32
			var call api.ToolInvocation
			s, creates, call = continuityFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && r.URL.Path == "/api/control/v1/sessions/main/state" {
					turn := value(s.state.Views[call.Session].State.Run.TurnId)
					writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer(turn), Status: pointer("completed")}})
					return
				}
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			})
			head := s.ConversationState()
			path, invalid := s.path, t.TempDir()
			ctx := api.WithRenewalCommit(t.Context(), func(_ string, adopt func() error) error {
				s.path = invalid
				defer func() { s.path = path }()
				return adopt()
			})
			if err := s.RenewIdleConversation(ctx, call.CallID, head); err == nil {
				t.Fatal("binding save failure not injected")
			}
			if restart {
				restored := New(Options{Directory: filepath.Dir(s.path)})
				restored.client, restored.connected = s.client, true
				restored.state.Views[call.Session].CommandCaughtUp = true
				s = restored
			}
			v := s.state.Views[call.Session]
			v.State.Run.TurnId = pointer("human-new-turn")
			v.Turns["human-new-turn"] = "completed"
			if err := s.RenewIdleConversation(t.Context(), call.CallID, head); !errors.Is(err, api.ErrConversationRenewalDeferred) {
				t.Fatal("original known create not finalized", err)
			}
			restored := New(Options{Directory: filepath.Dir(s.path)})
			op := "idle-renew-" + digest([]byte(call.CallID))
			if receipt := restored.state.Operations[op]; receipt.Resource != "next" || !receipt.RenewalDeferred || creates.Load() != 1 {
				t.Fatal("lost or replayed original create", receipt, creates.Load())
			}
			nextHead := s.ConversationState()
			if err := s.RenewIdleConversation(t.Context(), "B", nextHead); err != nil || s.ConversationState().Session != "next" || creates.Load() != 2 {
				t.Fatal("unused original blocked later renewal", s.ConversationState().Session, err, creates.Load())
			}
		})
	}
}

func TestRebuildOnlyConfirmedCaelisLoss(t *testing.T) {
	for _, mode := range []string{"missing", "archived", "bare-404", "unavailable", "foreign", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			profile := wire.SessionProfile{Model: "original-model", Execution: "workspace-write"}
			s, creates, _ := continuityFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
				switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
				case "/sessions/main/profile":
					switch mode {
					case "archived":
						writeFixture(w, wire.SessionBinding{SessionId: "main", PrincipalId: "owner", Archived: true, Profile: profile})
					case "foreign":
						writeFixture(w, wire.SessionBinding{SessionId: "main", PrincipalId: "other", Archived: true, Profile: profile})
					case "bare-404":
						http.NotFound(w, r)
					case "unavailable":
						w.WriteHeader(503)
						writeFixture(w, map[string]string{"code": "not_found"})
					default:
						w.WriteHeader(404)
						writeFixture(w, map[string]string{"code": "not_found"})
					}
				case "/sessions/next/configuration":
					writeFixture(w, wire.SessionConfiguration{SessionId: "next", Revision: "1", Profile: &profile})
				default:
					http.NotFound(w, r)
				}
			})
			s.state.StoreID = "fixture-store"
			s.executionMode = profile.Execution
			s.state.Session.Profile = profile
			s.state.LastReceipt = api.Receipt{ID: "original-input", Outcome: "accepted"}
			s.state.Operations["original-input"] = journal{Path: "/sessions/main/prompt", Outcome: "committed"}
			if mode == "unknown" {
				s.state.Operations["restore-"+digest([]byte("main"))] = journal{Path: "/sessions", Outcome: "unknown"}
			}
			before := s.Snapshot().LastReceipt.ChatOwner
			err := s.ensureSession(t.Context(), s.client)
			if mode == "missing" || mode == "archived" {
				if err != nil || creates.Load() != 1 || s.state.Session.SessionId != "next" || len(s.state.PastSessions) != 1 || s.state.PastSessions[0] != "main" || before == "" || s.Snapshot().LastReceipt.ChatOwner != before {
					t.Fatal("rebuild or previous receipt", err, creates.Load())
				}
			} else if err == nil || creates.Load() != 0 || s.state.Session.SessionId != "main" {
				t.Fatal("created without proof", err, creates.Load())
			}
		})
	}
}

func TestResidentBindingIgnoresRetiredCompletionAndLegacyDreamState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "application.json")
	legacy := json.RawMessage(`{
		"version":2,"projectionVersion":10,"storeID":"store","principalID":"owner",
		"session":{"session_id":"main"},"views":{"main":{"turns":{"original":"completed"}}},
		"operations":{
			"unresolved":{"path":"/sessions/main/prompt","outcome":"unknown"},
			"dream-prompt":{"path":"/sessions/main/prompt","outcome":"committed","scheduled":true,"dream":true,"turnID":"original"},
			"tool-renew-legacy":{"path":"/sessions","outcome":"unknown"},
			"dream-renew-legacy":{"path":"/sessions","outcome":"unknown"}
		},
		"residentCompletions":{"Session":"main","Turns":{"original":true}}
	}`)
	if err := privateWrite(path, legacy); err != nil {
		t.Fatal(err)
	}
	b, err := loadBinding(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := b.Views["main"]; b.Session.SessionId != "main" || v == nil || v.Turns["original"] != "completed" || b.Operations["unresolved"].Outcome != "unknown" {
		t.Fatal("lost native binding, turn history or unresolved receipt")
	}
	if raw, err := json.Marshal(b); err != nil || strings.Contains(string(raw), `"residentCompletions"`) || strings.Contains(string(raw), `"dream"`) {
		t.Fatal("retired data survived binding rewrite", err)
	}
}

func TestLegacyRenewalReceiptsDoNotBlockIdleStateOrNewRenewal(t *testing.T) {
	s, creates, call := continuityFixture(t, nil)
	s.state.Operations["tool-renew-old"] = journal{Path: "/sessions", Outcome: "unknown"}
	s.state.Operations["dream-renew-old"] = journal{Path: "/sessions", Outcome: "unknown"}
	head := s.ConversationState()
	if !head.Observed || !head.Idle {
		t.Fatalf("legacy Dream/tool renewal blocked idle state: %+v", head)
	}
	if err := s.RenewIdleConversation(t.Context(), "idle-fresh", head); err != nil || s.ConversationState().Session != "next" || creates.Load() != 1 {
		t.Fatalf("legacy Dream/tool renewal blocked RenewIdleConversation: session=%s creates=%d err=%v", s.ConversationState().Session, creates.Load(), err)
	}
	if s.state.Operations["tool-renew-old"].Outcome != "unknown" || s.state.Operations["dream-renew-old"].Outcome != "unknown" {
		t.Fatal("legacy receipts were overwritten or deleted")
	}
	_ = call
}

func TestResidentRenewalReadyOnFeedSync(t *testing.T) {
	state := wire.SessionState{SessionId: "main", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1", Run: wire.RunState{TurnId: pointer("last"), Status: pointer("completed"), Active: pointer(false)}}
	s := fixtureSession(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		body, _ := json.Marshal(state)
		fmt.Fprintf(w, "event: caelis.control.bootstrap\ndata: %s\n\n", body)
		body, _ = json.Marshal(wire.SessionFeedDelivery{Kind: "sync", Source: "exact", NextCursor: pointer("cursor")})
		fmt.Fprintf(w, "event: caelis.control.delivery\ndata: %s\n\n", body)
	})
	s.state.StoreID = "store"
	v := s.state.Views["main"]
	v.State, v.Cursor = state, "cursor"
	before := s.Snapshot()
	if s.ResidentRenewalReady() || !before.CanSend {
		t.Fatal("bootstrap must not admit renewal")
	}
	if err := s.watch(t.Context(), s.client, "main", "instance"); err != io.EOF {
		t.Fatal(err)
	}
	after := s.Snapshot()
	if head := s.ConversationState(); head.ChatOwner == "" || head.ChatOwner != after.ChatOwner || head.ChatOwner == after.RuntimeOwner {
		t.Fatal("renewal lookup must use the durable chat owner")
	}
	if !s.ResidentRenewalReady() || !after.CanSend || before.CurrentTurn != after.CurrentTurn || before.Phase != after.Phase || before.Connection != after.Connection || after.Revision == before.Revision {
		t.Fatal("sync must publish readiness even without a new turn")
	}
}
