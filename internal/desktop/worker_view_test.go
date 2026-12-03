package desktop

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
)

type assemblyWorkerTasks []api.Task

func (f assemblyWorkerTasks) ListTasks() []api.Task { return f }
func (assemblyWorkerTasks) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	return api.TaskConversation{}, errors.New("routing must not read history")
}
func (assemblyWorkerTasks) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	return api.WorkObservation{}, errors.New("routing must not observe a worker")
}

// Keep the production assembly callback: a stub workerTaskView hid the local
// terminal regression. Only the task catalog and native effects are controlled.
func workerRoutingAssembly(t *testing.T) (*productAssembly, *int) {
	t.Helper()
	a, err := newProductAssembly(t.TempDir(), []string{"en"}, func(*Service, *diagnosticlog.Logger) app.Host { return app.Host{} })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Core.Close() })
	s := a.Service
	s.needsIntroduction = func() bool { return false }
	s.start(&fakeDriver{displays: []Rect{{0, 40, 1440, 860}}})
	t.Cleanup(s.shutdown)
	a.Core.Backend.ConfigureWorkerTaskView(assemblyWorkerTasks{
		{ID: "local-codex", MachineName: "My Mac", Status: "working"},
		{ID: "local-caelis", Status: "completed"},
		{ID: "local-acp", Status: "completed"},
		// A display name is never the environment authority.
		{ID: "peer", Machine: "machine-original-peer", MachineName: "本机", Status: "working"},
	})
	s.observeTasks([]api.TaskPreview{
		{ID: "local-codex", Provider: "codex"},
		{ID: "local-caelis", Provider: "caelis"},
		{ID: "peer"}, {ID: "stale"},
	})
	opened := 0
	s.openHistory = func() { t.Fatal("worker routing opened the Bot conversation") }
	s.openWorkerTask = func(task api.Task) error { opened++; return nil }
	return a, &opened
}

func TestDesktopWorkbenchRoutesOriginalTaskAndFencesTerminal(t *testing.T) {
	a, legacy := workerRoutingAssembly(t)
	s := a.Service
	var opened, checked []string
	s.openWorkerHistory = func(id string, toggle bool) { opened = append(opened, workerHistorySection(id, toggle)) }
	s.workerTerminalAvailable = func(_ context.Context, id string) bool {
		checked = append(checked, id)
		return id == "local-codex" || id == "local-caelis"
	}
	s.taskWindows = &taskControllerStub{click: func(context.Context, string) error {
		t.Fatal("opening a task in chat tried to attach a terminal")
		return nil
	}}
	for _, id := range []string{"local-codex", "local-caelis", "local-acp", "peer", "local-codex"} {
		if err := s.OpenWorkerTask(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ToggleWorkerTask("peer"); err != nil {
		t.Fatal(err)
	}
	if err := s.ToggleWorkerTask("stale"); err == nil || *legacy != 0 ||
		!slices.Equal(opened, []string{"worker:local-codex", "worker:local-caelis", "worker:local-acp", "worker:peer", "worker:local-codex", "toggle-worker:peer"}) {
		t.Fatalf("unexpected workbench selection: %v", opened)
	}
	for _, id := range []string{"local-codex", "local-caelis", "local-acp", "peer", "stale"} {
		want := id == "local-codex" || id == "local-caelis"
		if got := s.WorkerTerminalAvailable(t.Context(), id); got != want {
			t.Errorf("%s terminal capability is %t, want %t", id, got, want)
		}
	}
	if !slices.Equal(checked, []string{"local-codex", "local-caelis", "local-acp"}) {
		t.Fatalf("remote or stale card reached the local terminal resolver: %v", checked)
	}
}

func TestAssemblyWorkerCardRoutesLocalTerminalAndRemoteViewer(t *testing.T) {
	a, viewed := workerRoutingAssembly(t)
	s := a.Service
	var terminal []string
	s.taskWindows = &taskControllerStub{click: func(_ context.Context, id string) error {
		terminal = append(terminal, id)
		return nil
	}}
	for _, id := range []string{"local-codex", "local-caelis", "local-codex"} {
		if err := s.OpenTaskTerminal(id); err != nil {
			t.Fatal(err)
		}
	}
	if len(terminal) != 3 || terminal[0] != "local-codex" || terminal[1] != "local-caelis" || terminal[2] != "local-codex" || *viewed != 0 || s.WorkerTaskSelection() != "" {
		t.Fatalf("local task did not reach its original terminal: %v, viewed=%d", terminal, *viewed)
	}
	s.taskWindows = nil // Remote viewing needs no local terminal capability.
	if err := s.OpenTaskTerminal("peer"); err != nil || *viewed != 1 || s.WorkerTaskSelection() != "peer" {
		t.Fatalf("remote task did not open its viewer: %v, viewed=%d", err, *viewed)
	}
	s.CloseWorkerTask()
	if s.WorkerTaskSelection() != "" {
		t.Fatal("view selection survived close")
	}
	for _, id := range []string{"foreign", "stale", "local-codex"} {
		if err := s.OpenTaskTerminal(id); err == nil {
			t.Fatalf("%s opened without an owned task or native terminal", id)
		}
	}
	if *viewed != 1 || len(terminal) != 3 {
		t.Fatal("unavailable terminal silently fell back to history")
	}
}

func TestAssemblyLocalTerminalFailureDoesNotOpenHistory(t *testing.T) {
	a, viewed := workerRoutingAssembly(t)
	cause := errors.New("native terminal capability unavailable")
	a.Service.taskWindows = &taskControllerStub{click: func(context.Context, string) error { return cause }}
	if err := a.Service.OpenTaskTerminal("local-codex"); !errors.Is(err, cause) || *viewed != 0 {
		t.Fatalf("native failure was replaced with a viewer: %v, viewed=%d", err, *viewed)
	}
	a.Service.shutdown()
	if err := a.Service.OpenTaskTerminal("peer"); err == nil || *viewed != 0 {
		t.Fatal("stopped surface opened a remote window")
	}
}

func TestAssemblyChatTaskEntrySurvivesCardRemoval(t *testing.T) {
	a, viewed := workerRoutingAssembly(t)
	s := a.Service
	// Completing or unpinning a card does not remove the original task record.
	s.observeTasks(nil)
	var terminal string
	s.taskWindows = &taskControllerStub{click: func(_ context.Context, id string) error { terminal = id; return nil }}
	if err := s.OpenTaskTerminal("peer"); err != nil || *viewed != 1 {
		t.Fatalf("hidden remote card blocked history: %v, viewed=%d", err, *viewed)
	}
	if err := s.OpenTaskTerminal("local-caelis"); err != nil || terminal != "local-caelis" {
		t.Fatalf("hidden local card lost original terminal: %v, terminal=%s", err, terminal)
	}
	for _, id := range []string{"foreign", "stale"} {
		if err := s.OpenTaskTerminal(id); err == nil {
			t.Fatalf("%s bypassed original task ownership", id)
		}
	}
	s.shutdown()
	if err := s.OpenTaskTerminal("peer"); err == nil || *viewed != 1 {
		t.Fatal("stopped surface opened history")
	}
}

func TestWorkerTerminalDiscoveryAndSelectionStayOnOriginalLocalTask(t *testing.T) {
	assembly, viewed := workerRoutingAssembly(t)
	s := assembly.Service
	probes := 0
	s.terminalChoices = func() []taskterminal.Choice {
		probes++
		return []taskterminal.Choice{
			{ID: "system", Available: true},
			{ID: "terminal", Name: "Terminal", Available: true},
			{ID: "ghostty", Name: "Ghostty", Available: false},
		}
	}
	opened := [][2]string{}
	s.taskWindows = &taskControllerStub{choice: func(_ context.Context, id, app string) error {
		opened = append(opened, [2]string{id, app})
		return nil
	}}
	for _, id := range []string{"peer", "foreign"} {
		if _, err := s.WorkerTerminalChoices(id); err == nil {
			t.Fatal("foreign terminal discovery accepted", id)
		}
		if err := s.OpenWorkerTerminal(t.Context(), id, "system"); err == nil {
			t.Fatal("foreign terminal selection accepted", id)
		}
	}
	if probes != 0 || len(opened) != 0 || *viewed != 0 {
		t.Fatal("nonlocal target reached terminal discovery or dispatch")
	}
	choices, err := s.WorkerTerminalChoices("local-codex")
	if err != nil || len(choices) != 1 || choices[0].ID != "terminal" || probes != 1 {
		t.Fatal(choices, err, probes)
	}
	if err := s.OpenWorkerTerminal(t.Context(), "local-codex", "system"); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenWorkerTerminal(t.Context(), "local-caelis", "terminal"); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenWorkerTerminal(t.Context(), "local-codex", "ghostty"); err == nil {
		t.Fatal("disappeared terminal dispatched")
	}
	if !slices.Equal(opened, [][2]string{{"local-codex", "system"}, {"local-caelis", "terminal"}}) || *viewed != 0 {
		t.Fatal("terminal selection changed the original task route", opened, *viewed)
	}
}
