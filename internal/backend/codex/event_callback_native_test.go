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
	"github.com/caelis-labs/caelis-bot/internal/testsupport/callbackfixture"
)

// Exercise upgrade delivery after an ordinary turn using an isolated native
// runtime and synthetic provider. The model never receives a ticket.
func TestNativeCodexLegacyEventCallbackCrossTurn(t *testing.T) {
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

	for _, dir := range []string{home, notebook} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := notebookvault.OpenVault(notebook)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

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
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", home)
	if err := botworkspace.EnsureNotebookRules(notebook); err != nil {
		t.Fatal(err)
	}
	if _, err := botskills.InstallProject(notebook, nil); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex

	turn2Step := 0
	seq := 0
	var turn2Prompt string
	var assembled strings.Builder
	var pagesRead int
	var readComplete bool
	var parseErr string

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
				parseErr = fmt.Sprintf("codex turn2 step %d: failed to parse read_callback output", step)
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

	ticket := callbackfixture.Seed(t, root, "codex", time.Now(), callbackfixture.Request{ID: "native-codex-cb", Label: "Real Codex watcher"}, callbackfixture.Request{ID: "still-pending"})["native-codex-cb"]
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

	// Settle a normal turn before sending the old ticket.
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
	callbackfixture.DeliverRetries(t, ticket, expectedBytes)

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
	t.Logf("native legacy callback confirmed and cleared in %d UTF-8 pages", gotPages)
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
