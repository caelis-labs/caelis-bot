package bot

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/hostfixture"
)

func TestLiveACPReminderAndNotebookCallback(t *testing.T) {
	agy, core := os.Getenv("CAELIS_BOT_TEST_AGY"), os.Getenv("CAELIS_BOT_TEST_SHELL_BINARY")
	if agy == "" || core == "" {
		t.Skip("requires isolated official agy and Shell-capable Core")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	store := hostfixture.New(t, core, "store")
	dir := filepath.Join(store.Root, "Notebook")
	e, err := acp.New(acp.Options{Agent: acp.AntigravityAgent(agy), Directory: filepath.Join(store.Root, "acp"), Notebook: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	store.IsolateRecoveryEnvironment(t)
	process, err := store.StartForeground(ctx)
	if err != nil {
		t.Fatal(err)
	}
	observer := caelis.NewNotebookObserver(api.RuntimeSettings{Runtime: "caelis", CaelisStore: store.Path}, dir)
	r, err := NewForRuntime(filepath.Join(store.Root, "bot.json"), acp.Antigravity, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.ConfigureShellObserver(observer)
	r.BindEngine(e)
	now := time.Now().UTC().Truncate(time.Second)
	r.now = func() time.Time { return now }
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !observer.ShellObservationAvailable(ctx) {
		select {
		case <-tick.C:
		case <-process.Done():
			t.Fatal("isolated Core exited before Shell readiness")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if _, err := r.Upsert(Schedule{ID: "live-clock", Label: "Synthetic timer", At: now.Add(time.Minute).Format(time.RFC3339), Prompt: "Reply with CLOCK_FIRED only. No tools."}); err != nil {
		t.Fatal(err)
	}
	command := platformObservation("printf '%s' '{\"ready\":true}'", "'{\"ready\":true}'")
	registerObservation(t, r, "live-shell", command, "event.ready == true")
	now = now.Add(time.Minute)
	var reminder, callback string
	for {
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if wake := r.State().Wake; wake != nil && wake.Status == "accepted" {
			reminder = wake.ID
		}
		for _, occurrence := range r.events.Snapshot().Occurrences {
			if occurrence.Status == "completed" {
				callback = occurrence.ID
			}
		}
		if reminder != "" && callback != "" && e.Snapshot().CanSend {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("timed out: reminder accepted=%t callback completed=%t phase=%s", reminder != "", callback != "", e.Snapshot().Phase)
		}
	}
	for _, id := range []string{reminder, callback} {
		if receipt := r.SystemReceipt(id); receipt.Outcome != "accepted" || e.SystemReceipt(id).Outcome != "accepted" {
			t.Fatalf("original receipt: %+v", receipt)
		}
	}
	revision := e.Snapshot().Revision
	for range 3 {
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if e.Snapshot().Revision != revision {
		t.Fatal("a settled occurrence was sent repeatedly")
	}
	t.Log("clock reminder and Core-shell condition retained separate accepted ACP receipts")
}
