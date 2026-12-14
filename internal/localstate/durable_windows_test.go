package localstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAtomicWriteSurvivesBriefReceiptReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := WriteConfirmed(path, map[string]string{"state": "waiting"}); err != nil {
		t.Fatal(err)
	}
	// os.Open's Windows handle does not share DELETE access. A UI polling the
	// receipt can therefore overlap its atomic replacement, without modifying it.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	done := make(chan error, 1)
	go func() { done <- WriteConfirmed(path, map[string]string{"state": "failed"}) }()
	select {
	case err := <-done:
		t.Fatalf("write ended while reader still held the destination: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receipt replacement did not recover after reader closed")
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "{\"state\":\"failed\"}\n" {
		t.Fatalf("receipt was not atomically replaced: %s %v", body, err)
	}
}

// A delayed Windows reader can outlast one MoveFileEx retry window.
// Cancellation stops further attempts. Releasing the reader at once can
// let an already issued move succeed. Also test a definitive refusal.
func TestWindowsSubmissionDuringReceiptReader(t *testing.T) {
	for _, name := range []string{"released", "cancelled", "overlap"} {
		t.Run(name, func(t *testing.T) {
			cancelled := name != "released"
			overlap := name == "overlap"
			path := filepath.Join(t.TempDir(), "journal.json")
			if err := WriteConfirmed(path, "prior"); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			done := make(chan error, 1)
			go func() { done <- SubmissionWriter(ctx)(path, "incoming") }()
			delay := 1150 * time.Millisecond
			if cancelled {
				delay = 200 * time.Millisecond
			}
			select {
			case err := <-done:
				t.Fatalf("admission stopped before release: %v", err)
			case <-time.After(delay):
			}
			want := "\"incoming\"\n"
			if cancelled {
				stop()
				err := <-done
				var failure *WriteError
				if !errors.As(err, &failure) || !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled write: %v", err)
				}
				if overlap {
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					var owner sync.Mutex
					owner.Lock()
					ReconcileUnsent(err, &owner, func() {
						if err := WriteConfirmed(path, "prior"); err != nil {
							t.Error(err)
						}
					})
					owner.Unlock()
				}
				if failure.Completion != nil {
					select {
					case final := <-failure.Completion:
						var result *WriteError
						if final.Err == nil && overlap {
							break
						}
						if !errors.As(final.Err, &result) || result.MayHavePublished || !errors.Is(result, context.Canceled) {
							t.Fatalf("cancelled retry: %v", final.Err)
						}
					case <-time.After(time.Second):
						t.Fatal("writer kept retrying after cancellation")
					}
				} else if !overlap && failure.MayHavePublished {
					t.Fatal("uncertain replacement without completion")
				}
				want = "\"prior\"\n"
			}
			if !overlap {
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !cancelled {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			body, err := ReadAfterWrites(path)
			if err != nil || string(body) != want {
				t.Fatalf("unexpected checkpoint %q, error %v", body, err)
			}
		})
	}
}
