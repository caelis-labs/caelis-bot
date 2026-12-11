package modelcatalog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func waitRefresh(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("catalog refresh did not finish")
	}
}

func TestSnapshotsSurviveRestartAndTransientFailure(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	store, err := Open[[]string](path)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := store.Read(ctx, "caelis", "store:principal")
	if err != nil || !initial.Observed.IsZero() || initial.Refreshing {
		t.Fatal(initial, err)
	}
	waitRefresh(t, store.Refresh("caelis", "store:principal", false, time.Second, func(context.Context) ([]string, error) {
		return []string{"first"}, nil
	}))
	first, err := store.Read(ctx, "caelis", "store:principal")
	if err != nil || first.Observed.IsZero() || len(first.Value) != 1 || first.Value[0] != "first" {
		t.Fatal(first, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open[[]string](path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	waitRefresh(t, store.Refresh("caelis", "store:", false, time.Second, func(context.Context) ([]string, error) {
		return nil, errors.New("isolated source unavailable")
	}))
	stale, err := store.Read(ctx, "caelis", "store:")
	if err != nil || !stale.Failed || !stale.Observed.Equal(first.Observed) || len(stale.Value) != 1 || stale.Value[0] != "first" {
		t.Fatal(stale, err)
	}
	for _, account := range []struct{ source, identity string }{{"caelis", "other-store:"}, {"caelis", "store:other-principal"}, {"codex", "store:principal"}} {
		other, err := store.Read(ctx, account.source, account.identity)
		if err != nil || !other.Observed.IsZero() {
			t.Fatal("snapshot crossed identity", account, other, err)
		}
	}
}

func TestRefreshCoalescesAndFencesOlderAccountResults(t *testing.T) {
	store, err := Open[string](filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	release := make(chan struct{})
	load := func(ctx context.Context) (string, error) {
		select {
		case <-release:
			return "old account", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	old := store.Refresh("codex", "first", false, time.Second, load)
	if duplicate := store.Refresh("codex", "first", true, time.Second, load); duplicate != old {
		t.Fatal("manual refresh duplicated the source probe")
	}
	other := store.Refresh("antigravity", "first", false, time.Second, func(context.Context) (string, error) { return "other source", nil })
	waitRefresh(t, other)
	store.Invalidate("codex", true)
	next := store.Refresh("codex", "second", true, time.Second, func(context.Context) (string, error) { return "new account", nil })
	waitRefresh(t, next)
	close(release)
	waitRefresh(t, old)
	state, err := store.Read(t.Context(), "codex", "second")
	if err != nil || state.Value != "new account" {
		t.Fatal(state, err)
	}
	if state, err := store.Read(t.Context(), "codex", "first"); err != nil || state.Value != "" {
		t.Fatal("old account became visible", state, err)
	}
}
