package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

func TestSlowACPConversationConfirmationDoesNotBlockCodexSave(t *testing.T) {
	root := t.TempDir()
	if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
		t.Fatal(err)
	}
	engines := make(map[string]*routingEngine)
	enterACP := make(chan struct{})
	releaseACP := make(chan struct{})
	a, err := newApplication(root, Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
			engine := newRoutingEngine(id, config)
			engines[id] = engine
			if id == acp.Antigravity {
				engine.connectGate = func(ctx context.Context) error {
					close(enterACP)
					select {
					case <-releaseACP:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			return engine, nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	configureCatalogFixture(t, a, acp.Antigravity, "antigravity-chat", nil)
	seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-next"}})
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	old := make(chan error, 1)
	go func() {
		old <- a.Backend.SaveSelectedModel(ctx, "conversation", acp.Antigravity, api.WorkExecutionSettings{Model: "antigravity-chat"})
	}()
	select {
	case <-enterACP:
	case <-ctx.Done():
		t.Fatal("ACP did not reach resident Connect", ctx.Err())
	}
	newer := make(chan error, 1)
	go func() {
		newer <- a.Backend.SaveSelectedModel(ctx, "conversation", "codex", api.WorkExecutionSettings{Model: "codex-next"})
	}()
	if err := awaitConversationSelection(t, ctx, newer); err != nil {
		t.Fatalf("Codex confirmation did not succeed while ACP Connect was held: %v", err)
	}
	assertCodexConversationSelection(t, a, engines["codex"], "codex-next")
	t.Log("Codex model and active connection confirmed while the ACP handshake was held")
	close(releaseACP)
	var blocked *api.SetupBlockedError
	if err := awaitConversationSelection(t, ctx, old); !errors.As(err, &blocked) || blocked.Code != "conversation_selection_superseded" {
		t.Fatalf("late ACP confirmation did not report a superseded choice: %v", err)
	}
	assertCodexConversationSelection(t, a, engines["codex"], "codex-next")
	engines[acp.Antigravity].mu.Lock()
	oldSettings := engines[acp.Antigravity].execution
	engines[acp.Antigravity].mu.Unlock()
	if oldSettings.Model != "" {
		t.Fatalf("stale model was applied to the ACP connection: %+v", oldSettings)
	}
	if _, err := os.Stat(filepath.Join(root, "providers", acp.Antigravity, "execution.json")); !os.IsNotExist(err) {
		t.Fatalf("stale ACP preference was written: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := newApplication(root, Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
			return newRoutingEngine(id, config), nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	assertCodexConversationSelection(t, restarted, restarted.currentEngine().(*routingEngine), "codex-next")
	t.Log("ACP reply left the Codex connection, active runtime, and restart model intact")
}

func awaitConversationSelection(t *testing.T, ctx context.Context, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		t.Fatal("confirmation did not reach the expected event", ctx.Err())
		return ctx.Err()
	}
}

func assertCodexConversationSelection(t *testing.T, a *Application, engine *routingEngine, model string) {
	t.Helper()
	binding := a.Backend.CurrentRuntimeBinding()
	engine.mu.Lock()
	actual := engine.execution.Model
	engine.mu.Unlock()
	if binding.Engine != engine || a.currentEngine() != engine || binding.Settings.Runtime != "codex" || binding.Execution.Model != model || actual != model {
		t.Fatalf("expected Codex %s on the actual and saved connection, got %s/%s, actual %s", model, binding.Settings.Runtime, binding.Execution.Model, actual)
	}
}

func TestSlowACPModelWriteCannotReplaceNewerConversationChoice(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root := t.TempDir()
	if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
		t.Fatal(err)
	}
	var fixturePath string
	var acpEngine *acp.Engine
	var codexEngine *routingEngine
	a, err := newApplication(root, Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
			if id == acp.Antigravity {
				agent := acp.Agent{ID: id, Command: config.Settings.CLIPath, Args: []string{"--catalog-agent-fixture", fixturePath}}
				engine, err := acp.New(acp.Options{Agent: agent, Directory: filepath.Dir(config.ConversationFile), WorkRoot: config.WorkRoot, Execution: config.Execution}, false)
				acpEngine = engine
				return engine, err
			}
			codexEngine = newRoutingEngine(id, config)
			return codexEngine, nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturePath = configureCatalogFixture(t, a, acp.Antigravity, "original alternate", nil)
	defer a.Close()
	seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-next"}})
	save := func(id, model string) error {
		return a.Backend.SaveSelectedModel(ctx, "conversation", id, api.WorkExecutionSettings{Model: model})
	}
	if err := save(acp.Antigravity, "original"); err != nil {
		t.Fatal("connect the synthetic ACP resident:", err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixturePath+".hold-config", []byte(listener.Addr().String()), 0600); err != nil {
		t.Fatal(err)
	}
	pending := make(chan error, 1)
	go func() { pending <- save(acp.Antigravity, "alternate") }()
	held, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal("ACP did not reach the model write:", err)
	}
	defer held.Close()

	if err := save("codex", "codex-next"); err != nil {
		t.Fatal("Codex failed while the ACP model write was outstanding:", err)
	}
	assertCodexConversationSelection(t, a, codexEngine, "codex-next")
	if _, err := held.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var blocked *api.SetupBlockedError
	if err := awaitConversationSelection(t, ctx, pending); !errors.As(err, &blocked) || blocked.Code != "conversation_selection_superseded" {
		t.Fatalf("late ACP model write did not settle as superseded: %v", err)
	}
	actual, err := acpEngine.ConversationExecution(ctx)
	saved, loadErr := backend.LoadExecutionSettings(filepath.Join(root, "providers", acp.Antigravity, "execution.json"), api.ExecutionSettings{})
	if err != nil || loadErr != nil || actual.Model != "original" || saved.Model != "original" {
		t.Fatalf("superseded ACP update changed the original settings: actual %+v (%v), saved %+v (%v)", actual, err, saved, loadErr)
	}
	assertCodexConversationSelection(t, a, codexEngine, "codex-next")
	t.Log("Codex committed while ACP session/set_config_option was held; ACP restored the original model and kept its saved preference")
}

func TestConversationSelectionRecoversFromCanceledOrFailedConnect(t *testing.T) {
	for _, mode := range []string{"cancel", "failure", "close"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			root := t.TempDir()
			if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
				t.Fatal(err)
			}
			entered, fail := make(chan struct{}), make(chan struct{})
			connectResult := make(chan error, 1)
			var target *routingEngine
			a, err := newApplication(root, Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}, func(id string) (providerFactory, error) {
				return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
					engine := newRoutingEngine(id, config)
					if id == acp.Antigravity {
						target = engine
						engine.connectGate = func(ctx context.Context) error {
							close(entered)
							select {
							case <-fail:
								err := errors.New("synthetic handshake failure")
								connectResult <- err
								return err
							case <-ctx.Done():
								connectResult <- ctx.Err()
								return ctx.Err()
							}
						}
					}
					return engine, nil
				}}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			configureCatalogFixture(t, a, acp.Antigravity, "antigravity-chat", nil)
			defer a.Close()
			seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-chat"}})
			save := func(ctx context.Context, id string) error {
				return a.Backend.SaveSelectedModel(ctx, "conversation", id, api.WorkExecutionSettings{Model: id + "-chat"})
			}
			if err := save(ctx, "codex"); err != nil {
				t.Fatal(err)
			}
			original := a.currentEngine().(*routingEngine)
			attempt, stop := context.WithCancel(ctx)
			defer stop()
			done := make(chan error, 1)
			go func() { done <- save(attempt, acp.Antigravity) }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("target did not enter Connect")
			}

			switch mode {
			case "cancel":
				stop()
			case "failure":
				close(fail)
			case "close":
				closed := make(chan error, 1)
				go func() { closed <- a.Close() }()
				if err := awaitConversationSelection(t, ctx, closed); err != nil {
					t.Fatal(err)
				}
			}
			if err := awaitConversationSelection(t, ctx, done); err == nil || (mode == "failure" && err.Error() != "setup_blocked_worker_runtime_unavailable") || (mode != "failure" && err.Error() != "model_selection_unconfirmed") {
				t.Fatalf("unexpected product confirmation result after %s: %v", mode, err)
			}
			if err := awaitConversationSelection(t, ctx, connectResult); (mode != "failure") != errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected native connection result after %s: %v", mode, err)
			}
			assertCodexConversationSelection(t, a, original, "codex-chat")
			saved, err := backend.LoadRuntimeSettings(filepath.Join(root, "runtime.json"), "")
			if err != nil || saved.Runtime != "codex" {
				t.Fatalf("failed confirmation changed the saved route: %+v %v", saved, err)
			}
			if mode == "close" {
				target.testEngine.mu.Lock()
				stops := target.testEngine.closed
				target.testEngine.mu.Unlock()
				if stops != 1 {
					t.Fatalf("destination engine closed %d times", stops)
				}
				return
			}
			target.mu.Lock()
			target.connectGate = nil
			target.mu.Unlock()
			if err := save(ctx, acp.Antigravity); err != nil || a.Backend.RuntimeSettings().Runtime != acp.Antigravity {
				t.Fatalf("explicit retry did not connect the original destination: %v", err)
			}
		})
	}
}
