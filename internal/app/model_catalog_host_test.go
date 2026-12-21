package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/hostfixture"
)

func startCatalogHost(t *testing.T, ctx context.Context) (string, api.RuntimeSettings, <-chan string) {
	t.Helper()
	binary := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY to a released CLI for isolated native Host acceptance")
	}
	fixture := hostfixture.New(t, binary, "store")
	fixture.IsolateRecoveryEnvironment(t)
	t.Setenv("CODEX_HOME", filepath.Join(fixture.Root, "codex"))
	p := api.RuntimeSettings{Runtime: "caelis", CLIPath: binary, CaelisStore: fixture.Path}
	process, err := fixture.StartForeground(ctx)
	if err != nil {
		t.Fatal(err)
	}
	detect := time.NewTicker(25 * time.Millisecond)
	defer detect.Stop()
	for {
		if _, _, err := caelis.Discover(p); err == nil {
			break
		}
		select {
		case <-process.Done():
			t.Fatal("isolated Caelis Host exited before advertising its endpoint", process.Wait(ctx))
		case <-ctx.Done():
			t.Fatal("isolated Caelis discovery", ctx.Err())
		case <-detect.C:
		}
	}
	calls := make(chan string, 8)
	modelService := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		var selector string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || json.Unmarshal(body["model"], &selector) != nil {
			http.Error(w, "invalid fixture payload", http.StatusBadRequest)
			return
		}
		select {
		case calls <- selector:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, responses := body["input"]; responses {
			fmt.Fprintf(w, `data: {"type":"response.output_text.delta","item_id":"fixture","output_index":0,"delta":%q}`+"\n\n", catalogReply)
			fmt.Fprintf(w, `data: {"type":"response.completed","response":{"model":%q,"status":"completed","output":[{"id":"fixture","type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}]}}`, selector, catalogReply)
		} else {
			fmt.Fprintf(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, catalogReply)
		}
		fmt.Fprint(w, "\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(modelService.Close)
	for _, model := range []string{"fixture-resident", "fixture-worker"} {
		if err := caelis.ApplySetup(ctx, api.SetupRequest{Settings: p, Action: "connect-model", Provider: "custom", BaseURL: modelService.URL + "/v1", Model: model, APIKey: "SYNTHETIC_ONLY"}); err != nil {
			t.Fatal(err)
		}
	}

	return filepath.Join(fixture.Root, "bot"), p, calls
}

const catalogReply = "isolated-worker-first-reply"

func TestCaelisSavedWorkerSelectionStartsNativeFirstTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	root, p, calls := startCatalogHost(t, ctx)
	if err := backend.SaveActiveRuntimeSettings(root, p); err != nil {
		t.Fatal(err)
	}
	a, err := New(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	models, err := a.setup.SetupModels(ctx, p.Runtime)
	i := slices.IndexFunc(models, func(model api.ModelOption) bool { return strings.Contains(model.Name, "fixture-worker") })
	if err != nil || i < 0 {
		t.Fatal("Caelis worker selector missing", models, err)
	}
	option := models[i]
	t.Logf("Caelis selector %s with %d effort choices", option.Model, len(option.Efforts))
	if len(option.Efforts) != 0 && !slices.Equal(option.Efforts, []string{"none"}) {
		t.Fatal("fixture should have no reasoning control", option)
	}
	seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: option.Model, Name: option.Name}})
	expected := api.WorkExecutionSettings{Model: option.Model, Profile: api.WorkerProfileID("caelis", option.Model), Effort: option.DefaultEffort}
	if err := a.Backend.SaveSelectedModel(ctx, "work", "caelis", expected); err != nil {
		t.Fatal(err)
	}
	invalid := expected
	invalid.Profile = api.WorkerProfileID("codex", expected.Model)
	if err := a.Backend.SaveSelectedModel(ctx, "work", "caelis", invalid); err == nil {
		t.Fatal("a same-named Codex profile was accepted as Caelis")
	}
	invalid = expected
	invalid.Effort = "high"
	if err := a.Backend.SaveSelectedModel(ctx, "work", "caelis", invalid); err == nil {
		t.Fatal("unsupported reasoning effort was accepted")
	}
	got, err := a.Backend.LocalWorkerSelection()
	if err != nil || got.Runtime != "caelis" || got.Work != expected {
		t.Fatal("failed selection changed the saved choice", got, err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if err := a.Backend.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	toolCtx := api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "caelis", CallID: "native-worker-catalog", CaelisMCP: true})
	result := a.companion.CallTool(toolCtx, "delegate", json.RawMessage(`{"prompt":"Reply with the fixture marker."}`))
	body, _ := json.Marshal(result.StructuredContent)
	var reply struct {
		Data struct {
			ID, RequestID, Outcome, Profile string
			Execution                       *api.WorkExecutionSettings
		}
	}
	err = json.Unmarshal(body, &reply)
	task := reply.Data
	if err != nil || result.IsError || task.Outcome != "accepted" || task.Profile != expected.Profile || task.Execution == nil || *task.Execution != expected {
		t.Fatalf("native readback or initial receipt: %s %v", body, err)
	}
	select {
	case model := <-calls:
		if model != "fixture-worker" {
			t.Fatalf("provider received %q", model)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	for {
		view, err := a.tasks.ReadTask(ctx, task.ID)
		if err == nil && view.Status == "completed" && strings.Contains(view.Result, catalogReply) {
			t.Logf("confirmed original start %s and first response on %s", task.ID, view.Execution.Model)
			return
		}
		if view.Status == "failed" {
			t.Fatalf("native Worker failed: %+v %v", view, err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("first Worker result did not arrive", view.Status, err, ctx.Err())
		}
	}
}

// The Caelis client, profile store, private Host and plugin manager are real.
// A local Codex stand-in keeps the switch independent of installed accounts.
func TestCaelisRetainedPluginSelectionAfterRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	root, p, calls := startCatalogHost(t, ctx)
	if err := backend.SaveActiveRuntimeSettings(root, p); err != nil {
		t.Fatal(err)
	}
	if err := backend.SaveRuntimeProfile(root, p); err != nil {
		t.Fatal(err)
	}
	open := func() *Application {
		t.Helper()
		a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
			if id != "codex" {
				return resolveProvider(id)
			}
			return providerFactory{ID: id, Open: func(c providerConfig) (api.Engine, error) { return newRoutingEngine(id, c), nil }}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := a.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := a.Start(); err != nil {
			t.Fatal(err)
		}
		if err := a.Backend.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		return a
	}
	check := func(a *Application, roots int) string {
		t.Helper()
		s := a.currentEngine().(*caelis.Session)
		for {
			snap := s.Snapshot()
			cfg, err := s.Configuration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if snap.CanSend && len(cfg.Profile.SkillRoots) == roots && slices.Equal(cfg.Profile.SkillRoots, a.pluginSelection().SkillRoots) && !s.BotPluginProjectionPending() {
				return cfg.SessionId
			}
			if _, err := s.WaitSnapshot(ctx, snap.Revision); err != nil {
				t.Fatalf("wanted %d roots, got %d, can send %t: %v", roots, len(cfg.Profile.SkillRoots), snap.CanSend, err)
			}
		}
	}
	a := open()
	sid := check(a, 0)
	if _, err := a.PluginAction(ctx, "markdown-work", "install"); err != nil {
		t.Fatal(err)
	}
	if check(a, 1) != sid {
		t.Fatal("install replaced conversation")
	}
	draft, err := a.Backend.SaveDraft(api.Draft{Text: "unsent Caelis draft"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.activateRuntime(ctx, api.RuntimeSettings{Runtime: "codex"}, false); err != nil {
		t.Fatal(err)
	}
	other, err := a.Backend.SaveDraft(api.Draft{Text: "unsent Codex draft"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.PluginAction(ctx, "markdown-work", "disable"); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}

	a = open()
	if d := a.Backend.Draft(); d.Text != other.Text || d.Revision != other.Revision {
		t.Fatal("Codex draft changed across restart")
	}
	if err := a.activateRuntime(ctx, p, false); err != nil {
		t.Fatal(err)
	}
	if check(a, 0) != sid {
		t.Fatal("plugin clear replaced conversation")
	}
	if d := a.Backend.Draft(); d.Text != draft.Text || d.Revision != draft.Revision {
		t.Fatal("Caelis draft changed across restart")
	}
	if len(calls) != 0 {
		t.Fatal("draft restoration invoked a model")
	}
	t.Log("retained Caelis Session, both unsent drafts and send readiness confirmed after explicit plugin removal")
}
