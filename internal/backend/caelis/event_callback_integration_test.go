package caelis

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

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
)

const nativeCallbackWatcherPy = `import concurrent.futures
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

deadline = time.time() + 20.0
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

conflict_status, _ = post_body(b'{"different":"payload"}')

get_req = urllib.request.Request(url, method="GET", headers={"Authorization": f"Bearer {token}"})
try:
    with urllib.request.urlopen(get_req, timeout=5) as resp:
        get_status = resp.status
except urllib.error.HTTPError as err:
    get_status = err.code
except Exception as err:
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
except Exception as err:
    other_status = -1

statuses = [r[0] for r in results]
receipts = [r[1].get("receiptId", "") if isinstance(r[1], dict) else "" for r in results]
report = {
    "statuses": statuses,
    "receipts": receipts,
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

// Exercises a real installed Caelis Host binary on an isolated Store with a
// synthetic local model: Turn 1 registers a local callback via private stdio
// MCP and launches a detached Python watcher through Caelis RunCommand; after
// Turn 1 settles, the watcher performs concurrent retries, a conflicting POST,
// and unauthorized read probes; the real loopback wake triggers Turn 2, which
// reads the multi-page UTF-8 letter through private stdio MCP until cleared.
func TestNativeEventCallbackCrossTurnBackgroundShell(t *testing.T) {
	bin := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if bin == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for real Caelis Host event callback verification")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()

	hostFixture := newNativeHostFixture(t, bin)
	root, settings := hostFixture.Root, hostFixture.settings
	notebook := filepath.Join(root, "Notebook")
	scriptsDir := filepath.Join(notebook, "scripts")
	if err := os.MkdirAll(scriptsDir, 0700); err != nil {
		t.Fatal(err)
	}
	watcherScript := filepath.Join(scriptsDir, "watch_and_deliver.py")
	if err := os.WriteFile(watcherScript, []byte(nativeCallbackWatcherPy), 0600); err != nil {
		t.Fatal(err)
	}
	triggerFile := filepath.Join(notebook, "trigger.ready")
	reportFile := filepath.Join(notebook, "watcher-report.json")
	payloadFile := filepath.Join(notebook, "payload.json")

	// ~8.5KB UTF-8 JSON body containing multi-byte runes so Turn 2 must page.
	expectedBodyObj := map[string]any{
		"sentinel": "CAELIS_CROSS_TURN_SENTINEL",
		"summary":  "跨轮次本地事件回调验证 🚀",
		"detail":   strings.Repeat("本地回调数据块-Alphaβγ-🚀-", 280),
	}
	expectedBodyBytes, err := json.Marshal(expectedBodyObj)
	if err != nil {
		t.Fatal(err)
	}
	if len(expectedBodyBytes) < 7000 {
		t.Fatalf("expected multi-page payload size, got %d bytes", len(expectedBodyBytes))
	}
	if err := os.WriteFile(payloadFile, expectedBodyBytes, 0600); err != nil {
		t.Fatal(err)
	}

	urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+/v1/callbacks/[A-Za-z0-9_]+`)
	authRe := regexp.MustCompile(`Bearer ([A-Za-z0-9_-]{20,})`)

	var mu sync.Mutex
	turn1Step := 0
	turn2Step := 0
	var turn2Prompt string
	var assembled strings.Builder
	var pagesRead int
	var readComplete bool
	var parseErr string
	seq := 0

	emitChat := func(w http.ResponseWriter, reply, toolName string, args any, callID string) {
		w.Header().Set("Content-Type", "text/event-stream")
		delta := map[string]any{"role": "assistant", "content": reply}
		finish := "stop"
		if toolName != "" {
			rawArgs, _ := json.Marshal(args)
			delta = map[string]any{"role": "assistant", "tool_calls": []any{
				map[string]any{"index": 0, "id": callID, "type": "function", "function": map[string]any{"name": toolName, "arguments": string(rawArgs)}},
			}}
			finish = "tool_calls"
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		modelName, _ := body["model"].(string)
		if modelName == "codex/gpt-6-luna" {
			emitChat(w, `{"option_id":"allow_once","rationale":"Allow synthetic local callback watcher fixture."}`, "", nil, "")
			return
		}
		text := string(raw)
		mu.Lock()
		seq++
		callID := fmt.Sprintf("cb-call-%d", seq)
		switch {
		case strings.Contains(text, "Bot system event: callback"):
			turn2Step++
			step := turn2Step
			if step == 1 {
				turn2Prompt = extractLastCaelisSystemMessage(body)
			}
			mu.Unlock()
			if step == 1 {
				stepSpec := residentToolStep("bot_schedule", map[string]any{"request": map[string]any{"type": "inbox"}})
				emitChat(w, "", stepSpec.Name, stepSpec.Args, callID)
				return
			}
			if step == 2 {
				stepSpec := residentToolStep("bot_schedule", map[string]any{"request": map[string]any{"type": "read_callback", "id": "native-caelis-cb", "maxBytes": 2800}})
				emitChat(w, "", stepSpec.Name, stepSpec.Args, callID)
				return
			}
			// Extract the last read_callback structured output from the tool message.
			chunk, nextCursor, complete, ok := extractLastReadCallbackOutput(body)
			mu.Lock()
			if !ok {
				parseErr = fmt.Sprintf("turn2 step %d: failed to parse read_callback output from %s", step, text)
				mu.Unlock()
				emitChat(w, "PARSE_ERROR", "", nil, "")
				return
			}
			assembled.WriteString(chunk)
			pagesRead++
			if complete {
				readComplete = true
				mu.Unlock()
				emitChat(w, "CALLBACK_READ_COMPLETE", "", nil, "")
				return
			}
			mu.Unlock()
			stepSpec := residentToolStep("bot_schedule", map[string]any{"request": map[string]any{
				"type": "read_callback", "id": "native-caelis-cb", "cursor": nextCursor, "maxBytes": 2800,
			}})
			emitChat(w, "", stepSpec.Name, stepSpec.Args, callID)
			return

		case strings.Contains(text, "CASE_NATIVE_CALLBACK_TURN1"):
			turn1Step++
			step := turn1Step
			mu.Unlock()
			switch step {
			case 1:
				stepSpec := residentToolStep("bot_schedule_update", map[string]any{"request": map[string]any{
					"type": "callback", "id": "native-caelis-cb", "label": "Real Caelis watcher",
					"context": "Inspect cross-turn callback body.", "ttlSeconds": 300,
				}})
				emitChat(w, "", stepSpec.Name, stepSpec.Args, callID)
				return
			case 2:
				u := urlRe.FindString(text)
				m := authRe.FindStringSubmatch(text)
				if u == "" || len(m) < 2 {
					mu.Lock()
					parseErr = fmt.Sprintf("turn1 step 2: missing callback url/token in MCP output: %s", text)
					mu.Unlock()
					emitChat(w, "MISSING_TICKET", "", nil, "")
					return
				}
				cmd := fmt.Sprintf(
					"CAELIS_CB_URL=%s CAELIS_CB_TOKEN=%s WATCH_TRIGGER=%s WATCH_REPORT=%s WATCH_PAYLOAD_FILE=%s python3 -c 'import subprocess, sys; subprocess.Popen([sys.executable, sys.argv[1]], stdin=subprocess.DEVNULL, stdout=open(sys.argv[2], \"w\"), stderr=subprocess.STDOUT, start_new_session=True, close_fds=True)' %s %s",
					executionQuote(u), executionQuote(m[1]), executionQuote(triggerFile), executionQuote(reportFile), executionQuote(payloadFile), executionQuote(watcherScript), executionQuote(filepath.Join(notebook, "watcher.log")),
				)
				emitChat(w, "", "RunCommand", map[string]any{
					"command":             cmd,
					"sandbox_permissions": "require_escalated",
					"justification":       "Launch bounded local loopback callback watcher script",
				}, callID)
				return
			default:
				emitChat(w, "WATCHER_DISPATCHED", "", nil, "")
				return
			}
		default:
			mu.Unlock()
			emitChat(w, "READY", "", nil, "")
		}
	}))
	defer closeNativeHTTP(server)

	hostFixture.start(t, ctx)
	d, token, err := Discover(settings)
	if err != nil {
		t.Fatal(err)
	}
	host, err := newClient(d.Endpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	defer host.http.CloseIdleConnections()

	for _, name := range []string{"mimo-v2.6-flash", "codex/gpt-6-luna"} {
		var state wire.StatusSnapshot
		if err = host.json(ctx, "GET", "/status", nil, &state, "", ""); err != nil {
			t.Fatal(err)
		}
		op := "configure-" + strings.ReplaceAll(name, "/", "-")
		var result wire.CommandResult
		if err = host.json(ctx, "POST", "/configuration/connect-model", wire.ConnectModelRequest{
			OperationId: &op, ExpectedRevision: &state.Configuration.Revision,
			Config: wire.ConnectConfig{Provider: "custom-chat", Model: name, BaseUrl: pointer(server.URL + "/v1"), ApiKey: pointer("SYNTHETIC_ONLY")},
		}, &result, op, string(state.Configuration.Revision)); err != nil || !succeeded(result.Outcome) {
			t.Fatalf("connect model %s: %v %+v", name, err, result)
		}
	}

	mainSelector := fixtureModelSelector(t, ctx, host, "mimo-v2.6-flash")
	reviewerSelector := fixtureModelSelector(t, ctx, host, "codex/gpt-6-luna")
	bindFixtureGuardian(t, ctx, host, reviewerSelector, "cb-guardian-binding")

	callbacks, err := eventcallback.Start(root, eventcallback.Options{
		CoalesceWindow:  300 * time.Millisecond,
		MinWakeInterval: 400 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer callbacks.Close()

	if err := botworkspace.EnsureNotebookRules(notebook); err != nil {
		t.Fatal(err)
	}
	if _, err := botskills.InstallProject(notebook, nil); err != nil {
		t.Fatal(err)
	}
	resident, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resident.Close()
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
	opts := Options{
		Directory: filepath.Join(root, "binding"),
		Settings:  settings,
		Execution: api.ExecutionSettings{
			Model: mainSelector,
		},
	}
	s := New(opts)
	defer closeNativeFixture(t, s)
	cfg := bridge.Config(executable)
	cfg.Args = []string{"-test.run=^TestCaelisTaskStdioHelper$", "--"}
	cfg.NotebookDirectory = notebook
	cfg.ReadWorkspaceRules = func() (string, error) { return botworkspace.ReadNotebookRules(notebook) }
	if err := s.ConfigureBotTools(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(ctx); err != nil {
		t.Fatal("connect resident:", err)
	}
	resident.Start(s)

	waitAcceptance(t, ctx, func() bool { return s.Snapshot().CanSend })
	// Activate Core's lazy stdio MCP directory on a warm-up turn.
	submitAcceptance(t, ctx, s, "CASE_NATIVE_CALLBACK_WARMUP")
	waitAcceptance(t, ctx, func() bool {
		var status wire.SessionMCPStatus
		if err := s.client.json(ctx, "GET", "/sessions/"+idPath(s.ConversationState().Session)+"/mcp-status", nil, &status, "", ""); err != nil {
			return false
		}
		for _, srv := range status.Servers {
			if srv.Name == privateTasksService && value(srv.Ready) {
				return true
			}
		}
		return false
	})

	// Turn 1: register callback ticket and spawn detached background Python watcher.
	beforeTurn1 := s.Snapshot().CurrentTurn
	if receipt, err := resident.SubmitUser(ctx, api.Submission{ID: "native-cb-turn1", Text: "CASE_NATIVE_CALLBACK_TURN1"}, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatalf("submit turn 1: receipt=%+v err=%v", receipt, err)
	}
	waitTurn(t, ctx, s, beforeTurn1)

	mu.Lock()
	errText := parseErr
	mu.Unlock()
	if errText != "" {
		t.Fatal(errText)
	}

	// Confirm Turn 1 settled cleanly before releasing the cross-turn watcher.
	if unread, err := callbacks.UnreadCount("caelis"); err != nil || unread != 0 {
		t.Fatalf("expected 0 unread before cross-turn trigger, got %d err=%v", unread, err)
	}

	turn1ID := s.Snapshot().CurrentTurn
	if err := os.WriteFile(triggerFile, []byte("go\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Wait for background watcher to finish delivering and write its report.
	waitAcceptance(t, ctx, func() bool {
		_, err := os.Stat(reportFile)
		return err == nil
	})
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
		t.Fatalf("decode watcher report %q: %v", string(rawReport), err)
	}
	if report.Error != "" || len(report.Errors) > 0 || len(report.Statuses) != 6 {
		t.Fatalf("watcher delivery failed: %s", string(rawReport))
	}
	for i, code := range report.Statuses {
		if code != http.StatusOK || report.Receipts[i] == "" || report.Receipts[i] != report.Receipts[0] {
			t.Fatalf("concurrent retries must all return 200 with identical receiptId: %s", string(rawReport))
		}
	}
	if report.ConflictStatus != http.StatusConflict || report.GetStatus != http.StatusMethodNotAllowed || report.OtherPathStatus != http.StatusNotFound {
		t.Fatalf("unexpected protocol isolation statuses: %s", string(rawReport))
	}

	// Wait for Turn 2 to wake, page through read_callback, and settle.
	waitAcceptance(t, ctx, func() bool {
		mu.Lock()
		done := readComplete
		pErr := parseErr
		mu.Unlock()
		if pErr != "" {
			return true
		}
		return done && s.Snapshot().CanSend && s.Snapshot().CurrentTurn != turn1ID
	})

	mu.Lock()
	errText = parseErr
	gotPrompt := turn2Prompt
	gotBody := assembled.String()
	gotPages := pagesRead
	mu.Unlock()
	if errText != "" {
		t.Fatal(errText)
	}
	if !strings.Contains(gotPrompt, "You have 1 unread local event callback.") {
		t.Fatalf("Turn 2 wake prompt missing English unread count reminder: %s", gotPrompt)
	}
	if strings.Contains(gotPrompt, "Real Caelis watcher") || strings.Contains(gotPrompt, "CAELIS_CROSS_TURN_SENTINEL") {
		t.Fatalf("Turn 2 wake prompt leaked callback label or body: %s", gotPrompt)
	}
	if gotPages < 3 {
		t.Fatalf("expected multi-page read_callback (>=3 pages), got %d", gotPages)
	}
	if !bytes.Equal([]byte(gotBody), expectedBodyBytes) {
		t.Fatalf("assembled multi-page body mismatch: got %d bytes want %d bytes", len(gotBody), len(expectedBodyBytes))
	}
	waitAcceptance(t, ctx, func() bool {
		unread, err := callbacks.UnreadCount("caelis")
		return err == nil && unread == 0
	})
	t.Logf("real Caelis Host cross-turn callback passed: 6 concurrent retries -> single receipt %s, conflict=409, GET=405, badPath=404, %d UTF-8 pages (%d bytes) read and auto-cleared",
		report.Receipts[0], gotPages, len(gotBody))
}

// Exercises a real installed `caelis acp` process with an isolated Store and
// synthetic local provider: after a regular Turn 1 settles, a detached local
// Python process delivers a callback over loopback HTTP, waking the real ACP
// resident with an English unread-count notice and settling its ACP receipt.
func TestNativeCoreACPEventCallbackWake(t *testing.T) {
	bin := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if bin == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for real Core ACP event callback verification")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	hostFixture := newNativeHostFixture(t, bin)
	root, settings := hostFixture.Root, hostFixture.settings
	notebook := filepath.Join(root, "Notebook")
	if err := os.MkdirAll(notebook, 0700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var wakeRequestText string
	var wakeSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		text := string(raw)
		reply := "ACP_TURN1_DONE"
		if strings.Contains(text, "Bot system event: callback") {
			mu.Lock()
			wakeRequestText = text
			wakeSeen = true
			mu.Unlock()
			reply = "ACP_CALLBACK_WAKE_ACK"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": reply},
				"finish_reason": "stop",
			}},
		})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	defer closeNativeHTTP(server)

	hostFixture.start(t, ctx)
	d, token, err := Discover(settings)
	if err != nil {
		t.Fatal(err)
	}
	host, err := newClient(d.Endpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	defer host.http.CloseIdleConnections()
	var state wire.StatusSnapshot
	if err := host.json(ctx, "GET", "/status", nil, &state, "", ""); err != nil {
		t.Fatal(err)
	}
	op := "configure-acp-cb-model"
	var result wire.CommandResult
	if err := host.json(ctx, "POST", "/configuration/connect-model", wire.ConnectModelRequest{
		OperationId: &op, ExpectedRevision: &state.Configuration.Revision,
		Config: wire.ConnectConfig{Provider: "custom-chat", Model: "acp-cb-fixture", BaseUrl: pointer(server.URL + "/v1"), ApiKey: pointer("SYNTHETIC_ONLY")},
	}, &result, op, string(state.Configuration.Revision)); err != nil || !succeeded(result.Outcome) {
		t.Fatalf("connect model for Core ACP: %v %+v", err, result)
	}

	callbacks, err := eventcallback.Start(root, eventcallback.Options{
		CoalesceWindow:  250 * time.Millisecond,
		MinWakeInterval: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer callbacks.Close()

	engine, err := acp.New(acp.Options{
		Agent:     acp.Agent{ID: "fixture-core-acp", Name: "Core ACP", Command: settings.CLIPath, Args: []string{"acp", "--store-dir", settings.CaelisStore}},
		Directory: filepath.Join(root, "acp-state"),
		Notebook:  notebook,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close(context.Background()) })
	if err := engine.Connect(ctx); err != nil {
		t.Fatal(err)
	}

	resident, err := bot.NewForRuntime(filepath.Join(root, "acp-bot.json"), "fixture-core-acp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resident.Close()
	resident.ConfigureEventCallbacks(callbacks)
	resident.Start(engine)

	// Turn 1: ordinary user prompt settles cleanly.
	if receipt, err := resident.SubmitUser(ctx, api.Submission{ID: "acp-turn1", Text: "ACP_TURN1_START"}, nil); err != nil || receipt.Outcome == "rejected" {
		t.Fatalf("acp turn 1 submit: %+v %v", receipt, err)
	}
	waitAcceptance(t, ctx, func() bool {
		v := engine.Snapshot()
		return v.CanSend && v.Phase == "completed"
	})

	// Issue one-shot callback ticket and deliver over loopback HTTP from an external client.
	reg := resident.CallTool(ctx, "bot_schedule_update", json.RawMessage(`{"request":{"type":"callback","id":"acp-cb-1","label":"ACP hidden label","context":"Inspect ACP callback."}}`))
	if reg.IsError {
		t.Fatalf("register callback for ACP: %+v", reg.StructuredContent)
	}
	delivery := reg.StructuredContent["delivery"].(map[string]any)
	headers := delivery["headers"].(map[string]string)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, delivery["url"].(string), strings.NewReader(`{"sentinel":"ACP_HIDDEN_BODY","ok":true}`))
	req.Header.Set("Authorization", headers["Authorization"])
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("deliver to ACP callback: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// Wait for the real Core ACP process to receive the English unread wake and settle.
	waitAcceptance(t, ctx, func() bool {
		mu.Lock()
		seen := wakeSeen
		mu.Unlock()
		return seen && engine.Snapshot().CanSend && engine.Snapshot().Phase == "completed"
	})
	mu.Lock()
	gotWake := wakeRequestText
	mu.Unlock()
	if !strings.Contains(gotWake, "You have 1 unread local event callback.") {
		t.Fatalf("Core ACP wake missing English unread count: %s", gotWake)
	}
	if strings.Contains(gotWake, "ACP hidden label") || strings.Contains(gotWake, "ACP_HIDDEN_BODY") {
		t.Fatalf("Core ACP wake leaked callback label or body: %s", gotWake)
	}

	// Read letter through resident private tool and confirm auto-cleanup on delivery.
	page := resident.CallTool(ctx, "bot_schedule", json.RawMessage(`{"request":{"type":"read_callback","id":"acp-cb-1"}}`))
	if page.IsError || page.OnDelivery == nil {
		t.Fatalf("ACP read_callback failed: %+v", page)
	}
	page.OnDelivery(true)
	if unread, err := callbacks.UnreadCount("fixture-core-acp"); err != nil || unread != 0 {
		t.Fatalf("expected 0 unread after ACP read_callback delivery confirmation, got %d err=%v", unread, err)
	}
	t.Log("real Core ACP (`caelis acp`) cross-turn callback wake and read-after-delivery cleanup passed")
}

func extractLastCaelisSystemMessage(body map[string]any) string {
	messages, _ := body["messages"].([]any)
	for i := len(messages) - 1; i >= 0; i-- {
		raw, _ := json.Marshal(messages[i])
		if strings.Contains(string(raw), "Bot system event: callback") {
			return string(raw)
		}
	}
	return ""
}

func extractLastReadCallbackOutput(body map[string]any) (chunk, nextCursor string, complete, ok bool) {
	messages, _ := body["messages"].([]any)
	for i := len(messages) - 1; i >= 0; i-- {
		msg, _ := messages[i].(map[string]any)
		role, _ := msg["role"].(string)
		if role != "tool" {
			continue
		}
		content, _ := msg["content"].(string)
		if !strings.Contains(content, `"body"`) || !strings.Contains(content, `"complete"`) {
			continue
		}
		var envelope any
		if err := json.NewDecoder(strings.NewReader(content)).Decode(&envelope); err == nil {
			if c, nc, done, found := findReadCallbackData(envelope); found {
				return c, nc, done, true
			}
		}
	}
	return "", "", false, false
}

func findReadCallbackData(v any) (chunk, nextCursor string, complete, ok bool) {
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
			if c, nc, done, found := findReadCallbackData(child); found {
				return c, nc, done, true
			}
		}
	case []any:
		for _, item := range x {
			if c, nc, done, found := findReadCallbackData(item); found {
				return c, nc, done, true
			}
		}
	case string:
		if idx := strings.Index(x, "{"); idx >= 0 && strings.Contains(x[idx:], `"body"`) && strings.Contains(x[idx:], `"complete"`) {
			var nested any
			if err := json.Unmarshal([]byte(x[idx:]), &nested); err == nil {
				return findReadCallbackData(nested)
			}
		}
	}
	return "", "", false, false
}
