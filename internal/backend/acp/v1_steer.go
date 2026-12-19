package acp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// v1TurnPrompt tracks one session/prompt RPC sharing an active ACP v1 turn.
// Some v1 servers (including observed Antigravity builds) hand off an active
// turn's wait to a newly sent session/prompt and resolve the earlier RPC with
// end_turn immediately, without emitting a live read receipt when the model
// absorbs the steer. Others may queue the prompt behind the active one.
type v1TurnPrompt struct {
	request           string
	initial           bool
	sent              bool
	inflight          bool
	reason            wire.StopReason
	err               error
	rejected          bool
	rejection         string
	priorStillRunning bool
}

func unconfirmedV1Outcome(outcome string) bool {
	return outcome == "unknown" || outcome == "sent"
}

// Caller holds engine.mu. Promote an active v1 Worker request from unknown to
// non-terminal sent once the full JSON-RPC frame is written cleanly. It does
// not confirm the model has read the prompt or that the turn succeeded.
func (s *session) markV1PromptSentLocked(t *turn, id string) {
	if s.active != t {
		return
	}
	op, ok := s.Operations[id]
	if !ok || op.Outcome != "unknown" {
		return
	}
	op.Outcome = "sent"
	s.Operations[id] = op
	if s.LastReceipt.ID == id && s.LastReceipt.Outcome == "unknown" {
		s.LastReceipt.Outcome = "sent"
	}
	if s.Task.ID != "" && s.Task.Outcome == "unknown" {
		s.Task.Outcome = "sent"
	}
	for i := range s.Items {
		item := &s.Items[i]
		if item.TurnKey == t.id && item.ID == id && item.RequestID == id && item.Kind == "user" && item.Status == "pending" {
			s.Items = slices.Clone(s.Items)
			s.Items[i].Status = "sent"
			break
		}
	}
}

// v1 does not standardize a mid-turn steering capability. Allow overlapping
// session/prompt calls on any v1 Worker unless the server explicitly opts out
// in its capability metadata, and let the real peer response decide.
func supportsV1WorkerSteer(response wire.InitializeResponse) bool {
	if response.ProtocolVersion != wire.WireProtocolVersion {
		return false
	}
	if raw, ok := response.AgentCapabilities.Meta["antigravity"]; ok {
		var meta map[string]json.RawMessage
		if json.Unmarshal(raw, &meta) == nil && meta != nil {
			for _, key := range []string{"midTurnSteering", "steering"} {
				if v, present := meta[key]; present {
					var enabled bool
					if json.Unmarshal(v, &enabled) == nil && !enabled {
						return false
					}
				}
			}
		}
	}
	return true
}

// isAntigravityWaitingInteractionError matches Antigravity's pre-admission
// JSON-RPC -32603 refusal when the active prompt awaits a permission or form.
func isAntigravityWaitingInteractionError(session, msg string) bool {
	return session != "" && strings.HasPrefix(msg, "Can't add this prompt to session "+session+
		": the running prompt is waiting for a permission or question answer;")
}

// Caller holds engine.mu.
func (s *session) hasBlockingInteractionLocked() bool {
	for _, p := range s.approvals {
		if p.turn == s.active {
			return true
		}
	}
	return false
}

// Caller holds engine.mu.
func (s *session) canSteerV1ActiveLocked() bool {
	c := s.connection
	t := s.active
	if s.Task.ID == "" || !c.v1SteerSupported || t == nil {
		return false
	}
	if t.stopRequest != "" || s.hasBlockingInteractionLocked() {
		return false
	}
	// A late handoff reply does not keep the newest prompt open. Require the
	// tail prompt to have been written cleanly so we preserve FIFO order and
	// never pile new work onto an uncertain dispatch.
	tail := t.lastV1Prompt()
	return tail != nil && tail.inflight && (tail.sent || !unconfirmedV1Outcome(s.Operations[tail.request].Outcome))
}

func (t *turn) lastV1Prompt() *v1TurnPrompt {
	for _, p := range slices.Backward(t.v1Prompts) {
		if !p.rejected {
			return p
		}
	}
	return nil
}

func (s *session) v1SteerToken() string {
	return api.WorkFingerprint([]string{s.Task.ID, s.Session, s.Turn})
}

// Caller holds engine.mu.
func (t *turn) hasPendingV1Prompt(id string) bool {
	for _, p := range t.v1Prompts {
		if p.request == id && (p.inflight || !p.initial && p.err == nil && p.reason == wire.StopReasonEndTurn) {
			return true
		}
	}
	return false
}

// Caller holds engine.mu.
func (s *session) turnHasAcceptedOperation(turnID string) bool {
	if turnID == "" {
		return false
	}
	for _, op := range s.Operations {
		if (op.Kind == "start" || op.Kind == "send") && op.Turn == turnID && op.Outcome == "accepted" {
			return true
		}
	}
	return false
}

func classifyV1PromptRejection(session string, p *v1TurnPrompt, err error, preWrite bool) (bool, string) {
	if preWrite {
		return true, "native_rejected"
	}
	if err == nil {
		return false, ""
	}
	var rpc *wire.RequestError
	if !errors.As(err, &rpc) {
		return false, ""
	}
	switch rpc.Code {
	case wire.NewAuthRequired(nil).Code:
		return true, "worker_auth_required"
	case wire.NewInvalidParams(nil).Code, wire.NewMethodNotFound("").Code:
		return true, "native_rejected"
	case wire.NewInternalError(nil).Code:
		if !p.initial && isAntigravityWaitingInteractionError(session, rpc.Message) {
			return true, "native_rejected"
		}
	}
	return false, ""
}

// Recheck the exact target after attachment preparation. Never fall back to an idle send.
func (e *Engine) dispatchV1WorkerSteer(ctx context.Context, s *session, c *connection, t *turn, fp string, item api.Item, blocks []wire.ContentBlock) (api.Receipt, error) {
	id := item.RequestID
	rejected := api.Receipt{ID: id, Outcome: "rejected"}
	e.mu.Lock()
	if e.closed || s.connection != c || s.active != t || t == nil || !s.canPromptWhileActive() || ctx.Err() != nil {
		e.mu.Unlock()
		return rejected, rejectWork("worker_turn_changed", "The original ACP Worker cannot currently accept mid-turn input.")
	}
	req, err := c.preparePrompt(id, blocks)
	if err != nil {
		e.mu.Unlock()
		return rejected, err
	}
	prev := s.savedSession
	prevSegment := t.assistantSegment
	record := operation{Kind: "send", Fingerprint: fp, Outcome: "unknown", Turn: t.id, V1Steer: true}
	s.Operations[id] = record
	s.LastReceipt = api.Receipt{ID: id, Outcome: "unknown"}
	pending := item
	pending.TurnKey, pending.Status, pending.SeenAt = t.id, "pending", time.Now().UnixMicro()
	s.Items = append(slices.Clone(s.Items), pending)
	// Without a message ID this is display order only. Remaining chunks
	// can still belong to the earlier prompt, even after its end_turn.
	t.assistantSegment++
	if err := s.save(); err != nil {
		delete(s.Operations, id)
		s.savedSession = prev
		t.assistantSegment = prevSegment
		e.mu.Unlock()
		req.Abandon()
		return rejected, err
	}
	p := &v1TurnPrompt{request: id, inflight: true}
	t.v1Prompts = append(t.v1Prompts, p)
	e.signal()
	e.mu.Unlock()

	err = req.Dispatch(ctx, wire.DispatchOptions{Abort: func(error) error { return c.close() }})
	if err != nil {
		preWrite := req.Abandon() == wire.RequestSubmissionNotStarted
		e.settleV1Prompt(s, t, p, "", err, preWrite)
		e.mu.Lock()
		out := api.Receipt{ID: id, Outcome: s.Operations[id].Outcome, Pending: s.receiptPendingLocked(id)}
		e.mu.Unlock()
		return out, err
	}
	e.mu.Lock()
	p.sent = true
	s.markV1PromptSentLocked(t, id)
	finishSettlement := e.trackPromptSettlementLocked()
	e.signal()
	out := api.Receipt{ID: id, Outcome: s.Operations[id].Outcome, Pending: s.receiptPendingLocked(id)}
	e.mu.Unlock()
	go func() {
		reason, err := req.wait(e.life, c, t)
		e.settleV1Prompt(s, t, p, reason, err, false)
		finishSettlement()
		e.trimAfterWorkerTurn()
	}()
	return out, nil
}

// Each RPC owns its receipt. Only the last admitted prompt in dispatch
// order can finish the execution. Wait for all replies so a delayed handoff
// cannot overwrite cancellation or loss of the newer request.
func (e *Engine) settleV1Prompt(s *session, t *turn, p *v1TurnPrompt, reason wire.StopReason, err error, preWrite bool) {
	e.mu.Lock()
	if s.active != t || !p.inflight {
		e.mu.Unlock()
		return
	}
	p.inflight, p.reason, p.err = false, reason, err
	if len(t.v1Prompts) == 1 {
		e.settleLocked(s, t, reason, err, preWrite)
		return
	}
	if unconfirmedV1Outcome(s.Operations[p.request].Outcome) {
		p.rejected, p.rejection = classifyV1PromptRejection(s.Session, p, err, preWrite)
	}
	if slices.ContainsFunc(t.v1Prompts, func(q *v1TurnPrompt) bool { return q.inflight }) {
		// A refusal received before the previous RPC terminates does not
		// interrupt that wait. A previous handoff cannot rescue a later error.
		if err != nil && !p.initial {
			for _, q := range t.v1Prompts {
				if q == p {
					break
				}
				if !q.rejected {
					p.priorStillRunning = q.inflight
				}
			}
		}
		// A successful handoff only confirms the initial prompt. Defer
		// steered receipts until the terminal response, even for P2 of P3.
		if p.initial && err == nil && reason == wire.StopReasonEndTurn {
			_ = e.confirm(s, t)
		} else if p.rejected || err != nil || reason != wire.StopReasonEndTurn {
			prev, op := s.savedSession, s.Operations[p.request]
			s.Items = slices.Clone(s.Items)
			s.recordV1Prompt(p, false)
			if s.save() != nil {
				s.savedSession = prev
				if op.Outcome == "sent" {
					op.Outcome = "unknown"
					if s.LastReceipt.ID == p.request && s.LastReceipt.Outcome == "sent" {
						s.LastReceipt.Outcome = "unknown"
					}
					if s.Task.Outcome == "sent" {
						s.Task.Outcome = "unknown"
					}
				}
				s.Operations[p.request] = op
				for i := range s.Items {
					if item := &s.Items[i]; item.TurnKey == op.Turn && item.ID == p.request && item.RequestID == p.request && item.Kind == "user" && item.Status == "sent" {
						s.Items = slices.Clone(s.Items)
						s.Items[i].Status = "unknown"
						break
					}
				}
			}
		}
		e.signal()
		e.mu.Unlock()
		return
	}
	e.finishV1WorkerTurn(s, t)
	e.mu.Unlock()
	close(t.done)
}

// Caller holds engine.mu. One checkpoint publishes all terminal receipts
// together with the final transcript, task status and original stop receipt.
func (e *Engine) finishV1WorkerTurn(s *session, t *turn) {
	prev := s.savedSession
	s.Items = slices.Clone(s.Items)
	s.Operations = maps.Clone(s.Operations)
	// An RPC refusal carries no terminal reason for the original work.
	// Transport loss, in contrast, cannot establish completion.
	var tail *v1TurnPrompt
	clean := !t.stopSent
	for _, q := range slices.Backward(t.v1Prompts) {
		if q.rejected {
			continue
		}
		if q.err != nil || q.reason != wire.StopReasonEndTurn {
			clean = false
		}
		var rpc *wire.RequestError
		if tail == nil && (!q.priorStillRunning || !errors.As(q.err, &rpc)) {
			tail = q
		}
	}
	var reason wire.StopReason
	var err error
	switch {
	case tail == nil:
		s.Phase = "failed"
	case tail.err != nil:
		err = tail.err
		s.Phase, s.lost = "unknown", true
	case tail.reason == "" || tail.reason == unknownStopReason:
		s.Phase, s.lost = "unknown", true
	case tail.reason == wire.StopReasonEndTurn:
		reason, s.Phase = tail.reason, "completed"
	case tail.reason == wire.StopReasonCancelled:
		reason, s.Phase = tail.reason, "interrupted"
	default:
		reason, s.Phase = tail.reason, "failed"
	}
	// A permission race is a proven refusal. An unrecognized RPC error
	// cannot establish delivery, even if the original work finishes.
	for _, q := range t.v1Prompts {
		if q.initial && q.err == nil && q.reason == wire.StopReasonEndTurn {
			e.accept(s, t)
		}
		s.recordV1Prompt(q, clean)
		if !q.rejected {
			op := s.Operations[q.request]
			op.Terminal = s.Phase
			s.Operations[q.request] = op
		}
	}
	outcome := s.LastReceipt.Outcome
	if s.turnHasAcceptedOperation(t.id) {
		outcome = "accepted"
	} else {
		s.discardUnconfirmedOutput(t.id)
	}
	e.finishTurnLocked(s, t, reason, err, outcome)
	if s.save() != nil {
		s.savedSession = prev
		s.Operations = maps.Clone(s.Operations)
		for _, q := range t.v1Prompts {
			if op := s.Operations[q.request]; op.Outcome == "sent" {
				op.Outcome = "unknown"
				s.Operations[q.request] = op
				if s.LastReceipt.ID == q.request {
					s.LastReceipt.Outcome = "unknown"
				}
			}
		}
		s.Phase, s.Task.Status, s.lost = "unknown", "unknown", true
		if s.Task.Outcome == "sent" {
			s.Task.Outcome = "unknown"
		}
		s.markUnresolvedRows(t.id)
		if !s.turnHasAcceptedOperation(t.id) {
			s.discardUnconfirmedOutput(t.id)
		}
	}
	e.signal()
}

func (s *session) recordV1Prompt(p *v1TurnPrompt, cleanEnd bool) {
	op := s.Operations[p.request]
	if !unconfirmedV1Outcome(op.Outcome) {
		return
	}
	status := "unknown"
	op.Outcome = "unknown"
	switch {
	case p.rejected:
		status, op.Outcome, op.Rejection = "rejected", "rejected", p.rejection
	case cleanEnd && p.err == nil && p.reason == wire.StopReasonEndTurn:
		status, op.Outcome = "completed", "accepted"
	}
	s.Operations[p.request] = op
	if s.LastReceipt.ID == p.request {
		s.LastReceipt.Outcome = op.Outcome
	}
	for i := range s.Items {
		item := &s.Items[i]
		if item.TurnKey == op.Turn && item.ID == p.request && item.RequestID == p.request && item.Kind == "user" {
			item.Status = status
			return
		}
	}
}

// Keep all original input rows on recovery, including superseded steers.
func (s *session) discardUnconfirmedOutput(turnID string) {
	s.Items = slices.DeleteFunc(slices.Clone(s.Items), func(item api.Item) bool {
		if item.TurnKey != turnID {
			return false
		}
		_, ok := s.workerInputOperation(item)
		return !ok
	})
	s.Task.Result = ""
}

// A crashed or unsaved terminal checkpoint has no live waiters.
func (s *session) markUnresolvedRows(turnID string) {
	for i := range s.Items {
		row := &s.Items[i]
		if row.TurnKey == turnID && (row.Status == "running" || row.Kind == "user" && (row.Status == "pending" || row.Status == "sent")) {
			row.Status = "unknown"
		}
	}
}
