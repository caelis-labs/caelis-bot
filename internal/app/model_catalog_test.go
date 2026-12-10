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
	"github.com/caelis-labs/caelis-bot/internal/modelcatalog"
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

func TestBotDiscoversNewAntigravityProfileWithoutSettings(t *testing.T) {
	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, _ := fixtureApp(t, resident, Host{})
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	a.setup.catalogs.Clock = func() time.Time { return time.Unix(0, clock.Load()) }
	// Isolate the other catalogs and avoid touching an installed Codex or Caelis.
	a.localWork.codexModels = func(context.Context) ([]api.ModelOption, error) { return nil, errors.New("no Codex fixture") }
	a.localWork.open = func(original func(string) (retainedWorker, error)) func(string) (retainedWorker, error) {
		return func(id string) (retainedWorker, error) {
			if id == acp.Antigravity {
				return original(id)
			}
			return nil, errors.New("fixture has one Worker runtime")
		}
	}(a.localWork.open)
	path := filepath.Join(t.TempDir(), "models")
	t.Setenv("BOT_TEST_ACP_CATALOG", path)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.setup.saveProfile(api.RuntimeSettings{Runtime: acp.Antigravity, CLIPath: binary}); err != nil {
		t.Fatal(err)
	}
	write := func(models string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(models), 0600); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		t.Helper()
		b, err := os.ReadFile(path + ".launches")
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "session\n")
	}
	write("original")
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 0 {
		t.Fatalf("startup launched %d catalog sessions", got)
	}
	ctx := t.Context()
	read := func() []api.ModelProfile {
		t.Helper()
		result := a.companion.CallTool(ctx, "bot_tasks", json.RawMessage(`{"request":{"type":"profiles"}}`))
		var reply struct{ Data []api.ModelProfile }
		body, _ := json.Marshal(result.StructuredContent)
		if err := json.Unmarshal(body, &reply); err != nil || result.IsError {
			t.Fatalf("bot_tools catalog failed: %s, %v", body, err)
		}
		return reply.Data
	}
	has := func(options []api.ModelProfile, model string) bool {
		return slices.ContainsFunc(options, func(p api.ModelProfile) bool { return p.Harness == acp.Antigravity && p.Model.Model == model })
	}
	if !has(read(), "original") || !has(read(), "original") || count() != 1 {
		t.Fatalf("cold/warm catalog did not share a single ACP probe: %d", count())
	}
	write("original neon")
	clock.Add(int64(modelcatalog.Lifetime))
	if !has(read(), "neon") || count() != 2 {
		t.Fatal("Bot discovery did not re-observe the expired ACP catalog")
	}
	write("original neon ozone")
	profile := api.WorkerProfileID(acp.Antigravity, "ozone")
	request, _ := json.Marshal(map[string]string{"prompt": "synthetic response only", "profile": profile})
	result := a.companion.CallTool(api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "fixture", CallID: "catalog-new-model", Session: "fixture-session", Turn: "fixture-turn", TurnKey: "fixture-turn"}), "bot_delegate", request)
	body, _ := json.Marshal(result.StructuredContent)
	if result.IsError || !strings.Contains(string(body), `"model":"ozone"`) || count() != 4 {
		t.Fatalf("delegation did not refresh and bind the explicitly selected model: %s, ACP sessions: %d", body, count())
	}
	write("offline")
	clock.Add(int64(modelcatalog.Lifetime))
	if !has(read(), "ozone") || count() != 5 {
		t.Fatal("failed ACP refresh lost the last discovered model")
	}
	if _, _, err := a.localWork.ResolveWorkerProfile(ctx, api.WorkerProfileID(acp.Antigravity, "missing")); err == nil {
		t.Fatal("unavailable explicit profile fell back to a different model")
	}
	write("original recovered")
	clock.Add(int64(6 * time.Second))
	if !has(read(), "recovered") || has(read(), "ozone") || count() != 6 {
		t.Fatal("Bot did not recover the ACP catalog after a transient failure")
	}
}

func TestOnboardingValidatesExplicitModelParametersBeforeSaving(t *testing.T) {
	a, _ := fixtureApp(t, newTestEngine(), Host{})
	path := filepath.Join(t.TempDir(), "models")
	if err := os.WriteFile(path, []byte("original alternate"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOT_TEST_ACP_CATALOG", path)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	profile := api.RuntimeSettings{Runtime: acp.Antigravity, CLIPath: binary}
	request := api.SetupRequest{Settings: profile, Action: "use-model", Model: "alternate"}
	dir, _ := providerDirectory(a.root, acp.Antigravity)
	prefs := filepath.Join(dir, "execution.json")
	request.Parameters = &api.WorkExecutionSettings{Model: "alternate", ServiceTier: "ultrafast"}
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
