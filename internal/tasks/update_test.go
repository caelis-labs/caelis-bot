package tasks

import (
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPauseForUpdatePreservesActiveReceiptAndRecoversAdmission(t *testing.T) {
	f := newRuntime()
	root := t.TempDir()
	m := openFixture(t, root, "fixture", f)
	v := start(t, m, "update-active-request")
	guarded := false
	if err := m.PauseForUpdate(func() error {
		guarded = true
		b, err := os.ReadFile(filepath.Join(root, "tasks.json"))
		if err != nil || !strings.Contains(string(b), v.ID) || !strings.Contains(string(b), "update-active-request") {
			t.Fatal("original owner and request were not saved before guard", err)
		}
		return nil
	}); err != nil || !guarded {
		t.Fatal(err, guarded)
	}
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "during-update", Prompt: "continue"}); err == nil {
		t.Fatal("continuation crossed update fence")
	}
	if f.states[v.ID].Task.Status != "working" {
		t.Fatal("active native work was stopped")
	}
	m.ResumeAfterUpdate()
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "after-cancel", Prompt: "continue"}); err != nil {
		t.Fatal("admission was not restored", err)
	}
}

func TestPauseForUpdatePersistenceFailureDoesNotFreeze(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "fixture", f)
	m.write = func() error { return errors.New("disk full") }
	called := false
	if err := m.PauseForUpdate(func() error { called = true; return nil }); err == nil || !strings.Contains(err.Error(), "disk full") || called {
		t.Fatal("failed persistence admitted update", err, called)
	}
	m.write = m.save
	start(t, m, "after-failed-update")
}

func TestUpdateFencesTaskStartContinuationAndReports(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "fixture", f)
	v := start(t, m, "first-task")
	if err := m.PauseIfIdle(func() error { return nil }); err == nil {
		t.Fatal("admitted active task")
	}
	f.complete(v.ID)
	if err := m.PauseIfIdle(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartTask(t.Context(), input("second-task")); err == nil {
		t.Fatal("new work crossed fence")
	}
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "followup", Prompt: "continue"}); err == nil {
		t.Fatal("continuation crossed fence")
	}
	if err := m.DeliverTaskReport(t.Context()); err != nil || f.reports != 0 {
		t.Fatal("report crossed fence", err)
	}
	if f.starts != 1 || f.states[v.ID].Task.Status != "completed" {
		t.Fatal("native work changed")
	}
	m.ResumeAfterUpdate()
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "followup", Prompt: "continue"}); err != nil {
		t.Fatal(err)
	}
	if f.states[v.ID].Task.Status != "working" {
		t.Fatal("cancel did not resume admission")
	}
}

func TestUpdateCannotUseFailedProjectionAsIdleAuthority(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "fixture", f)
	writes := m.write
	m.write = func() error { return errors.New("disk full") }
	if err := m.PauseIfIdle(func() error { return nil }); err == nil {
		t.Fatal("persistence error ignored")
	}
	m.write = writes
	if err := m.PauseIfIdle(func() error { return errors.New("resident busy") }); err == nil {
		t.Fatal("guard ignored")
	}
	start(t, m, "still-open")
}

func TestIdleUpdateWaitsForUnconfirmedWorkerOutcome(t *testing.T) {
	for _, view := range []api.Task{
		{ID: "original", Status: "failed", Outcome: "unknown"},
		{ID: "original", Status: "completed", Outcome: "unconfirmed"},
		{ID: "original", Status: "completed", InputPending: true},
	} {
		f := newRuntime()
		f.states[view.ID] = api.WorkState{Task: view, ExecutionKey: "first"}
		m := openFixture(t, t.TempDir(), "codex", f)
		if m.NotebookIdle() || m.PauseIfIdle(func() error { return nil }) == nil {
			t.Errorf("idle maintenance or update admitted unsettled task: %+v", view)
		}
		view.Outcome, view.InputPending = "accepted", false
		f.states[view.ID] = api.WorkState{Task: view, ExecutionKey: "first"}
		if err := m.RefreshWatchlist(); err != nil || !m.NotebookIdle() {
			t.Fatal("confirmed terminal task kept maintenance blocked", err)
		}
		if err := m.PauseIfIdle(func() error { return nil }); err != nil {
			t.Fatal("confirmed terminal task kept idle update blocked", err)
		}
	}
}

func TestIdleUpdateWaitsForInputDuringActiveExecution(t *testing.T) {
	root := t.TempDir()
	f := &messageReceiptRuntime{fixtureRuntime: newRuntime()}
	m := f.open(t, root)
	id := start(t, m, "active-start").ID
	in := api.TaskMessage{ID: id, RequestID: "active-input", Prompt: "synthetic"}
	f.result = api.Task{ID: id, Outcome: "unknown"}
	if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "unknown" {
		t.Fatal("missing active input", err)
	}
	f.complete(id)
	m = f.open(t, root)
	guard := func() error { return nil }
	if m.NotebookIdle() || m.PauseIfIdle(guard) == nil {
		t.Fatal("earlier work completed without confirming the concurrent input")
	}
	if err := m.PauseForUpdate(guard); err != nil {
		t.Fatal("explicit handoff could not keep original input", err)
	}
	m.ResumeAfterUpdate()
	v := f.states[id]
	v.InputReceipt = &api.WorkOperation{WorkOperationQuery: m.state.Records[id].Operations[in.RequestID], Outcome: "accepted", Pending: true}
	f.states[id] = v
	if err := m.RefreshWatchlist(); err != nil || m.NotebookIdle() || m.PauseIfIdle(guard) == nil {
		t.Fatal("pending receipt released idle work", err)
	}
	v.InputReceipt.Pending = false
	save := m.write
	m.write = func() error { return errors.New("checkpoint failed") }
	if err := m.RefreshWatchlist(); err == nil || m.NotebookIdle() {
		t.Fatal("failed receipt checkpoint released maintenance")
	}
	m.write = save
	if err := m.PauseIfIdle(guard); err != nil || f.calls != 1 {
		t.Fatal("original receipt did not clear the pending input without replay", err)
	}
}

func TestIdleUpdateDoesNotBorrowCompletionFromEarlierExecution(t *testing.T) {
	root := t.TempDir()
	f := &messageReceiptRuntime{fixtureRuntime: newRuntime()}
	m := f.open(t, root)
	id := start(t, m, "original-start").ID
	f.complete(id)
	in := api.TaskMessage{ID: id, RequestID: "original-continuation", Prompt: "synthetic"}
	f.result = api.Task{ID: id, Outcome: "unknown"}
	if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "unknown" {
		t.Fatal("missing original uncertain input", err)
	}
	m = f.open(t, root)
	state := f.states[id]
	for _, outcome := range []string{"unknown", "accepted"} {
		state.InputReceipt = &api.WorkOperation{
			WorkOperationQuery: api.WorkOperationQuery{TaskID: id, RequestID: in.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(in)},
			Outcome:            outcome,
		}
		f.states[id] = state
		if err := m.PauseIfIdle(func() error { return nil }); err == nil {
			t.Errorf("previous execution authorized idle update while continuation was %s", outcome)
			m.ResumeAfterUpdate()
		}
	}
	state.ExecutionKey = "later-completed-execution"
	f.states[id] = state
	if err := m.PauseIfIdle(func() error { return nil }); err != nil || f.calls != 1 {
		t.Fatal("later completion did not release idle update or replayed input", err)
	}
	m.ResumeAfterUpdate()
	in.RequestID = "refused-continuation"
	f.result = api.Task{ID: id, Outcome: "rejected"}
	if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "rejected" {
		t.Fatal("missing explicit refusal", err)
	}
	if err := m.PauseIfIdle(func() error { return nil }); err != nil || f.calls != 2 {
		t.Fatal("explicitly refused continuation required an execution", err)
	}
}
