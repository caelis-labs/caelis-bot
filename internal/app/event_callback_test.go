package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/callbackfixture"
)

type callbackAppEngine struct {
	*testEngine
	mu      sync.Mutex
	canSend bool
	wakes   []api.SystemMessage
	woke    chan api.SystemMessage
}

func newCallbackAppEngine(canSend bool) *callbackAppEngine {
	return &callbackAppEngine{
		testEngine: newTestEngine(),
		canSend:    canSend,
		woke:       make(chan api.SystemMessage, 8),
	}
}

func (e *callbackAppEngine) Snapshot() api.Snapshot {
	e.mu.Lock()
	canSend := e.canSend
	e.mu.Unlock()
	return api.Snapshot{Connection: "ready", Phase: "idle", CanSend: canSend}
}

func (e *callbackAppEngine) SubmitSystem(_ context.Context, msg api.SystemMessage) (api.Receipt, error) {
	e.mu.Lock()
	e.wakes = append(e.wakes, msg)
	e.mu.Unlock()
	select {
	case e.woke <- msg:
	default:
	}
	return api.Receipt{ID: msg.ID, Outcome: "accepted"}, nil
}

func (e *callbackAppEngine) SystemReceipt(id string) api.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, msg := range e.wakes {
		if msg.ID == id {
			return api.Receipt{ID: id, Outcome: "accepted"}
		}
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}

func TestApplicationStartsLoopbackEventCallbacksAndSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "runtime.json"), []byte(`{"runtime":"fixture","cliPath":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	openApp := func(e api.Engine) *Application {
		t.Helper()
		a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
			return providerFactory{
				ID:   id,
				Open: func(providerConfig) (api.Engine, error) { return e, nil },
			}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Start(); err != nil {
			t.Fatal(err)
		}
		return a
	}

	tickets := callbackfixture.Seed(t, root, "fixture", time.Now(), callbackfixture.Request{ID: "app-cb-1"}, callbackfixture.Request{ID: "app-cb-2"})
	e1 := newCallbackAppEngine(false) // busy during initial delivery
	a1 := openApp(e1)
	if a1.eventCallbacks == nil {
		t.Fatal("Application.Start did not start local event callback service")
	}
	firstAddr := a1.eventCallbacks.Addr()

	if stale := a1.companion.CallTool(t.Context(), "bot_schedule_update", json.RawMessage(`{"request":{"type":"callback","id":"new-cb"}}`)); !stale.IsError {
		t.Fatal("upgrade still issues new tickets")
	}
	d1, d2 := tickets["app-cb-1"], tickets["app-cb-2"]

	// Deliver app-cb-1 while Bot is busy, then restart the entire Application.
	client := &http.Client{Timeout: 5 * time.Second}
	req1, _ := http.NewRequest(http.MethodPost, d1.URL, strings.NewReader(`{"from":"before-restart"}`))
	req1.Header.Set("Authorization", "Bearer "+d1.DeliveryToken)
	req1.Header.Set("Content-Type", "application/json")
	resp1, err := client.Do(req1)
	if err != nil || resp1.StatusCode != http.StatusOK {
		t.Fatalf("deliver app-cb-1: resp=%v err=%v", resp1, err)
	}
	_ = resp1.Body.Close()

	if err := a1.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart Application against the same root with an idle resident engine.
	e2 := newCallbackAppEngine(true)
	a2 := openApp(e2)
	defer a2.Close()

	if a2.eventCallbacks == nil || a2.eventCallbacks.Addr() != firstAddr {
		t.Fatalf("restarted Application did not preserve loopback listener addr: got=%v want=%s", a2.eventCallbacks, firstAddr)
	}

	// An in-flight watcher from before restart delivers app-cb-2 to the original URL!
	req2, _ := http.NewRequest(http.MethodPost, d2.URL, strings.NewReader(`{"from":"after-restart"}`))
	req2.Header.Set("Authorization", "Bearer "+d2.DeliveryToken)
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := client.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("deliver app-cb-2 after restart: resp=%v err=%v", resp2, err)
	}
	_ = resp2.Body.Close()

	// Wait for the resident to receive an English unread reminder wake!
	var woke api.SystemMessage
	select {
	case woke = <-e2.woke:
	case <-time.After(6 * time.Second):
		t.Fatal("restarted resident did not receive local callback wake")
	}
	if woke.Source != api.SystemCallback ||
		(!strings.Contains(woke.Text, "You have 1 unread local event callback.") && !strings.Contains(woke.Text, "You have 2 unread local event callbacks.")) {
		t.Fatalf("unexpected wake message: %+v", woke)
	}

	// Inbox contains both surviving letters.
	inbox := a2.companion.CallTool(t.Context(), "bot_schedule", json.RawMessage(`{"request":{"type":"inbox"}}`))
	if inbox.IsError || inbox.StructuredContent["data"].(map[string]any)["total"] != 2 {
		t.Fatalf("expected 2 unread callbacks across restart, got %+v", inbox.StructuredContent)
	}
	for _, id := range []string{"app-cb-1", "app-cb-2"} {
		page := a2.companion.CallTool(t.Context(), "bot_schedule", json.RawMessage(`{"request":{"type":"read_callback","id":"`+id+`"}}`))
		if page.IsError || page.OnDelivery == nil {
			t.Fatalf("read_callback %s failed: %+v", id, page)
		}
		page.OnDelivery(true)
	}
	ctxAfter := a2.companion.CallTool(t.Context(), "bot_schedule", json.RawMessage(`{"request":{"type":"context"}}`))
	if ctxAfter.IsError || ctxAfter.StructuredContent["unreadCallbacks"] != 0 {
		t.Fatalf("expected 0 unread after reading both letters, got %+v", ctxAfter.StructuredContent)
	}
}

func TestBindResidentFailurePreservesActiveEventCallbackNotifier(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "runtime.json"), []byte(`{"runtime":"fixture","cliPath":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	d := callbackfixture.Seed(t, root, "fixture", time.Now(), callbackfixture.Request{ID: "still-alive"})["still-alive"]
	activeEngine := newCallbackAppEngine(true)
	a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
		return providerFactory{
			ID:   id,
			Open: func(providerConfig) (api.Engine, error) { return activeEngine, nil },
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	// Simulate a same-provider candidate preparePeer whose bindResident fails
	// in ConfigureBotTools and then closes its candidate bot.Runtime.
	failingEngine := newTestEngine()
	failingEngine.bindErr = os.ErrPermission
	if _, err := a.preparePeer(failingEngine, api.RuntimeSettings{Runtime: "fixture"}); err == nil {
		t.Fatal("expected preparePeer to fail when ConfigureBotTools fails")
	}

	// A legacy delivery must still wake the active resident.
	req, _ := http.NewRequest(http.MethodPost, d.URL, strings.NewReader(`{"alive":true}`))
	req.Header.Set("Authorization", "Bearer "+d.DeliveryToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("deliver still-alive failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	select {
	case woke := <-activeEngine.woke:
		if woke.Source != api.SystemCallback || !strings.Contains(woke.Text, "You have 1 unread local event callback.") {
			t.Fatalf("unexpected wake message: %+v", woke)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("active resident stopped receiving callback wakes after candidate bind failure")
	}
}

func TestApplicationCallbackStorageFailureKeepsScheduler(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "runtime.json"), []byte(`{"runtime":"fixture","cliPath":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "event-callbacks.sqlite")
	if err := os.WriteFile(path, []byte("damaged fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	engine := newCallbackAppEngine(true)
	a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) { return engine, nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if a.eventCallbacks != nil {
		t.Fatal("opened damaged ledger")
	}
	contextResult := a.companion.CallTool(t.Context(), "bot_schedule", []byte(`{"request":{"type":"context"}}`))
	if contextResult.IsError || contextResult.StructuredContent["unreadCallbacks"] != nil || contextResult.StructuredContent["eventCallbackAvailable"] != false {
		t.Fatal("lost clock or claimed an empty inbox")
	}
	for _, q := range []string{`{"request":{"type":"inbox"}}`, `{"request":{"type":"list","kind":"callback"}}`} {
		if !a.companion.CallTool(t.Context(), "bot_schedule", []byte(q)).IsError {
			t.Fatal("damaged history reported as empty")
		}
	}
	if result := a.companion.CallTool(t.Context(), "bot_schedule_update", []byte(`{"request":{"type":"after","seconds":300,"id":"later","context":"check"}}`)); result.IsError {
		t.Fatal("damaged history blocked timer")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "damaged fixture" {
		t.Fatal("damaged ledger replaced")
	}
}
