package tasks

import (
	"errors"
	"fmt"
)

// PauseForUpdate serializes the last native projection and durable receipt
// snapshot with task admission. Running workers remain owned by their runtime;
// only this host's new submissions and report dispatch are frozen.
func (m *Manager) PauseForUpdate(guard func() error) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return fmt.Errorf("无法保存原任务、请求回执和通知代际: %w", err)
	}
	if err := guard(); err != nil {
		return err
	}
	m.paused = true
	return nil
}

// PauseIfIdle shares admission with StartTask/SendTask/report delivery. Projection
// reads cannot authorize an update: refresh/persistence errors fail closed here.
// guard must not call back into Manager; it checks the resident conversation.
func (m *Manager) PauseIfIdle(guard func() error) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return err
	}
	m.mu.Lock()
	busy := len(m.quarantined) != 0
	for _, r := range m.state.Records {
		if m.owns(r) && r.View.Machine == "" && r.blocksIdle() {
			busy = true
			break
		}
	}
	m.mu.Unlock()
	if busy {
		return errors.New(m.text("host.pendingWorkOrReviewRemaining"))
	}
	if err := guard(); err != nil {
		return err
	}
	m.paused = true
	return nil
}

// A terminal status can belong to the previous turn while the next input
// still has no receipt. Neither updates nor maintenance may assume idle.
func (r *record) blocksIdle() bool {
	if r == nil || r.Activity == "active" || !terminal(r.View.Status) ||
		r.View.InputPending || r.View.Outcome == "unknown" || r.View.Outcome == "unconfirmed" ||
		r.ReportState == "dispatching" || r.hasUnsettledInput() {
		return true
	}
	// An accepted continuation still needs its own execution. Only an
	// explicit refusal leaves the previous completion authoritative.
	for request, base := range r.ContinuationBases {
		outcome := r.RequestOutcomes[request]
		if base == r.Execution && outcome != "rejected" && outcome != "conflicted" {
			return true
		}
	}
	return false
}

func (m *Manager) ResumeAfterUpdate() { m.op.Lock(); m.paused = false; m.op.Unlock() }
