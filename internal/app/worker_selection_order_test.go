package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
)

func TestLateACPWorkerConfirmationCannotReplaceNewerCodexChoice(t *testing.T) {
	a, root := fixtureApp(t, newTestEngine(), Host{Diagnostics: diagnosticlog.New(t.TempDir())})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const acpModel = "fixture-model"
	path := configureCatalogFixture(t, a, acp.Antigravity, acpModel, nil)
	defer a.Close()
	state, err := a.setup.InspectSaved(ctx, acp.Antigravity)
	if err != nil || state.State != "ready" || len(state.Models) != 1 || state.Models[0].Value != acpModel {
		t.Fatalf("seed ACP catalog: %s %v", state.State, err)
	}
	codex := api.WorkExecutionSettings{Model: "fixture-codex", Effort: "medium", ServiceTier: "priority"}
	seedCatalog(t, a.setup, "codex", []api.ModelOption{{Model: codex.Model, Efforts: []string{"medium"}, ServiceTiers: []api.ServiceTier{{ID: "priority"}}}})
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
	old := make(chan error, 1)
	go func() {
		old <- a.Backend.SaveSelectedModel(ctx, "work", acp.Antigravity, api.WorkExecutionSettings{Model: acpModel})
	}()
	held, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal("ACP confirmation did not enter session/new validation", err)
	}
	defer held.Close()

	if err := a.Backend.SaveSelectedModel(ctx, "work", "codex", codex); err != nil {
		t.Fatal("held ACP confirmation delayed the Codex save", err)
	}
	before, err := a.Backend.LocalWorkerSelection()
	if err != nil || before.Runtime != "codex" || before.Work.Model != codex.Model || before.Work.Effort != codex.Effort || before.Work.ServiceTier != codex.ServiceTier {
		t.Fatalf("newer Codex confirmation was not authoritative while ACP was held: %s %+v %v", before.Runtime, before.Work, err)
	}
	t.Logf("while ACP session/new was held: %s %s %s %s", before.Runtime, before.Work.Model, before.Work.Effort, before.Work.ServiceTier)
	if _, err := held.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var olderErr error
	select {
	case olderErr = <-old:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	after, err := a.Backend.LocalWorkerSelection()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := newApplication(root, Host{Diagnostics: a.host.Diagnostics}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) {
			return newTestEngine(), nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := reopened.Backend.LocalWorkerSelection()
	if err != nil {
		t.Fatal(err)
	}
	savedCodex, err := reopened.localWork.savedWorkExecution("codex")
	if err != nil || savedCodex.Model != codex.Model || savedCodex.Effort != codex.Effort || savedCodex.ServiceTier != codex.ServiceTier {
		t.Fatalf("Codex-specific preference lost: %+v %v", savedCodex, err)
	}
	t.Logf("late ACP reply: %v; active after release: %s %s; reload from %s: %s %s; Codex-specific preference: %s %s %s",
		olderErr, after.Runtime, after.Work.Model, filepath.Base(root), persisted.Runtime, persisted.Work.Model, savedCodex.Model, savedCodex.Effort, savedCodex.ServiceTier)
	var superseded *api.SetupBlockedError
	if !errors.As(olderErr, &superseded) || superseded.Code != "worker_configuration_changed" {
		t.Fatalf("late ACP confirmation did not report a superseded choice: %v", olderErr)
	}
	if after.Runtime != "codex" || persisted.Runtime != "codex" || after.Work != persisted.Work {
		t.Fatalf("older ACP confirmation displaced the newer Codex choice in memory and on disk")
	}
}

func TestWorkerSelectionOrdersLegacyAndPickerCommits(t *testing.T) {
	for _, tc := range []struct {
		name, newer, want string
	}{
		{"same provider", "new", "new"},
		{"follow conversation", "follow", ""},
		{"rejected newer request", "invalid", "old"},
		{"canceled newer request", "canceled", "old"},
		{"shutdown", "shutdown", "initial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, root := fixtureApp(t, newTestEngine(), Host{Diagnostics: diagnosticlog.New(t.TempDir())})
			worker := a.localWork
			models := []api.ModelOption{{Model: "initial"}, {Model: "old"}, {Model: "new"}}
			seedCatalog(t, a.setup, "codex", models)
			save := func(ctx context.Context, model string) error {
				return a.Backend.SaveSelectedModel(ctx, "work", "codex", api.WorkExecutionSettings{Model: model})
			}
			if err := save(t.Context(), "initial"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			worker.validateModel = func(ctx context.Context, _ string, model api.WorkExecutionSettings) (bool, error) {
				if model.Model != "old" {
					return false, nil
				}
				close(entered)
				select {
				case <-release:
					return true, nil
				case <-ctx.Done():
					return true, ctx.Err()
				}
			}
			older := make(chan error, 1)
			go func() {
				_, err := worker.SaveLocalWorkerModel(ctx, api.WorkExecutionSettings{Model: "old"})
				older <- err
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("older confirmation did not begin validation")
			}
			var newerErr error
			switch tc.newer {
			case "follow":
				newerErr = a.Backend.SaveSelectedModel(ctx, "work", "conversation", api.WorkExecutionSettings{})
			case "canceled":
				canceled, stop := context.WithCancel(ctx)
				stop()
				newerErr = save(canceled, "new")
			case "shutdown":
				newerErr = a.Close()
			default:
				newerErr = save(ctx, tc.newer)
			}
			wantError := tc.newer == "invalid" || tc.newer == "canceled"
			if (newerErr != nil) != wantError {
				t.Fatalf("unexpected newer confirmation result: %v", newerErr)
			}
			close(release)
			select {
			case err := <-older:
				if (err == nil) != wantError {
					t.Fatalf("unexpected older confirmation result: %v", err)
				}
				if tc.newer == "shutdown" && !errors.Is(err, context.Canceled) {
					t.Fatalf("shutdown did not cancel validation: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("older confirmation did not finish")
			}

			restarted := workPool(root, "codex", nil)
			if err := restarted.loadSettings(); err != nil {
				t.Fatal(err)
			}
			for _, pool := range []*localWorkers{worker, restarted} {
				got, err := pool.LocalWorkerSelection()
				wantSource := "codex"
				if tc.newer == "follow" {
					wantSource = "conversation"
				}
				if err != nil || got.Runtime != wantSource || got.Work.Model != tc.want {
					t.Fatalf("selection = %s/%s (%v), want %s/%s", got.Runtime, got.Work.Model, err, wantSource, tc.want)
				}
			}
		})
	}
}
