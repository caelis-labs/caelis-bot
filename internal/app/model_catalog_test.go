package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	started, err := os.OpenFile(path+".starts", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = started.WriteString("start\n")
	_ = started.Close()
	if err != nil {
		return err
	}
	scanner, writer := bufio.NewScanner(input), json.NewEncoder(output)
	var models []map[string]string
	current := "original"
	modelSpecificEffort, alternateEffort := false, false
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
				if address, ok := strings.CutPrefix(string(data), "block "); ok {
					conn, err := net.Dial("tcp", address)
					if err != nil {
						return err
					}
					_, err = io.ReadFull(conn, make([]byte, 1))
					_ = conn.Close()
					if err != nil {
						return err
					}
					data = []byte("fixture-model")
				}
				if string(data) == "offline" {
					return errors.New("transient fixture failure")
				}
				models = nil
				list := string(data)
				if names, ok := strings.CutPrefix(list, "model-effort "); ok {
					list, modelSpecificEffort = names, true
				}
				if names, ok := strings.CutPrefix(list, "model-effort-alternate "); ok {
					list, modelSpecificEffort, alternateEffort = names, true, true
				}
				for _, id := range strings.Fields(list) {
					models = append(models, map[string]string{"value": id, "name": id})
				}
			} else {
				current = request.Params.Value
				if current == "alternate" {
					address, err := os.ReadFile(path + ".hold-config")
					if err != nil && !os.IsNotExist(err) {
						return err
					}
					if err == nil {
						conn, err := net.Dial("tcp", string(address))
						if err != nil {
							return err
						}
						_, err = io.ReadFull(conn, make([]byte, 1))
						_ = conn.Close()
						if err != nil {
							return err
						}
					}
				}
			}
			options := []map[string]any{{"id": "model", "category": "model", "type": "select", "name": "Model", "currentValue": current, "options": models}}
			if modelSpecificEffort && current == "original" {
				options = append(options, map[string]any{"id": "reasoning", "category": "thought_level", "type": "select", "name": "Reasoning", "currentValue": "high", "options": []map[string]string{{"value": "high", "name": "High"}}})
			}
			if alternateEffort && current == "alternate" {
				options = append(options, map[string]any{"id": "reasoning", "category": "thought_level", "type": "select", "name": "Reasoning", "currentValue": "low", "options": []map[string]string{{"value": "low", "name": "Low"}}})
			}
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
	adapter := setup.catalogAdapters[runtime]
	inspect := func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
		choices := make([]api.SetupChoice, 0, len(models))
		for _, m := range models {
			m.Profile = api.WorkerProfileID(runtime, m.Model)
			choices = append(choices, api.SetupChoice{Value: m.Model, Label: m.Name, Parameters: &m})
		}
		return api.SetupState{Settings: p, State: "ready", ResidentACP: true, Models: choices}, nil
	}
	if adapter.identity == nil {
		adapter.inspect = inspect
		setup.catalogAdapters[runtime] = adapter
		return
	}
	waitSignal(t, setup.catalogs.Refresh(runtime, adapter.key(p), true, time.Second, func(ctx context.Context) (api.SetupState, error) { return inspect(ctx, p) }))
}

func configureCatalogFixture(t *testing.T, a *Application, id, contents string, account func() string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "models")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if account == nil {
		account = func() string { return "synthetic-account" }
	}
	if err := backend.SaveRuntimeProfile(a.root, api.RuntimeSettings{Runtime: id, CLIPath: exe}); err != nil {
		t.Fatal(err)
	}
	a.setup.catalogAdapters[id] = a.setup.acpCatalogAdapter(id, func(string) acp.Agent {
		return acp.Agent{ID: id, Name: id, Command: exe, Args: []string{"--catalog-agent-fixture", path}, AccountIdentity: account}
	})
	return path
}

func catalogLaunches(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path + ".starts")
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "start\n")
}

func TestScopedCatalogQueriesShareProtocolPolicy(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	ctx, stop := context.WithTimeout(t.Context(), 25*time.Second)
	defer stop()
	left, right, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	gate := release
	var native [2]atomic.Int32
	for i, id := range []string{"caelis", "codex"} {
		adapter := a.setup.catalogAdapters[id]
		adapter.inspect = func(ctx context.Context, _ api.RuntimeSettings) (api.SetupState, error) {
			if native[i].Add(1) == 1 {
				if i == 0 {
					close(left)
				} else {
					close(right)
				}
				select {
				case <-gate:
				case <-ctx.Done():
					return api.SetupState{}, ctx.Err()
				}
			}
			model := api.ModelOption{Model: id + "-native"}
			return api.SetupState{State: "ready", Models: []api.SetupChoice{{Parameters: &model}}}, nil
		}
		a.setup.catalogAdapters[id] = adapter
	}
	var account atomic.Value
	account.Store("account-a")
	first := configureCatalogFixture(t, a, acp.Antigravity, "antigravity-model", nil)
	other := configureCatalogFixture(t, a, "virtual-acp", "original", func() string { return account.Load().(string) })
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}

	type result struct {
		value api.ModelProfileListing
		err   error
	}
	listed := make(chan result, 1)
	go func() {
		v, e := a.tasks.QueryWorkerModelProfiles(ctx, "", api.ModelProfileQuery{})
		listed <- result{v, e}
	}()
	waitSignal(t, left)
	waitSignal(t, right) // Both native probes have entered while each is still held.
	close(release)
	release = nil
	initial := <-listed
	if initial.err != nil || len(initial.value.Profiles) != 4 || len(initial.value.Sources) != 4 {
		t.Fatal(initial)
	}
	for _, source := range initial.value.Sources {
		if (source.Source == acp.Antigravity || source.Source == "virtual-acp") && source.Status != "ready" {
			t.Fatal(initial)
		}
	}
	state, err := a.setup.InspectSaved(ctx, acp.Antigravity)
	if err != nil || state.CatalogUpdatedAt == "" || state.Models[0].Value != "antigravity-model" {
		t.Fatal(state, err)
	}
	q := api.ModelProfileQuery{Source: "virtual-acp"}
	var concurrent sync.WaitGroup
	for range 8 {
		concurrent.Go(func() {
			v, e := a.tasks.QueryWorkerModelProfiles(ctx, "", q)
			if e != nil || len(v.Profiles) != 1 || v.Profiles[0].Model.Model != "original" || len(v.Sources) != 1 || v.Sources[0].UpdatedAt == "" {
				t.Error(v, e)
			}
		})
	}
	concurrent.Wait()
	if catalogLaunches(t, other) != 1 || catalogLaunches(t, first) != 1 {
		t.Fatal("cold reads did not coalesce or crossed sources")
	}
	arguments := json.RawMessage(`{"request":{"type":"list","source":"virtual-acp"}}`)
	tool := a.companion.CallTool(ctx, "models", arguments)
	data, _ := json.Marshal(tool.StructuredContent)
	var returned struct {
		Data    []api.ModelProfile
		Sources []api.ModelProfileSource
	}
	if err := json.Unmarshal(data, &returned); err != nil || tool.IsError || len(returned.Data) != 1 || len(returned.Sources) != 1 ||
		returned.Data[0].Harness != "virtual-acp" || returned.Sources[0].Count != 1 || returned.Sources[0].UpdatedAt == "" {
		t.Fatalf("models list lost the legacy data list or the source metadata: %s (%v)", data, err)
	}
	blocked := a.companion.CallTool(ctx, "models", json.RawMessage(`{"request":{"type":"list","refresh":true}}`))
	if !blocked.IsError {
		t.Fatal("models list accepted global refresh")
	}
	v, err := a.tasks.QueryWorkerModelProfiles(ctx, "", q)
	before := v.Sources[0].UpdatedAt
	if err != nil || before == "" {
		t.Fatal(v, err)
	}
	if err := os.WriteFile(other, []byte("offline"), 0600); err != nil {
		t.Fatal(err)
	}
	q.Refresh = true
	stale, err := a.tasks.QueryWorkerModelProfiles(ctx, "", q)
	if err != nil || len(stale.Profiles) != 1 || stale.Profiles[0].Model.Model != "original" || !stale.Sources[0].Stale || stale.Sources[0].UpdatedAt != before {
		t.Fatal(stale, err)
	}
	account.Store("account-b")
	q.Refresh = false
	v, err = a.tasks.QueryWorkerModelProfiles(ctx, "", q)
	if err != nil || len(v.Profiles) != 0 || v.Sources[0].UpdatedAt != "" {
		t.Fatal("old account snapshot leaked", v, err)
	}
	account.Store("account-a")
	state, err = a.setup.InspectSaved(ctx, "virtual-acp")
	if err != nil || state.CatalogUpdatedAt != before || state.Models[0].Value != "original" {
		t.Fatal(state, err)
	}
	if _, err := a.tasks.QueryWorkerModelProfiles(ctx, "", api.ModelProfileQuery{Refresh: true}); err == nil {
		t.Fatal("accepted global refresh")
	}
	if catalogLaunches(t, other) != 3 || catalogLaunches(t, first) != 1 {
		t.Fatal("unrelated sources were refreshed")
	}
	// The old watcher would schedule another scan at its five-second tick.
	select {
	case <-time.After(5200 * time.Millisecond):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if catalogLaunches(t, other) != 3 || catalogLaunches(t, first) != 1 || native[0].Load() != 1 || native[1].Load() != 1 {
		t.Fatal("idle coordinator launched discovery")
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

func TestExplicitSetupRecheckRecoversFailedACPSource(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	path := configureCatalogFixture(t, a, acp.Antigravity, "offline", nil)
	other := configureCatalogFixture(t, a, "virtual-acp", "other", nil)
	p, err := a.setup.Profile(acp.Antigravity)
	if err != nil {
		t.Fatal(err)
	}
	state, err := a.setup.Inspect(t.Context(), p)
	if err != nil || state.State != "unavailable" || catalogLaunches(t, path) != 1 {
		t.Fatalf("failed first discovery: %s %v", state.State, err)
	}
	if err := os.WriteFile(path, []byte("recovered-model"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err = a.setup.Inspect(t.Context(), p)
	if err != nil || state.State != "unavailable" || catalogLaunches(t, path) != 1 {
		t.Fatalf("passive read started a new discovery: %s %v", state.State, err)
	}
	state, err = a.setup.Apply(t.Context(), api.SetupRequest{Settings: p, Action: "detect"})
	if err != nil || state.State != "ready" || len(state.Models) != 1 || state.Models[0].Value != "recovered-model" ||
		catalogLaunches(t, path) != 2 || catalogLaunches(t, other) != 0 {
		t.Fatalf("active recheck did not recover only its source: %s %v probes=%d", state.State, err, catalogLaunches(t, path))
	}
}

func TestACPWorkerSaveChecksEffortAfterModelSwitch(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	path := configureCatalogFixture(t, a, acp.Antigravity, "model-effort original alternate", nil)
	ctx := t.Context()
	original := api.WorkExecutionSettings{Model: "original", Effort: "high", Profile: api.WorkerProfileID(acp.Antigravity, "original")}
	if err := a.Backend.SaveSelectedModel(ctx, "work", acp.Antigravity, original); err != nil {
		t.Fatal(err)
	}
	want := api.WorkExecutionSettings{Model: "alternate", Effort: "high"}
	err := a.Backend.SaveSelectedModel(ctx, "work", acp.Antigravity, want)
	var blocked *api.SetupBlockedError
	got, readErr := a.Backend.LocalWorkerSelection()
	if !errors.As(err, &blocked) || readErr != nil || got.Work != original {
		t.Fatalf("unsupported combination persisted: save=%v read=%v selection=%+v", err, readErr, got.Work)
	}
	if catalogLaunches(t, path) != 3 { // One catalog and a disposable validation session per confirmation.
		t.Fatalf("wrong discovery/validation count: %d", catalogLaunches(t, path))
	}
	want.Effort = ""
	if err := a.Backend.SaveSelectedModel(ctx, "work", acp.Antigravity, want); err != nil {
		t.Fatal(err)
	}
	got, err = a.Backend.LocalWorkerSelection()
	if err != nil || got.Work.Model != want.Model || got.Work.Effort != "" {
		t.Fatalf("valid selection did not persist atomically: %+v %v", got.Work, err)
	}
}

func TestTaskProfilesExposeModelSpecificEfforts(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	defer a.Close()
	path := configureCatalogFixture(t, a, acp.Antigravity, "model-effort-alternate original alternate", nil)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	tool := a.companion.CallTool(t.Context(), "models", json.RawMessage(`{"request":{"type":"list","source":"antigravity"}}`))
	raw, _ := json.Marshal(tool.StructuredContent)
	var result struct{ Data []api.ModelProfile }
	if err := json.Unmarshal(raw, &result); err != nil || tool.IsError || len(result.Data) != 2 || catalogLaunches(t, path) != 1 {
		t.Fatal(string(raw), err)
	}
	for _, p := range result.Data {
		want := map[string]string{"original": "high", "alternate": "low"}[p.Model.Model]
		if want == "" || p.Model.Default != (p.Model.Model == "original") || p.Model.DefaultEffort != want || strings.Join(p.Model.Efforts, ",") != want {
			t.Fatal(p)
		}
	}
}

func TestACPPairingChecksSavedNonDefaultModelCapabilities(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	configureCatalogFixture(t, a, acp.Antigravity, "model-effort-alternate original alternate", nil)
	if err := a.Backend.SaveSelectedModel(t.Context(), "work", acp.Antigravity, api.WorkExecutionSettings{Model: "alternate", Effort: "low"}); err != nil {
		t.Fatal("Agent did not accept the saved choice", err)
	}
	if err := a.localWork.workerReadiness(t.Context()); err != nil {
		t.Fatalf("pairing refused the saved ACP model and validated effort: %v", err)
	}
}

func TestColdOverviewDiscoversDirectModels(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	for _, id := range []string{"caelis", "codex"} {
		seedCatalog(t, a.setup, id, []api.ModelOption{{Model: id + "-model"}})
	}
	path := configureCatalogFixture(t, a, acp.Antigravity, "gemini-4-neon", nil)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		start := time.Now()
		tool := a.companion.CallTool(t.Context(), "models", json.RawMessage(`{"request":{"type":"list"}}`))
		t.Logf("list %d took %s, total ACP launches %d", i+1, time.Since(start), catalogLaunches(t, path))
		data, _ := json.Marshal(tool.StructuredContent)
		var result struct {
			Data    []api.ModelProfile
			Sources []api.ModelProfileSource
		}
		if err := json.Unmarshal(data, &result); err != nil || tool.IsError || len(result.Data) != 3 || result.Data[0].Model.Model != "gemini-4-neon" || catalogLaunches(t, path) != 1 {
			t.Fatalf("models=%d sources=%+v discovery=%d err=%v", len(result.Data), result.Sources, catalogLaunches(t, path), err)
		}
	}
}

func TestWarmModelsAndBoundedColdJoin(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	s := a.setup
	gate, entered := make(chan struct{}), make(chan struct{})
	var slow, fast, quota atomic.Int32
	s.catalogAdapters = map[string]catalogAdapter{
		"caelis": {name: "Caelis", inspect: func(ctx context.Context, _ api.RuntimeSettings) (api.SetupState, error) {
			if slow.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-gate:
			case <-ctx.Done():
				return api.SetupState{}, ctx.Err()
			}
			return api.SetupState{State: "ready", Models: []api.SetupChoice{{Parameters: &api.ModelOption{Model: "c"}}}}, nil
		}},
		"codex": {name: "Codex", inspect: func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
			fast.Add(1)
			return api.SetupState{State: "ready", AccountType: "chatgpt", Models: []api.SetupChoice{{Parameters: &api.ModelOption{Model: "x"}}}}, nil
		}, quotaIdentity: func(api.RuntimeSettings) string { return "A" }, quotaTimeout: time.Second, quota: func(context.Context, api.RuntimeSettings) (*api.ModelSourceQuota, error) {
			quota.Add(1)
			return &api.ModelSourceQuota{Source: "codex", Credits: &api.QuotaCredits{Balance: "0"}}, nil
		}},
	}
	warmed := make(chan struct{})
	go func() { s.warmModels(t.Context()); close(warmed) }()
	waitSignal(t, entered)
	got, err := s.queryModelProfiles(t.Context(), api.ModelProfileQuery{})
	if err != nil || len(got.Profiles) != 1 || got.Profiles[0].Model.Model != "x" || len(got.Sources) != 2 || got.Sources[0].Status != "catalog_pending" || !got.Sources[0].Refreshing || got.Sources[1].Quota == nil {
		t.Fatal(got, err)
	}
	close(gate)
	waitSignal(t, warmed)
	for range 4 {
		got, err = s.queryModelProfiles(t.Context(), api.ModelProfileQuery{})
		if err != nil || len(got.Profiles) != 2 || got.Sources[0].Refreshing {
			t.Fatal(got, err)
		}
		if v, e := s.InspectSaved(t.Context(), "codex"); e != nil || v.State != "ready" {
			t.Fatal(v, e)
		}
		if q, e := s.ModelSourceQuota(t.Context(), "codex"); e != nil || q.Credits == nil {
			t.Fatal(q, e)
		}
	}
	if slow.Load() != 1 || fast.Load() != 1 || quota.Load() != 1 {
		t.Fatal("duplicate observations", slow.Load(), fast.Load(), quota.Load())
	}
}
