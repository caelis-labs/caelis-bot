package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
)

func TestManagedUpdateWaitsForOriginalWorkAndUnknown(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine()}
	a, _ := fixtureApp(t, e, Host{})
	for _, snapshot := range []api.Snapshot{
		{CanInterrupt: true}, {Phase: "sending"}, {Phase: "unknown"},
		{LastReceipt: api.Receipt{ID: "original", Outcome: "unknown"}},
		{Approvals: []api.Approval{{ID: "original-decision", Status: "pending"}}},
	} {
		e.snapshot = snapshot
		if err := a.PrepareIdleUpdate(); err == nil {
			t.Fatal("active/unknown owner admitted", snapshot)
		}
		if a.updatePrepared || e.detached != 0 || e.closed != 0 {
			t.Fatal("failed preflight changed owner")
		}
	}
	e.snapshot = api.Snapshot{}
	if err := a.PrepareIdleUpdate(); err != nil {
		t.Fatal(err)
	}
	assertRestartSubmissionRejected(t, t.Context(), a, api.Submission{ID: "racing-input"})
	a.CancelUpdate()
	if a.updatePrepared {
		t.Fatal("cancel retained fence")
	}
}

func TestManagedUpdateHandsOffPausedChannelWithoutSettlingUnknown(t *testing.T) {
	e := &updateEngine{testEngine: newTestEngine()}
	a, _ := fixtureApp(t, e, Host{})
	root := t.TempDir()
	original := []byte(`{"version":1,"enabled":false,"chatId":1,"inputs":{},"messages":{"original-outbound":{"state":"unknown"}}}`)
	path := filepath.Join(root, "telegram.json")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	bridge, err := telegram.Open(root, telegram.Host{})
	if err != nil {
		t.Fatal(err)
	}
	a.Telegram = bridge
	if err = a.PrepareIdleUpdate(); err != nil {
		t.Fatal(err)
	}
	reopened, err := telegram.Open(root, telegram.Host{})
	if err != nil || reopened.Status().Enabled || !reopened.Status().Paired || !a.updatePrepared {
		t.Fatal("paused channel not handed off", err)
	}
	stored, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(stored), `"original-outbound"`) {
		t.Fatal("original receipt removed", err)
	}
	a.CancelUpdate()
	if bridge.Status().Enabled {
		t.Fatal("update enabled a paused channel")
	}
}

type manualUpdateResident struct {
	*updateEngine
	interrupt func()
}

func (e *manualUpdateResident) Interrupt(context.Context) error {
	e.interrupt()
	e.snapshot.CanInterrupt = false
	e.snapshot.Phase = "interrupted"
	return nil
}

func TestManualManagedUpdateStopsResidentAndDetachesOriginalWorkers(t *testing.T) {
	e := &manualUpdateResident{updateEngine: &updateEngine{testEngine: newTestEngine()}}
	a, root := fixtureApp(t, e, Host{})
	worker := &detachableWorkerFixture{workerFixture: &workerFixture{runtime: "codex", states: map[string]api.WorkState{
		"task-live":        {Task: api.Task{ID: "task-live", Status: "working"}, ExecutionKey: "live-native-turn"},
		"task-unconfirmed": {Task: api.Task{ID: "task-unconfirmed", Status: "unknown", Outcome: "unknown"}},
	}}}
	a.localWork = &localWorkers{active: "fixture", resident: e, owners: map[string]retainedWorker{"codex": worker}, routes: map[string]string{}}
	path := filepath.Join(root, "isolated-tasks.json")
	manager, err := tasks.Open(path, filepath.Join(root, "isolated-tasks"), "fixture", a.localWork, worker, e.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	a.tasks = manager

	e.interrupt = func() { t.Fatal("idle install interrupted the resident") }
	if err := a.PrepareIdleUpdate(); err == nil {
		t.Fatal("idle install passed active and unconfirmed Workers")
	}
	e.snapshot = api.Snapshot{Phase: "working", CanInterrupt: true, LastReceipt: api.Receipt{ID: "resident-original", Outcome: "unknown"}}
	interrupts := 0
	e.interrupt = func() {
		interrupts++
		assertRestartSubmissionRejected(t, t.Context(), a, api.Submission{ID: "racing-with-stop"})
	}
	if err := a.PrepareManualUpdate(); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if interrupts != 1 || e.detached != 1 || worker.detached != 1 || worker.stops != 0 || worker.closed != 0 ||
		worker.states["task-live"].Task.Status != "working" || e.snapshot.LastReceipt.Outcome != "unknown" {
		t.Fatalf("incorrect resident stop or worker handoff: resident stops=%d, worker=%+v", interrupts, worker)
	}
	reopened, err := tasks.Open(path, filepath.Join(root, "isolated-tasks"), "fixture", a.localWork, worker, e.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]api.Task)
	for _, task := range reopened.ListTasks() {
		got[task.ID] = task
	}
	unconfirmed, live := got["task-unconfirmed"], got["task-live"]
	if len(got) != 2 || unconfirmed.Runtime != "codex" || unconfirmed.Status != "unknown" || unconfirmed.Outcome != "unknown" ||
		live.Runtime != "codex" || live.Status != "working" {
		t.Fatalf("original owners or task outcomes changed: %+v", got)
	}
}

func TestManualManagedUpdateRestoresAdmissionAfterDetachFailure(t *testing.T) {
	errSave := errors.New("fixture detach write failed")
	e := &updateEngine{testEngine: newTestEngine(), prepareErr: errSave}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.PrepareManualUpdate(); !errors.Is(err, errSave) || a.updatePrepared {
		t.Fatal(err, a.updatePrepared)
	}
	e.prepareErr = nil
	if err := a.PrepareManualUpdate(); err != nil {
		t.Fatal("failed preparation left admission frozen", err)
	}
	a.CancelUpdate()
}
