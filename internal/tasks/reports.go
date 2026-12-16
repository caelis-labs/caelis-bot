package tasks

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

// An in-flight read only matters if admission later proves nothing was sent.
// After a crash a dispatching record always requires its original receipt.
func (r *record) observeReport() bool {
	switch r.ReportState {
	case "pending":
		r.ReportState = "observed"
		return true
	case "dispatching":
		r.readDuringDispatch = true
	}
	return false
}

// DeliverTaskReport submits at most one ready group per admission edge. Never
// hold the operation gate across SubmitSystem. A continuation can move a
// member into PreviousReports before the original receipt arrives.
func (m *Manager) DeliverTaskReport(ctx context.Context) error {
	message, err := m.prepareTaskReport()
	if err != nil || message.ID == "" {
		return err
	}
	receipt, err := m.reports.SubmitSystem(ctx, message)
	if receipt.ID != message.ID {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settleReportsLocked(&receipt) {
		return errors.Join(err, m.write())
	}
	return err
}

// Read one native receipt per delivery, including a batch split across current
// and retired executions. A receipt never settles a different dispatch.
func (m *Manager) settleReportsLocked(submitted *api.Receipt) bool {
	receipts := make(map[string]api.Receipt)
	changed := false
	settle := func(reportID, batchID string, state *string, current *record) {
		if *state != "dispatching" {
			return
		}
		id := cmp.Or(batchID, reportID)
		receipt, ok := receipts[id]
		if !ok {
			if submitted != nil {
				if id != submitted.ID {
					return
				}
				receipt = *submitted
			} else {
				receipt = m.reports.SystemReceipt(id)
			}
			receipts[id] = receipt
		}
		if receipt.ID != id {
			return
		}
		switch receipt.Outcome {
		case "accepted":
			*state = "delivered"
		case "rejected":
			if receipt.Deferred {
				*state = "observed"
				if current != nil {
					current.ReportBatchID = ""
					if !current.readDuringDispatch {
						*state = "pending"
					}
				}
			} else {
				*state = "rejected"
				m.diagnostics.Write(diagnosticlog.Record{Component: "tasks", Code: "report_rejected", Item: reportID})
			}
		default:
			return
		}
		changed = true
	}
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		settle(r.ReportID, r.ReportBatchID, &r.ReportState, r)
		for i := range r.PreviousReports {
			p := &r.PreviousReports[i]
			settle(p.ID, p.BatchID, &p.State, nil)
		}
	}
	return changed
}

func (m *Manager) prepareTaskReport() (api.SystemMessage, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.paused {
		return api.SystemMessage{}, nil
	}
	if err := m.refresh(); err != nil {
		return api.SystemMessage{}, err
	}
	current := m.snapshot().CanSend
	ready := func(string) bool { return current }
	if source, ok := m.reports.(interface{ ReportReady(string) bool }); ok {
		// A busy-to-idle transition during selection must not split a
		// recipient's backlog. Admission still checks readiness at submit.
		sampled := make(map[string]bool)
		ready = func(provider string) bool {
			if v, ok := sampled[provider]; ok {
				return v
			}
			sampled[provider] = source.ReportReady(provider)
			return sampled[provider]
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settleReportsLocked(nil) {
		if err := m.write(); err != nil {
			return api.SystemMessage{}, err
		}
	}
	var pending []*record
	for _, r := range m.state.Records {
		if m.owns(r) && terminal(r.View.Status) && r.ReportState == "pending" && r.ReportID != "" {
			pending = append(pending, r)
		}
	}
	slices.SortFunc(pending, func(a, b *record) int { return strings.Compare(a.View.ID, b.View.ID) })
	for i, first := range pending {
		if !ready(first.Provider) {
			continue
		}
		message, members := taskReportMessage(pending[i:])
		for _, r := range members {
			r.ReportState = "dispatching"
			if len(members) > 1 {
				r.ReportBatchID = message.ID
			}
		}
		if err := m.write(); err != nil {
			for _, r := range members {
				r.ReportState, r.ReportBatchID = "pending", ""
			}
			return api.SystemMessage{}, err
		}
		return message, nil
	}
	return api.SystemMessage{}, nil
}

// Preserve the ordered membership identity, route and whole result records.
// The final model envelope must fit the receiving adapter too.
func taskReportMessage(pending []*record) (api.SystemMessage, []*record) {
	first := pending[0]
	message := api.SystemMessage{ID: first.ReportID, Source: api.SystemWorkerResult, ReportRuntime: first.Provider}
	limit := api.MaxSystemMessageTextBytes
	if first.Provider == "codex" {
		limit = api.MaxCodexInputBytes
	}
	used := len(message.NativeInput().Text)
	var members []*record
	var ids []string
	for _, r := range pending {
		if r.Provider != first.Provider || r.Runtime != first.Runtime || r.View.Machine != first.View.Machine {
			continue
		}
		result := api.ResultEvent{Task: r.View.ID, Status: r.View.Status, Execution: r.Execution, Report: r.ReportID, Stop: r.StopResolution, Runtime: r.Runtime, Machine: r.View.Machine}
		if r.View.Status == "failed" {
			result.Failure = r.View.Failure
		}
		// Freeze facts across deferred admission and restart. An older
		// pending entry can still supply its original, opaque body.
		if r.ReportPayload != nil {
			result = *r.ReportPayload
		} else if r.ReportText != "" {
			result.LegacyBody = r.ReportText
		}
		used += len(result.Line(true))
		if len(members) > 0 && used > limit {
			break
		}
		used++ // newline between members
		if r.ReportPayload == nil && r.ReportText == "" {
			r.ReportPayload = &result
		}
		message.Results = append(message.Results, result)
		members = append(members, r)
		ids = append(ids, r.ReportID)
	}
	if len(members) > 1 {
		message.ID = "task-report-batch-" + hash(ids...)
	}
	return message, members
}
