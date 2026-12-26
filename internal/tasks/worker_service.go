package tasks

import (
	"context"
	"errors"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
	"path/filepath"
	"slices"
)

// These failures concern the ledger identity itself. Temporary owner or
// persistence failures use their original errors so the caller can retry.
type originalOperationReadError string

func (originalOperationReadError) Unwrap() error   { return api.ErrWorkOperationIdentity }
func (e originalOperationReadError) Error() string { return string(e) }

func (r *record) unsettledFollowup() string {
	switch r.RequestOutcomes[r.UserFollowup] {
	case "", "unknown":
		return r.UserFollowup
	default:
		return ""
	}
}

// WorkerPendingFollowup lets a reopened window check the existing receipt.
func (m *Manager) WorkerPendingFollowup(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.state.Records[id]; r != nil && m.owns(r) {
		return r.unsettledFollowup()
	}
	return ""
}

func (m *Manager) WorkerFollowupReceipt(id string) *api.Receipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.state.Records[id]; m.owns(r) && r.UserFollowup != "" {
		outcome := r.RequestOutcomes[r.UserFollowup]
		if outcome != "" && outcome != "unknown" {
			return &api.Receipt{ID: r.UserFollowup, Outcome: outcome, Rejection: r.RequestRejections[r.UserFollowup]}
		}
	}
	return nil
}

func (m *Manager) WorkerStartOutcome(id string) string {
	m.mu.Lock()
	r := m.state.Records[id]
	if !m.owns(r) || len(r.Requests) == 0 {
		m.mu.Unlock()
		return ""
	}
	request := r.Requests[0]
	q, runtime, machine, outcome := r.Operations[request], r.Runtime, r.View.Machine, r.RequestOutcomes[request]
	m.mu.Unlock()
	if runtime == "" && machine == "" {
		runtime = m.provider
	}
	if q.Kind != "start" {
		return ""
	}
	if settledRequestOutcome(outcome) {
		return outcome
	}
	for _, state := range m.work.WorkStates() {
		if state.Task.ID != id || state.Task.Machine != machine || state.Runtime != runtime {
			continue
		}
		for _, op := range state.InputReceiptList() {
			if op.WorkOperationQuery == q {
				if op.Pending {
					return "pending"
				}
				return op.Outcome
			}
		}
	}
	return outcome
}

func (m *Manager) stopWork(ctx context.Context, id, expected string) (api.Task, error) {
	p, ok := m.work.(api.WorkStopper)
	if !ok {
		if expected != "" {
			return api.Task{ID: id, Outcome: "rejected"}, errors.New("worker_guarded_stop_unsupported")
		}
		return m.work.StopWork(ctx, id)
	}
	var target api.WorkState
	for _, state := range m.work.WorkStates() {
		if state.Task.ID == id {
			target = state
			break
		}
	}
	key := target.StopExecutionKey
	if key == "" {
		key = target.ExecutionKey
	}
	// Stable for this execution, including a lost response. A subsequent turn has
	// a different native key; a late old request cannot stop the later turn.
	op := "stop-" + api.WorkFingerprint(struct{ ID, Execution string }{id, key})
	in := api.WorkStop{ID: id, RequestID: op, ExecutionKey: key}
	m.mu.Lock()
	r := m.state.Records[id]
	if expected != "" && (!m.ownsExecution(r, target) || api.WorkerStopToken(target) != expected) {
		m.mu.Unlock()
		return api.Task{ID: id, Outcome: "rejected"}, errors.New("original_worker_execution_changed")
	}
	if r.Operations == nil {
		r.Operations = map[string]api.WorkOperationQuery{}
	}
	r.Operations[op] = api.WorkOperationQuery{TaskID: id, RequestID: op, Kind: "stop", Fingerprint: api.WorkFingerprint(in)}
	err := m.write()
	m.mu.Unlock()
	if err != nil {
		return api.Task{}, err
	}
	return p.StopWorkRequest(ctx, in)
}
func (m *Manager) MaterializeTaskFile(ctx context.Context, id, ref string, refresh bool) (api.TaskFileCopy, error) {
	if err := m.owned(id); err != nil {
		return api.TaskFileCopy{}, err
	}
	if parsed, ok := api.ParseTaskArtifactID(ref); ok {
		if parsed.TaskID != id {
			return api.TaskFileCopy{}, errors.New("worker_file_source_conflict")
		}
		ref = parsed.ID
	}
	m.fileCopiesOnce.Do(func() { m.fileCopies = workerfiles.OpenOutputs(filepath.Join(m.root, ".files")) })
	return m.fileCopies.Materialize(ctx, id, ref, refresh, func(ctx context.Context) (api.WorkFileContent, error) { return m.ReadTaskFile(ctx, id, ref) })
}

// Caller holds m.mu. Observation and guarded stop use the same owner fence.
func (m *Manager) ownsExecution(r *record, state api.WorkState) bool {
	return m.owns(r) && r.View.Machine == state.Task.Machine &&
		(r.Runtime == "" || r.Runtime == state.Runtime) && !retiredExecution(r, state)
}

// LocalWorkerWorkspace reads the owning ledger without refreshing all tasks
// or treating a remote machine's absolute paths as local selections.
func (m *Manager) LocalWorkerWorkspace(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[id]
	if !m.owns(r) || r.View.Machine != "" || r.View.ID != id {
		return ""
	}
	return r.View.Workspace
}

func (m *Manager) ObserveTask(ctx context.Context, id string) (api.WorkObservation, error) {
	if err := m.owned(id); err != nil {
		return api.WorkObservation{}, err
	}
	p, ok := m.work.(api.WorkObserver)
	if !ok {
		return api.WorkObservation{}, errors.New("worker_observe_unsupported")
	}
	v, err := p.ObserveWork(ctx, id)
	v.State.Task.StatusCurrent = false
	if err == nil && v.State.Task.ID == id {
		m.mu.Lock()
		r := m.state.Records[id]
		if m.ownsExecution(r, v.State) {
			var rollbacks []func()
			for _, op := range v.State.InputReceiptList() {
				if op.TaskID == id {
					if rollback := r.applyInputReceipt(op); rollback != nil {
						rollbacks = append(rollbacks, rollback)
					}
				}
			}
			if len(rollbacks) > 0 {
				if err := m.write(); err != nil {
					for _, rollback := range slices.Backward(rollbacks) {
						rollback()
					}
				}
			}
			v.State.Task.StatusCurrent = m.workerStatusCurrent(r, v.State)
		}
		m.mu.Unlock()
	}
	v.Items = scopeWorkerItems(id, v.Items)
	return v, err
}

// An original owner may still report the prior terminal state while a later
// input is unconfirmed. A separately observed active turn remains current.
func (m *Manager) workerStatusCurrent(r *record, v api.WorkState) bool {
	return m.workerStatusObserved(r, v) && (v.Activity == "active" || !r.waitingForExecution(v))
}

func (m *Manager) workerStatusObserved(r *record, v api.WorkState) bool {
	if !workerStatusEvidence(v) {
		return false
	}
	if v.Activity == "active" {
		return true
	}
	return !m.inflight[v.Task.ID] && !r.hasUnsettledInput()
}

func (r *record) hasUnsettledInput() bool {
	if r.unsettledFollowup() != "" {
		return true
	}
	// UserFollowup tracks only the workbench's last receipt. A delegation
	// or question answer has its own identity, even across a restart.
	for request, op := range r.Operations {
		if op.Kind == "send" && !settledRequestOutcome(r.RequestOutcomes[request]) {
			return true
		}
	}
	return false
}

func (r *record) waitingForExecution(v api.WorkState) bool {
	for request, base := range r.ContinuationBases {
		if (base == v.ExecutionKey || base == v.LegacyExecutionKey) && r.RequestOutcomes[request] == "accepted" {
			return true
		}
	}
	return false
}

func workerStatusEvidence(v api.WorkState) bool {
	if v.Activity != "active" && v.Activity != "idle" {
		return false
	}
	switch v.Task.Status {
	case "", "unknown", "unconfirmed", "unavailable":
		return false
	case "running", "working":
		return v.Activity == "active"
	case "completed", "failed", "interrupted", "cancelled", "canceled", "stopped":
		return v.Activity == "idle" && v.ExecutionKey != "" && !v.StopPending &&
			v.Task.Outcome != "unknown" && v.Task.Outcome != "unconfirmed"
	default:
		return true
	}
}

func scopeWorkerArtifactID(taskID, raw string) string {
	if raw == "" {
		return ""
	}
	if parsed, ok := api.ParseTaskArtifactID(raw); ok && parsed.TaskID == taskID {
		return raw
	}
	return api.TaskArtifactID(taskID, raw)
}

func scopeWorkerLinks(taskID string, links []api.ChatLink) []api.ChatLink {
	if len(links) == 0 {
		return links
	}
	out := slices.Clone(links)
	for i := range out {
		if out[i].File.ID != "" {
			out[i].File.ID = scopeWorkerArtifactID(taskID, out[i].File.ID)
		}
		if out[i].Image != nil {
			img := *out[i].Image
			if img.ID != "" {
				img.ID = scopeWorkerArtifactID(taskID, img.ID)
			}
			out[i].Image = &img
		}
	}
	return out
}

func scopeWorkerItems(id string, items []api.Item) []api.Item {
	items = slices.Clone(items)
	for i := range items {
		items[i].Artifacts = slices.Clone(items[i].Artifacts)
		for j := range items[i].Artifacts {
			a := &items[i].Artifacts[j]
			a.ID = scopeWorkerArtifactID(id, a.ID)
		}
		items[i].Links = scopeWorkerLinks(id, items[i].Links)
	}
	return items
}
func (m *Manager) ReadTaskFile(ctx context.Context, id, ref string) (api.WorkFileContent, error) {
	if err := m.owned(id); err != nil {
		return api.WorkFileContent{}, err
	}
	p, ok := m.work.(api.WorkFileReader)
	if !ok {
		return api.WorkFileContent{}, errors.New("worker_files_unsupported")
	}
	if parsed, ok := api.ParseTaskArtifactID(ref); ok {
		if parsed.TaskID != id {
			return api.WorkFileContent{}, errors.New("worker_file_source_conflict")
		}
		ref = parsed.ID
	}
	return p.ReadWorkFile(ctx, id, ref)
}
func (m *Manager) ReconcileTaskOperation(ctx context.Context, in api.WorkOperationQuery) (api.WorkOperation, error) {
	m.mu.Lock()
	r := m.state.Records[in.TaskID]
	if !m.owns(r) {
		m.mu.Unlock()
		return api.WorkOperation{}, originalOperationReadError(m.text("host.onlyOperateBotCreatedTasks"))
	}
	refusal := r.StartRejection
	original := r.Operations[in.RequestID]
	m.mu.Unlock()
	if refusal != "" {
		// The durable start receipt has no native binding to query.
		if in.Kind != "start" || in.Fingerprint == "" || original != in {
			return api.WorkOperation{}, originalOperationReadError("original operation identity mismatch")
		}
		return api.WorkOperation{WorkOperationQuery: original, Outcome: "rejected", Rejection: refusal}, nil
	}
	p, ok := m.work.(api.WorkOperationReader)
	if !ok {
		return api.WorkOperation{}, api.ErrWorkOperationUnsupported
	}
	return p.ReadWorkOperation(ctx, in)
}

func (m *Manager) ReconcileTaskRequest(ctx context.Context, id, request string) (api.WorkOperation, error) {
	op, err := m.reconcileTaskRequest(ctx, id, request, true)
	// A rejected lookup does not reject the original submission.
	var refusal *api.WorkMessageRejection
	if errors.As(err, &refusal) {
		return api.WorkOperation{}, fmt.Errorf("original Worker receipt read failed: %v", err)
	}
	return op, err
}

func (m *Manager) reconcileTaskRequest(ctx context.Context, id, request string, notify bool) (api.WorkOperation, error) {
	m.mu.Lock()
	r := m.state.Records[id]
	if !m.owns(r) {
		m.mu.Unlock()
		return api.WorkOperation{}, originalOperationReadError(m.text("host.onlyOperateBotCreatedTasks"))
	}
	q, ok := r.Operations[request]
	refusedStart := r.StartRejection != "" && q.Kind == "start"
	prior, priorRejection := r.RequestOutcomes[request], r.RequestRejections[request]
	observer := m.operationObserver
	m.mu.Unlock()
	if !ok || request == "" || q.TaskID != id || q.RequestID != request || q.Fingerprint == "" {
		return api.WorkOperation{}, originalOperationReadError("original_operation_digest_unavailable")
	}
	if refusedStart {
		return m.ReconcileTaskOperation(ctx, q)
	}
	input := q.Kind == "start" || q.Kind == "send"
	publish := func(v api.WorkOperation) (api.WorkOperation, error) {
		if notify && observer != nil && settledRequestOutcome(v.Outcome) {
			return v, observer(v)
		}
		return v, nil
	}
	cached := api.WorkOperation{WorkOperationQuery: q, Outcome: prior, Rejection: priorRejection}
	settled := input && settledRequestOutcome(prior)
	if settled && (prior != "rejected" || priorRejection != "") {
		return publish(cached)
	}
	v, err := m.ReconcileTaskOperation(ctx, q)
	if err != nil || v.WorkOperationQuery != q {
		// Older settled refusals may have no reason. Query only to enrich
		// that receipt, and keep its outcome if the owner cannot supply proof.
		if settled {
			return publish(cached)
		}
		if err != nil {
			return v, err
		}
		return api.WorkOperation{}, originalOperationReadError("original operation identity mismatch")
	}
	m.mu.Lock()
	r = m.state.Records[id]
	if !m.owns(r) || r.Operations[request] != q {
		m.mu.Unlock()
		return api.WorkOperation{}, originalOperationReadError("original operation identity changed")
	}
	if input {
		if v.Outcome != "rejected" {
			v.Rejection = ""
		}
		err = m.saveInputReceipt(r, v)
		if prior := r.RequestOutcomes[request]; settledRequestOutcome(prior) {
			v.Outcome, v.Pending, v.Rejection = prior, false, r.RequestRejections[request]
		}
	} else if settledRequestOutcome(v.Outcome) {
		previous, had := r.RequestOutcomes[request]
		if r.RequestOutcomes == nil {
			r.RequestOutcomes = map[string]string{}
		}
		r.RequestOutcomes[request] = v.Outcome
		if err = m.write(); err != nil {
			if had {
				r.RequestOutcomes[request] = previous
			} else {
				delete(r.RequestOutcomes, request)
			}
		}
	}
	m.mu.Unlock()
	if err != nil {
		return v, err
	}
	return publish(v)
}

func settledRequestOutcome(outcome string) bool {
	return outcome == "accepted" || outcome == "rejected" || outcome == "conflicted"
}

func (m *Manager) SetOperationObserver(f func(api.WorkOperation) error) {
	m.mu.Lock()
	m.operationObserver = f
	m.mu.Unlock()
}
