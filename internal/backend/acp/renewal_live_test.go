package acp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

// The official CLI does the ACP handshake, native creation and prompt delivery.
// Only synthetic prompts and a loopback Gemini response are used.
func TestLiveAntigravityDailyRenewal(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY_RENEWAL")
	if binary == "" {
		t.Skip("requires an absolute path to the official agy CLI")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("expected absolute path")
	}
	root := t.TempDir()
	settings := filepath.Join(root, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(settings, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "settings.json"), []byte(`{"modelProvider":"gemini"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(strings.ToLower(req.URL.Path), "generatecontent") {
			http.NotFound(w, req)
			return
		}
		requests.Add(1)
		raw := `{"candidates":[{"content":{"role":"model","parts":[{"text":"synthetic-confirmed"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15}}`
		if strings.Contains(req.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", raw)
		} else {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, raw)
		}
	}))
	defer server.Close()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, root)
	}
	t.Setenv("GOOGLE_GEMINI_BASE_URL", server.URL)
	t.Setenv("GEMINI_API_KEY", "synthetic-local-only")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "localhost,127.0.0.1")
	a := AntigravityAgent(binary)
	a.Args = append(a.Args, "--disable-telemetry", "--include-default-customizations=false")
	opts := Options{Agent: a, Directory: root, Notebook: filepath.Join(root, "Notebook")}
	e := fixtureEngine(t, opts, false)
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.BindEngine(e)
	bridge, err := bot.Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bridge.Close)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := bridge.Config(exe)
	config.NotebookDirectory = opts.Notebook
	if err := e.ConfigureBotTools(config); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	start := time.Now()
	if err := e.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Log("connect", time.Since(start))
	prompt := func(id string) {
		t.Helper()
		before := requests.Load()
		start := time.Now()
		receipt, err := r.SubmitUser(ctx, api.Submission{ID: id, Text: "Synthetic test " + id}, nil)
		if err != nil || receipt.Outcome == "rejected" {
			t.Fatalf("submit outcome %s, error %T", receipt.Outcome, err)
		}
		submitted := time.Since(start)
		for v := e.Snapshot(); ; {
			if v.LastReceipt.ID == id && v.CanSend && e.ConversationState().Status == "completed" && v.LastReceipt.Outcome == "accepted" {
				if requests.Load() == before {
					t.Fatal("no synthetic provider response")
				}
				t.Logf("%s admission=%v outcome=%s completed=%v", id, submitted, receipt.Outcome, time.Since(start))
				return
			}
			if v.Phase == "failed" {
				t.Fatalf("failed with %d requests", requests.Load())
			}
			v, err = e.WaitSnapshot(ctx, v.Revision)
			if err != nil {
				t.Fatalf("awaiting original receipt: %v, requests=%d", err, requests.Load())
			}
		}
	}
	prompt("old")
	original := e.ConversationState()
	last := time.Now().AddDate(0, 0, -4)
	r.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
		return chatlog.Activity{LastUser: last, First: last}, nil
	})
	before := requests.Load()
	start = time.Now()
	switchCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := r.Tick(switchCtx); err != nil {
		t.Fatalf("renewal after %v: %v", time.Since(start), err)
	}
	t.Log("host switch", time.Since(start))
	fresh := e.ConversationState()
	if requests.Load() != before || fresh.Session == "" || fresh.Session == original.Session || fresh.ChatOwner == "" || fresh.ChatOwner == original.ChatOwner {
		t.Fatal("invalid new session or extra inference")
	}
	prompt("first")
	prompt("reuse")
	final := e.ConversationState()
	if final.Session != fresh.Session || e.ReadSubmissionReceipt("old").ChatOwner != original.ChatOwner ||
		e.ReadSubmissionReceipt("first").ChatOwner != fresh.ChatOwner || e.ReadSubmissionReceipt("reuse").ChatOwner != fresh.ChatOwner {
		t.Fatal("new session was not reused")
	}
}
