package modelcatalog

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCatalogColdWarmExpiryAndFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache Cache[string]
		var calls atomic.Int32
		started, release := make(chan struct{}), make(chan struct{})
		value, failure := "original", errors.New("fixture offline")
		var offline bool
		load := func(context.Context) (string, error) {
			if calls.Add(1) == 1 {
				close(started)
				<-release
			}
			if offline {
				return "", failure
			}
			return value, nil
		}
		read := func(ctx context.Context, force bool, contains func(string) bool) (string, error) {
			return cache.Read(ctx, "antigravity", "account", force, contains, time.Second, load)
		}
		done := make(chan string, 2)
		for range 2 {
			go func() {
				v, err := read(t.Context(), false, nil)
				if err != nil {
					t.Error(err)
				}
				done <- v
			}()
		}
		<-started
		synctest.Wait()
		close(release)
		if first, second := <-done, <-done; first != "original" || second != "original" || calls.Load() != 1 {
			t.Fatal(first, second, calls.Load())
		}
		value = "after-expiry"
		if got, err := read(t.Context(), false, nil); err != nil || got != "original" || calls.Load() != 1 {
			t.Fatal(got, err, calls.Load())
		}
		time.Sleep(Lifetime)
		if got, err := read(t.Context(), false, nil); err != nil || got != value || calls.Load() != 2 {
			t.Fatal(got, err, calls.Load())
		}
		offline = true
		if got, err := read(t.Context(), true, nil); !errors.Is(err, failure) || got != value || calls.Load() != 3 {
			t.Fatal(got, err, calls.Load())
		}
		if got, err := read(t.Context(), false, nil); err == nil || got != value || calls.Load() != 3 {
			t.Fatal(got, err, calls.Load())
		}
		offline = false
		value = "after-targeted-miss"
		time.Sleep(retryDelay)
		if got, err := read(t.Context(), false, func(v string) bool { return v == value }); err != nil || got != value || calls.Load() != 4 {
			t.Fatal(got, err, calls.Load())
		}
	})
}

func TestCatalogInvalidationFencesOldAccountAndKeepsOtherSource(t *testing.T) {
	var cache Cache[string]
	ctx := t.Context()
	load := func(context.Context) (string, error) { return "available", nil }
	if _, err := cache.Read(ctx, "codex", "account", false, nil, time.Second, load); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	old := make(chan error, 1)
	go func() {
		_, err := cache.Read(ctx, "antigravity", "first", false, nil, time.Second, func(context.Context) (string, error) {
			close(started)
			<-release
			return "old-account", nil
		})
		old <- err
	}()
	<-started
	cache.Invalidate("antigravity")
	if got, err := cache.Read(ctx, "antigravity", "second", false, nil, time.Second, load); err != nil || got != "available" {
		t.Fatal(got, err)
	}
	close(release)
	if err := <-old; !errors.Is(err, errChanged) {
		t.Fatal(err)
	}
	unexpected := func(context.Context) (string, error) { t.Error("warm catalog was reloaded"); return "", nil }
	for key, id := range map[string]string{"codex": "account", "antigravity": "second"} {
		if got, err := cache.Read(ctx, key, id, false, nil, time.Second, unexpected); err != nil || got != "available" {
			t.Fatal(got, err)
		}
	}
}
