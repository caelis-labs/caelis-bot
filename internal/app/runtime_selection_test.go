package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Open is expected once for the initial provider. No selection may bind or connect it.
type catalogProbeEngine struct {
	*switchEngine
	binds, connects atomic.Int32
}

func (e *catalogProbeEngine) ConfigureBotTools(tools *api.ToolConnection) error {
	e.binds.Add(1)
	return e.switchEngine.ConfigureBotTools(tools)
}

func (e *catalogProbeEngine) Connect(ctx context.Context) error {
	e.connects.Add(1)
	return e.switchEngine.Connect(ctx)
}

func TestMissingRuntimeCatalogDoesNotSelectOrExposeModels(t *testing.T) {
	watchCatalogHost(t)
	const model = "previous-model"
	for _, tc := range []struct {
		runtime   string
		catalog   api.SetupState
		blockCode string
	}{
		{"codex", api.SetupState{State: "missing"}, "worker_model_unavailable"},
		{"caelis", api.SetupState{State: "missing"}, "worker_model_unavailable"},
		{
			runtime: "codex",
			catalog: api.SetupState{
				State: "unavailable",
				Models: []api.SetupChoice{{
					Value:      model,
					Parameters: &api.ModelOption{Model: model},
				}},
			},
			blockCode: "worker_catalog_unavailable",
		},
	} {
		t.Run(tc.runtime+"/"+tc.catalog.State, func(t *testing.T) {
			root := t.TempDir()
			engine := &catalogProbeEngine{switchEngine: &switchEngine{testEngine: newTestEngine(), id: "codex"}}
			var opens atomic.Int32
			// Complete selection diagnostics before TempDir cleanup can remove their directory.
			// The product's asynchronous logger intentionally does not join writes on Close.
			a, err := newApplication(root, Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}, func(id string) (providerFactory, error) {
				return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) {
					if opens.Add(1) != 1 || id != "codex" {
						return nil, errors.New("unexpected runtime open")
					}
					return engine, nil
				}}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				a.Close()
				if opens.Load() != 1 || engine.connects.Load() != 0 || a.started || engine.binds.Load() != 0 {
					t.Errorf("unexpected runtime lifecycle: opens=%d binds=%d connects=%d started=%v", opens.Load(), engine.binds.Load(), engine.connects.Load(), a.started)
				}
			}()

			profile := api.RuntimeSettings{Runtime: tc.runtime, CLIPath: filepath.Join(t.TempDir(), "missing-runtime")}
			if err := a.setup.saveProfile(profile); err != nil {
				t.Fatal(err)
			}
			// A missing executable can still use the host's running Codex server.
			// Supply the catalog result at discovery, before either product entry point uses it.
			adapter := a.setup.catalogAdapters[tc.runtime]
			adapter.inspect = func(_ context.Context, got api.RuntimeSettings) (api.SetupState, error) {
				if got != profile {
					t.Fatalf("catalog inspected profile %+v, want %+v", got, profile)
				}
				return tc.catalog, nil
			}
			a.setup.catalogAdapters[tc.runtime] = adapter

			models, err := a.setup.SetupModels(t.Context(), tc.runtime)
			if err != nil || len(models) != 0 || a.HasRuntimeChoice() {
				t.Fatalf("catalog inspection returned %d models, selected runtime=%v, err=%v", len(models), a.HasRuntimeChoice(), err)
			}

			err = a.setup.SaveSelectedModel(t.Context(), "conversation", tc.runtime, api.WorkExecutionSettings{Model: model})
			var blocked *api.SetupBlockedError
			if !errors.As(err, &blocked) || blocked.Code != tc.blockCode {
				t.Fatalf("model selection returned %v, want %s", err, tc.blockCode)
			}
			if a.HasRuntimeChoice() {
				t.Fatal("blocked model selection changed the resident runtime")
			}
			if _, err := os.Stat(filepath.Join(a.root, "runtime.json")); !os.IsNotExist(err) {
				t.Fatalf("runtime selection file should be absent, stat returned %v", err)
			}
		})
	}
}

func TestWorkerModelSelectionCommitsAtomicallyFromCatalog(t *testing.T) {
	root := t.TempDir()
	original := &workerFixture{runtime: "codex", states: map[string]api.WorkState{"old": {Task: api.Task{ID: "old"}}}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": original})
	pool.routes["old"] = "codex"
	pool.catalogModels = func(context.Context, string) ([]api.ModelOption, error) {
		return []api.ModelOption{{Model: "caelis-model"}}, nil
	}
	pool.open = func(string) (retainedWorker, error) { t.Fatal("selection opened an execution owner"); return nil, nil }
	value := api.WorkExecutionSettings{Model: "caelis-model"}
	if err := os.Mkdir(pool.path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := pool.saveSelectedModel(t.Context(), "caelis", value); err == nil {
		t.Fatal("failed save accepted")
	}
	if pool.defaultRuntime != "codex" {
		t.Fatal("failed save changed default")
	}
	if err := os.Remove(pool.path); err != nil {
		t.Fatal(err)
	}
	if err := pool.saveSelectedModel(t.Context(), "caelis", value); err != nil {
		t.Fatal(err)
	}
	reopened := workPool(root, "codex", nil)
	if err := reopened.loadSettings(); err != nil {
		t.Fatal(err)
	}
	value.Profile = api.WorkerProfileID("caelis", value.Model)
	selection, err := reopened.LocalWorkerSelection()
	if err != nil || selection.Runtime != "caelis" || selection.Work != value {
		t.Fatal("offline read lost saved parameters", selection, err)
	}
	if _, err := pool.ReadWork(t.Context(), "old"); err != nil {
		t.Fatal("old work lost its owner", err)
	}
}

func TestWorkerSelectionReadPreservesOfflineSavedChoice(t *testing.T) {
	root := t.TempDir()
	pool := workPool(root, "codex", map[string]*workerFixture{})
	pool.open = func(string) (retainedWorker, error) { t.Fatal("read attempted to open runtime"); return nil, nil }
	dir, _ := providerDirectory(root, "codex")
	value := api.WorkExecutionSettings{Model: "saved-model", Effort: "high"}
	if err := localstate.Write(filepath.Join(dir, "work-execution.json"), value); err != nil {
		t.Fatal(err)
	}
	got, err := pool.LocalWorkerSelection()
	value.Profile = api.WorkerProfileID("codex", value.Model)
	if err != nil || got.Runtime != "codex" || got.Work != value {
		t.Fatal(got, err)
	}
}

type followingWorkerFixture struct {
	*workerFixture
	execution  *api.WorkExecutionSettings
	current    api.WorkExecutionSettings
	currentErr error
}

func (w *followingWorkerFixture) ConversationExecution(context.Context) (api.WorkExecutionSettings, error) {
	return w.current, w.currentErr
}
func (w *followingWorkerFixture) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	w.execution = in.ExecutionOverride
	return w.workerFixture.StartWork(ctx, in)
}
func TestWorkerFollowConversationUsesCurrentModelAndKeepsOldRoutes(t *testing.T) {
	root := t.TempDir()
	original := &workerFixture{runtime: "codex", states: map[string]api.WorkState{"old": {Task: api.Task{ID: "old"}}}}
	next := &followingWorkerFixture{workerFixture: &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": original})
	if err := pool.SelectFirstRuntime("conversation"); err != nil {
		t.Fatal(err)
	}
	pool.routes["old"] = "codex"
	pool.owners["codex"] = original
	pool.active, pool.resident = "caelis", next
	pool.catalogModels = func(ctx context.Context, _ string) ([]api.ModelOption, error) { return next.Models(ctx) }
	dir, _ := providerDirectory(root, "caelis")
	for i, model := range []string{"first-model", "changed-model"} {
		prefs := api.ExecutionSettings{Model: model, Effort: "medium"}
		next.current = api.WorkModel(prefs)
		if err := localstate.Write(filepath.Join(dir, "execution.json"), prefs); err != nil {
			t.Fatal(err)
		}
		id := []string{"new-one", "new-two"}[i]
		if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: id}); err != nil {
			t.Fatal(err)
		}
		if next.execution == nil || next.execution.Model != model || next.execution.Effort != "medium" || pool.routes[id] != "caelis" {
			t.Fatal("did not follow conversation", next.execution, pool.routes)
		}
	}
	if _, err := pool.ReadWork(t.Context(), "old"); err != nil {
		t.Fatal(err)
	}
	selected, err := pool.LocalWorkerSelection()
	if err != nil || selected.Runtime != "conversation" || selected.Work.Model != "" {
		t.Fatal(selected, err)
	}
	pool.defaultRuntime = "caelis"
	if err := localstate.Write(filepath.Join(dir, "work-execution.json"), api.WorkExecutionSettings{Model: "caelis-model"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: "explicit"}); err != nil {
		t.Fatal(err)
	}
	if next.execution == nil || next.execution.Model != "caelis-model" {
		t.Fatal("explicit worker choice was overridden")
	}
}

func TestWorkerFollowConversationResolvesUnsavedDefault(t *testing.T) {
	for _, runtime := range []string{"codex", "caelis"} {
		t.Run(runtime, func(t *testing.T) {
			root := t.TempDir()
			worker := &followingWorkerFixture{workerFixture: &workerFixture{runtime: runtime, states: map[string]api.WorkState{}}, current: api.WorkExecutionSettings{Model: "native-default", Effort: "medium", ServiceTier: "priority"}}
			pool := workPool(root, runtime, map[string]*workerFixture{runtime: worker.workerFixture})
			pool.resident = worker
			if err := pool.SelectFirstRuntime("conversation"); err != nil {
				t.Fatal(err)
			}
			dir, _ := providerDirectory(root, runtime)
			if err := localstate.Write(filepath.Join(dir, "execution.json"), api.ExecutionSettings{}); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: "inherited"}); err != nil {
				t.Fatal(err)
			}
			if worker.execution == nil || *worker.execution != worker.current {
				t.Fatal(worker.execution)
			}
			worker.currentErr = errors.New("read failed")
			starts := worker.starts
			if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: "failed"}); err == nil || worker.starts != starts {
				t.Fatal("failed read started work", err)
			}
		})
	}
}

func TestSavedOptionalRuntimeStatusIgnoresUnrelatedSetupAdmission(t *testing.T) {
	a, err := New(t.TempDir(), Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	path := filepath.Join(t.TempDir(), "agy-absent")
	profile := api.RuntimeSettings{Runtime: "antigravity", CLIPath: path}
	if err := a.setup.saveProfile(profile); err != nil {
		t.Fatal(err)
	}
	directory, _ := providerDirectory(a.root, profile.Runtime)
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "execution.json"), []byte("invalid preference fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	a.setup.mu.Lock()
	state, err := a.Backend.InspectSavedSetup(ctx, profile.Runtime)
	a.setup.mu.Unlock()
	if err != nil || state.State != "missing" || state.Installation.Installed || state.Settings != profile {
		t.Fatalf("missing optional agent: state=%s installed=%v err=%v", state.State, state.Installation.Installed, err)
	}
	saved, err := a.setup.Profile(profile.Runtime)
	if err != nil || saved != profile {
		t.Fatal("status inspection changed the saved profile", err)
	}
}

func TestSaveSelectedModelSanitizesTransportFailure(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{Diagnostics: diagnosticlog.New(t.TempDir())})
	a.setup.catalogAdapters["caelis"] = catalogAdapter{
		inspect: func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
			return api.SetupState{}, errors.New("GET /private/config?api_key=secret: status 502")
		},
	}
	err := a.setup.SaveSelectedModel(t.Context(), "conversation", "caelis", api.WorkExecutionSettings{Model: "fixture"})
	if err == nil || strings.Contains(err.Error(), "secret") || err.Error() != "model_selection_unconfirmed" {
		t.Fatalf("unexpected public save error: %v", err)
	}
}
