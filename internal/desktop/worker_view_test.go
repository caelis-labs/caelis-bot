package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

type assemblyWorkerTasks []api.Task

func (f assemblyWorkerTasks) ListTasks() []api.Task { return f }
func (assemblyWorkerTasks) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	return api.TaskConversation{}, errors.New("routing must not read history")
}
func (assemblyWorkerTasks) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	return api.WorkObservation{}, errors.New("routing must not observe a worker")
}

func workerRoutingAssembly(t *testing.T) (*productAssembly, *int) {
	t.Helper()
	root := t.TempDir()
	legacy := filepath.Join(root, "task-preferences.json")
	const previous = `{"terminal":"ghostty","customCommand":"legacy {script}","maxRunning":2,"revision":1}`
	if err := os.WriteFile(legacy, []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, err := os.ReadFile(legacy); err != nil || string(b) != previous {
			t.Fatal("legacy preferences changed", err)
		}
	})
	a, err := newProductAssembly(root, []string{"en"}, func(*Service, *diagnosticlog.Logger) app.Host { return app.Host{} })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Core.Close() })
	s := a.Service
	s.needsSetup = func() bool { return false }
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

func TestDesktopWorkbenchRoutesOriginalTask(t *testing.T) {
	a, legacy := workerRoutingAssembly(t)
	s := a.Service
	var opened []string
	s.openWorkerHistory = func(id string, toggle bool) { opened = append(opened, workerHistorySection(id, toggle)) }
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
	s.observeTasks(nil)
	if err := s.OpenWorkerTask("local-caelis"); err != nil || opened[len(opened)-1] != "worker:local-caelis" {
		t.Fatal("completed task must remain readable after dock removal", err)
	}
	s.shutdown()
	if s.OpenWorkerTask("peer") == nil {
		t.Fatal("stopped host opened a task")
	}
}
