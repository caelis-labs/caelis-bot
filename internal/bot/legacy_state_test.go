package bot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestRetiredDreamAndHandoffFilesDoNotBlockOrDeleteUserData(t *testing.T) {
	for _, provider := range []string{"codex", "caelis", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			root := t.TempDir()
			dreamFile := filepath.Join(root, "dream-"+provider+".json")
			handoffFile := filepath.Join(root, "handoff-"+provider+".json")
			dreamBytes := []byte(`{"Version":1,"Attempt":{"ID":"old-dream","Session":"old","Turn":"t1","Outcome":"unknown"}}`)
			handoffBytes := []byte(`{"version":1,"callId":"old-handoff","source":"old","turn":"t1","text":"legacy summary","digest":"deadbeef"}`)
			if err := os.WriteFile(dreamFile, dreamBytes, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(handoffFile, handoffBytes, 0600); err != nil {
				t.Fatal(err)
			}
			vault, err := notebook.OpenVault(filepath.Join(root, "Notebook"))
			if err != nil {
				t.Fatal(err)
			}
			defer vault.Close()
			handoffMD := filepath.Join(vault.Path(), "HANDOFF.md")
			handoffMDBytes := []byte("<!-- caelis-dream: old-dream -->\nLegacy summary kept untouched.\n")
			if err := os.WriteFile(handoffMD, handoffMDBytes, 0600); err != nil {
				t.Fatal(err)
			}
			r, err := NewForRuntime(filepath.Join(root, "bot.json"), provider, nil)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
			r.now = func() time.Time { return now }
			engine := &idleConversationFixture{
				conversationStateEngine: conversationStateEngine{
					fakeEngine: fakeEngine{view: api.Snapshot{CanSend: true, ChatOwner: "owner-old"}, outcome: "accepted"},
					state:      api.ConversationState{Session: "old", Turn: "t1", Status: "completed", ChatOwner: "owner-old", Observed: true, Idle: true},
				},
			}
			r.BindEngine(engine)
			r.ConfigureIdleConversation(func(_ context.Context, _, owner string, _ time.Time) (chatlog.Activity, error) {
				if owner != "owner-old" {
					return chatlog.Activity{}, nil
				}
				return chatlog.Activity{First: now.Add(-100 * time.Hour), LastUser: now.Add(-80 * time.Hour)}, nil
			})
			if out := r.CallTool(t.Context(), "bot_dream", json.RawMessage(`{"handoff":"retired"}`)); !out.IsError {
				t.Fatal("retired bot_dream accepted")
			}
			if out := r.CallTool(t.Context(), "schedule", json.RawMessage(`{"request":{"type":"context"}}`)); out.IsError {
				t.Fatalf("legacy files blocked healthy tool: %+v", out)
			}
			if receipt, err := r.SubmitSystem(t.Context(), api.SystemMessage{ID: "sys-1", Source: api.SystemWorkerResult, Text: "done"}); err != nil || receipt.Outcome != "accepted" {
				t.Fatalf("legacy files blocked system delivery: %+v %v", receipt, err)
			}
			if receipt, err := r.SubmitUser(t.Context(), api.Submission{ID: "u1", Text: "hello"}, nil); err != nil || receipt.Outcome != "accepted" {
				t.Fatalf("legacy files blocked user submission: %+v %v", receipt, err)
			}
			if engine.calls != 1 || engine.state.Session != "fresh" {
				t.Fatalf("legacy files blocked direct RenewIdleConversation: renewals=%d session=%q", engine.calls, engine.state.Session)
			}
			for path, want := range map[string][]byte{
				dreamFile:   dreamBytes,
				handoffFile: handoffBytes,
				handoffMD:   handoffMDBytes,
			} {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != string(want) {
					t.Fatalf("user file %s modified or deleted: err=%v got=%q", path, err, got)
				}
			}
		})
	}
}
