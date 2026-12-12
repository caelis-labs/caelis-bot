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
	"github.com/caelis-labs/caelis-bot/internal/testsupport/callbackfixture"
)

// Exercise upgrade delivery after an ordinary turn using an isolated native
// runtime and synthetic provider. The model never receives a ticket.
func TestNativeLegacyEventCallbackCrossTurn(t *testing.T) {
	bin := os.Getenv("CAELIS_BOT_TEST_BINARY")
	if bin == "" {
		t.Skip("set CAELIS_BOT_TEST_BINARY for real Caelis Host event callback verification")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()

	hostFixture := newNativeHostFixture(t, bin)
	root, settings := hostFixture.Root, hostFixture.settings
	notebook := filepath.Join(root, "Notebook")
	if err := os.MkdirAll(notebook, 0700); err != nil {
		t.Fatal(err)
	}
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
	var mu sync.Mutex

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
			emitChat(w, `{"option_id":"allow_once","rationale":"Synthetic compatibility fixture."}`, "", nil, "")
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
				parseErr = fmt.Sprintf("turn2 step %d: failed to parse read_callback output", step)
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

	ticket := callbackfixture.Seed(t, root, "caelis", time.Now(), callbackfixture.Request{ID: "native-caelis-cb", Label: "Real Caelis watcher"}, callbackfixture.Request{ID: "still-pending"})["native-caelis-cb"]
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

	// Settle a normal turn before sending the old ticket.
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

	// Confirm Turn 1 settled cleanly before sending the legacy delivery.
	if unread, err := callbacks.UnreadCount("caelis"); err != nil || unread != 0 {
		t.Fatalf("expected 0 unread before cross-turn trigger, got %d err=%v", unread, err)
	}

	turn1ID := s.Snapshot().CurrentTurn
	callbackfixture.DeliverRetries(t, ticket, expectedBodyBytes)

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
	t.Logf("native legacy callback confirmed and cleared in %d UTF-8 pages", gotPages)
}

// Exercises a real installed `caelis acp` process with an isolated Store and
// synthetic local provider: after a regular Turn 1 settles, a synthetic client
// delivers a callback over loopback HTTP, waking the real ACP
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

	ticket := callbackfixture.Seed(t, root, "fixture-core-acp", time.Now(), callbackfixture.Request{ID: "acp-cb-1", Label: "ACP hidden label"})["acp-cb-1"]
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

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ticket.URL, strings.NewReader(`{"sentinel":"ACP_HIDDEN_BODY","ok":true}`))
	req.Header.Set("Authorization", "Bearer "+ticket.DeliveryToken)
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
