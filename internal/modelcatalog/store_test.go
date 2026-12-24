package modelcatalog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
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
	initial, err := store.Read(ctx, "first-acp", "account-1")
	if err != nil || !initial.Observed.IsZero() || initial.Refreshing {
		t.Fatal(initial, err)
	}
	waitRefresh(t, store.Refresh("first-acp", "account-1", false, time.Second, func(context.Context) ([]string, error) {
		return []string{"first"}, nil
	}))
	first, err := store.Read(ctx, "first-acp", "account-1")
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
	waitRefresh(t, store.Refresh("first-acp", "account-1", true, time.Second, func(context.Context) ([]string, error) {
		return nil, errors.New("isolated source unavailable")
	}))
	stale, err := store.Read(ctx, "first-acp", "account-1")
	if err != nil || !stale.Failed || !stale.Observed.Equal(first.Observed) || len(stale.Value) != 1 || stale.Value[0] != "first" {
		t.Fatal(stale, err)
	}
	for _, account := range []struct{ source, identity string }{{"first-acp", "other-store:"}, {"first-acp", "store:other-principal"}, {"second-acp", "account-1"}} {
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
	old := store.Refresh("second-acp", "first", false, time.Second, load)
	if duplicate := store.Refresh("second-acp", "first", true, time.Second, load); duplicate != old {
		t.Fatal("manual refresh duplicated the source probe")
	}
	other := store.Refresh("antigravity", "first", false, time.Second, func(context.Context) (string, error) { return "other source", nil })
	waitRefresh(t, other)
	next := store.Refresh("second-acp", "second", true, time.Second, func(context.Context) (string, error) { return "new account", nil })
	waitRefresh(t, next)
	close(release)
	waitRefresh(t, old)
	state, err := store.Read(t.Context(), "second-acp", "second")
	if err != nil || state.Value != "new account" {
		t.Fatal(state, err)
	}
	if state, err := store.Read(t.Context(), "second-acp", "first"); err != nil || state.Value != "" {
		t.Fatal("old account became visible", state, err)
	}
}

func TestDemandRefreshBackoffAndClose(t *testing.T) {
	for _, persistent := range []bool{true, false} {
		store := Memory[string]()
		if persistent {
			var err error
			store, err = Open[string](filepath.Join(t.TempDir(), "observations.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
		}
		now := time.Unix(1700000000, 0)
		store.now = func() time.Time { return now }
		calls := 0
		read := func() Snapshot[string] {
			t.Helper()
			waitRefresh(t, store.Refresh("source", "A", false, time.Second, func(context.Context) (string, error) {
				calls++
				switch calls {
				case 1:
					return "first", nil
				case 2:
					return "", errors.New("offline")
				case 3:
					return "recovered", nil
				default:
					return "", ErrUnavailable
				}
			}))
			state, err := store.Read(t.Context(), "source", "A")
			if err != nil {
				t.Fatal(err)
			}
			return state
		}
		if read().Value != "first" || read().Value != "first" || calls != 1 {
			t.Fatal("cold/hot", calls)
		}
		now = now.Add(FreshFor)
		if got := read(); got.Value != "first" || !got.Failed || calls != 2 {
			t.Fatal("failure lost snapshot", got, calls)
		}
		now = now.Add(RetryAfter - time.Millisecond)
		if !read().Failed || calls != 2 {
			t.Fatal("backoff", calls)
		}
		now = now.Add(time.Millisecond)
		if got := read(); got.Value != "recovered" || got.Failed || calls != 3 {
			t.Fatal("recovery", got, calls)
		}
		now = now.Add(FreshFor)
		if got := read(); got.Value != "" || !got.Observed.IsZero() {
			t.Fatal("signed out", got)
		}
		entered := make(chan struct{})
		done := store.Refresh("source", "B", false, time.Minute, func(ctx context.Context) (string, error) { close(entered); <-ctx.Done(); return "late", nil })
		<-entered
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		default:
			t.Fatal("close did not drain discovery")
		}
	}
}

func TestIdleExpirationDoesNotWakeDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := Memory[string]()
		defer store.Close()
		calls := 0
		read := func() {
			<-store.Refresh("source", "account", false, time.Second, func(context.Context) (string, error) {
				calls++
				return "catalog", nil
			})
		}
		read()
		time.Sleep(24 * time.Hour) // Virtual time, including every expiry boundary.
		synctest.Wait()
		if calls != 1 {
			t.Fatal("idle observations", calls)
		}
		read()
		read()
		if calls != 2 {
			t.Fatal("demand observations", calls)
		}
	})
}
