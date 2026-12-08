package tasks

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// The ACP prompt write and native acceptance are separate. Allow the initial
// reply to catch normal startup latency while leaving the original owner live.
const acpInputReceiptWait = 8 * time.Second

func (m *Manager) awaitACPInput(ctx context.Context, task api.Task, request string, callErr error) (api.Task, error) {
	if task.ID == "" || task.Outcome != "unknown" || callErr != nil {
		return task, callErr
	}
	m.mu.Lock()
	r := m.state.Records[task.ID]
	acp := r != nil && (r.Runtime == "antigravity" || r.Runtime == "" && m.provider == "antigravity")
	m.mu.Unlock()
	if !acp {
		return task, callErr
	}
	ctx, cancel := context.WithTimeout(ctx, acpInputReceiptWait)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		receipt, err := m.ReconcileTaskRequest(ctx, task.ID, request)
		if err == nil && settledRequestOutcome(receipt.Outcome) {
			task.Outcome = receipt.Outcome
			if receipt.Outcome != "accepted" {
				if receipt.Kind == "start" {
					task.Status = "failed"
				}
				return task, m.releaseRejectedInputFiles(task.ID, request)
			}
			return task, nil
		}
		// A transient owner read failure says nothing about an already
		// dispatched prompt. Keep reading the original operation within budget.
		if (err == nil && !receipt.Pending) || errors.Is(err, api.ErrWorkOperationUnsupported) {
			break
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return task, callErr
}

// Only exact native input receipts may resolve the original task intent.
// Snapshot status and later executions carry no evidence about that request.
func (r *record) applyInputReceipt(v api.WorkOperation) (rollback func()) {
	if (v.Kind != "start" && v.Kind != "send") || (v.Outcome != "accepted" && v.Outcome != "rejected") ||
		v.RequestID == "" || v.Fingerprint == "" || r.Operations[v.RequestID] != v.WorkOperationQuery {
		return nil
	}
	previous, had := r.RequestOutcomes[v.RequestID]
	if previous != "" && previous != "unknown" {
		return nil
	}
	if r.RequestOutcomes == nil {
		r.RequestOutcomes = map[string]string{}
	}
	r.RequestOutcomes[v.RequestID] = v.Outcome
	return func() {
		if had {
			r.RequestOutcomes[v.RequestID] = previous
		} else {
			delete(r.RequestOutcomes, v.RequestID)
		}
	}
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
	task.Outcome = "unknown"
	m.mu.Lock()
	r := m.state.Records[task.ID]
	if !m.owns(r) {
		m.mu.Unlock()
		return task, errors.New("original task unavailable")
	}
	prior := r.RequestOutcomes[request]
	q := r.Operations[request]
	refusedStart := r.StartRejection != "" && q.Kind == "start"
	m.mu.Unlock()
	if settledRequestOutcome(prior) {
		task.Outcome = prior
		return task, nil
	}
	if q.Kind != "start" && q.Kind != "send" {
		return task, nil // historical records may have no exact native query
	}
	if _, ok := m.work.(api.WorkOperationReader); !ok && !refusedStart {
		return task, nil
	}
	receipt, err := m.ReconcileTaskRequest(ctx, task.ID, request)
	if errors.Is(err, api.ErrWorkOperationUnsupported) {
		return task, nil
	}
	if err == nil && settledRequestOutcome(receipt.Outcome) {
		task.Outcome = receipt.Outcome
	}
	return task, err
}
