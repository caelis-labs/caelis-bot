package tasks

import (
	"maps"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type chatWorkerInputs struct {
	approvals []api.Approval
	questions map[string]bool
}

type chatWorkerState struct {
	execution, turn, status string
	activityAt              int64
}

type chatWorkerSnapshot struct {
	statuses map[string]string
	revision uint64
}

// ObserveChatWorkers reuses the host's existing aggregate observation for
// questions and chat presentation. It samples adapter memory, without opening
// a Worker or requesting its transcript or status from the native owner.
func (m *Manager) ObserveChatWorkers(approvals []api.Approval, questions map[string]bool) []api.WorkState {
	states, _ := m.refreshTasks(nil, &chatWorkerInputs{approvals, questions})
	return m.InteractionStates(states)
}

// WorkerChatStatuses returns an immutable snapshot of presentation-only facts.
func (m *Manager) WorkerChatStatuses() (map[string]string, uint64) {
	if snapshot := m.chatWorkerSnapshot.Load(); snapshot != nil {
		return snapshot.statuses, snapshot.revision
	}
	return nil, 0
}

// Called under mu after the ledger has accepted its current execution samples.
func (m *Manager) projectChatWorkerStatuses(observed map[string]api.WorkState, retired map[string]bool, inputs chatWorkerInputs) {
	states := make(map[string]chatWorkerState, len(observed))
	statuses := make(map[string]string, len(observed))
	type approvalTurn struct{ task, turn string }
	blocked := make(map[approvalTurn]bool)
	for _, approval := range inputs.approvals {
		if approval.TaskID != "" && !approval.HistoryOnly && (approval.Status == "pending" || approval.Status == "sending") {
			blocked[approvalTurn{approval.TaskID, approval.TurnKey}] = true
		}
	}
	for id, r := range m.state.Records {
		if !m.owns(r) || r.StartRejection != "" {
			continue
		}
		prior, state := m.chatWorkerStates[id], chatWorkerState{}
		v, seen := observed[id]
		sameExecution := prior.execution != "" && (prior.execution == r.Execution || seen && prior.execution == v.LegacyExecutionKey)
		waitingForExecution := r.FollowupBaseExecution != "" &&
			(r.FollowupBaseExecution == r.Execution || seen && r.FollowupBaseExecution == v.LegacyExecutionKey) &&
			r.RequestOutcomes[r.UserFollowup] == "accepted"
		// A delayed sample from a retired execution says nothing about the
		// current one. A missing terminal row can also be evicted by its owner.
		if !seen {
			if sameExecution && (retired[id] || terminal(prior.status)) &&
				!m.inflight[id] && r.unsettledFollowup() == "" && r.View.Status == prior.status {
				state = prior
			} else if retired[id] && r.Execution != "" {
				// Another ledger refresh may already have accepted the new run.
				current := api.WorkState{Task: r.View, Activity: r.Activity, ExecutionKey: r.Execution}
				if (r.View.Status == "working" || r.View.Status == "running") && m.workerStatusCurrent(r, current) {
					state = chatWorkerState{execution: r.Execution, status: r.View.Status}
				}
			}
		}
		if seen && v.Task.Status == r.View.Status && v.Activity == r.Activity &&
			(v.ExecutionKey == "" || v.ExecutionKey == r.Execution) && m.workerStatusCurrent(r, v) {
			state = chatWorkerState{v.ExecutionKey, v.TurnKey, v.Task.Status, v.LastActivityAt}
			// The same completed native execution cannot become active again.
			// A continuation must present its own execution identity.
			if sameExecution && (v.LastActivityAt != 0 && v.LastActivityAt < prior.activityAt ||
				terminal(prior.status) && v.Activity == "active") {
				state = prior
			}
		}
		if waitingForExecution {
			// A confirmed continuation settles the old terminal badge even
			// before the owner advertises the continuation's new execution.
			statuses[id] = "sending"
			continue
		}
		if state.status == "" {
			continue
		}
		states[id] = state
		status := state.status
		if state.turn != "" && blocked[approvalTurn{id, state.turn}] {
			status = "approval"
		} else if (status == "completed" || status == "idle") && inputs.questions[id] {
			status = "attention"
		} else if status == "pending" {
			status = "sending"
		}
		statuses[id] = status
	}
	m.chatWorkerStates = states
	previous, revision := m.WorkerChatStatuses()
	if !maps.Equal(previous, statuses) {
		m.chatWorkerSnapshot.Store(&chatWorkerSnapshot{statuses: statuses, revision: revision + 1})
	}
}
