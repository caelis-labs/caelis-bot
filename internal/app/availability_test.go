package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestBackgroundRecoveryRequiresSuccessfulToolBinding(t *testing.T) {
	a, _, engines := newSwitchFixture(t, true, nil)
	engine := (*engines)[0]
	engine.bindErr = errors.New("tool binding unavailable")
	next, err := a.recoverFeatures(t.Context(), time.Time{})
	if !errors.Is(err, engine.bindErr) || !next.IsZero() || engine.Snapshot().Connection != "offline" {
		t.Fatal("a failed tool binding allowed a connection probe", err)
	}
	engine.bindErr = nil
	next, err = a.recoverFeatures(t.Context(), next)
	if err != nil || !a.started || !next.After(time.Now()) {
		t.Fatal("repaired resident did not own its first connection attempt", err)
	}
	if err := a.Backend.Connect(t.Context()); err != nil || engine.Snapshot().Connection != "ready" {
		t.Fatal("repaired resident could not connect", err)
	}
}

func TestTaskRecoveryRestoresChatPresentationAndOriginalTurn(t *testing.T) {
	a, _ := newRoutingApp(t)
	path := filepath.Join(a.root, "tasks.json")
	if err := os.WriteFile(path, []byte("unreadable"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil || a.tasks != nil {
		t.Fatal("task failure must leave the resident available", err)
	}
	if err := a.PrepareIdleUpdate(); err == nil {
		t.Fatal("an unreadable ledger was treated as idle")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"records":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil || a.tasks == nil {
		t.Fatal("task manager did not recover", err)
	}
	if err := a.PrepareIdleUpdate(); err != nil {
		t.Fatal("repaired ledger did not restore idle updates", err)
	}
	a.CancelUpdate()
	manager := a.tasks
	if err := a.Start(); err != nil || a.tasks != manager {
		t.Fatal("healthy manager was replaced", err)
	}
	if err := a.Backend.SaveSelectedModel(t.Context(), "work", "codex", api.WorkExecutionSettings{Model: "codex-work"}); err != nil {
		t.Fatal(err)
	}
	ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{
		Provider: "codex", Session: "codex-session", CallID: "call", Turn: "turn", TurnKey: "original-turn",
	})
	in := api.TaskStart{RequestID: "recovered-task", Title: "Recovered", Prompt: "fixture"}
	task, err := manager.StartTask(ctx, in)
	if err != nil || task.Outcome != "accepted" {
		t.Fatal("task was not accepted", err)
	}
	if got, err := manager.StartTask(ctx, in); err != nil || got.ID != task.ID {
		t.Fatal("lost original task receipt", err)
	}
	var cards int
	for _, item := range a.Backend.Snapshot().Items {
		if item.Task != nil && item.Task.ID == task.ID {
			cards++
			if item.TurnKey != "original-turn" || item.Task.Title != in.Title {
				t.Fatal("task card lost the original turn or title")
			}
		}
	}
	if cards != 1 {
		t.Fatalf("got %d task cards after recovery and receipt read, want one", cards)
	}
}

func TestTaskRecoveryIncludesResidentRetainedDuringOutage(t *testing.T) {
	a, _, _ := newSwitchFixture(t, true, nil)
	path := filepath.Join(a.root, "tasks.json")
	if err := os.WriteFile(path, []byte("unreadable"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if err := a.activateRuntime(t.Context(), api.RuntimeSettings{Runtime: "caelis"}, false); err != nil {
		t.Fatal("optional task failure blocked conversation choice", err)
	}
	if a.notebookMaintenanceIdle() {
		t.Fatal("unavailable ledger authorized maintenance")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"records":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"codex", "caelis"} {
		entry := a.residents[id]
		if entry == nil || entry.bot.CallTool(t.Context(), "tasks", []byte(`{"request":{"type":"list"}}`)).IsError {
			t.Fatalf("%s did not regain access to the shared manager", id)
		}
	}
	if !a.notebookMaintenanceIdle() {
		t.Fatal("maintenance kept the unavailable startup manager after recovery")
	}
}

func TestDeliveryFailureKeepsOwnedTasksAndOriginalReceipts(t *testing.T) {
	a, _ := newRoutingApp(t)
	const damaged = "original damaged delivery log"
	const records = `{"version":1,"records":{"task-42":{
		"view":{"id":"task-42","title":"Fixture","status":"completed","outcome":"accepted"},
		"provider":"codex","execution":"native-execution-42","reportId":"report-42","reportState":"dispatching"
	}}}`
	for name, body := range map[string]string{"system-deliveries.json": damaged, "tasks.json": records} {
		if err := os.WriteFile(filepath.Join(a.root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Start(); err != nil || a.tasks == nil {
		t.Fatal("delivery store failure disabled the task ledger", err)
	}
	if got := a.tasks.ListTasks(); len(got) != 1 || got[0].ID != "task-42" {
		t.Fatal("original task is no longer available")
	}
	if err := a.tasks.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	if receipts := a.tasks.LegacySystemReceipts(); len(receipts) != 1 || receipts[0].ID != "report-42" || receipts[0].Outcome != "unknown" {
		t.Fatal("missing delivery evidence settled the original operation", receipts)
	}
	if b, err := os.ReadFile(filepath.Join(a.root, "system-deliveries.json")); err != nil || string(b) != damaged {
		t.Fatal("replaced the damaged receipt log", err)
	}
}

func TestControlLedgerFailureReleasesUnpublishedEngine(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "text-channel-control.json")
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	e := &switchEngine{testEngine: newTestEngine(), id: "codex"}
	a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) { return e, nil }}, nil
	})
	if a != nil || err == nil || e.closed != 1 || e.connected != 0 {
		t.Fatalf("expected a failed construction and one close, got app=%t err=%v closes=%d", a != nil, err, e.closed)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "damaged" {
		t.Fatal("original control evidence was changed", err)
	}
}

type closeFailureEngine struct {
	*testEngine
	failure error
}

func (e *closeFailureEngine) Close(ctx context.Context) error {
	_ = e.testEngine.Close(ctx)
	return e.failure
}

func TestClosePreservesFailuresFromEveryOwner(t *testing.T) {
	resident := &closeFailureEngine{newTestEngine(), errors.New("resident close")}
	peer := &closeFailureEngine{newTestEngine(), errors.New("peer close")}
	a, _ := fixtureApp(t, resident, Host{})
	a.peer.owners["fixture"] = peer
	for range 2 {
		err := a.Close()
		if !errors.Is(err, resident.failure) || !errors.Is(err, peer.failure) {
			t.Fatalf("lost shutdown failure: %v", err)
		}
	}
	if resident.closed != 1 || peer.closed != 1 {
		t.Fatalf("closed resident %d and peer %d times", resident.closed, peer.closed)
	}
}

func TestCorruptOptionalStoresKeepApplicationAndControlsAvailable(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"bot-initialization.json", "task-preferences.json", "tasks.json", "worker-runtime.json", "telegram.json", "Machines/machines.json"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("original damaged bytes"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "runtime.json"), []byte(`{"runtime":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	e := newTestEngine()
	a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) { return e, nil }}, nil
	})
	if err != nil {
		t.Fatal("optional error prevented shell assembly", err)
	}
	defer a.Close()
	startErr := a.Start()
	if startErr != nil {
		t.Fatal("optional error prevented runtime observation", startErr)
	}
	waitSignal(t, e.connectSeen)
	started := time.Now()
	_ = a.Backend.Snapshot()
	_ = a.Backend.RecoveryState()
	_ = a.Telegram.Status()
	if time.Since(started) > time.Second || !a.started || a.tasks != nil {
		t.Fatal("optional fault disabled controls")
	}
	for _, name := range []string{"bot-initialization.json", "tasks.json", "worker-runtime.json", "telegram.json", "Machines/machines.json"} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(b) != "original damaged bytes" {
			t.Fatal("replaced unresolved identity/receipt", name, err)
		}
	}
}

func TestUnrecognizedRuntimeKeepsShellAndOriginalConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "runtime.json")
	original := []byte(`{"version":1,"runtime":"unavailable-provider"}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	a, err := New(root, Host{})
	if err != nil {
		t.Fatal("unsupported config prevented shell", err)
	}
	defer a.Close()
	_ = a.Backend.Snapshot()
	if err := a.Backend.Connect(t.Context()); err == nil {
		t.Fatal("guessed runtime became an execution owner")
	}
	if b, _ := os.ReadFile(path); string(b) != string(original) {
		t.Fatal("original runtime config replaced")
	}
}
