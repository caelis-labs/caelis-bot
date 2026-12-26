package tasks

import (
	"context"
	"errors"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Only exact native input receipts may resolve the original task intent.
// Snapshot status and later executions carry no evidence about that request.
func (r *record) applyInputReceipt(v api.WorkOperation) (rollback func()) {
	if v.Pending || (v.Kind != "start" && v.Kind != "send") || !settledRequestOutcome(v.Outcome) ||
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
	// A refusal can arrive long after dispatch. Release the retained inputs
	// in the same checkpoint as the exact negative receipt.
	paths, refs := r.InputPaths[v.RequestID], r.InputReferences[v.RequestID]
	if v.Outcome == "rejected" || v.Outcome == "conflicted" {
		delete(r.InputPaths, v.RequestID)
		delete(r.InputReferences, v.RequestID)
	}
	if addRejection {
		if r.RequestRejections == nil {
			r.RequestRejections = map[string]string{}
		}
		r.RequestRejections[v.RequestID] = v.Rejection
	}
	return func() {
		if paths != nil {
			r.InputPaths[v.RequestID] = paths
		}
		if refs != nil {
			r.InputReferences[v.RequestID] = refs
		}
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

// Old ledgers may identify a start solely by its opaque task key. Compute
// historical keys once per lookup, independent of the size of the ledger.
func (m *Manager) startKeys(request, machine string) map[string]bool {
	keys := map[string]bool{
		"task-" + hash(request):             true,
		"task-" + hash("local", request):    true,
		"task-" + hash(m.provider, request): true,
	}
	for _, owner := range api.WorkerHarnesses {
		keys["task-"+hash(owner, request)] = true
	}
	if machine != "" {
		keys["task-"+hash("remote", machine, request)] = true
	}
	return keys
}

func matchesRequest(key string, r *record, request string, keys map[string]bool) bool {
	if r == nil {
		return keys[key]
	}
	if keys[key] || keys[r.View.ID] || slices.Contains(r.Requests, request) {
		return true
	}
	if r.View.Machine != "" {
		id := "task-" + hash("remote", r.View.Machine, request)
		if id == key || id == r.View.ID {
			return true
		}
	}
	if r.Provider != "" && !api.SupportedWorkerHarness(r.Provider) {
		id := "task-" + hash(r.Provider, request)
		return id == key || id == r.View.ID
	}
	return false
}

// Quarantine is immutable after Open. Check before file preparation, remote
// reservations or any other effect, even if the owner is currently offline.
func (m *Manager) quarantinedRequest(request, machine string) bool {
	if len(m.quarantined) == 0 || len(request) < 8 || len(request) > 128 {
		return false
	}
	keys := m.startKeys(request, machine)
	for key, r := range m.quarantined {
		if matchesRequest(key, r, request, keys) {
			return true
		}
		if r == nil {
			continue
		}
		_, operation := r.Operations[request]
		_, outcome := r.RequestOutcomes[request]
		_, fingerprint := r.RequestFingerprints[request]
		_, confirmation := r.ConfirmedRequests[request]
		_, rejection := r.RequestRejections[request]
		_, continuation := r.ContinuationBases[request]
		_, paths := r.InputPaths[request]
		_, refs := r.InputReferences[request]
		if operation || outcome || fingerprint || confirmation || rejection || continuation || paths || refs || request == r.UserFollowup {
			return true
		}
		for _, op := range r.Operations {
			if op.RequestID == request || keys[op.TaskID] {
				return true
			}
		}
	}
	return false
}

// ReadTaskRequest resolves only an existing ledger record. A missing/ambiguous
// record is uncertainty, never authority to create another worker.
func (m *Manager) ReadTaskRequest(ctx context.Context, request string) (api.Task, error) {
	if len(request) < 8 || len(request) > 128 {
		return api.Task{}, errors.New("invalid original requestId")
	}
	if m.quarantinedRequest(request, "") {
		return api.Task{Status: "unknown", Outcome: "unknown"}, errors.New(m.text("host.taskLedgerInvalidOwner"))
	}
	keys := m.startKeys(request, "")
	m.mu.Lock()
	id := ""
	for key, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		if matchesRequest(key, r, request, keys) {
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
