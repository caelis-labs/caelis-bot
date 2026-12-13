package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

func TestConversationStartsWithoutNamingSetup(t *testing.T) {
	const originalID = "intro-original-fixture"
	const originalText = "你的名字是旧记录。"
	const memoryText = "# User memory\nRemember the existing preference.\n"
	for _, tc := range []struct {
		name, legacy string
		history      bool
	}{
		{name: "fresh"},
		{name: "pending", legacy: `{"version":1,"status":"pending","id":"intro-original-fixture","name":"旧记录","prompt":"你的名字是旧记录。"}`},
		{name: "unknown", legacy: `{"version":1,"status":"unknown","id":"intro-original-fixture","runtime":"codex","prompt":"你的名字是旧记录。"}`},
		{name: "accepted", legacy: `{"version":1,"status":"accepted","id":"intro-original-fixture","runtime":"codex","name":"旧记录"}`, history: true},
		{name: "accepted_without_name", legacy: `{"version":1,"status":"accepted","id":"intro-original-fixture","runtime":"codex"}`, history: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			legacyPath := filepath.Join(root, "bot-initialization.json")
			memoryPath := filepath.Join(root, "Notebook", "MEMORY.md")
			if err := os.MkdirAll(filepath.Dir(memoryPath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(memoryPath, []byte(memoryText), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.legacy != "" {
				if err := os.WriteFile(legacyPath, []byte(tc.legacy), 0600); err != nil {
					t.Fatal(err)
				}
				if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.history {
				log := chatlog.Open(filepath.Join(root, "chat.sqlite"))
				log.Observe([]api.Item{{ID: "input:" + originalID, RequestID: originalID, Kind: "user",
					Text: originalText, Status: "completed", SeenAt: time.Now().UnixMicro()}})
				activity, err := log.ConversationActivity(t.Context(), originalID, "", time.Time{}, nil)
				log.Close()
				if err != nil || !activity.Duplicate {
					t.Fatal("could not seed accepted chat history", err)
				}
			}

			var engine *routingEngine
			a, err := newApplication(root, Host{ResolveFiles: func([]string) ([]api.InputFile, error) { return nil, nil }}, func(id string) (providerFactory, error) {
				return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
					engine = newRoutingEngine(id, config)
					return engine, nil
				}}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close() })
			if a.NeedsSetup() != (tc.legacy == "") {
				t.Fatal("setup gate did not follow the saved Runtime choice")
			}
			first := api.Submission{ID: "manual-first", Text: "First manual message"}
			if tc.legacy == "" {
				if receipt, err := a.Backend.Submit(t.Context(), first); err != nil || receipt.ID != first.ID || receipt.Outcome != "rejected" {
					t.Fatal("fresh install submitted before selecting a Runtime", receipt, err)
				}
				seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-chat"}})
				if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", "codex", api.WorkExecutionSettings{Model: "codex-chat"}); err != nil {
					t.Fatal(err)
				}
			} else if err := a.Start(); err != nil {
				t.Fatal(err)
			}
			if err := a.Backend.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := a.companion.Tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if v := a.Backend.Snapshot(); a.NeedsSetup() || !v.CanSend {
				t.Fatal("ready connection did not admit chat", v)
			}
			second := api.Submission{ID: "manual-second", Text: "Second manual message"}
			for _, in := range []api.Submission{first, second} {
				if receipt, err := a.Backend.Submit(t.Context(), in); err != nil || receipt.Outcome != "accepted" {
					t.Fatal("manual message did not reach the resident", receipt, err)
				}
				engine.finish(in.ID)
			}
			engine.mu.Lock()
			inputs := slices.Clone(engine.deliveries)
			engine.mu.Unlock()
			if len(inputs) != 2 || inputs[0].ID != first.ID || inputs[0].Text != first.Text ||
				inputs[1].ID != second.ID || inputs[1].Text != second.Text {
				t.Fatal("unexpected resident submissions", inputs)
			}
			v := a.Backend.Snapshot()
			history := slices.DeleteFunc(slices.Clone(v.Items), func(item api.Item) bool { return item.RequestID != originalID })
			if tc.history && (len(history) != 1 || history[0].Text != originalText) || !tc.history && len(history) != 0 {
				t.Fatal("changed or fabricated a legacy chat item", history)
			}
			if got, err := os.ReadFile(memoryPath); err != nil || string(got) != memoryText {
				t.Fatal("existing MEMORY.md changed", err)
			}
			got, err := os.ReadFile(legacyPath)
			if tc.legacy == "" && !errors.Is(err, os.ErrNotExist) ||
				tc.legacy != "" && (err != nil || string(got) != tc.legacy) {
				t.Fatal("legacy setup file was created or changed", err)
			}
		})
	}
}
