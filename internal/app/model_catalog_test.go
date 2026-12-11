package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// This uses the installed-agent launch path, with a disposable executable
// speaking standard ACP over stdio. Each new session sees the fixture's model list.
func runCatalogAgentFixture(input io.Reader, output io.Writer, path string) error {
	scanner, writer := bufio.NewScanner(input), json.NewEncoder(output)
	var models []map[string]string
	current := "original"
	for scanner.Scan() {
		var request struct {
			ID     json.RawMessage
			Method string
			Params struct{ Value string }
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return err
		}
		if request.ID == nil {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": request.ID}
		switch request.Method {
		case "initialize":
			reply["result"] = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}}
		case "session/new", "session/set_config_option":
			if request.Method == "session/new" {
				log, err := os.OpenFile(path+".launches", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					return err
				}
				_, err = log.WriteString("session\n")
				_ = log.Close()
				if err != nil {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if string(data) == "offline" {
					return errors.New("transient fixture failure")
				}
				models = nil
				for _, id := range strings.Fields(string(data)) {
					models = append(models, map[string]string{"value": id, "name": id})
				}
			} else {
				current = request.Params.Value
			}
			options := []map[string]any{{"id": "model", "category": "model", "type": "select", "name": "Model", "currentValue": current, "options": models}}
			reply["result"] = map[string]any{"sessionId": "fixture", "configOptions": options}
		case "session/prompt":
			reply["result"] = map[string]string{"stopReason": "end_turn"}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "unsupported fixture method"}
		}
		if err := writer.Encode(reply); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func seedCatalog(t *testing.T, setup *runtimeSetup, runtime string, models []api.ModelOption) {
	t.Helper()
	p, err := setup.Profile(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ready := setup.catalogs.Refresh(runtime, catalogIdentity(p), true, time.Second, func(context.Context) (api.SetupState, error) {
		choices := make([]api.SetupChoice, 0, len(models))
		for _, m := range models {
			m.Profile = api.WorkerProfileID(runtime, m.Model)
			choices = append(choices, api.SetupChoice{Value: m.Model, Label: m.Name, Parameters: &m})
		}
		return api.SetupState{Settings: p, State: "ready", ResidentACP: true, Models: choices}, nil
	})
	waitSignal(t, ready)
}

func TestCatalogReadsDoNotWaitForBackgroundRefresh(t *testing.T) {
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, _ := fixtureApp(t, resident, Host{})
	var observed atomic.Int32
	a.setup.inspectCatalog = func(ctx context.Context, p api.RuntimeSettings) (api.SetupState, error) {
		observed.Add(1)
		id := "later"
		model := api.ModelOption{Model: id, Name: id}
		return api.SetupState{Settings: p, State: "ready", Models: []api.SetupChoice{{Value: id, Parameters: &model}}}, nil
	}
	seedCatalog(t, a.setup, "caelis", []api.ModelOption{{Model: "saved"}})
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := a.Backend.SaveSelectedModel(ctx, "work", "caelis", api.WorkExecutionSettings{Model: "saved"}); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	p, _ := a.setup.Profile("caelis")
	held := a.setup.catalogs.Refresh("caelis", catalogIdentity(p), true, 10*time.Second, func(ctx context.Context) (api.SetupState, error) {
		close(entered)
		select {
		case <-release:
			return api.SetupState{}, errors.New("isolated catalog transport loss")
		case <-ctx.Done():
			return api.SetupState{}, ctx.Err()
		}
	})
	waitSignal(t, entered)
	for range 3 {
		state, err := a.Backend.RefreshSavedSetup(ctx, "caelis")
		if err != nil || !state.CatalogRefreshing || len(state.Models) != 1 || state.Models[0].Value != "saved" || state.CatalogUpdatedAt == "" {
			t.Fatal("refresh did not return the retained snapshot immediately", state, err)
		}
	}
	profiles, err := a.localWork.WorkerModelProfiles(ctx, "")
	if err != nil || len(profiles) != 1 || profiles[0].Harness != "caelis" {
		t.Fatal(profiles, err)
	}
	runtime, err := a.localWork.BindWork(ctx, api.TaskStart{}, "isolated-worker", "")
	if err != nil || runtime != "caelis" || observed.Load() != 0 {
		t.Fatal("selection or binding probed a source", runtime, observed.Load(), err)
	}
	close(release)
	waitSignal(t, held)
	state, err := a.Backend.InspectSavedSetup(ctx, "caelis")
	if err != nil || !state.CatalogStale || state.CatalogRefreshing || state.Models[0].Value != "saved" {
		t.Fatal("failed refresh replaced the snapshot", state, err)
	}
	if _, err := a.Backend.InspectSavedSetup(ctx, "codex"); err != nil || observed.Load() != 0 {
		t.Fatal("a read launched another source", err)
	}
	waitSignal(t, a.setup.refreshCatalog(p, true))
	state, err = a.Backend.InspectSavedSetup(ctx, "caelis")
	if err != nil || state.CatalogStale || state.Models[0].Value != "later" || observed.Load() != 1 {
		t.Fatal("background refresh did not publish a new snapshot", state, observed.Load(), err)
	}
}

func TestBackgroundCatalogDiscoversNewAntigravityProfile(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	path := filepath.Join(t.TempDir(), "models")
	t.Setenv("BOT_TEST_ACP_CATALOG", path)
	t.Setenv("HOME", t.TempDir())
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := api.RuntimeSettings{Runtime: acp.Antigravity, CLIPath: binary}
	if err := a.setup.saveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor := func(model string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			models, err := a.setup.SetupModels(ctx, p.Runtime)
			if err == nil && slices.ContainsFunc(models, func(m api.ModelOption) bool { return m.Model == model }) {
				return
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("background catalog did not publish %s", model)
			}
		}
	}
	waitFor("original")
	if err := os.WriteFile(path, []byte("original neon"), 0600); err != nil {
		t.Fatal(err)
	}
	a.setup.invalidateModelCatalog(p.Runtime)
	waitFor("neon")
	if got, err := os.ReadFile(path + ".launches"); err != nil || strings.Count(string(got), "session\n") != 2 {
		t.Fatal("catalog reads launched extra sessions", string(got), err)
	}
	runtime, execution, err := a.localWork.ResolveWorkerProfile(t.Context(), api.WorkerProfileID(p.Runtime, "neon"))
	if err != nil || runtime != p.Runtime || execution.Model != "neon" {
		t.Fatal(runtime, execution, err)
	}
}

func TestOnboardingValidatesExplicitModelParametersBeforeSaving(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	seedCatalog(t, a.setup, acp.Antigravity, []api.ModelOption{{Model: "alternate"}})
	profile, _ := a.setup.Profile(acp.Antigravity)
	request := api.SetupRequest{Settings: profile, Action: "use-model", Model: "alternate", Parameters: &api.WorkExecutionSettings{Model: "alternate", ServiceTier: "ultrafast"}}
	dir, _ := providerDirectory(a.root, acp.Antigravity)
	prefs := filepath.Join(dir, "execution.json")
	if _, err := a.Backend.ApplySetup(t.Context(), request); err == nil {
		t.Fatal("unsupported speed was admitted through onboarding")
	}
	if _, err := os.Stat(prefs); !os.IsNotExist(err) {
		t.Fatal("rejected selection wrote preferences", err)
	}
	request.Parameters.ServiceTier = ""
	state, err := a.Backend.ApplySetup(t.Context(), request)
	if err != nil || state.SelectedExecution == nil || *state.SelectedExecution != *request.Parameters {
		t.Fatal("onboarding did not confirm its selection", state.SelectedExecution, err)
	}
	saved, err := backend.LoadExecutionSettings(prefs, api.ExecutionSettings{})
	if err != nil || api.WorkModel(saved) != *request.Parameters {
		t.Fatal("onboarding parameters were not persisted together", saved, err)
	}
}

func TestDelegateBeforeDispatchReportsColdOrMissingProfile(t *testing.T) {
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, _ := fixtureApp(t, resident, Host{})
	a.localWork.open = func(string) (retainedWorker, error) {
		t.Error("catalog refusal opened a native Worker")
		return nil, errors.New("unexpected native open")
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"worker_catalog_unavailable", "profile_unavailable"} {
		if reason == "profile_unavailable" {
			seedCatalog(t, a.setup, "caelis", []api.ModelOption{{Model: "available"}})
		}
		ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "fixture", CallID: reason, Session: "fixture", Turn: "fixture"})
		args, _ := json.Marshal(map[string]string{"prompt": "isolated fixture", "profile": api.WorkerProfileID("caelis", "unavailable")})
		result := a.companion.CallTool(ctx, "bot_delegate", args)
		data, _ := json.Marshal(result.StructuredContent)
		var reply struct {
			Outcome string
			Data    struct{ ID, RequestID string }
			Error   struct{ Code, Reason string }
		}
		err := json.Unmarshal(data, &reply)
		if err != nil || !result.IsError || reply.Outcome != "rejected" || reply.Data.ID != "" || reply.Data.RequestID == "" ||
			reply.Error.Code != "submission_rejected" || reply.Error.Reason != reason || len(a.tasks.ListTasks()) != 0 {
			t.Fatalf("invalid undispatched refusal for %s: %s, %v", reason, data, err)
		}
	}
}
