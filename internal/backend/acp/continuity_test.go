package acp

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func TestACPRepeatedHandoffKeepsOriginalDecisionsAndUsesNewBotConfiguration(t *testing.T) {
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
	input := api.Submission{ID: "old-user", Text: "needs-permission needs-answer"}
	if _, err := e.Submit(t.Context(), input, nil); err != nil {
		t.Fatal(err)
	}
	oldApproval := waitFor(t, e, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
	call, ok := e.ResidentMCPInvocation(oldConnection.scope, "dream-call")
	if !ok {
		t.Fatal("original stdio owner missing")
	}
	if err := e.UpdateBotPlugins(t.Context(), plugins.Selection{Revision: 7, SkillRoots: []string{filepath.Join(options.Notebook, "plugin")}}); err != nil {
		t.Fatal(err)
	}
	commits := 0
	ctx := api.WithRenewalCommit(t.Context(), func(_ string, adopt func() error) error {
		commits++
		return adopt()
	})
	id, err := e.RenewAfterTool(ctx, call)
	if err != nil || id == old.Session {
		t.Fatalf("renewal = %q %v", id, err)
	}
	again, err := e.RenewAfterTool(ctx, call)
	if err != nil || again != id || commits != 1 {
		t.Fatalf("original renewal replay: %s %v, commits=%d", again, err, commits)
	}
	view := e.Snapshot()
	if !view.CanSend || view.RuntimeOwner == oldOwner || len(view.Approvals) != 1 || view.Approvals[0].ID != oldApproval.ID {
		t.Fatalf("handoff lost original approval or new ingress: %+v", view)
	}
	if got, ok := e.ResidentMCPInvocation(oldConnection.scope, "old-followup"); !ok || got.Session != old.Session || got.Turn != call.Turn {
		t.Fatal("old stdio call moved to the successor")
	}
	if oldConnection.tools.Plugins.Revision != 0 || e.resident.connection.tools.Plugins.Revision != 7 {
		t.Fatal("Bot selection changed old running configuration or was lost on rotation")
	}
	if _, err := e.Submit(t.Context(), api.Submission{ID: "new-user", Text: "new request"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
	if err := e.Decide(t.Context(), api.Decision{ID: oldApproval.ID, Choice: "allow-original"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool {
		return approvalByAction(v.Approvals, "question").ID != ""
	})
	oldQuestion := approvalByAction(e.Snapshot().Approvals, "question")
	if err := e.Decide(t.Context(), api.Decision{ID: oldQuestion.ID, Choice: "accept", Answers: map[string][]string{"value": {"one"}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool {
		return slices.ContainsFunc(v.Items, func(i api.Item) bool {
			return i.Kind == "assistant" && i.ChatOwner == oldOwner && i.Status == "completed"
		})
	})
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened := fixtureEngine(t, options, false)
	if got, err := reopened.RenewAfterTool(t.Context(), call); err != nil || got != id {
		t.Fatalf("restart lost the original handoff receipt: %q %v", got, err)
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
