package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
	notebookvault "github.com/caelis-labs/caelis-bot/internal/notebook"
)

const codexCallbackWatcherPy = `import concurrent.futures
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

url = os.environ["CAELIS_CB_URL"]
token = os.environ["CAELIS_CB_TOKEN"]
trigger = os.environ["WATCH_TRIGGER"]
report_path = os.environ["WATCH_REPORT"]
payload_path = os.environ["WATCH_PAYLOAD_FILE"]

deadline = time.time() + 25.0
while time.time() < deadline:
    if os.path.exists(trigger):
        break
    time.sleep(0.05)

if not os.path.exists(trigger):
    with open(report_path, "w", encoding="utf-8") as fh:
        json.dump({"error": "trigger_timeout"}, fh)
    sys.exit(2)

with open(payload_path, "rb") as fh:
    body = fh.read()

def post_body(data):
    req = urllib.request.Request(
        url,
        data=data,
        method="POST",
        headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/json",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=5) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as err:
        raw = err.read().decode("utf-8", errors="replace")
        return err.code, raw
    except Exception as err:
        return -1, str(err)

with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
    futs = [pool.submit(post_body, body) for _ in range(6)]
    results = [f.result() for f in futs]

conflict_status, _ = post_body(b'{"different":"codex-payload"}')

get_req = urllib.request.Request(url, method="GET", headers={"Authorization": f"Bearer {token}"})
try:
    with urllib.request.urlopen(get_req, timeout=5) as resp:
        get_status = resp.status
except urllib.error.HTTPError as err:
    get_status = err.code
except Exception:
    get_status = -1

parsed = urllib.parse.urlparse(url)
other_url = f"{parsed.scheme}://{parsed.netloc}/v1/callbacks"
other_req = urllib.request.Request(
    other_url,
    data=b"{}",
    method="POST",
    headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
)
try:
    with urllib.request.urlopen(other_req, timeout=5) as resp:
        other_status = resp.status
except urllib.error.HTTPError as err:
    other_status = err.code
except Exception:
    other_status = -1

report = {
    "statuses": [r[0] for r in results],
    "receipts": [r[1].get("receiptId", "") if isinstance(r[1], dict) else "" for r in results],
    "conflictStatus": conflict_status,
    "getStatus": get_status,
    "otherPathStatus": other_status,
    "errors": [r[1] for r in results if r[0] != 200],
}
tmp = report_path + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    json.dump(report, fh)
os.replace(tmp, report_path)
`

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// Exercises a real installed Codex App Server on an isolated CODEX_HOME with a
// synthetic local Responses provider: Turn 1 registers a local callback via
// private stdio MCP (mcp__caelis_schedule) and spawns a detached background
// Python watcher through Codex exec_command; after Turn 1 finishes, the watcher
// delivers concurrent retries + conflict + read probes over loopback HTTP; the
// English unread wake starts Turn 2, which pages through read_callback until
// the letter auto-clears.
func TestNativeCodexEventCallbackCrossTurnBackgroundShell(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_CODEX")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX for real Codex App Server event callback verification")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, notebook := filepath.Join(root, "runtime"), filepath.Join(root, "Notebook")
	scriptsDir := filepath.Join(notebook, "scripts")
	for _, dir := range []string{home, notebook, scriptsDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := notebookvault.OpenVault(notebook)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

	watcherScript := filepath.Join(scriptsDir, "watch_and_deliver.py")
	if err := os.WriteFile(watcherScript, []byte(codexCallbackWatcherPy), 0600); err != nil {
		t.Fatal(err)
	}
	triggerFile := filepath.Join(notebook, "trigger.ready")
	reportFile := filepath.Join(notebook, "watcher-report.json")
	payloadFile := filepath.Join(notebook, "payload.json")

	expectedObj := map[string]any{
		"sentinel": "CODEX_CROSS_TURN_SENTINEL",
		"summary":  "Codex 跨轮次本机事件回调验证 🎯",
		"detail":   strings.Repeat("Codex回调分片-Ωλ-🎯-", 280),
	}
	expectedBytes, err := json.Marshal(expectedObj)
	if err != nil {
		t.Fatal(err)
	}
	if len(expectedBytes) < 7000 {
		t.Fatalf("expected multi-page payload size, got %d bytes", len(expectedBytes))
	}
	if err := os.WriteFile(payloadFile, expectedBytes, 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", home)
	if err := botworkspace.EnsureNotebookRules(notebook); err != nil {
		t.Fatal(err)
	}
	if _, err := botskills.InstallProject(notebook, nil); err != nil {
		t.Fatal(err)
	}

	urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+/v1/callbacks/[A-Za-z0-9_]+`)
	authRe := regexp.MustCompile(`Bearer ([A-Za-z0-9_-]{20,})`)

	var mu sync.Mutex
	turn1Step := 0
	turn2Step := 0
	seq := 0
	var turn2Prompt string
	var assembled strings.Builder
	var pagesRead int
	var readComplete bool
	var parseErr string
	var guardianCount int

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		text := string(raw)
		var reqObj map[string]any
		_ = json.Unmarshal(raw, &reqObj)

		emitItem := func(id string, item map[string]any) {
			w.Header().Set("Content-Type", "text/event-stream")
			emit := func(event any) { b, _ := json.Marshal(event); fmt.Fprintf(w, "data: %s\n\n", b) }
			emit(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}})
			emit(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
			emit(map[string]any{"type": "response.completed", "response": map[string]any{
				"id": id, "status": "completed", "output": []any{item},
				"usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2},
			}})
		}
		emitMsg := func(id, reply string) {
			emitItem(id, map[string]any{
				"id": id, "type": "message", "role": "assistant", "status": "completed", "phase": "final_answer",
				"content": []any{map[string]any{"type": "output_text", "text": reply, "annotations": []any{}}},
			})
		}
		emitCall := func(id, namespace, name string, args any) {
			rawArgs, _ := json.Marshal(args)
			call := map[string]any{"id": id, "type": "function_call", "name": name, "call_id": id, "arguments": string(rawArgs)}
			if namespace != "" {
				call["namespace"] = namespace
			}
			emitItem(id, call)
		}

		mu.Lock()
		seq++
		id := fmt.Sprintf("codex-cb-%d", seq)
		if strings.Contains(text, "risk_level") && strings.Contains(text, "user_authorization") {
			guardianCount++
			mu.Unlock()
			emitMsg(id, `{"risk_level":"low","user_authorization":"high","outcome":"allow","rationale":"Synthetic local loopback callback watcher fixture."}`)
			return
		}
		switch {
		case strings.Contains(text, "Bot system event: callback"):
			turn2Step++
			step := turn2Step
			if step == 1 {
				turn2Prompt = extractLastCodexSystemMessage(reqObj)
			}
			mu.Unlock()
			if step == 1 {
				emitCall(id, "mcp__caelis_schedule", "bot_schedule", map[string]any{"request": map[string]any{"type": "inbox"}})
				return
			}
			if step == 2 {
				emitCall(id, "mcp__caelis_schedule", "bot_schedule", map[string]any{"request": map[string]any{
					"type": "read_callback", "id": "native-codex-cb", "maxBytes": 2800,
				}})
				return
			}
			chunk, nextCursor, complete, ok := extractCodexReadCallbackOutput(reqObj)
			mu.Lock()
			if !ok {
				parseErr = fmt.Sprintf("codex turn2 step %d: failed to parse read_callback output: %s", step, text)
				mu.Unlock()
				emitMsg(id, "PARSE_ERROR")
				return
			}
			assembled.WriteString(chunk)
			pagesRead++
			if complete {
				readComplete = true
				mu.Unlock()
				emitMsg(id, "CODEX_CALLBACK_READ_COMPLETE")
				return
			}
			mu.Unlock()
			emitCall(id, "mcp__caelis_schedule", "bot_schedule", map[string]any{"request": map[string]any{
				"type": "read_callback", "id": "native-codex-cb", "cursor": nextCursor, "maxBytes": 2800,
			}})
			return

		case strings.Contains(text, "FIXTURE_CODEX_CALLBACK_TURN1"):
			turn1Step++
			step := turn1Step
			mu.Unlock()
			switch step {
			case 1:
				emitCall(id, "mcp__caelis_schedule", "bot_schedule_update", map[string]any{"request": map[string]any{
					"type": "callback", "id": "native-codex-cb", "label": "Real Codex watcher",
					"context": "Inspect Codex cross-turn callback body.", "ttlSeconds": 300,
				}})
				return
			case 2:
				u := urlRe.FindString(text)
				m := authRe.FindStringSubmatch(text)
				if u == "" || len(m) < 2 {
					mu.Lock()
					parseErr = fmt.Sprintf("codex turn1 step 2: missing url/token in MCP tool output: %s", text)
					mu.Unlock()
					emitMsg(id, "MISSING_TICKET")
					return
				}
				cmd := fmt.Sprintf(
					"CAELIS_CB_URL=%s CAELIS_CB_TOKEN=%s WATCH_TRIGGER=%s WATCH_REPORT=%s WATCH_PAYLOAD_FILE=%s python3 -c 'import subprocess, sys; subprocess.Popen([sys.executable, sys.argv[1]], stdin=subprocess.DEVNULL, stdout=open(sys.argv[2], \"w\"), stderr=subprocess.STDOUT, start_new_session=True, close_fds=True)' %s %s",
					shellQuote(u), shellQuote(m[1]), shellQuote(triggerFile), shellQuote(reportFile), shellQuote(payloadFile), shellQuote(watcherScript), shellQuote(filepath.Join(notebook, "watcher.log")),
				)
				emitCall(id, "", "exec_command", map[string]any{
					"cmd":                 cmd,
					"workdir":             notebook,
					"sandbox_permissions": "require_escalated",
					"justification":       "Launch bounded local loopback callback watcher script",
				})
				return
			default:
				t.Logf("codex turn1 step %d exec_command output snippet: %.800s", step, lastCodexOutput(reqObj))
				emitMsg(id, "CODEX_WATCHER_STARTED")
				return
			}
		default:
			mu.Unlock()
			emitMsg(id, "CODEX_READY")
		}
	}))
	defer provider.Close()

	config := fmt.Sprintf("model = \"fixture\"\nmodel_provider = \"fixture\"\n[model_providers.fixture]\nname = \"Local fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\nsupports_websockets = false\n", provider.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	callbacks, err := eventcallback.Start(root, eventcallback.Options{
		CoalesceWindow:  300 * time.Millisecond,
		MinWakeInterval: 400 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer callbacks.Close()

	resident, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	resident.ConfigureEventCallbacks(callbacks)
	bridge, err := bot.Serve(resident)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	connection := bridge.Config(executable)
	connection.Args = []string{"-test.run=^TestDreamMCPHelper$"}
	connection.Env["CAELIS_BOT_MCP_HELPER"], connection.Env["FIXTURE_AUTH"] = "1", "synthetic-only"
	connection.PrepareContext = vault.PrepareContext
	connection.NotebookDirectory = notebook

	work := filepath.Join(root, "Tasks")
	s := NewSession(SessionOptions{Binary: binary, Directory: notebook, WorkRoot: work, StateFile: filepath.Join(root, "binding.json")})
	defer s.Close(context.Background())
	if err := s.ConfigureBotTools(connection); err != nil {
		t.Fatal(err)
	}
	resident.Start(s)
	defer resident.Close()
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}

	// Turn 1: issue callback ticket via mcp__caelis_schedule and spawn background Python watcher.
	beforeTurn1 := s.ConversationState().TurnKey
	if receipt, err := resident.SubmitUser(ctx, api.Submission{ID: "codex-cb-turn1", Text: "FIXTURE_CODEX_CALLBACK_TURN1"}, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatalf("submit turn 1: receipt=%+v err=%v", receipt, err)
	}
	awaitState(t, s, func(v api.Snapshot) bool {
		return s.ConversationState().TurnKey != beforeTurn1 && v.CanSend && v.Phase == "completed"
	})

	mu.Lock()
	errText := parseErr
	mu.Unlock()
	if errText != "" {
		t.Fatal(errText)
	}
	if unread, err := callbacks.UnreadCount("codex"); err != nil || unread != 0 {
		t.Fatalf("expected 0 unread before cross-turn trigger, got %d err=%v", unread, err)
	}

	turn1Key := s.ConversationState().TurnKey
	if err := os.WriteFile(triggerFile, []byte("go\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Wait for background watcher report.
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(reportFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			logBytes, _ := os.ReadFile(filepath.Join(notebook, "watcher.log"))
			t.Fatalf("background watcher did not produce watcher-report.json; watcher.log=%q", string(logBytes))
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	rawReport, err := os.ReadFile(reportFile)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Statuses        []int    `json:"statuses"`
		Receipts        []string `json:"receipts"`
		ConflictStatus  int      `json:"conflictStatus"`
		GetStatus       int      `json:"getStatus"`
		OtherPathStatus int      `json:"otherPathStatus"`
		Errors          []any    `json:"errors"`
		Error           string   `json:"error"`
	}
	if err := json.Unmarshal(rawReport, &report); err != nil {
		t.Fatalf("decode report %q: %v", string(rawReport), err)
	}
	if report.Error != "" || len(report.Errors) > 0 || len(report.Statuses) != 6 {
		t.Fatalf("watcher delivery failed: %s", string(rawReport))
	}
	for i, code := range report.Statuses {
		if code != http.StatusOK || report.Receipts[i] == "" || report.Receipts[i] != report.Receipts[0] {
			t.Fatalf("concurrent retries must return identical receiptId: %s", string(rawReport))
		}
	}
	if report.ConflictStatus != http.StatusConflict || report.GetStatus != http.StatusMethodNotAllowed || report.OtherPathStatus != http.StatusNotFound {
		t.Fatalf("unexpected protocol isolation statuses: %s", string(rawReport))
	}

	// Wait for Turn 2 wake and multi-page read completion.
	awaitState(t, s, func(v api.Snapshot) bool {
		mu.Lock()
		done := readComplete
		pErr := parseErr
		mu.Unlock()
		if pErr != "" {
			return true
		}
		return done && v.CanSend && v.Phase == "completed" && s.ConversationState().TurnKey != turn1Key
	})

	mu.Lock()
	errText = parseErr
	gotPrompt := turn2Prompt
	gotBody := assembled.String()
	gotPages := pagesRead
	guardians := guardianCount
	mu.Unlock()
	if errText != "" {
		t.Fatal(errText)
	}
	if !strings.Contains(gotPrompt, "You have 1 unread local event callback.") {
		t.Fatalf("Turn 2 wake prompt missing English unread count reminder: %s", gotPrompt)
	}
	if strings.Contains(gotPrompt, "Real Codex watcher") || strings.Contains(gotPrompt, "CODEX_CROSS_TURN_SENTINEL") {
		t.Fatalf("Turn 2 wake prompt leaked callback label or body: %s", gotPrompt)
	}
	if gotPages < 3 {
		t.Fatalf("expected multi-page read_callback (>=3 pages), got %d", gotPages)
	}
	if !bytes.Equal([]byte(gotBody), expectedBytes) {
		t.Fatalf("assembled multi-page body mismatch: got %d bytes want %d bytes", len(gotBody), len(expectedBytes))
	}
	waitDeadline := time.Now().Add(5 * time.Second)
	for {
		unread, err := callbacks.UnreadCount("codex")
		if err == nil && unread == 0 {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("expected 0 unread after Turn 2 read_callback completion, got %d err=%v", unread, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("real Codex App Server cross-turn callback passed: guardianReviews=%d, 6 concurrent retries -> receipt %s, conflict=409, GET=405, badPath=404, %d UTF-8 pages (%d bytes) read and auto-cleared",
		guardians, report.Receipts[0], gotPages, len(gotBody))
}

func extractLastCodexSystemMessage(req map[string]any) string {
	items, _ := req["input"].([]any)
	for i := len(items) - 1; i >= 0; i-- {
		raw, _ := json.Marshal(items[i])
		if strings.Contains(string(raw), "Bot system event: callback") {
			return string(raw)
		}
	}
	return ""
}

func lastCodexOutput(req map[string]any) string {
	items, _ := req["input"].([]any)
	for i := len(items) - 1; i >= 0; i-- {
		item, _ := items[i].(map[string]any)
		if item["type"] == "function_call_output" {
			b, _ := json.Marshal(item["output"])
			return string(b)
		}
	}
	return ""
}

func extractCodexReadCallbackOutput(req map[string]any) (chunk, nextCursor string, complete, ok bool) {
	items, _ := req["input"].([]any)
	for i := len(items) - 1; i >= 0; i-- {
		item, _ := items[i].(map[string]any)
		if item["type"] != "function_call_output" {
			continue
		}
		if c, nc, done, found := findCodexReadCallbackData(item["output"]); found {
			return c, nc, done, true
		}
	}
	return "", "", false, false
}

func findCodexReadCallbackData(v any) (chunk, nextCursor string, complete, ok bool) {
	switch x := v.(type) {
	case map[string]any:
		if _, hasBody := x["body"]; hasBody {
			if _, hasComplete := x["complete"]; hasComplete {
				chunk, _ = x["body"].(string)
				nextCursor, _ = x["nextCursor"].(string)
				complete, _ = x["complete"].(bool)
				return chunk, nextCursor, complete, true
			}
		}
		for _, child := range x {
			if c, nc, done, found := findCodexReadCallbackData(child); found {
				return c, nc, done, true
			}
		}
	case []any:
		for _, item := range x {
			if c, nc, done, found := findCodexReadCallbackData(item); found {
				return c, nc, done, true
			}
		}
	case string:
		if idx := strings.Index(x, "{"); idx >= 0 && strings.Contains(x[idx:], `"body"`) && strings.Contains(x[idx:], `"complete"`) {
			var nested any
			if err := json.Unmarshal([]byte(x[idx:]), &nested); err == nil {
				return findCodexReadCallbackData(nested)
			}
		}
	}
	return "", "", false, false
}
