package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type reportSink struct {
	messages []api.SystemMessage
	lookups  []string
	receipt  api.Receipt
	submit   func(api.SystemMessage) (api.Receipt, error)
}

func (s *reportSink) SubmitSystem(_ context.Context, msg api.SystemMessage) (api.Receipt, error) {
	s.messages = append(s.messages, msg)
	if s.submit != nil {
		return s.submit(msg)
	}
	return api.Receipt{ID: msg.ID, Outcome: "accepted"}, nil
}

func (s *reportSink) SystemReceipt(id string) api.Receipt {
	s.lookups = append(s.lookups, id)
	return s.receipt
}

func reportFixture(t *testing.T, ids ...string) (*fixtureRuntime, *reportSink, func() *Manager) {
	t.Helper()
	root, f, sink := t.TempDir(), newRuntime(), &reportSink{}
	for _, id := range ids {
		f.states[id] = api.WorkState{ExecutionKey: "turn-" + id, Activity: "idle", Task: api.Task{ID: id, Status: "completed", Outcome: "accepted"}}
	}
	return f, sink, func() *Manager {
		t.Helper()
		m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, sink, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
}

func TestReportBatchRecoveryAcrossExecutions(t *testing.T) {
	f, sink, open := reportFixture(t, "a", "b")
	m := open()
	a, b := m.state.Records["a"].ReportID, m.state.Records["b"].ReportID
	sink.submit = func(msg api.SystemMessage) (api.Receipt, error) {
		// A continuation and another result arrive before the first receipt.
		if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: "a", RequestID: "continue-a", Prompt: "Continue."}); err != nil {
			t.Fatal(err)
		}
		f.complete("a")
		f.states["c"] = api.WorkState{ExecutionKey: "turn-c", Activity: "idle", Task: api.Task{ID: "c", Status: "failed", Outcome: "accepted"}}
		return api.Receipt{ID: msg.ID, Outcome: "unknown"}, context.DeadlineExceeded
	}
	if err := m.DeliverTaskReport(t.Context()); !errors.Is(err, context.DeadlineExceeded) || len(sink.messages) != 1 {
		t.Fatal("lost original submission", err)
	}
	original := sink.messages[0].ID
	sink.submit = nil
	sink.receipt = api.Receipt{ID: b, Outcome: "accepted"} // A member is not the dispatch.
	m = open()
	if receipts := m.LegacySystemReceipts(); len(receipts) != 1 || receipts[0].ID != original || receipts[0].Outcome != "unknown" {
		t.Fatal("invented individual receipts", receipts)
	}
	if err := m.DeliverTaskReport(t.Context()); err != nil || len(sink.messages) != 2 || !slices.Equal(sink.lookups, []string{original}) {
		t.Fatal("missing new results or duplicate lookup", err, sink.lookups)
	}
	next := sink.messages[1]
	if next.ID == original || !strings.Contains(next.Body(), "native-turn-2") || !strings.Contains(next.Body(), "turn-c") || strings.Contains(next.Body(), a) || strings.Contains(next.Body(), b) {
		t.Fatal("wrong members", next)
	}
	m = open()
	previous := m.state.Records["a"].PreviousReports
	if len(previous) != 1 || previous[0].ID != a || previous[0].Execution != "turn-a" || previous[0].Status != "completed" || previous[0].BatchID != original || previous[0].State != "dispatching" || m.state.Records["b"].ReportState != "dispatching" {
		t.Fatal("wrong receipt settled the original batch", previous)
	}
	sink.receipt = api.Receipt{ID: original, Outcome: "accepted"}
	if err := m.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	m = open()
	if m.state.Records["a"].PreviousReports[0].State != "delivered" || m.TaskForReportID(a) != "a" || m.TaskForReportID(b) != "b" || m.TaskForReportID(original) != "" {
		t.Fatal("lost retired member or misattributed batch")
	}
	for _, id := range []string{"a", "b", "c"} {
		r := m.state.Records[id]
		want := next.ID
		if id == "b" {
			want = original
		}
		if r.ReportState != "delivered" || r.ReportBatchID != want {
			t.Errorf("%s: state=%s batch=%s", id, r.ReportState, r.ReportBatchID)
		}
	}
	if len(sink.messages) != 2 || len(m.HostReportIDs()) != 2 || !slices.Equal(sink.lookups, []string{original, original}) {
		t.Fatal("replayed or fabricated delivery", sink.lookups)
	}
}

func TestReportBatchDeferredAfterRead(t *testing.T) {
	f, sink, open := reportFixture(t, "a", "b", "c")
	m := open()
	m.write = func() error {
		if m.state.Records["b"].ReportState == "dispatching" {
			return os.ErrPermission
		}
		return m.save()
	}
	if err := m.DeliverTaskReport(t.Context()); !errors.Is(err, os.ErrPermission) || len(sink.messages) != 0 {
		t.Fatal("unwritten intent escaped", err)
	}
	m.write = m.save
	sink.submit = func(msg api.SystemMessage) (api.Receipt, error) {
		m.confirmReportRead(f.states["a"])
		return api.Receipt{ID: msg.ID, Outcome: "rejected", Deferred: true}, os.ErrPermission
	}
	if err := m.DeliverTaskReport(t.Context()); !errors.Is(err, os.ErrPermission) || len(sink.messages) != 1 {
		t.Fatal(err)
	}
	m = open()
	if m.state.Records["a"].ReportState != "observed" || len(m.HostReportIDs()) != 0 {
		t.Fatal("deferred report claimed delivery or lost a read")
	}
	sink.submit = nil
	if err := m.DeliverTaskReport(t.Context()); err != nil || len(sink.messages) != 2 {
		t.Fatal(err)
	}
	next := sink.messages[1]
	if next.ID == sink.messages[0].ID || strings.Contains(next.Body(), "turn-a") || !strings.Contains(next.Body(), "turn-b") || !strings.Contains(next.Body(), "turn-c") {
		t.Fatal("deferred subset", next)
	}
}

func TestReportBatchReceiptWriteFailure(t *testing.T) {
	_, sink, open := reportFixture(t, "a", "b")
	m := open()
	sink.submit = func(msg api.SystemMessage) (api.Receipt, error) {
		m.write = func() error { return os.ErrPermission }
		sink.receipt = api.Receipt{ID: msg.ID, Outcome: "accepted"}
		return sink.receipt, nil
	}
	if err := m.DeliverTaskReport(t.Context()); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	m = open()
	if err := m.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	m = open()
	if len(sink.messages) != 1 || len(sink.lookups) != 1 || m.state.Records["a"].ReportState != "delivered" || m.state.Records["b"].ReportState != "delivered" {
		t.Fatal("failed checkpoint replayed or lost a member", sink.lookups)
	}
}

func TestReportBatchCapacityAndRoutes(t *testing.T) {
	f, sink, open := reportFixture(t, "a", "b", "c", "d", "e", "f")
	for id, v := range f.states {
		v.Runtime = "codex"
		v.Task.Machine = "peer"
		switch id {
		case "a", "c", "d":
			v.Task.Status = "failed"
			v.Task.Failure = api.UnknownTaskFailure("codex", v.ExecutionKey)
			v.Task.Failure.Reason = strings.Repeat("项", 30000)
		case "b":
			v.Runtime = "caelis"
		case "e":
			v.Task.Machine = "other-peer"
		}
		f.states[id] = v
	}
	m := open()
	m.state.Records["f"].Provider = "caelis"
	for i, want := range []string{"a", "b", "c", "d", "e", "f"} {
		if err := m.DeliverTaskReport(t.Context()); err != nil || len(sink.messages) != i+1 {
			t.Fatal(i, err)
		}
		got := sink.messages[i]
		if !got.Valid() || got.Source != api.SystemWorkerResult || len(got.Grants) != 0 || (got.ReportRuntime == "caelis") != (want == "f") {
			t.Fatalf("invalid batch %d", i)
		}
		for id := range f.states {
			if strings.Contains(got.Body(), "Task "+id+" is") != strings.Contains(want, id) {
				t.Errorf("batch %d, task %s, want %s", i, id, want)
			}
		}
		if len(got.NativeInput().Text) > api.MaxCodexInputBytes {
			t.Fatal("oversized report")
		}
		if i == 0 || i == 2 {
			if strings.Count(got.Body(), "项") != 30000 || m.state.Records["d"].ReportState != "pending" || m.state.Records["d"].ReportBatchID != "" {
				t.Fatal("split inside a failure or consumed the overflow")
			}
			m = open()
		}
	}
	if pending, _ := m.ReportWork(); pending {
		t.Fatal("lost pending reports")
	}
}

type changingReadiness struct {
	*reportSink
	checks int
}

func (s *changingReadiness) ReportReady(string) bool {
	s.checks++
	return s.checks > 1
}

func TestReportBatchAdmissionSnapshot(t *testing.T) {
	_, sink, open := reportFixture(t, "a", "b", "c")
	m := open()
	source := &changingReadiness{reportSink: sink}
	m.reports = source
	if err := m.DeliverTaskReport(t.Context()); err != nil || len(sink.messages) != 0 || source.checks != 1 {
		t.Fatalf("readiness transition split one recipient: checks=%d submits=%d err=%v", source.checks, len(sink.messages), err)
	}
	if err := m.DeliverTaskReport(t.Context()); err != nil || len(sink.messages) != 1 || strings.Count(sink.messages[0].Body(), "Report: ") != 3 {
		t.Fatal("idle edge did not deliver all three", err)
	}
}

func TestReportBatchUsesWholeNativeInputBudget(t *testing.T) {
	for _, provider := range []string{"codex", "caelis"} {
		limit := api.MaxSystemMessageTextBytes
		if provider == "codex" {
			limit = api.MaxCodexInputBytes
		}
		makeBatch := func(n int) api.SystemMessage {
			var records []*record
			for _, id := range []string{"a", "b"} {
				failure := api.UnknownTaskFailure(provider, id)
				if id == "b" {
					failure.Reason = strings.Repeat("x", n)
				}
				records = append(records, &record{Provider: provider, Execution: id, ReportID: "report-" + id, View: api.Task{ID: id, Status: "failed", Failure: failure}})
			}
			m, _ := taskReportMessage(records)
			return m
		}
		room := limit - len(makeBatch(0).NativeInput().Text)
		if got := makeBatch(room); len(got.Results) != 2 || len(got.NativeInput().Text) != limit {
			t.Fatal("did not fit exact budget", provider)
		}
		if got := makeBatch(room + 1); len(got.Results) != 1 || got.Results[0].Task != "a" {
			t.Fatal("overflow was not deferred intact", provider)
		}
	}
}
