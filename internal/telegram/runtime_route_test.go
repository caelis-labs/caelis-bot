package telegram

import (
	"context"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type routeFixtureEngine struct {
	api.Engine
	owner string
	seen  []string
}

func (e *routeFixtureEngine) Snapshot() api.Snapshot {
	return api.Snapshot{Connection: "ready", RuntimeOwner: e.owner, CanSend: true}
}

func (e *routeFixtureEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	e.seen = append(e.seen, in.ID)
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestTelegramRuntimeRouteKeepsOriginalInputLedger(t *testing.T) {
	codex := &routeFixtureEngine{owner: "codex-fixture"}
	caelis := &routeFixtureEngine{owner: "caelis-fixture"}
	back := backend.NewService(codex, nil, nil, nil, nil)
	bridge, client := testBridge(t, Host{
		Snapshot: back.Snapshot,
		Recovery: back.RecoveryState,
		Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			return backend.SubmitRemote(ctx, back, in, files)
		},
	})
	paired(bridge)
	input := func(id int) {
		t.Helper()
		if !bridge.input(t.Context(), client, message(id, 10, 20, "fixture request")) {
			t.Fatalf("Telegram fixture rejected update %d", id)
		}
	}
	input(1)
	choose := func(engine api.Engine) {
		t.Helper()
		if err := back.CommitRuntime(t.Context(), backend.RuntimeBinding{Engine: engine}, false, func() error { return nil }, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	choose(caelis)
	input(1) // Original delivery is still deduplicated after the route changes.
	input(2)
	choose(codex)
	input(3)
	if !slices.Equal(codex.seen, []string{"telegram:123:1", "telegram:123:3"}) ||
		!slices.Equal(caelis.seen, []string{"telegram:123:2"}) {
		t.Fatal("Telegram update escaped its selected owner or replayed", codex.seen, caelis.seen)
	}
}
