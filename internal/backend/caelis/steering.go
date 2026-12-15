package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

var errSteerTargetChanged = errors.New("original steering target ended or changed")

// Some receipts omit target fields. Any supplied field must refer to the
// same native steering operation, including during recovery after restart.
func matchesSteerReceipt(j journal, result wire.CommandResult) bool {
	if !strings.HasSuffix(j.Path, "/steer") || result.Target == nil && result.SessionId == nil {
		return true
	}
	var in struct {
		SessionID string          `json:"session_id"`
		Target    wire.TurnTarget `json:"target"`
	}
	if json.Unmarshal(j.Body, &in) != nil || result.SessionId != nil && *result.SessionId != in.SessionID {
		return false
	}
	t := result.Target
	return t == nil || (t.HandleId == nil || *t.HandleId == in.Target.HandleId) &&
		(t.RunId == nil || *t.RunId == in.Target.RunId) && (t.TurnId == nil || *t.TurnId == in.Target.TurnId)
}

type steerTarget struct {
	Session  string          `json:"session"`
	Instance string          `json:"instance"`
	Target   wire.TurnTarget `json:"target"`
}

func (s *Session) activeSteerLocked() steerTarget {
	sid := s.state.Session.SessionId
	v := s.state.Views[sid]
	if v == nil || !value(v.State.Run.Active) {
		return steerTarget{}
	}
	run := v.State.Run
	return steerTarget{sid, s.state.InstanceID, wire.TurnTarget{HandleId: value(run.HandleId), RunId: value(run.RunId), TurnId: value(run.TurnId)}}
}

type unsentSteer struct {
	steerTarget
	RetryDigest string `json:"retryDigest,omitempty"`
}

type steerReservation struct {
	s          *Session
	id         string
	owner      string
	digest     string
	selection  bool
	frozen     steerTarget
	generation uint64
	receivedAt int64
	ready      chan struct{}
}

type steerKey struct{}

// Reserve before the resident runtime's admission lock and before attachment
// preparation. Neither the order of mutex acquisition nor upload speed is FIFO.
func (s *Session) ReserveSteer(ctx context.Context, in api.Submission) (context.Context, api.SteerReservation, api.Receipt) {
	id := in.ID
	conflict := api.Receipt{ID: id, Outcome: "rejected", Rejection: "input_conflict", Message: "同一标识不能用于不同消息"}
	if bound, ok := ctx.Value(steerKey{}).(*steerReservation); ok {
		if bound.s != s || bound.id != id {
			return ctx, nil, conflict
		}
		return ctx, nil, api.Receipt{}
	}
	// Fingerprint the original selection before opaque handles are resolved,
	// consumed or augmented with host-only model metadata.
	if len(in.FileIDs) == 0 {
		in.FileIDs = nil
	}
	if len(in.ReferenceIDs) == 0 {
		in.ReferenceIDs = nil
	}
	digest := api.WorkFingerprint(struct {
		Input   api.Submission
		Owner   string
		Offsets []int `json:",omitempty"`
	}{in, in.SystemOwner, in.AttachmentOffsets})
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.steers {
		if r.id == id {
			if digest != r.digest {
				return ctx, nil, conflict
			}
			return ctx, nil, api.Receipt{ID: id, ChatOwner: r.owner, Outcome: "unknown", Pending: true}
		}
	}
	r := &steerReservation{s: s, id: id, digest: digest, selection: len(in.FileIDs) > 0}
	ctx = context.WithValue(ctx, steerKey{}, r)
	if j, exists := s.state.Operations[id]; exists {
		if j.SelectionHash != "" {
			if digest != j.SelectionHash {
				return ctx, nil, conflict
			}
			// A consumed selection returns before reply-route admission can mark the replay.
			receipt := s.submissionReceiptLocked(id)
			receipt.Replayed = true
			return ctx, nil, receipt
		}
		return ctx, nil, api.Receipt{} // Native retries still check the original wire input.
	}
	frozen := s.activeSteerLocked()
	original, retry := s.state.UnsentSteers[id]
	if retry {
		owner := s.chatOwner(original.Session)
		if original.RetryDigest == "" {
			return ctx, nil, api.Receipt{ID: id, ChatOwner: owner, Outcome: "rejected"}
		}
		if original.RetryDigest != digest || in.NativeIngressFence == "" {
			return ctx, nil, conflict
		}
		if original.steerTarget != frozen || !s.connected || s.closed {
			original.RetryDigest = ""
			s.state.UnsentSteers[id] = original
			_ = s.saveLocked()
			return ctx, nil, steerEnded(id, owner)
		}
	}
	if id == "" || len(id) > 128 || frozen.Session == "" || !s.connected || s.closed {
		return ctx, nil, api.Receipt{}
	}
	r.frozen, r.owner, r.generation = frozen, s.chatOwner(frozen.Session), s.generation
	r.receivedAt, r.ready = time.Now().UnixMicro(), make(chan struct{})
	if s.state.UnsentSteers == nil {
		s.state.UnsentSteers = map[string]unsentSteer{}
	}
	s.state.UnsentSteers[id] = unsentSteer{steerTarget: frozen}
	if err := s.saveBindingLocked(localstate.SubmissionWriter(ctx)); err != nil {
		s.componentError("steer_reservation", "", err)
		if retry {
			s.state.UnsentSteers[id] = original
		} else {
			delete(s.state.UnsentSteers, id)
		}
		s.reconcileUnsentLocked(err)
		return ctx, nil, api.Receipt{ID: id, ChatOwner: r.owner, Outcome: "rejected"}
	}
	if n := len(s.steers); n == 0 {
		close(r.ready)
	} else {
		r.receivedAt = max(r.receivedAt, s.steers[n-1].receivedAt+1)
	}
	s.steers = append(s.steers, r)
	return ctx, r, api.Receipt{}
}

func (r *steerReservation) ChatOwner() string { return r.owner }
func (r *steerReservation) TurnKey() string   { return r.frozen.Target.TurnId }
func (r *steerReservation) ReceivedAt() int64 { return r.receivedAt }

// Only a channel's proven pre-dispatch recovery refusal permits re-admission.
// Retain the target across recovery. A native journal always takes precedence.
func (r *steerReservation) DeferRecovery() {
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending, ok := s.state.UnsentSteers[r.id]; ok && pending.steerTarget == r.frozen {
		pending.RetryDigest = r.digest
		s.state.UnsentSteers[r.id] = pending
		_ = s.saveLocked()
	}
}

func (r *steerReservation) Release() {
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.steers, r)
	if i < 0 {
		return
	}
	s.steers = slices.Delete(s.steers, i, i+1)
	if i == 0 && len(s.steers) != 0 {
		close(s.steers[0].ready)
	}
}

func (r *steerReservation) currentLocked() bool {
	s := r.s
	return len(s.steers) > 0 && s.steers[0] == r && s.connected && !s.closed && r.generation == s.generation && r.frozen == s.activeSteerLocked()
}

func steerEnded(id, owner string) api.Receipt {
	return api.Receipt{ID: id, ChatOwner: owner, Outcome: "rejected", Rejection: "steer_target_changed", Message: "原来的工作已结束或已切换，这条补充未发送。"}
}

// Wait outside both mutation locks. A lost response only permits a read of
// the original operation. The existing observer can also settle it while we wait.
func (r *steerReservation) Wait(ctx context.Context) (context.Context, api.Receipt) {
	s := r.s
	refused := api.Receipt{ID: r.id, ChatOwner: r.owner, Outcome: "rejected"}
	select {
	case <-ctx.Done():
		return ctx, refused
	case <-r.ready:
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var checked string
	for {
		s.mu.Lock()
		if !r.currentLocked() {
			s.mu.Unlock()
			return ctx, steerEnded(r.id, r.owner)
		}
		id := s.unsettledSteerLocked(r.frozen.Session)
		live, changed := s.dispatching[id], s.changed
		s.mu.Unlock()
		if wait.Err() != nil {
			if ctx.Err() == nil {
				refused.Rejection = "steer_reconcile_timeout"
				refused.Message = "上一条消息的发送结果尚未确认，这条补充未发送。"
			}
			return ctx, refused
		}
		if id == "" {
			return ctx, api.Receipt{}
		}
		if !live && checked != id {
			checked = id
			_ = s.recoverOperation(wait, id)
			continue
		}
		select {
		case <-wait.Done():
		case <-changed:
		}
	}
}

func (s *Session) unsettledSteerLocked(sid string) string {
	path := "/sessions/" + idPath(sid) + "/steer"
	for id, j := range s.state.Operations {
		if j.Path == path && j.Outcome == "unknown" && j.Work == nil {
			return id
		}
	}
	return ""
}

func (s *Session) ReadSubmissionReceipt(id string) api.Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.submissionReceiptLocked(id)
}

func (s *Session) submissionReceiptLocked(id string) api.Receipt {
	if j, ok := s.state.Operations[id]; ok && !j.Scheduled && !j.hostNotice() && j.Work == nil && !s.workerOperationLocked(j) {
		if owner := s.operationChatOwner(j.Path); owner != "" {
			return api.Receipt{ID: id, ChatOwner: owner, Outcome: productOutcome(wire.Outcome(j.Outcome)), Pending: j.Outcome == "unknown" && s.dispatching[id]}
		}
	}
	for _, r := range s.steers {
		if r.id == id {
			return api.Receipt{ID: id, ChatOwner: r.owner, Outcome: "unknown", Pending: true}
		}
	}
	if original, ok := s.state.UnsentSteers[id]; ok {
		return api.Receipt{ID: id, ChatOwner: s.chatOwner(original.Session), Outcome: "rejected", Deferred: original.RetryDigest != ""}
	}
	return api.Receipt{}
}

func (s *Session) isSteeringRetry(op string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.HasSuffix(s.state.Operations[op].Path, "/steer")
}

// Freeze the expected Turn in the durable outbound intent. A retry must never
// acquire a later Turn's identity or become a prompt after the old Turn ends.
func (s *Session) submitNativeInput(ctx context.Context, sid, op, text string, parts []wire.PromptContentPart, steer bool) (wire.CommandResult, error) {
	s.mu.Lock()
	previous, exists := s.state.Operations[op]
	v := s.state.Views[sid]
	var target wire.TurnTarget
	if v != nil {
		target = wire.TurnTarget{HandleId: value(v.State.Run.HandleId), RunId: value(v.State.Run.RunId), TurnId: value(v.State.Run.TurnId)}
	}
	if reserved, ok := ctx.Value(steerKey{}).(*steerReservation); ok && !exists {
		target = reserved.frozen.Target
	}
	s.mu.Unlock()
	if exists {
		steer = strings.HasSuffix(previous.Path, "/steer")
		if len(previous.Body) > 0 {
			var saved wire.SteerRequest
			if err := json.Unmarshal(previous.Body, &saved); err != nil {
				return wire.CommandResult{}, err
			}
			if value(saved.Input) != text || !reflect.DeepEqual(saved.ContentParts, parts) && !reflect.DeepEqual(saved.ContentParts, promptWithResourceText(text, parts)) {
				return wire.CommandResult{OperationId: op, Outcome: "conflicted"}, errors.New("操作标识已用于不同消息")
			}
			target = saved.Target
		}
	}
	if steer {
		if target.HandleId == "" || target.RunId == "" || target.TurnId == "" {
			return wire.CommandResult{OperationId: op, Outcome: "rejected"}, errors.New("运行目标未确认，请等待恢复")
		}
		return s.command(ctx, op, "/sessions/"+idPath(sid)+"/steer", wire.SteerRequest{OperationId: &op, SessionId: &sid, Target: target, Input: &text, ContentParts: parts})
	}
	return s.command(ctx, op, "/sessions/"+idPath(sid)+"/prompt", wire.PromptRequest{OperationId: &op, SessionId: &sid, Input: &text, ContentParts: parts})
}
