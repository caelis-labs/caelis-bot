package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"slices"
)

type approvalObserver interface {
	Snapshot() api.Snapshot
	Decide(context.Context, api.Decision) error
}

// Inactive native owners retain decisions for their original work.
// Native IDs and choices are passed unchanged to the exact original adapter.
func (w *localWorkers) RetainedApprovals() []api.Approval {
	v, _ := w.RetainedApprovalState()
	return v
}

func (w *localWorkers) RetainedApprovalState() ([]api.Approval, uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []api.Approval{}
	for id, owner := range w.owners {
		if id == w.active {
			continue
		}
		if source, ok := owner.(approvalObserver); ok {
			snapshot := source.Snapshot()
			available := snapshot.Connection == "ready" || snapshot.Connection == "connected" || snapshot.ConnectionIssue == "workspace_trust"
			for _, v := range snapshot.Approvals {
				if v.Owner == "task" || w.residentOwners[id] {
					if v.Available == nil && !v.HistoryOnly {
						v.Available = &available
					}
					out = append(out, v)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b api.Approval) int { return cmp.Compare(a.ID, b.ID) })
	encoded, _ := json.Marshal(out)
	if string(encoded) != w.approvalFingerprint {
		w.approvalFingerprint = string(encoded)
		w.approvalRevision++
	}
	return out, w.approvalRevision
}

func (w *localWorkers) DecideRetainedApproval(ctx context.Context, d api.Decision) (bool, error) {
	w.mu.Lock()
	var target approvalObserver
	taskID := ""
	sources := map[approvalObserver]bool{}
	if source, ok := w.resident.(approvalObserver); ok {
		sources[source] = true
	}
	for id, owner := range w.owners {
		if id == w.active {
			continue
		}
		if source, ok := owner.(approvalObserver); ok {
			sources[source] = w.residentOwners[id]
		}
	}
	for source, resident := range sources {
		for _, v := range source.Snapshot().Approvals {
			if v.ID == d.ID && (v.Owner == "task" || resident) {
				if target != nil {
					w.mu.Unlock()
					return true, errors.New("ambiguous original approval owner")
				}
				target = source
				taskID = v.TaskID
				break
			}
		}
	}
	w.mu.Unlock()
	if target == nil {
		return false, nil
	}
	if owner, ok := target.(api.WorkDecider); ok && taskID != "" {
		return true, owner.DecideWork(ctx, api.WorkDecision{TaskID: taskID, RequestID: api.WorkDecisionRequestID(taskID, d), Decision: d})
	}
	return true, target.Decide(ctx, d)
}

func (a *Application) allApprovalSnapshot() api.Snapshot {
	v := a.currentEngine().Snapshot()
	if a.localWork != nil {
		v.Approvals = append(v.Approvals, a.retainedWorkerApprovals()...)
	}
	return v
}

func (w *localWorkers) RetainedApprovalURL(id string) (string, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var target api.ApprovalNavigator
	for runtime, owner := range w.owners {
		if runtime == w.active {
			continue
		}
		source, ok := owner.(approvalObserver)
		if !ok {
			continue
		}
		for _, approval := range source.Snapshot().Approvals {
			if approval.ID != id || approval.Owner != "task" && !w.residentOwners[runtime] {
				continue
			}
			if target != nil {
				return "", true, errors.New("ambiguous original approval owner")
			}
			target, ok = owner.(api.ApprovalNavigator)
			if !ok {
				return "", true, errors.New("original approval does not support navigation")
			}
		}
	}
	if target == nil {
		return "", false, nil
	}
	url, err := target.ApprovalURL(id)
	return url, true, err
}
