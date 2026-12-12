package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type unusedSetupEngine struct {
	*updateEngine
	unused bool
}

func (e *unusedSetupEngine) CanLeaveUnsubmittedSetup() bool { return e.unused }
func TestFirstActivationExceptionDoesNotWeakenRuntimeRecovery(t *testing.T) {
	e := &unusedSetupEngine{updateEngine: &updateEngine{testEngine: newTestEngine(), snapshot: api.Snapshot{Phase: "unknown"}}, unused: true}
	a, _ := fixtureApp(t, e, Host{})
	if err := a.guardRuntimeActivation("caelis"); err != nil {
		t.Fatal("empty first setup blocked", err)
	}
	if err := a.guardRuntimeActivation("fixture"); err == nil {
		t.Fatal("same provider recovery bypassed")
	}
	if err := a.guardRuntimeChange(); err == nil {
		t.Fatal("ordinary runtime guard weakened")
	}
	e.unused = false
	if err := a.guardRuntimeActivation("caelis"); err == nil {
		t.Fatal("unknown work ignored")
	}
}

func TestFirstCodexActivationCommitsAfterThreadCreation(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		name := "direct"
		if failCommit {
			name = "retry"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			runtimePath := filepath.Join(root, "runtime.json")
			var engine *routingEngine
			a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
				return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
					engine = newRoutingEngine(id, config)
					engine.connectGate = func(context.Context) error {
						// Codex persists the empty thread before Connect returns ready.
						if err := os.WriteFile(config.ConversationFile, []byte(`{"version":1,"threadId":"first","unsubmitted":true}`), 0600); err != nil {
							return err
						}
						if failCommit {
							return os.Mkdir(runtimePath, 0700)
						}
						return nil
					}
					return engine, nil
				}}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if err := a.PreparePersonal(); err != nil {
				t.Fatal(err)
			}
			inputs := func() []routedInput {
				engine.mu.Lock()
				defer engine.mu.Unlock()
				return slices.Clone(engine.inputs)
			}
			seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-chat"}})
			ctx := t.Context()
			profile := api.RuntimeSettings{Runtime: "codex"}
			if _, err := a.Backend.ApplySetup(ctx, api.SetupRequest{Settings: profile, Action: "use-model", Model: "codex-chat"}); err != nil {
				t.Fatal(err)
			}
			input := api.Submission{ID: "first-request", Text: "synthetic first message"}
			if _, err := a.Backend.SaveDraft(api.Draft{Text: input.Text}); err != nil {
				t.Fatal(err)
			}
			if failCommit {
				if err := a.Backend.ActivateRuntime(ctx, profile); err == nil {
					t.Fatal("reported a choice without saving runtime.json")
				}
				if err := os.Remove(runtimePath); err != nil {
					t.Fatal(err)
				}
				if v := a.Backend.SetupOverview(); v.HasRuntimeChoice || !v.Onboarding || !a.NeedsSetup() {
					t.Fatal("uncommitted thread bypassed onboarding", v)
				}
				if v := a.Backend.Snapshot(); v.Connection != "ready" || v.ConnectionIssue != "setup_required" || v.CanSend || v.CanSteer {
					t.Fatal("ready adapter advertised admission before commit")
				}
				if r, err := a.Backend.Submit(ctx, input); err != nil || r.ID != input.ID || r.Outcome != "rejected" {
					t.Fatal("pre-dispatch refusal did not identify the original request", r, err)
				}
				if draft := a.Backend.Draft(); draft.Text != input.Text || draft.PendingSend || len(inputs()) != 0 {
					t.Fatal("local refusal changed the draft or sent input")
				}
			}
			if err := a.Backend.ActivateRuntime(ctx, profile); err != nil {
				t.Fatal(err)
			}
			if saved, err := backend.LoadRuntimeSettings(runtimePath, ""); err != nil || saved != profile {
				t.Fatal("first activation did not commit the selected runtime", saved, err)
			}
			if v := a.Backend.SetupOverview(); !v.HasRuntimeChoice || v.Onboarding || a.NeedsSetup() || !a.Backend.Snapshot().CanSend {
				t.Fatal("committed selection did not admit chat", v)
			}
			if r, err := a.Backend.Submit(ctx, input); err != nil || r.ID != input.ID || r.Outcome != "accepted" {
				t.Fatal("first submission refused", r, err)
			}
			if got := inputs(); len(got) != 1 || got[0].id != input.ID || got[0].model != "codex-chat" {
				t.Fatal("first submission did not reach the selected model exactly once", got)
			}
		})
	}
}

func TestCodexChoiceOnStartupWithoutRuntimeSettings(t *testing.T) {
	for _, tc := range []struct {
		name, binding string
		chosen        bool
	}{
		{"empty setup thread", `{"version":1,"threadId":"first","unsubmitted":true}`, false},
		{"legacy thread", `{"version":1,"threadId":"legacy"}`, true},
		{"prior receipt", `{"version":1,"threadId":"new","unsubmitted":true,"lastReceipt":{"id":"old-request","outcome":"accepted"}}`, true},
		{"renewed thread", `{"version":1,"threadId":"new","unsubmitted":true,"pastThreads":["old"]}`, true},
		{"unresolved input", `{"version":1,"threadId":"original","unsubmitted":true,"pending":{"id":"original-request"}}`, true},
		{"worker only", `{"version":1,"tasks":{}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "conversation.json"), []byte(tc.binding), 0600); err != nil {
				t.Fatal(err)
			}
			a, err := New(root, Host{})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if a.HasRuntimeChoice() != tc.chosen || a.NeedsSetup() == tc.chosen {
				t.Fatal("unexpected startup admission", a.Backend.SetupOverview())
			}
		})
	}
}
