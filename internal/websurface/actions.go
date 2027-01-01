package websurface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type operation struct {
	Remote        bool                        `json:"remote,omitempty"` // host-owned remote effect routing, never success
	BotConnection *api.BotConnectionReference `json:"botConnection,omitempty"`
	Digest        string                      `json:"digest"`
	Owner         string                      `json:"owner"`
	State         string                      `json:"state"`
	Value         json.RawMessage             `json:"value,omitempty"`
	Error         string                      `json:"error,omitempty"`
	Detail        string                      `json:"detail,omitempty"`
	At            int64                       `json:"at"`
	Native        *nativeReceipt              `json:"native,omitempty"`
}
type actionRequest struct {
	ID   string            `json:"id"`
	Args []json.RawMessage `json:"args"`
}
type action struct {
	Path                  string
	Function              any
	Read, Composer, Local bool
	NativeReceipt         bool
	Remote                bool
}

// bind only decodes the signature of a function explicitly listed in routes.go.
// There is no service name, reflection method lookup, arbitrary Go call, Core
// route or shell command supplied by an HTTP client.
func bind(function any) (func(context.Context, []json.RawMessage) (any, error), error) {
	f := reflect.ValueOf(function)
	t := f.Type()
	if t.Kind() != reflect.Func {
		return nil, errors.New("invalid action")
	}
	ctxType := reflect.TypeFor[context.Context]()
	errType := reflect.TypeFor[error]()
	return func(ctx context.Context, raw []json.RawMessage) (any, error) {
		args := make([]reflect.Value, t.NumIn())
		offset := 0
		if t.NumIn() > 0 && t.In(0) == ctxType {
			args[0] = reflect.ValueOf(ctx)
			offset = 1
		}
		if len(raw) != t.NumIn()-offset {
			return nil, &api.ActionRejectedError{Code: "invalid_argument_count"}
		}
		for i, b := range raw {
			v := reflect.New(t.In(i + offset))
			d := json.NewDecoder(bytes.NewReader(b))
			d.DisallowUnknownFields()
			if e := d.Decode(v.Interface()); e != nil {
				return nil, &api.ActionRejectedError{Code: "invalid_argument"}
			}
			args[i+offset] = v.Elem()
		}
		out := f.Call(args)
		var callErr error
		if len(out) > 0 && out[len(out)-1].Type() == errType {
			e := out[len(out)-1]
			out = out[:len(out)-1]
			if !e.IsNil() {
				callErr = e.Interface().(error)
			}
		}
		if len(out) == 0 {
			return nil, callErr
		}
		return out[0].Interface(), callErr
	}, nil
}

func (s *Server) register(a action) {
	invoke, err := bind(a.Function)
	if err != nil {
		panic(err)
	}
	s.mux.HandleFunc("POST "+a.Path, func(w http.ResponseWriter, r *http.Request) {
		var in actionRequest
		if decode(w, r, &in) != nil {
			fail(w, 400, "invalid_request")
			return
		}
		// Retained pre-upgrade pages omit the service epoch on this read only.
		if a.Path == "/api/v1/conversation/chat-snapshot" && len(in.Args) == 2 {
			in.Args = append(in.Args, json.RawMessage(`""`))
		}
		if a.Composer {
			s.composerMu.Lock()
			owned := s.ownsComposer(r)
			// Never hold the writer lease lock across a model request.
			if a.Path == "/api/v1/conversation/prediction" {
				s.composerMu.Unlock()
			} else {
				defer s.composerMu.Unlock()
			}
			if !owned {
				fail(w, 409, "composer_owned_elsewhere")
				return
			}
		}
		if a.Read || a.Local {
			if a.Read {
				releaseReadAdmission(r.Context())
			}
			value, e := invoke(api.WithSetupAccess(r.Context(), "web:"+sessionID(r)), in.Args)
			if e != nil {
				code := "read_unavailable"
				if e.Error() == "original_machine_unavailable" {
					code = "original_machine_unavailable"
				}
				// A refused navigation is neither a vanished native request nor
				// an execution effect. Publish only these fixed owner-certified
				// reasons, never the URL or arbitrary adapter diagnostics.
				var rejected *api.ActionRejectedError
				if a.Path == "/api/v1/conversation/approval-url" && errors.As(e, &rejected) {
					switch rejected.Code {
					case "remote_native_url_not_reachable", "remote_native_url_invalid":
						code = rejected.Code
					}
				}

				if a.Path == "/api/v1/conversation/approval-page" {
					switch e.Error() {
					case "worker_url_page_unsupported", "worker_url_page_unavailable":
						code = e.Error()
					}
				}
				if a.Path == "/api/v1/machines/decide-worker-pairing" {
					code = "worker_pairing_unavailable"
					if reason := api.WorkerReadinessCode(e); reason != "" {
						code = reason
					}
					if errors.As(e, &rejected) {
						switch rejected.Code {
						case "pairing_request_closed", "pairing_request_changed", "pairing_request_unknown":
							code = rejected.Code
						}
					}
				}

				if strings.HasPrefix(a.Path, "/api/v1/machines/ssh-") {
					switch e.Error() {
					case "ssh_config_changed", "ssh_config_syntax", "ssh_config_unreadable", "ssh_config_size", "ssh_config_save_failed", "ssh_config_save_unconfirmed", "ssh_platform_unsupported", "ssh_not_installed", "ssh_target_invalid", "ssh_prompt_expired", "ssh_answer_invalid", "ssh_closed":
						code = e.Error()
					}
				}
				fail(w, 503, code)
				return
			}
			jsonOut(w, 200, map[string]any{"value": value})
			return
		}
		if len(in.ID) < 16 || len(in.ID) > 128 {
			fail(w, 400, "request_id_required")
			return
		}
		body, _ := json.Marshal(in.Args)
		fingerprint := digest(a.Path + string(body))
		owner := sessionID(r)
		remote := a.Remote
		if a.Path == "/api/v1/conversation/decide" && len(in.Args) == 1 {
			var d api.Decision
			if json.Unmarshal(in.Args[0], &d) == nil {
				remote = backend.RemoteWorkApproval(s.services.Backend, d.ID)
			}
		}
		s.mu.Lock()
		old, exists, lookupErr := s.lookupOperation(in.ID)
		if lookupErr != nil {
			s.mu.Unlock()
			fail(w, 503, "receipt_unavailable")
			return
		}
		if exists {
			s.mu.Unlock()
			if old.Owner != owner || old.Digest != fingerprint {
				fail(w, 409, "request_conflict")
				return
			}
			if old.State != "complete" {
				fail(w, 409, "operation_unconfirmed")
				return
			}
			if old.Error != "" {
				operationFailure(w, 409, old)
				return
			}
			jsonOut(w, 200, map[string]any{"value": old.Value})
			return
		}
		used := 0
		for _, op := range s.operations {
			if (op.Remote || op.BotConnection != nil) == remote {
				used++
			}
		}
		if used >= 4096 {
			s.mu.Unlock()
			fail(w, 503, "operation_capacity")
			return
		}
		var authorization *botConnectionCall
		var authorizationErr error
		if a.Path == botConnectionPath {
			authorization, authorizationErr = s.prepareBotConnectionLocked(in)
		}
		if authorizationErr != nil {
			var refusal *api.ActionRejectedError
			if errors.As(authorizationErr, &refusal) {
				record := operation{Digest: fingerprint, Owner: owner, Remote: remote, State: "complete", Error: "operation_rejected", Detail: safeRejectionDetail(refusal.Code), At: time.Now().Unix()}
				s.operations[in.ID] = record
				if err := s.saveOperations(); err != nil {
					delete(s.operations, in.ID)
					s.mu.Unlock()
					fail(w, 503, "not_dispatched")
					return
				}
				s.mu.Unlock()
				operationFailure(w, 409, record)
				return
			}
			s.mu.Unlock()
			fail(w, 409, "not_dispatched")
			return
		}
		s.operations[in.ID] = operation{Digest: fingerprint, Owner: owner, Remote: remote, State: "pending", At: time.Now().Unix()}
		if authorization != nil {
			record := s.operations[in.ID]
			ref := authorization.reference
			record.BotConnection = &ref
			s.operations[in.ID] = record
		}
		if e := s.saveOperations(); e != nil {
			delete(s.operations, in.ID)
			s.mu.Unlock()
			if authorization != nil {
				_ = backend.AbortPreparedBotConnection(s.services.Backend, authorization.reference)
			}
			fail(w, 503, "not_dispatched")
			return
		}
		s.mu.Unlock()
		// A browser disconnect does not cancel admitted Bot work. Shutdown and
		// the original owner still govern lifetime; no automatic effect retry.
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
		defer cancel()
		// Capture the execution owner, not a browser-supplied identity. Retain
		// that engine across dispatch so a later binding cannot claim its reply.
		var beforeOwner string
		var engine api.Engine
		var native *nativeReceipt
		var submission api.Submission
		if a.NativeReceipt && len(in.Args) == 1 && json.Unmarshal(in.Args[0], &submission) == nil {
			engine = s.services.Backend.CurrentRuntimeBinding().Engine
			beforeOwner = engine.Snapshot().RuntimeOwner
			ctx = backend.WithSteerReceipt(ctx, func(chatOwner, id string) error {
				if chatOwner == "" || id == "" || id != submission.ID {
					return errors.New("invalid steering receipt target")
				}
				ref := &nativeReceipt{Owner: chatOwner, ID: id}
				if err := s.checkpointSteer(in.ID, owner, fingerprint, ref); err != nil {
					return err
				}
				native = ref
				return nil
			})
		}
		if authorization != nil {
			ctx = context.WithValue(ctx, botConnectionCallKey{}, authorization)
		}
		invokeCtx := api.WithSetupAccess(ctx, "web:"+owner)
		// Remote selects a receipt partition only. A paired browser has
		// the same decision authority as any other user surface.
		value, e := invoke(invokeCtx, in.Args)
		if native != nil {
			receipt, _ := value.(api.Receipt)
			if receipt.ID != native.ID || receipt.ChatOwner != "" && receipt.ChatOwner != native.Owner || receipt.Outcome == "" {
				value = api.Receipt{ID: native.ID, Outcome: "unknown"}
			}
		}
		if receipt, ok := value.(api.Receipt); ok && a.NativeReceipt && receipt.ID != "" && receipt.ID == submission.ID {
			// A typed terminal submission receipt remains authoritative when the
			// adapter also returned a diagnostic error.
			if receipt.Outcome == "rejected" || receipt.Outcome == "accepted" {
				if e != nil {
					receipt.Message = ""
					value = receipt
				}
				e = nil
			}
			if receipt.Outcome == "unknown" && native == nil {
				owner := receipt.ChatOwner
				if owner == "" {
					after := engine.Snapshot()
					if after.LastReceipt.ID == receipt.ID && (beforeOwner == "" || after.RuntimeOwner == beforeOwner) {
						owner = after.RuntimeOwner
					}
				}
				if proof := backend.ReadChatSubmissionReceipt(s.services.Backend, owner, receipt.ID); proof.ID == receipt.ID {
					native = &nativeReceipt{Owner: owner, ID: receipt.ID}
				}
			}
		}
		result, _ := json.Marshal(receiptValue(value))
		s.mu.Lock()
		pending := s.operations[in.ID]
		record := pending
		record.State = "complete"
		record.Value = result
		record.Native = native
		if authorization != nil {
			ref := authorization.reference
			record.BotConnection = &ref
		}
		// Bound confirmed display payloads only. An unknown native receipt may
		// contain its original reconciliation target; never trim that evidence.
		if len(result) > 32<<10 && operationTerminal(record) {
			record.Value = nil
			record.Error = "operation_retired"
		}
		if e != nil {
			var connection *api.BotConnectionUnconfirmedError
			if a.Path == "/api/v1/machines/connect-bot" && errors.As(e, &connection) {
				ref := connection.Reference
				record.BotConnection = &ref
			}
			record.Error = "operation_unconfirmed"
			var rejected *api.ActionRejectedError
			var decision *api.DecisionValidationError
			var decisionValue api.DecisionValidationError
			if a.Path == "/api/v1/conversation/decide" && (errors.As(e, &decision) || errors.As(e, &decisionValue)) {
				record.Error = "operation_rejected"
			}
			if errors.As(e, &rejected) {
				record.Error = "operation_rejected"
				record.Detail = safeRejectionDetail(rejected.Code)
			}
			var blocked *api.SetupBlockedError
			if errors.As(e, &blocked) {
				switch blocked.Code {
				case "runtime_recovery_required", "runtime_not_ready", "worker_runtime_unavailable",
					"worker_catalog_unavailable", "worker_model_unavailable",
					"worker_effort_unsupported", "worker_tier_unsupported", "worker_selection_persistence_failed",
					"worker_model_parameters_unavailable", "worker_configuration_changed", "conversation_selection_superseded":
					record.Error = "setup_blocked_" + blocked.Code
				}
			}
			if native == nil || record.Error != "operation_unconfirmed" {
				record.Value = nil
			}
		}
		s.operations[in.ID] = record
		persistErr := s.saveOperations()
		if persistErr != nil {
			s.operations[in.ID] = pending
		}
		s.mu.Unlock()
		if e != nil && persistErr == nil {
			operationFailure(w, 409, record)
			return
		}
		if persistErr != nil {
			fail(w, 409, "operation_unconfirmed")
			return
		}
		jsonOut(w, 200, map[string]any{"value": value})
	})
}

// A detail is fixed presentation for an owner-certified pre-dispatch refusal.
// Error text and remote response bodies are never a source of Web diagnostics.
func safeRejectionDetail(code string) string {
	switch code {
	case "channel_pairing_changed", "channel_removal_changed", "machine_unknown", "original_machine_unavailable", "peer_authorization_revoked", "peer_authentication_required", "original_peer_proof_required", "worker_not_ready", "bot_worker_contract_incompatible", "bot_peer_identity_changed", "invalid_bot_address", "invalid_bot_name", "invalid_name", "machine_has_tasks", "pairing_request_not_dispatched", "bot_peer_unreachable", "pairing_request_conflict", "pairing_request_pending", "pairing_requests_full", "invalid_pairing_request", "invalid_peer_name", "bot_connection_changed", "bot_connection_target_unconfirmed":
		return code
	case "weixin_pause_not_applied":
		return code
	}
	return ""
}

func operationDetail(op operation) string {
	if op.Error == "operation_rejected" {
		return safeRejectionDetail(op.Detail)
	}
	return ""
}

func operationFailure(w http.ResponseWriter, status int, op operation) {
	body := map[string]string{"error": op.Error}
	if detail := operationDetail(op); detail != "" {
		body["detail"] = detail
	}
	jsonOut(w, status, body)
}

func (s *Server) saveOperations() error {
	return s.compactOperations()
}

func (s *Server) ownsComposer(r *http.Request) bool {
	return s.writer == sessionID(r)+":"+r.Header.Get("X-Caelis-Tab") && r.Header.Get("X-Caelis-Edit-Epoch") == s.writerEpoch && time.Now().Before(s.writerUntil)
}
func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TakeOver bool `json:"takeOver"`
	}
	if decode(w, r, &in) != nil {
		fail(w, 400, "invalid_request")
		return
	}
	tab := r.Header.Get("X-Caelis-Tab")
	if len(tab) < 16 || len(tab) > 128 {
		fail(w, 400, "invalid_tab")
		return
	}
	s.composerMu.Lock()
	defer s.composerMu.Unlock()
	key := sessionID(r) + ":" + tab
	if s.writer == key || s.writer == "" || time.Now().After(s.writerUntil) || in.TakeOver {
		if s.writer != key || time.Now().After(s.writerUntil) {
			s.writerEpoch = token()
		}
		s.writer = key
		s.writerUntil = time.Now().Add(30 * time.Second)
	}
	epoch := ""
	if s.writer == key {
		epoch = s.writerEpoch
	}
	jsonOut(w, 200, map[string]any{"editing": s.writer == key, "epoch": epoch})
}

// A completed receipt proves dispatch; challenge bytes are read from the live
// owner with InspectSetup. Do not persist codes or replay expired challenges.
func receiptValue(value any) any {
	if state, ok := value.(api.SetupState); ok {
		state.Login = nil
		return state
	}
	// Pending is live in-flight state only; persisted receipts must remain
	// conservatively unknown across restarts until native confirmation arrives.
	if receipt, ok := value.(api.Receipt); ok && receipt.Pending {
		receipt.Pending = false
		return receipt
	}
	return value
}
