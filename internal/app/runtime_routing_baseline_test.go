package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type recoveringFixtureEngine struct {
	*switchEngine
	observed chan struct{}
}

func (e *recoveringFixtureEngine) Connect(ctx context.Context) error {
	err := e.switchEngine.Connect(ctx)
	close(e.observed)
	return err
}

func TestFedoraLegacySelectionsStayInactiveAfterRestart(t *testing.T) {
	root := t.TempDir()
	legacy := `{"conversation":{"runtime":"codex","selection":{"model":"old-chat"},"revision":2,"state":"recovering"},"work":{"runtime":"codex","selection":{"model":"old-work"},"revision":3,"state":"recovering"}}`
	for file, body := range map[string]string{
		"runtime.json":          `{"version":1,"runtime":"caelis"}`,
		"worker-runtime.json":   `{"version":1,"runtime":"caelis"}`,
		"model-selections.json": legacy,
		"conversation.json":     `{"version":1,"threadId":"original-codex-thread"}`,
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	storeWorkerModel(t, root, "caelis", api.WorkExecutionSettings{Model: "current-caelis-worker"})
	for _, codexOnline := range []bool{false, true} {
		observed := make(chan struct{})
		a, err := newApplication(root, Host{}, func(id string) (providerFactory, error) {
			return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) {
				e := &switchEngine{testEngine: newTestEngine(), id: id}
				if id == "codex" {
					if !codexOnline {
						e.failure = errors.New("fixture Codex unavailable")
					}
					return &recoveringFixtureEngine{switchEngine: e, observed: observed}, nil
				}
				return e, nil
			}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close() })
		if err := a.Start(); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, observed)
		session, err := backend.LoadRuntimeSettings(filepath.Join(root, "runtime.json"), "")
		worker, workerErr := a.Backend.LocalWorkerSelection()
		if err != nil || workerErr != nil || session.Runtime != "caelis" || a.Backend.ProviderInfo().ID != "caelis" ||
			worker.Runtime != "caelis" || worker.Work.Model != "current-caelis-worker" {
			t.Fatal("recovering preference displaced effective Caelis", session, worker, err, workerErr)
		}
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(root, "model-selections.json"))
		if err != nil || string(data) != legacy {
			t.Fatal("startup rewrote the legacy preference journal", err)
		}
	}
}
