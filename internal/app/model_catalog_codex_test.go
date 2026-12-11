//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
)

func TestCodexDelegationAndFirstReplyWhileACPDiscoveryBlocked(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX_BINARY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX_BINARY to the native Codex CLI")
	}
	private, err := os.MkdirTemp("", "bot-cdx-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(private)
	home := filepath.Join(private, "codex")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", private)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(private, "config"))
	t.Setenv("CODEX_HOME", home)
	t.Setenv("CAELIS_CODEX_SOCKET", "")
	t.Setenv("OPENAI_API_KEY", "")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	models := make(chan string, 8)
	var calls atomic.Int32
	const marker = "isolated Codex first reply"
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if r.URL.Path != "/responses" || json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&body) != nil {
			http.Error(w, "unexpected synthetic provider request", http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		models <- body.Model
		id := fmt.Sprintf("reply-%d", n)
		item := map[string]any{"type": "message", "id": id + "-message", "role": "assistant", "status": "completed", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": marker, "annotations": []any{}}}}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(w, "data: %s\n\n", b) }
		emit(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}})
		emit(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		emit(map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
	}))
	defer provider.Close()
	config := fmt.Sprintf(`model = "fixture-default"
model_provider = "fixture"
[model_providers.fixture]
name = "Isolated test"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false
request_max_retries = 0
stream_max_retries = 0
`, provider.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	resident := &workerApprovalEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Connection: "ready"}}
	a, root := fixtureApp(t, resident, Host{})
	defer a.Close()
	discovery, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer discovery.Close()
	path := configureCatalogFixture(t, a, acp.Antigravity, "block "+discovery.Addr().String(), nil)
	var catalogQueries atomic.Int32
	native := a.setup.catalogAdapters["codex"]
	native.inspect = func(context.Context, api.RuntimeSettings) (api.SetupState, error) {
		catalogQueries.Add(1)
		return api.SetupState{}, fmt.Errorf("the Codex catalog must not be used by delegation")
	}
	a.setup.catalogAdapters["codex"] = native
	a.localWork.open = func(runtime string) (retainedWorker, error) {
		if runtime != "codex" {
			return nil, fmt.Errorf("unexpected Worker owner: %s", runtime)
		}
		return codex.NewWorkOwner(codex.SessionOptions{Binary: binary, Directory: filepath.Join(private, "work"), WorkRoot: filepath.Join(root, "Tasks"), StateFile: filepath.Join(private, "worker.json")})
	}
	a.localWork.mu.Lock()
	err = a.localWork.persistSelectionLocked("codex", map[string]api.WorkExecutionSettings{
		"codex": {Model: "fixture-saved", Effort: "medium", Profile: api.WorkerProfileID("codex", "fixture-saved")},
	})
	a.localWork.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	inspected := make(chan error, 1)
	go func() { _, err := a.setup.InspectSaved(ctx, acp.Antigravity); inspected <- err }()
	if err := discovery.SetDeadline(time.Now().Add(12 * time.Second)); err != nil {
		t.Fatal(err)
	}
	held, err := discovery.AcceptTCP()
	if err != nil {
		t.Fatal("ACP fixture never entered session/new", err)
	}
	defer held.Close()
	if catalogLaunches(t, path) != 1 {
		t.Fatal("isolated ACP probe was duplicated")
	}
	for i, model := range []string{"fixture-saved", "fixture-explicit"} {
		in := map[string]string{"prompt": "Return the fixture first reply."}
		if i == 1 {
			in["profile"] = api.WorkerProfileID("codex", model)
		}
		arguments, _ := json.Marshal(in)
		authorized := api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "fixture", CallID: fmt.Sprintf("blocked-catalog-%d", i), Session: "fixture", Turn: "fixture"})
		result := a.companion.CallTool(authorized, "bot_delegate", arguments)
		raw, _ := json.Marshal(result.StructuredContent)
		var receipt struct {
			Data struct {
				ID, RequestID string
				Execution     *api.WorkExecutionSettings
			}
		}
		if err := json.Unmarshal(raw, &receipt); err != nil || result.IsError || receipt.Data.ID == "" || receipt.Data.RequestID == "" || receipt.Data.Execution == nil || receipt.Data.Execution.Model != model {
			t.Fatalf("Codex declined exact Worker %s: %s (%v)", model, raw, err)
		}
		select {
		case sent := <-models:
			if sent != model {
				t.Fatalf("model service received %q, want %q", sent, model)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		tick := time.NewTicker(25 * time.Millisecond)
		for {
			task, err := a.tasks.ReadTask(ctx, receipt.Data.ID)
			if err == nil && task.Status == "completed" && strings.Contains(task.Result, marker) {
				break
			}
			if task.Status == "failed" {
				t.Fatalf("Codex first turn failed: %s", task.Result)
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("Codex first reply missing: %v, %v", task, err)
			}
		}
		tick.Stop()
		t.Logf("Codex first reply received for %s while the original ACP session/new remains blocked", model)
	}
	select {
	case err := <-inspected:
		t.Fatal("ACP discovery completed before Codex finished", err)
	default:
	}
	if catalogLaunches(t, path) != 1 || catalogQueries.Load() != 0 || calls.Load() != 2 {
		t.Fatal("delegation queried a catalog or replayed a model request")
	}
	if _, err := held.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-inspected:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	t.Log("zero ACP discovery calls and zero Codex directory calls attributable to the two delegations")
}
