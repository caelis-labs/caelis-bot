package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// The ACP prompt write and native acceptance are separate. Allow the initial
// reply to catch normal startup latency while leaving the original owner live.
const acpInputReceiptWait = 8 * time.Second

func (m *Manager) awaitACPInput(ctx context.Context, task api.Task, request string, callErr error) (api.Task, error) {
	if task.ID == "" || task.Outcome != "unknown" {
		return task, callErr
	}
	m.mu.Lock()
	r := m.state.Records[task.ID]
	acp := r != nil && (r.Runtime == "antigravity" || r.Runtime == "" && m.provider == "antigravity")
	m.mu.Unlock()
	if !acp && !task.InputPending {
		return task, callErr
	}
	ctx, cancel := context.WithTimeout(ctx, acpInputReceiptWait)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	var readErr error
	for ctx.Err() == nil {
		receipt, err := m.ReconcileTaskRequest(ctx, task.ID, request)
		if err == nil {
			task.InputPending = receipt.Pending
		}
		if err == nil && settledRequestOutcome(receipt.Outcome) {
			task.Outcome = receipt.Outcome
			if receipt.Outcome != "accepted" {
				if receipt.Kind == "start" {
					task.Status = "failed"
				}
				return task, originalInputRejection(receipt.Rejection, m.releaseRejectedInputFiles(task.ID, request))
			}
			return task, nil
		}
		// A transient owner read failure says nothing about an already
		// dispatched prompt. Keep reading the original operation within budget.
		var identityErr originalOperationReadError
		switch {
		case errors.As(err, &identityErr):
			return task, err
		case errors.Is(err, api.ErrWorkOperationUnsupported), err == nil && !receipt.Pending:
			return task, callErr
		}
		readErr = err
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	if task.InputPending {
		return task, nil
	}
	if readErr != nil {
		// A read failure can carry an adapter's validation error. It cannot
		// be passed up as a rejection of the original submission.
		return task, fmt.Errorf("original Worker receipt read failed: %v", readErr)
	}
	return task, callErr
}

// Only exact native input receipts may resolve the original task intent.
// Snapshot status and later executions carry no evidence about that request.
func (r *record) applyInputReceipt(v api.WorkOperation) (rollback func()) {
	if (v.Kind != "start" && v.Kind != "send") || !settledRequestOutcome(v.Outcome) ||
		v.RequestID == "" || v.Fingerprint == "" || r.Operations[v.RequestID] != v.WorkOperationQuery {
		return nil
	}
	previous, had := r.RequestOutcomes[v.RequestID]
	priorRejection := r.RequestRejections[v.RequestID]
	addRejection := v.Outcome == "rejected" && v.Rejection != "" && priorRejection == ""
	if settledRequestOutcome(previous) && (previous != v.Outcome || !addRejection) {
		return nil
	}
	if r.RequestOutcomes == nil {
		r.RequestOutcomes = map[string]string{}
	}
	r.RequestOutcomes[v.RequestID] = v.Outcome
	if addRejection {
		if r.RequestRejections == nil {
			r.RequestRejections = map[string]string{}
		}
		r.RequestRejections[v.RequestID] = v.Rejection
	}
	return func() {
		if addRejection {
			delete(r.RequestRejections, v.RequestID)
		}
		if had {
			r.RequestOutcomes[v.RequestID] = previous
		} else {
			delete(r.RequestOutcomes, v.RequestID)
		}
	}
}

// Caller holds m.mu and has checked the original task binding.
func (m *Manager) saveInputReceipt(r *record, v api.WorkOperation) error {
	if rollback := r.applyInputReceipt(v); rollback != nil {
		if err := m.write(); err != nil {
			rollback()
			return err
		}
	}
	return nil
}

func inputRejectionCode(err error) string {
	var rejection *api.WorkMessageRejection
	if errors.As(err, &rejection) {
		return rejection.Code
	}
	return ""
}

func originalInputRejection(code string, err error) error {
	if code == "" {
		return err
	}
	return &api.WorkMessageRejection{Code: code, Cause: errors.Join(errors.New("The original Worker rejected this input."), err)}
}

// ReadTaskRequest resolves only an existing ledger record. A missing/ambiguous
// record is uncertainty, never authority to create another worker.
func (m *Manager) ReadTaskRequest(ctx context.Context, request string) (api.Task, error) {
	if len(request) < 8 || len(request) > 128 {
		return api.Task{}, errors.New("invalid original requestId")
	}
	m.mu.Lock()
	id := ""
	for key, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		found := slices.Contains(r.Requests, request)
		// Historical ledgers encode start identity in the opaque task ID.
		for _, owner := range []string{"local", r.Provider, m.provider, "codex", "caelis"} {
			found = found || key == "task-"+hash(owner, request)
		}
		found = found || key == "task-"+hash(request)
		if r.View.Machine != "" {
			found = found || key == "task-"+hash("remote", r.View.Machine, request)
		}
		if found {
			if id != "" && id != key {
				m.mu.Unlock()
				return api.Task{}, errors.New("requestId matches multiple owned tasks; use exact task handle")
			}
			id = key
		}
	}
	m.mu.Unlock()
	if id == "" {
		return api.Task{}, errors.New("original request not found; outcome unconfirmed, do not replay")
	}
	task, err := m.ReadTask(ctx, id)
	if err != nil {
		task.Outcome = "unknown"
		return task, err
	}
	return m.readInputReceipt(ctx, task, request)
}

func (m *Manager) readInputReceipt(ctx context.Context, task api.Task, request string) (api.Task, error) {
	// A task outlives any one input. Even a successful current turn cannot
	// prove that this earlier input was accepted.
	task.Outcome, task.InputPending, task.InputRejection = "unknown", false, ""
	m.mu.Lock()
	r := m.state.Records[task.ID]
	if !m.owns(r) {
		m.mu.Unlock()
		return task, errors.New("original task unavailable")
	}
	prior, reason := r.RequestOutcomes[request], r.RequestRejections[request]
	q := r.Operations[request]
	refusedStart := r.StartRejection != "" && q.Kind == "start"
	m.mu.Unlock()
	input := q.Kind == "start" || q.Kind == "send"
	if settledRequestOutcome(prior) && (prior != "rejected" || reason != "" || !input) {
		task.Outcome, task.InputRejection = prior, reason
		return task, nil
	}
	if !input {
		return task, nil // historical records may have no exact native query
	}
	if _, ok := m.work.(api.WorkOperationReader); !ok && !refusedStart && !settledRequestOutcome(prior) {
		return task, nil
	}
	receipt, err := m.ReconcileTaskRequest(ctx, task.ID, request)
	if errors.Is(err, api.ErrWorkOperationUnsupported) {
		return task, nil
	}
	if err != nil {
		return task, err
	}
	task.Outcome, task.InputPending, task.InputRejection = receipt.Outcome, receipt.Pending, receipt.Rejection
	return task, nil
}
