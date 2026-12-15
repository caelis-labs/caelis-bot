package localstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubmissionWaitsForExactlyOneLocalIntent(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		writes  int
		success bool
	}{
		{"queue", 2, true}, {"queue-then-late", 2, true}, {"late", 1, true}, {"failed", 1, false}, {"uncertain", 1, false}, {"stalled", 1, false}, {"cancelled", 1, false}, {"persistent", 2, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				writes := 0
				err := writeSubmission(ctx, func() error {
					writes++
					if writes == 2 && tc.mode != "persistent" && tc.mode != "queue-then-late" {
						return nil
					}
					failure := &WriteError{Err: context.DeadlineExceeded, Stage: "queue"}
					if tc.mode == "cancelled" {
						cancel()
					}
					if tc.mode == "queue" || tc.mode == "cancelled" || tc.mode == "persistent" || tc.mode == "queue-then-late" && writes == 1 {
						return failure
					}
					failure.MayHavePublished = true
					if tc.mode == "uncertain" {
						return failure
					}
					done := make(chan WriteCompletion, 1)
					failure.Completion = done
					if tc.mode != "stalled" {
						go func() {
							time.Sleep(60 * time.Millisecond)
							var err error
							if tc.mode == "failed" {
								err = errors.New("failed")
							}
							done <- WriteCompletion{Err: err}
						}()
					}
					return failure
				})
				if writes != tc.writes || (err == nil) != tc.success {
					t.Fatalf("writes=%d, error=%v", writes, err)
				}
			})
		})
	}
}

// Unlike a retry that has already been refused, cancellation cannot recall a
// native move. The owner must see its one final result and remove only the
// abandoned local reservation. The HTTP boundary has not been crossed.
func TestCancelledSubmissionDuringReplacement(t *testing.T) {
	for _, reject := range []bool{false, true} {
		name := "published"
		if reject {
			name = "rejected"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path, staged := filepath.Join(dir, "journal.json"), filepath.Join(dir, "staged")
			if err := WriteConfirmed(path, "prior"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var mu sync.Mutex
			writes, restores := 0, 0
			state := "pending"
			release := make(chan struct{})
			err := writeSubmission(ctx, func() error {
				writes++
				return writeContext(ctx, path, state, time.Second, true, func(_ string, body [][]byte, a *writeAttempt) error {
					if err := os.WriteFile(staged, body[0], 0600); err != nil {
						return err
					}
					return a.replace(func() error {
						cancel()
						<-release
						if reject {
							return os.ErrPermission
						}
						return renameStateFile(nil, staged, path)
					})
				})
			})
			var failure *WriteError
			if writes != 1 || !errors.As(err, &failure) || !errors.Is(err, context.Canceled) || !failure.MayHavePublished || failure.Completion == nil {
				close(release)
				t.Fatalf("writes=%d, result=%v", writes, err)
			}
			mu.Lock()
			state = "prior"
			ReconcileUnsent(err, &mu, func() {
				restores++
				if err := WriteConfirmed(path, state); err != nil {
					t.Error(err)
				}
			})
			close(release)
			state = "new selection"
			mu.Unlock()
			select {
			case result := <-failure.Completion:
				if errors.Is(result.Err, os.ErrPermission) != reject {
					t.Fatal(result.Err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no original completion")
			}
			want, calls := "\"new selection\"\n", 1
			if reject {
				want, calls = "\"prior\"\n", 0
			}
			if got, err := ReadAfterWrites(path); err != nil || string(got) != want || restores != calls {
				t.Fatalf("checkpoint=%q, restores=%d, err=%v", got, restores, err)
			}
		})
	}
}

func TestUnsentAfterConfirmedPublication(t *testing.T) {
	var mu sync.Mutex
	mu.Lock()
	defer mu.Unlock()
	for _, published := range []bool{false, true} {
		calls := 0
		ReconcileUnsent(&WriteError{MayHavePublished: published}, &mu, func() { calls++ })
		if (calls == 1) != published {
			t.Fatalf("published=%v, restores=%d", published, calls)
		}
	}
}
