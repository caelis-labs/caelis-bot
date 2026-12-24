package caelis

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// A live steer is narrower than a session that accepts concurrent prompts.
// Only the original, fully identified running Turn may receive this input.
func workerSteerable(state wire.SessionState) bool {
	return value(state.Run.Active) && !value(state.Run.WaitingApproval) && state.Approval.Active == nil &&
		(value(state.Run.Status) == "running" || value(state.Run.Status) == "working" || value(state.Run.Status) == "")
}

func (s *Session) workerSteerTokenLocked(w worker, task api.Task) string {
	sid := w.Binding.SessionId
	v := s.state.Views[sid]
	if !s.connected || s.closed || s.client == nil || !w.Native || w.Stopped || w.Activity != "active" ||
		s.workerWriteAllowed(w) != nil ||
		task.Status != "working" || sid == "" || v == nil || v.State.SessionId != sid || !workerSteerable(v.State) {
		return ""
	}
	key := workStopExecutionKey(v.State)
	if key == "" || observedTurn(v) != value(v.State.Run.TurnId) {
		return ""
	}
	target := workerTurnTarget(v.State)
	for _, op := range s.state.Operations {
		if op.StopTarget != nil && *op.StopTarget == target && op.Work != nil &&
			op.Work.TaskID == w.Task.ID && (op.Outcome == "unknown" || succeeded(wire.Outcome(op.Outcome))) {
			return ""
		}
	}
	return api.WorkFingerprint([]string{w.Task.ID, s.state.StoreID, s.state.PrincipalID, sid, s.state.InstanceID, key})
}

func workerSteerRefusal(code string) error {
	return &api.WorkMessageRejection{Code: code, Cause: errors.New("original Worker Turn unavailable for steering")}
}

// A workbench steer is text-only. Freeze its target before preparing the
// operation so a feed update can never redirect it to a later Turn.
func (s *Session) sendWorkerSteer(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	unlock, lockErr := s.lockNativeStep(ctx, "worker:"+in.ID)
	if lockErr != nil {
		return api.Task{}, lockErr
	}
	defer unlock()
	admission := s.WorkAdmission(ctx)
	s.mu.Lock()
	w, owned := s.state.Workers[in.ID]
	op := w.operationID("send", in.RequestID)
	_, recorded := s.state.Operations[op]
	if admission != nil {
		s.mu.Unlock()
		if recorded || !owned {
			return api.Task{}, admission // A failed lookup cannot reject a prior send.
		}
		return api.Task{}, &api.WorkMessageRejection{Code: "owner_unavailable", Cause: admission}
	}
	if !owned || s.workerWriteAllowed(w) != nil {
		s.mu.Unlock()
		return api.Task{}, errors.New("original Worker owner unavailable")
	}
	sid := w.Binding.SessionId
	c := s.client
	generation := s.generation
	projected := s.workerViewLocked(w)
	token := s.workerSteerTokenLocked(w, projected)
	s.mu.Unlock()
	fingerprint := api.WorkFingerprint(in)
	if recorded {
		intent := workIntent{in.ID, in.RequestID, "send", fingerprint}
		outcome, _, err := s.originalWorkOperationLocked(ctx, op, intent)
		projected.Outcome = outcome
		return projected, err
	}
	if token == in.SteerToken && len(in.Files) > 0 {
		return projected, workerSteerRefusal("worker_attachments_unavailable")
	}
	if token != in.SteerToken || len(in.Attachments) != 0 || len(in.FileDigests) != 0 {
		return projected, workerSteerRefusal("worker_turn_changed")
	}
	var head wire.SessionState
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &head, "", ""); err != nil {
		return projected, workerSteerRefusal("owner_unavailable")
	}
	target := workerTurnTarget(head)
	s.mu.Lock()
	current := s.state.Workers[in.ID]
	v := s.state.Views[sid]
	if ctx.Err() != nil || c != s.client || s.generation != generation || !sameWorkerOwner(w, current) ||
		head.SessionId != sid || !workerSteerable(head) || v == nil || workerTurnTarget(v.State) != target ||
		s.workerSteerTokenLocked(current, s.workerViewLocked(current)) != token {
		s.mu.Unlock()
		return projected, workerSteerRefusal("worker_turn_changed")
	}
	prepared, err := s.beginWorkerSubmissionLocked(current, op, true)
	s.mu.Unlock()
	if err != nil {
		return projected, &api.WorkMessageRejection{Cause: err}
	}
	ctx = withWorkIntent(ctx, in.ID, in.RequestID, "send", fingerprint)
	result, err := s.command(ctx, op, "/sessions/"+idPath(sid)+"/steer", wire.SteerRequest{
		OperationId: &op, SessionId: &sid, Target: target, Input: &in.Prompt,
	})
	if _, unsent := errors.AsType[*commandNotDispatchedError](err); unsent {
		// command removed the unissued intent. Restore the exact preceding input,
		// not an unknown submission with no operation to reconcile.
		s.mu.Lock()
		s.state.Workers[in.ID] = current
		saveErr := s.saveLocked()
		s.bumpLocked()
		s.mu.Unlock()
		return projected, &api.WorkMessageRejection{Cause: errors.Join(err, saveErr)}
	}
	return s.finishWorkerSubmission(prepared, result, err)
}
