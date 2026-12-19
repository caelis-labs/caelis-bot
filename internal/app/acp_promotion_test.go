package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

func TestACPWorkerPromotionLeavesOtherConversationResponsive(t *testing.T) {
	for _, mode := range []string{"superseded", "promoted", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			testACPWorkerPromotion(t, mode)
		})
	}
}

func testACPWorkerPromotion(t *testing.T, mode string) {
	t.Helper()
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
		t.Fatal(err)
	}
	var promoting, confirmCodex atomic.Bool
	var targetOnce, codexOnce sync.Once
	targetResolved, codexRead := make(chan struct{}), make(chan struct{})
	host := Host{Diagnostics: diagnosticlog.New(filepath.Join(root, "Logs"))}
	a, err := newApplication(root, host, func(id string) (providerFactory, error) {
		if id == acp.Antigravity && promoting.Load() {
			targetOnce.Do(func() { close(targetResolved) })
		}
		return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
			if id != "codex" {
				return nil, fmt.Errorf("promotion opened a second owner for %s", id)
			}
			return newRoutingEngine(id, config), nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const acpModel = "fixture-model"
	path := configureCatalogFixture(t, a, acp.Antigravity, acpModel, nil)
	t.Setenv("CAELIS_BOT_PROMOTION_FIXTURE", path)
	defer a.Close()
	if state, err := a.setup.InspectSaved(ctx, acp.Antigravity); err != nil || state.State != "ready" {
		t.Fatalf("load synthetic ACP catalog: %s %v", state.State, err)
	}
	seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: "codex-next"}})
	codex := a.setup.catalogAdapters["codex"]
	inspect := codex.inspect
	codex.inspect = func(ctx context.Context, settings api.RuntimeSettings) (api.SetupState, error) {
		state, err := inspect(ctx, settings)
		if confirmCodex.Load() {
			codexOnce.Do(func() { close(codexRead) })
		}
		return state, err
	}
	a.setup.catalogAdapters["codex"] = codex
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	codexEngine := a.currentEngine().(*routingEngine)
	worker, err := a.localWork.settingsOwner(ctx, acp.Antigravity)
	if err != nil {
		t.Fatal(err)
	}
	retained, ok := worker.(*acp.Engine)
	if !ok {
		t.Fatalf("unexpected Worker owner %T", worker)
	}
	const taskID = "review-worker"
	workspace := filepath.Join(root, "Tasks", taskID)
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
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
	if err := os.WriteFile(path, []byte("block "+listener.Addr().String()), 0600); err != nil {
		t.Fatal(err)
	}
	workDone := make(chan error, 1)
	go func() {
		_, err := worker.StartWork(ctx, api.WorkStart{
			ID: taskID, Workspace: workspace,
			TaskStart:         api.TaskStart{RequestID: "review-start", Title: "Synthetic", Prompt: "Fixture"},
			ExecutionOverride: &api.WorkExecutionSettings{Model: acpModel},
		})
		workDone <- err
	}()
	held, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal("Worker did not reach session/new:", err)
	}
	defer held.Close()

	promotion, cancelPromotion := context.WithCancel(ctx)
	defer cancelPromotion()
	older := make(chan error, 1)
	promoting.Store(true)
	go func() {
		older <- a.Backend.SaveSelectedModel(promotion, "conversation", acp.Antigravity, api.WorkExecutionSettings{Model: acpModel})
	}()
	select {
	case <-targetResolved:
	case <-ctx.Done():
		t.Fatal("ACP confirmation did not enter destination preparation")
	}
	if mode != "promoted" {
		confirmCodex.Store(true)
		newer := make(chan error, 1)
		go func() {
			newer <- a.Backend.SaveSelectedModel(ctx, "conversation", "codex", api.WorkExecutionSettings{Model: "codex-next"})
		}()
		select {
		case <-codexRead:
		case <-ctx.Done():
			t.Fatal("Codex did not read its catalog")
		}
		if err := awaitConversationSelection(t, ctx, newer); err != nil {
			t.Fatal("Codex confirmation with ACP held:", err)
		}
		assertCodexConversationSelection(t, a, codexEngine, "codex-next")
		t.Log("Codex confirmed before the Worker session/new reply was released")
	}

	closed := make(chan error, 1)
	if mode == "cancel" || mode == "close" {
		if mode == "cancel" {
			cancelPromotion()
		} else {
			go func() { closed <- a.Close() }()
		}
		if err := awaitConversationSelection(t, ctx, older); err == nil || err.Error() != "model_selection_unconfirmed" {
			t.Fatalf("unexpected cancellation result while the Worker was held: %v", err)
		}
	}
	if err := os.WriteFile(path, []byte(acpModel), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := held.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := awaitConversationSelection(t, ctx, workDone); err != nil {
		t.Fatal("original Worker admission after releasing session/new:", err)
	}
	if mode == "close" {
		if err := awaitConversationSelection(t, ctx, closed); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "promoted" {
		if err := awaitConversationSelection(t, ctx, older); err != nil || a.currentEngine() != retained {
			t.Fatalf("promotion did not reuse the original Worker owner: %v", err)
		}
	} else {
		if mode == "superseded" {
			var blocked *api.SetupBlockedError
			if err := awaitConversationSelection(t, ctx, older); !errors.As(err, &blocked) || blocked.Code != "conversation_selection_superseded" {
				t.Fatalf("expected superseded promotion, got %v", err)
			}
		}
		assertCodexConversationSelection(t, a, codexEngine, "codex-next")
		stored, err := backend.LoadRuntimeSettings(filepath.Join(root, "runtime.json"), "")
		if err != nil || stored.Runtime != "codex" {
			t.Fatalf("saved route after release: %s (%v)", stored.Runtime, err)
		}
		a.residentMu.RLock()
		promoted := a.residents[acp.Antigravity]
		a.residentMu.RUnlock()
		if promoted != nil {
			t.Fatal("late promotion attached a resident to the Worker")
		}
		if launches := catalogLaunches(t, path); launches != 2 {
			t.Fatalf("expected only catalog and original Worker launches, got %d", launches)
		}
	}
	if !retained.WorkMessageRecorded(api.TaskMessage{ID: taskID, RequestID: "review-start"}) {
		t.Fatal("original Worker request was lost")
	}
	snapshot := retained.Snapshot()
	for {
		view, err := retained.ReadWork(ctx, taskID)
		if err != nil || view.ID != taskID {
			t.Fatalf("original Worker binding was lost: %+v %v", view, err)
		}
		if view.Outcome == "accepted" || mode == "close" && view.Outcome == "unknown" {
			break
		}
		if view.Outcome != "unknown" && view.Outcome != "sent" {
			t.Fatalf("unexpected original Worker outcome: %s", view.Outcome)
		}
		snapshot, err = retained.WaitSnapshot(ctx, snapshot.Revision)
		if err != nil {
			t.Fatalf("original Worker receipt did not settle: %v", err)
		}
	}
}
