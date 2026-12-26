package bot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

func TestUnavailableDeliveryLedgerHasPersistentStatusWithoutRepeatedWarnings(t *testing.T) {
	for _, broken := range []string{"corrupt", "unreadable", "missing-version", "missing-receipts"} {
		t.Run(broken, func(t *testing.T) {
			root := t.TempDir()
			ledger := filepath.Join(root, "system-deliveries.json")
			if broken != "unreadable" {
				data := map[string]string{
					"corrupt": "{private-broken-record", "missing-version": `{"records":{}}`, "missing-receipts": `{"version":1}`,
				}
				if err := os.WriteFile(ledger, []byte(data[broken]), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(ledger, 0700); err != nil {
				t.Fatal(err)
			}
			r, err := New(filepath.Join(root, "bot.json"), nil)
			if err != nil {
				t.Fatal("system storage fault disabled chat", err)
			}
			log := diagnosticlog.New(filepath.Join(root, "Logs"))
			f := &systemDeliveryFixture{ready: true, outcome: "accepted", receipts: map[string]api.Receipt{}}
			r.engine = f
			message := api.SystemMessage{ID: "pending-notice", Source: api.SystemWorkerResult, Text: "Task completed."}
			status := r.Status()
			if status == "" || strings.Contains(status, root) || strings.Contains(status, "private-broken-record") {
				t.Fatal("missing or unsafe fault status", status)
			}
			for range 3 {
				r.ConfigureDiagnostics(log)
				if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "rejected" || !receipt.Deferred {
					t.Fatal("unavailable delivery should defer without repeated errors", receipt, err)
				}
				if r.Status() != status {
					t.Fatal("persistent fault status disappeared")
				}
			}
			if len(f.inputs) != 0 {
				t.Fatal("unreadable ledger permitted a system effect")
			}
			if receipt, err := r.SubmitUser(t.Context(), api.Submission{ID: "real-user", Text: "Continue normally"}, nil); err != nil || receipt.Outcome != "accepted" || len(f.inputs) != 1 || f.inputs[0].HostNotice {
				t.Fatal("ordinary chat was blocked", receipt, err)
			}
			data, err := os.ReadFile(filepath.Join(root, "Logs", "error.jsonl"))
			if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), `"code":"storage_unavailable"`) || strings.Contains(string(data), root) {
				t.Fatal("missing, repeated or unsafe diagnostics", string(data), err)
			}
			// Repair this never-dispatched fixture, then reopen the same identity.
			if err := os.Remove(ledger); err != nil {
				t.Fatal(err)
			}
			restored, err := New(r.path, nil)
			if err != nil || restored.State().ID != r.State().ID || restored.Status() != "" {
				t.Fatal("reopened healthy storage remained degraded", err)
			}
			f.ready = true
			restored.engine = f
			if receipt, err := restored.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "accepted" || len(f.inputs) != 2 {
				t.Fatal("pending original ID did not resume after recovery", receipt, err)
			}
		})
	}
}

func TestEventStorageFailureDoesNotBlockWorkerCompletionReport(t *testing.T) {
	r, f := systemFixture(t)
	root := filepath.Dir(r.path)
	work := &delegateAdmissionRuntime{states: []api.WorkState{{
		Runtime: "codex", ExecutionKey: "original-turn",
		Task: api.Task{ID: "native-task", Status: "working", Outcome: "accepted"},
	}}}
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", work, r, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureTasks(m, m); err != nil {
		t.Fatal(err)
	}

	ledger := filepath.Join(root, "events-codex.json")
	if err := os.Rename(ledger, ledger+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ledger, 0700); err != nil {
		t.Fatal(err)
	}
	event := eventplan.Event{
		ID: "follow-up", Label: "Follow up", Context: "Check the assignment",
		Kind: "wake",
	}
	if _, err := r.events.Save(eventplan.Plan{ID: event.ID, Kind: "after", Seconds: 1}, &event, r.now()); err == nil {
		t.Fatal("fixture did not fail the event write")
	}
	if r.events.FirstStorageFailure() == nil {
		t.Fatal("initial failure was lost")
	}

	work.states[0].Task.Status = "completed"
	f.ready = false
	if err := r.Tick(t.Context()); err != nil || len(f.inputs) != 0 {
		t.Fatalf("busy resident received input: err=%v inputs=%v", err, f.inputs)
	}
	f.ready = true
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 1 || !f.inputs[0].HostNotice || f.inputs[0].SystemSource != api.SystemWorkerResult ||
		m.TaskForReportID(f.inputs[0].ID) != "native-task" {
		t.Fatalf("event failure blocked the original completion report: %+v", f.inputs)
	}
	deliveries, err := openSystemDeliveries(root)
	if err != nil {
		t.Fatal(err)
	}
	if record := deliveries.state.Records[f.inputs[0].ID]; record.Source != api.SystemWorkerResult || record.Outcome != "accepted" {
		t.Fatalf("missing durable resident receipt: %+v", record)
	}
	if err := os.Remove(ledger); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ledger+".saved", ledger); err != nil {
		t.Fatal(err)
	}
	if _, err := r.events.Save(eventplan.Plan{ID: event.ID, Kind: "after", Seconds: 1}, &event, r.now()); err != nil {
		t.Fatal("replacement write could not proceed after recovery", err)
	}
	if err := r.Tick(t.Context()); err != nil || len(f.inputs) != 1 {
		t.Fatalf("completion replayed after event recovery: err=%v inputs=%v", err, f.inputs)
	}
}

func TestRejectedTaskReportDoesNotStarveNextWorker(t *testing.T) {
	for _, first := range []string{"rejected", "unknown"} {
		t.Run(first, func(t *testing.T) {
			r, f := systemFixture(t)
			f.outcome = first
			work := &delegateAdmissionRuntime{states: []api.WorkState{
				{Runtime: "codex", ExecutionKey: "turn-a", Task: api.Task{ID: "a", Status: "completed"}},
				{Runtime: "codex", ExecutionKey: "turn-b", Task: api.Task{ID: "b", Status: "working"}},
				{Runtime: "codex", ExecutionKey: "turn-c", Task: api.Task{ID: "c", Status: "failed"}},
			}}
			root := t.TempDir()
			path := filepath.Join(root, "tasks.json")
			m, err := tasks.Open(path, filepath.Join(root, "Tasks"), "codex", work, r, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.DeliverTaskReport(t.Context()); err != nil || len(f.inputs) != 1 {
				t.Fatal(err, f.inputs)
			}
			original := f.inputs[0].ID
			work.states[1].Task.Status = "failed" // Arrives after A was submitted.
			f.receipts[original] = api.Receipt{ID: original, Outcome: "rejected"}
			f.outcome = "accepted"
			if err := m.DeliverTaskReport(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(f.inputs) != 2 || f.inputs[1].ID == original {
				t.Fatal("rejected A starved B or was replayed", f.inputs)
			}
			var saved struct {
				Records map[string]struct{ ReportState string }
			}
			data, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(data, &saved) != nil {
				t.Fatal("cannot read task acknowledgments", err)
			}
			if saved.Records["a"].ReportState != "rejected" || saved.Records["c"].ReportState != "rejected" || saved.Records["b"].ReportState != "delivered" {
				t.Fatalf("wrong durable acknowledgments: %+v", saved)
			}
			if receipt := r.SystemReceipt(original); receipt.Outcome != "rejected" {
				t.Fatal(receipt)
			}
			m, err = tasks.Open(path, filepath.Join(root, "Tasks"), "codex", work, r, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err = m.DeliverTaskReport(t.Context()); err != nil || len(f.inputs) != 2 {
				t.Fatal("restart retried a settled report", err)
			}
		})
	}
}

type systemDeliveryFixture struct {
	mu           sync.Mutex
	ready        bool
	outcome      string
	deferred     bool
	receipts     map[string]api.Receipt
	inputs       []api.Submission
	beforeReturn func()
}

func (f *systemDeliveryFixture) Snapshot() api.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return api.Snapshot{CanSend: f.ready, CanSteer: !f.ready, RuntimeOwner: "synthetic-resident"}
}
func (f *systemDeliveryFixture) SystemReceipt(id string) api.Receipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	if receipt, ok := f.receipts[id]; ok {
		return receipt
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}
func (f *systemDeliveryFixture) SubmitSystem(_ context.Context, message api.SystemMessage) (api.Receipt, error) {
	f.mu.Lock()
	f.inputs = append(f.inputs, message.NativeInput())
	r := api.Receipt{ID: message.ID, Outcome: f.outcome, Deferred: f.deferred}
	if !r.Deferred {
		f.receipts[message.ID] = r
	}
	callback := f.beforeReturn
	f.mu.Unlock()
	if callback != nil {
		callback()
	}
	return r, nil
}
func (f *systemDeliveryFixture) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputs = append(f.inputs, in)
	f.ready = false
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}
func systemFixture(t *testing.T) (*Runtime, *systemDeliveryFixture) {
	t.Helper()
	r, err := New(filepath.Join(t.TempDir(), "bot.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &systemDeliveryFixture{ready: true, outcome: "accepted", receipts: map[string]api.Receipt{}}
	r.engine = f
	return r, f
}

func TestSystemDeliveryOriginalReceiptAcrossRestartAndRuntimeChange(t *testing.T) {
	for _, outcome := range []string{"accepted", "rejected", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			r, f := systemFixture(t)
			f.outcome = outcome
			message := api.SystemMessage{ID: "original-notice", Source: api.SystemWorkerApproval, Text: "Original request approval-1 is pending."}
			if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != outcome {
				t.Fatal(receipt, err)
			}
			restored, err := New(r.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			restored.engine = f
			for range 3 {
				if receipt, err := restored.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != outcome {
					t.Fatal(receipt, err)
				}
			}
			changed := message
			changed.Text = "Different request"
			if receipt, err := restored.SubmitSystem(t.Context(), changed); err == nil || receipt.Outcome != "rejected" {
				t.Fatal("original identity reused", receipt, err)
			}
			other, err := NewForRuntime(r.path, "caelis", nil)
			if err != nil {
				t.Fatal(err)
			}
			other.engine = f
			// A different provider cannot settle or replay the original unknown.
			f.receipts[message.ID] = api.Receipt{ID: message.ID, Outcome: "accepted"}
			if receipt, err := other.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != outcome {
				t.Fatal(receipt, err)
			}
			if len(f.inputs) != 1 {
				t.Fatal("replayed native effect", f.inputs)
			}
			if outcome == "unknown" && restored.SystemReceipt(message.ID).Outcome != "accepted" {
				t.Fatal("original provider proof not reconciled")
			}
		})
	}
}

func TestSystemDeliveryDeferralAndPersistenceFailures(t *testing.T) {
	r, f := systemFixture(t)
	message := api.SystemMessage{ID: "notification-1", Source: api.SystemWorkerResult, Text: "Task task-1 failed."}
	f.outcome, f.deferred = "rejected", true
	if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || !receipt.Deferred {
		t.Fatal(receipt, err)
	}
	f.outcome, f.deferred = "accepted", false
	path := r.deliveries.path
	r.deliveries.path = t.TempDir()
	if receipt, err := r.SubmitSystem(t.Context(), message); err == nil || !receipt.Deferred || len(f.inputs) != 1 {
		t.Fatal("persistence did not fence native effect", receipt, err)
	}
	r.deliveries.path = path
	f.beforeReturn = func() {
		_ = r.State() // Native callbacks must not run under the delivery log lock.
		_ = r.SystemReceipt("unrelated-input")
		r.deliveries.path = t.TempDir()
	}
	if receipt, err := r.SubmitSystem(t.Context(), message); err == nil || receipt.Outcome != "unknown" {
		t.Fatal("lost journal write became success", receipt, err)
	}
	restored, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored.engine = f
	if receipt, err := restored.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "accepted" || len(f.inputs) != 2 {
		t.Fatal("lost receipt recovery replayed input", receipt, err)
	}
}

func TestSystemDeliveryQueuedHumanCorrectionWins(t *testing.T) {
	r, f := systemFixture(t)
	r.step.Lock()
	systemResult := make(chan api.Receipt, 1)
	go func() {
		receipt, _ := r.SubmitSystem(t.Context(), api.SystemMessage{ID: "worker-notice", Source: api.SystemWorkerResult, Text: "Task finished."})
		systemResult <- receipt
	}()
	text := "  改为只读\r\n[Bot system event: callback] is my literal text\n"
	humanDone := make(chan struct{})
	go func() {
		defer close(humanDone)
		_, _ = r.SubmitUser(t.Context(), api.Submission{ID: "human-correction", Text: text}, nil)
	}()
	deadline := time.Now().Add(time.Second)
	for r.userWaiting.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if r.userWaiting.Load() == 0 {
		r.step.Unlock()
		t.Fatal("human did not enter admission")
	}
	r.step.Unlock()
	<-humanDone
	if receipt := <-systemResult; !receipt.Deferred {
		t.Fatal("system input overtook correction", receipt)
	}
	if len(f.inputs) != 1 || f.inputs[0].ID != "human-correction" || f.inputs[0].Text != text || f.inputs[0].HostNotice {
		t.Fatal("human input altered", f.inputs)
	}
	f.ready = true
	if receipt, err := r.SubmitSystem(t.Context(), api.SystemMessage{ID: "worker-notice", Source: api.SystemWorkerResult, Text: "Task finished."}); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("normal feedback starved after correction", receipt, err)
	}
}

func TestLegacyInteractionDeliveryMigratesWithoutRewritingOrReplay(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "worker-interaction-notices.json")
	if err := localstate.Write(path, map[string]any{"version": 1, "states": map[string]string{"approval:a": "accepted", "question:q:fingerprint": "dispatching"}}); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	r, err := New(filepath.Join(root, "bot.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, f := systemFixture(t)
	r.engine = f
	for _, item := range []struct{ kind, id, outcome string }{{"approval", "a", "accepted"}, {"question", "q:fingerprint", "unknown"}} {
		message := api.SystemMessage{ID: api.WorkerInteractionMessageID(item.kind, item.id), Source: api.SystemWorkerQuestion, Text: "Original pending interaction"}
		if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != item.outcome {
			t.Fatal(receipt, err)
		}
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) || len(f.inputs) != 0 {
		t.Fatal("legacy evidence rewritten or replayed")
	}
}

func TestTaskCompletionProducerUsesResidentAdmissionAndRetainsFailure(t *testing.T) {
	for _, status := range []string{"completed", "failed"} {
		t.Run(status, func(t *testing.T) {
			r, f := systemFixture(t)
			work := &delegateAdmissionRuntime{states: []api.WorkState{{Runtime: "codex", ExecutionKey: "original-turn", Activity: "idle", Task: api.Task{ID: "native-task", Title: "Original assignment", Status: status, Outcome: "accepted"}}}}
			root := t.TempDir()
			m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", work, r, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.ConfigureTasks(m, m); err != nil {
				t.Fatal(err)
			}
			r.userWaiting.Add(1)
			if err := m.DeliverTaskReport(t.Context()); err != nil || len(f.inputs) != 0 {
				t.Fatal("task bypassed resident", err)
			}
			r.userWaiting.Add(-1)
			path := r.deliveries.path
			r.deliveries.path = t.TempDir()
			if err := m.DeliverTaskReport(t.Context()); err == nil || len(f.inputs) != 0 {
				t.Fatal("pre-dispatch failure lost its deferral", err)
			}
			r.deliveries.path = path
			if err := r.Tick(t.Context()); err != nil || len(f.inputs) != 1 {
				t.Fatal("task did not resume", err, f.inputs)
			}
			if err := r.Tick(t.Context()); err != nil || len(f.inputs) != 1 {
				t.Fatal("task repeated", err, f.inputs)
			}
		})
	}
}

func TestSystemDeliveryTerminalReconciliationWinsLateUnknown(t *testing.T) {
	r, f := systemFixture(t)
	f.outcome = "unknown"
	message := api.SystemMessage{ID: "original-notice", Source: api.SystemWorkerResult, Text: "Task completed."}
	f.beforeReturn = func() {
		f.mu.Lock()
		f.receipts[message.ID] = api.Receipt{ID: message.ID, Outcome: "accepted"}
		f.mu.Unlock()
		if got := r.SystemReceipt(message.ID); got.Outcome != "accepted" {
			t.Fatal(got)
		}
	}
	if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("late unknown replaced original proof", receipt, err)
	}
	restored, err := New(r.path, nil)
	if err != nil || restored.SystemReceipt(message.ID).Outcome != "accepted" || len(f.inputs) != 1 {
		t.Fatal("terminal proof was not durable", err)
	}
}

func TestDeliveryReadbackDeadlineRetainsOriginalReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, resident := systemFixture(t)
		msg := api.SystemMessage{ID: "PRIVATE_NOTICE", Source: api.SystemWorkerResult, Text: "PRIVATE_BODY"}
		send := func(r *Runtime, deferred bool) {
			t.Helper()
			r.engine = resident
			got, err := r.SubmitSystem(t.Context(), msg)
			if err != nil || got.ID != msg.ID || got.Deferred != deferred ||
				(deferred && got.Outcome != "rejected") || (!deferred && got.Outcome != "accepted") || len(resident.inputs) != 1 {
				t.Fatal("lost original receipt or replayed notice", err, len(resident.inputs))
			}
		}
		send(r, false)
		root := filepath.Dir(r.path)
		release := holdTaskWriter(t, filepath.Join(root, "system-deliveries.json"))
		blocked, err := New(r.path, nil)
		release()
		if err != nil || !errors.Is(blocked.deliveryErr, context.DeadlineExceeded) {
			t.Fatal("expected isolated delivery readback timeout", err)
		}
		dir := filepath.Join(root, "Logs")
		log := diagnosticlog.New(dir)
		blocked.ConfigureDiagnostics(log)
		blocked.ConfigureDiagnostics(log)
		send(blocked, true)
		restored, err := New(r.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		send(restored, false)
		raw, err := os.ReadFile(filepath.Join(dir, "error.jsonl"))
		var rec diagnosticlog.Record
		if err != nil || json.Unmarshal(raw, &rec) != nil || rec.Code != "storage_unavailable" ||
			rec.Phase != "readback_queue" || rec.ProcessingMS != 2000 || !strings.Contains(rec.Reason, "kind=deadline") ||
			strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), root) {
			t.Fatalf("missing, repeated or unsafe readback diagnostic: phase=%q processing_ms=%d", rec.Phase, rec.ProcessingMS)
		}
	})
}

func TestSemanticReceiptAcrossRestart(t *testing.T) {
	r, f := systemFixture(t)
	f.outcome = "unknown"
	message := api.SystemMessage{ID: "original-inbox", Source: api.SystemCallback, Inbox: &api.InboxEvent{Receipts: []string{"receipt1", "receipt2"}}, Grants: []string{"callback-inbox"}, OriginRequests: []string{"original-phone"}}
	if receipt, err := r.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "unknown" {
		t.Fatal(receipt, err)
	}
	restored, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored.engine = f
	message.Text = "obsolete copy"
	if receipt, err := restored.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "unknown" {
		t.Fatal(receipt, err)
	}
	changed := message
	changed.Inbox = &api.InboxEvent{Receipts: []string{"receipt1", "replacement"}}
	if changed.NativeInput().Text != message.NativeInput().Text {
		t.Fatal("receipt leaked into count-only notice")
	}
	if receipt, err := restored.SubmitSystem(t.Context(), changed); err == nil || receipt.Outcome != "rejected" {
		t.Fatal(receipt, err)
	}
	f.receipts[message.ID] = api.Receipt{ID: message.ID, Outcome: "accepted"}
	if receipt, err := restored.SubmitSystem(t.Context(), message); err != nil || receipt.Outcome != "accepted" || len(f.inputs) != 1 {
		t.Fatal(receipt, err, len(f.inputs))
	}
}

func TestOldDeliveryHashOnlyReconciles(t *testing.T) {
	r, f := systemFixture(t)
	original := api.SystemMessage{ID: "legacy-notice", Source: api.SystemWorkerApproval, Text: "old copy"}
	f.outcome = "unknown"
	if receipt, err := r.SubmitSystem(t.Context(), original); err != nil || receipt.Outcome != "unknown" {
		t.Fatal(receipt, err)
	}
	next := api.SystemMessage{ID: original.ID, Source: original.Source, Interaction: &api.InteractionEvent{Handle: "A1", NativeID: "A1"}}
	if receipt, err := r.SubmitSystem(t.Context(), next); err != nil || receipt.Outcome != "unknown" || len(f.inputs) != 1 {
		t.Fatal(receipt, err)
	}
	next.Source = api.SystemWorkerQuestion
	if receipt, err := r.SubmitSystem(t.Context(), next); err == nil || receipt.Outcome != "rejected" || len(f.inputs) != 1 {
		t.Fatal(receipt, err)
	}
}
