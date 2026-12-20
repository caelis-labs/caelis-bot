package acp

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func TestACPIdleRenewalKeepsHistoryAndUsesNewBotConfiguration(t *testing.T) {
	options := fixtureOptions(t, "bridge")
	e := fixtureEngine(t, options, false)
	tools := &api.ToolConnection{
		NotebookDirectory: options.Notebook, Command: options.Agent.Command,
		PublishCaelisMCP: func(dir string) (string, error) { return filepath.Join(dir, "unused.json"), nil },
		PublishScopedMCP: func(dir, scope string) (string, error) { return filepath.Join(dir, scope+".json"), nil },
	}
	if err := e.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := e.resident
	oldConnection := old.connection
	oldOwner := e.Snapshot().RuntimeOwner
	if _, err := e.Submit(t.Context(), api.Submission{ID: "old-user", Text: "first"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
	head := e.ConversationState()
	if err := e.UpdateBotPlugins(t.Context(), plugins.Selection{Revision: 7, SkillRoots: []string{filepath.Join(options.Notebook, "plugin")}}); err != nil {
		t.Fatal(err)
	}
	commits := 0
	ctx := api.WithRenewalCommit(t.Context(), func(_ string, adopt func() error) error {
		commits++
		return adopt()
	})
	if err := e.RenewIdleConversation(ctx, "idle-1", head); err != nil || e.ConversationState().Session == old.Session {
		t.Fatalf("renewal = %q %v", e.ConversationState().Session, err)
	}
	nextID := e.ConversationState().Session
	if err := e.RenewIdleConversation(ctx, "idle-1", head); err != nil || e.ConversationState().Session != nextID || commits != 1 {
		t.Fatalf("original renewal replay: %s %v, commits=%d", e.ConversationState().Session, err, commits)
	}
	view := e.Snapshot()
	if !view.CanSend || view.RuntimeOwner == oldOwner {
		t.Fatalf("renewal lost new ingress: %+v", view)
	}
	if oldConnection.tools.Plugins.Revision != 0 || e.resident.connection.tools.Plugins.Revision != 7 {
		t.Fatal("Bot selection changed old running configuration or was lost on rotation")
	}
	if _, err := e.Submit(t.Context(), api.Submission{ID: "new-user", Text: "new request"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" && v.LastReceipt.ID == "new-user" })
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened := fixtureEngine(t, options, false)
	if err := reopened.RenewIdleConversation(t.Context(), "idle-1", head); err != nil || reopened.ConversationState().Session != nextID {
		t.Fatalf("restart lost the original renewal receipt: %q %v", reopened.ConversationState().Session, err)
	}
}

func TestRenewalExitBeforeAndAfterNativeDispatch(t *testing.T) {
	for _, stage := range []string{"initialize", "session/new"} {
		t.Run(stage, func(t *testing.T) {
			opts := fixtureOptions(t, "renewal-exit")
			e := fixtureEngine(t, opts, false)
			if err := e.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			head := e.ConversationState()
			t.Setenv("BOT_TEST_ACP_EXIT", stage)
			err := e.RenewIdleConversation(t.Context(), "original", head)
			sent := stage == "session/new"
			if err == nil || errors.Is(err, api.ErrConversationRenewalUnknown) != sent {
				t.Fatalf("dispatch boundary: %v", err)
			}
			if err := e.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Setenv("BOT_TEST_ACP_EXIT", "")
			restarted := fixtureEngine(t, opts, false)
			if err := restarted.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			current := restarted.ConversationState()
			if !current.Idle || current.Session != head.Session {
				t.Fatal("lost original binding")
			}
			if sent {
				for _, id := range []string{"original", "later"} {
					if err := restarted.RenewIdleConversation(t.Context(), id, current); !errors.Is(err, api.ErrConversationRenewalUnknown) {
						t.Fatal("unconfirmed create was replayed", err)
					}
				}
			} else if err := restarted.RenewIdleConversation(t.Context(), "later", current); err != nil || restarted.ConversationState().Session == head.Session {
				t.Fatal("failed initialize prevented a later renewal", err)
			}
		})
	}
}
