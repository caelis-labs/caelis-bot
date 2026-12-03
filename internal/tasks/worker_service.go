package tasks

import (
	"context"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
	"path/filepath"
	"slices"
)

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

func (m *Manager) stopWork(ctx context.Context, id, expected string) (api.Task, error) {
	p, ok := m.work.(api.WorkStopper)
	if !ok {
		if expected != "" {
			return api.Task{ID: id, Outcome: "rejected"}, errors.New("worker_guarded_stop_unsupported")
		}
		return m.work.StopWork(ctx, id)
	}
	key := ""
	for _, state := range m.work.WorkStates() {
		if state.Task.ID == id {
			key = state.StopExecutionKey
			if key == "" {
				key = state.ExecutionKey
			}
			break
		}
	}
	if expected != "" && expected != api.WorkerStopTokenFor(id, key, "") {
		return api.Task{ID: id, Outcome: "rejected"}, errors.New("original_worker_execution_changed")
	}
	// Stable for this execution, including a lost response. A subsequent turn has
	// a different native key; a late old request cannot stop the later turn.
	op := "stop-" + api.WorkFingerprint(struct{ ID, Execution string }{id, key})
	in := api.WorkStop{ID: id, RequestID: op, ExecutionKey: key}
	m.mu.Lock()
	r := m.state.Records[id]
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
func (m *Manager) ObserveTask(ctx context.Context, id string) (api.WorkObservation, error) {
	if err := m.owned(id); err != nil {
		return api.WorkObservation{}, err
	}
	p, ok := m.work.(api.WorkObserver)
	if !ok {
		return api.WorkObservation{}, errors.New("worker_observe_unsupported")
	}
	v, err := p.ObserveWork(ctx, id)
	v.Items = scopeWorkerItems(id, v.Items)
	return v, err
}

func scopeWorkerItems(id string, items []api.Item) []api.Item {
	items = slices.Clone(items)
	for i := range items {
		items[i].Artifacts = slices.Clone(items[i].Artifacts)
		for j := range items[i].Artifacts {
			a := &items[i].Artifacts[j]
			a.ID = api.TaskArtifactID(id, a.ID)
		}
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
	if err := m.owned(in.TaskID); err != nil {
		return api.WorkOperation{}, err
	}
	m.mu.Lock()
	r := m.state.Records[in.TaskID]
	refused := r.StartRejection != ""
	original := r.Operations[in.RequestID]
	m.mu.Unlock()
	if refused {
		// The durable start receipt has no native binding to query.
		if in.Kind != "start" || in.Fingerprint == "" || original != in {
			return api.WorkOperation{}, errors.New("original operation identity mismatch")
		}
		return api.WorkOperation{WorkOperationQuery: original, Outcome: "rejected"}, nil
	}
	p, ok := m.work.(api.WorkOperationReader)
	if !ok {
		return api.WorkOperation{}, errors.New("worker_reconcile_unsupported")
	}
	return p.ReadWorkOperation(ctx, in)
}

func (m *Manager) ReconcileTaskRequest(ctx context.Context, id, request string) (api.WorkOperation, error) {
	if err := m.owned(id); err != nil {
		return api.WorkOperation{}, err
	}
	m.mu.Lock()
	q, ok := m.state.Records[id].Operations[request]
	m.mu.Unlock()
	if !ok {
		return api.WorkOperation{}, errors.New("original_operation_digest_unavailable")
	}
	v, err := m.ReconcileTaskOperation(ctx, q)
	if err != nil {
		return v, err
	}
	if v.WorkOperationQuery != q {
		return api.WorkOperation{}, errors.New("original operation identity mismatch")
	}
	if v.Outcome != "accepted" && v.Outcome != "rejected" && v.Outcome != "conflicted" {
		return v, nil
	}
	m.mu.Lock()
	r := m.state.Records[id]
	if r.StartRejection != "" && v.Kind == "start" && v.Outcome == "rejected" {
		m.mu.Unlock()
		return v, nil // This receipt was settled at creation.
	}
	observer := m.operationObserver
	if r.RequestOutcomes == nil {
		r.RequestOutcomes = map[string]string{}
	}
	previous, had := r.RequestOutcomes[request]
	r.RequestOutcomes[request] = v.Outcome
	err = m.write()
	if err != nil {
		if had {
			r.RequestOutcomes[request] = previous
		} else {
			delete(r.RequestOutcomes, request)
		}
	}
	m.mu.Unlock()
	if err != nil {
		return v, err
	}
	if observer != nil {
		err = observer(v)
	}
	return v, err
}

func (m *Manager) SetOperationObserver(f func(api.WorkOperation) error) {
	m.mu.Lock()
	m.operationObserver = f
	m.mu.Unlock()
}
