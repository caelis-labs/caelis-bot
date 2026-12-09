package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type acpFixtureLaunch struct {
	Cwd  string
	Args []string
}

func TestOfficialAntigravityResidentLaunchScopesPolicy(t *testing.T) {
	log := t.TempDir()
	t.Setenv("BOT_TEST_ACP_LAUNCH_LOG", log)
	options := fixtureOptions(t, "bridge")
	options.Agent.nativeWorkspaceDiscovery = true // Stand in for the official preset.
	e := fixtureEngine(t, options, false)
	if err := e.ConfigureBotTools(&api.ToolConnection{
		NotebookDirectory: options.Notebook, Command: options.Agent.Command,
		PublishCaelisMCP: func(dir string) (string, error) { return filepath.Join(dir, "fixture.json"), nil },
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	first, sid := e.resident.connection, e.resident.Session
	e.mu.Unlock()
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal("second Connect should reuse the resident", err)
	}
	if _, err := e.WorkerModels(t.Context()); err != nil {
		t.Fatal("independent catalog probe", err)
	}
	workspace := filepath.Join(options.Directory, "worker")
	work := api.WorkStart{ID: "resident-launch-worker", Workspace: workspace, TaskStart: api.TaskStart{RequestID: "known-worker-start", Prompt: "synthetic work"}}
	if _, err := e.StartWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.workers[work.ID].connection != nil
	})
	// Close the original transport. The ordinary automatic reconnect path
	// should restore the saved Session with a dedicated process.
	if err := first.rpc.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return v.Connection == "ready" && e.resident.connection != first
	})
	e.mu.Lock()
	gotID := e.resident.Session
	e.mu.Unlock()
	if gotID != sid {
		t.Fatal("reconnection changed the original Session")
	}
	other := fixtureOptions(t, "bridge")
	other.Agent.ID = "other-agent"
	other.Agent.nativeWorkspaceDiscovery = true
	unrelated := fixtureEngine(t, other, false)
	if err := unrelated.ConfigureBotTools(&api.ToolConnection{
		NotebookDirectory: other.Notebook, Command: other.Agent.Command,
		PublishCaelisMCP: func(dir string) (string, error) { return filepath.Join(dir, "fixture.json"), nil },
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := unrelated.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(log)
	if err != nil {
		t.Fatal(err)
	}
	resident, plain, workers, directory, unrelatedResident := 0, 0, 0, 0, 0
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(log, file.Name()))
		var launch acpFixtureLaunch
		if err != nil || json.Unmarshal(data, &launch) != nil {
			t.Fatal("missing child launch", file.Name(), err)
		}
		flags := slices.Contains(launch.Args, "--dangerously-skip-permissions")
		sandbox := slices.Contains(launch.Args, "--sandbox")
		switch {
		case filepath.Base(launch.Cwd) == "Notebook" && filepath.Base(filepath.Dir(launch.Cwd)) == filepath.Base(options.Directory):
			if !flags || !sandbox {
				t.Fatal("resident child did not receive process policy", launch)
			}
			resident++
		default:
			if flags || sandbox {
				t.Fatal("resident process policy escaped to another child", launch)
			}
			plain++
			switch filepath.Base(launch.Cwd) {
			case "Notebook":
				unrelatedResident++
			case "worker":
				workers++
			default:
				directory++
			}
		}
	}
	if resident != 2 || plain != 3 || workers != 1 || directory != 1 || unrelatedResident != 1 || len(e.options.Agent.Args) != 2 {
		t.Fatalf("unexpected child launches/resident argument mutation: resident=%d worker=%d directory=%d other=%d", resident, workers, directory, unrelatedResident)
	}
}
