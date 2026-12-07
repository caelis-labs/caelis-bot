package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
)

func TestLiveACPReminderAndLocalCallback(t *testing.T) {
	agy := os.Getenv("CAELIS_BOT_TEST_AGY")
	if agy == "" {
		t.Skip("requires isolated official agy launcher")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	dir := filepath.Join(root, "Notebook")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	e, err := acp.New(acp.Options{Agent: acp.AntigravityAgent(agy), Directory: filepath.Join(root, "acp"), Notebook: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	callbacks, err := eventcallback.Start(root, eventcallback.Options{
		Now:             clock,
		CoalesceWindow:  time.Second,
		MinWakeInterval: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = callbacks.Close() })

	r, err := NewForRuntime(filepath.Join(root, "bot.json"), acp.Antigravity, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.now = clock
	r.ConfigureEventCallbacks(callbacks)
	r.BindEngine(e)

	if _, err := r.Upsert(Schedule{ID: "live-clock", Label: "Synthetic timer", At: now.Add(time.Minute).Format(time.RFC3339), Prompt: "Reply with CLOCK_FIRED only. No tools."}); err != nil {
		t.Fatal(err)
	}
	reg := invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"callback","id":"live-cb","label":"Live ACP callback","context":"Acknowledge live callback."}}`)
	delivery := reg.StructuredContent["delivery"].(map[string]any)
	headers := delivery["headers"].(map[string]string)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, delivery["url"].(string), strings.NewReader(`{"ready":true}`))
	req.Header.Set("Authorization", headers["Authorization"])
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback POST status = %d", resp.StatusCode)
	}

	now = now.Add(time.Minute)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var reminder, callbackWake string
	for {
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if wake := r.State().Wake; wake != nil && wake.Status == "accepted" {
			reminder = wake.ID
		}
		if callbackWake == "" {
			for id := range r.deliveries.state.Records {
				if strings.HasPrefix(id, "callback-wake:") {
					callbackWake = id
				}
			}
		}
		if reminder != "" && e.Snapshot().CanSend {
			if callbackWake != "" {
				break
			}
			// Wait for the callback wake once the reminder turn settles.
			if n, _ := callbacks.UnreadCount(acp.Antigravity); n == 0 {
				break
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("timed out: reminder=%q callbackWake=%q phase=%s", reminder, callbackWake, e.Snapshot().Phase)
		}
	}
	if receipt := r.SystemReceipt(reminder); receipt.Outcome != "accepted" || e.SystemReceipt(reminder).Outcome != "accepted" {
		t.Fatalf("original reminder receipt: %+v", receipt)
	}
	if callbackWake != "" {
		if receipt := r.SystemReceipt(callbackWake); receipt.Outcome != "accepted" || e.SystemReceipt(callbackWake).Outcome != "accepted" {
			t.Fatalf("original callback receipt: %+v", receipt)
		}
	}
	page := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read_callback","id":"live-cb"}}`)
	if page.OnDelivery != nil {
		page.OnDelivery(true)
	}
	raw, _ := json.Marshal(page.StructuredContent)
	if !strings.Contains(string(raw), `"ready":true`) {
		t.Fatalf("expected delivered payload, got %s", string(raw))
	}
	t.Log("clock reminder and local loopback HTTP callback retained separate accepted ACP receipts")
}
