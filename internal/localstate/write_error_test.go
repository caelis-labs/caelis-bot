package localstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestWriteFailurePreservesCauseAndRedactsPrivatePath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private-document")
	if err := os.WriteFile(root, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	err := Write(filepath.Join(root, "child.json"), map[string]string{"secret": "never-in-diagnostics"})
	var failure *WriteError
	var pathError *os.PathError
	if !errors.As(err, &failure) || failure.Stage != "directory" || failure.Elapsed < 0 || !errors.As(err, &pathError) {
		t.Fatalf("missing write cause or timing: %v", err)
	}
	// A completed sub-tick operation may have zero elapsed time on Windows.
	// The held-admission case separately verifies the measured 2-second wait.
	t.Logf("failure stage=%s elapsed_ns=%d path_error=%t", failure.Stage, failure.Elapsed.Nanoseconds(), errors.As(err, &pathError))
	if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "never-in-diagnostics") {
		t.Fatal("diagnostic disclosed private data")
	}
}

func TestWriteTimeoutKeepsOriginalWriterAdmission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	gate, err := acquireWriter(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	err = Write(path, map[string]string{"state": "new"})
	var failure *WriteError
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &failure) || failure.Stage != "queue" || failure.Elapsed < 2*time.Second || failure.Completion != nil {
		t.Fatalf("missing bounded-wait diagnostic: %v", err)
	}
	if time.Since(before) < 2*time.Second || len(gate.slot) != 1 {
		t.Fatal("timeout released another writer's admission")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("timed-out admission performed a write")
	}
	gate.release()
	if err := Write(path, map[string]string{"state": "after-original-completion"}); err != nil {
		t.Fatal(err)
	}
}

func TestWriteTimeoutRetainsActualCommitResult(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "committed"
		if fail {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			release := make(chan struct{})
			err := write(path, map[string]int{"value": 1}, 100*time.Millisecond, false, func(path string, body [][]byte, a *writeAttempt) error {
				a.stage.Store(writeSync)
				<-release
				if fail {
					return a.run(writeRename, func() error { return os.ErrPermission })
				}
				return writeBytes(path, body, a)
			})
			close(release)
			var timeout *WriteError
			if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &timeout) || timeout.Completion == nil {
				t.Fatalf("in-flight wait lost writer result: %v", err)
			}
			select {
			case result := <-timeout.Completion:
				_, stat := os.Stat(path)
				if result.Elapsed < timeout.Elapsed || fail && (!errors.Is(result.Err, os.ErrPermission) || !errors.Is(stat, os.ErrNotExist)) ||
					!fail && (result.Err != nil || stat != nil) {
					t.Fatalf("wrong original writer outcome: result=%+v stat=%v", result, stat)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("writer completed without an observable result")
			}
		})
	}
}

func TestWriteAdmissionDeadlineBeforeReplacementKeepsCheckpoint(t *testing.T) {
	for _, stage := range []int32{writeContent, writeSync} {
		t.Run(writeStages[stage], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			synctest.Test(t, func(t *testing.T) {
				if err := WriteConfirmed(path, "pending"); err != nil {
					t.Fatal(err)
				}
				release := make(chan struct{})
				err := write(path, "dispatching", 2*time.Second, true, func(path string, body [][]byte, a *writeAttempt) error {
					a.stage.Store(stage)
					<-release
					return writeBytes(path, body, a)
				})
				close(release)
				var failure *WriteError
				if !errors.As(err, &failure) || !errors.Is(err, context.DeadlineExceeded) || failure.Stage != writeStages[stage] || failure.MayHavePublished || failure.Completion == nil {
					t.Fatalf("%s deadline did not fence replacement: %v", writeStages[stage], err)
				}
				if outcome := <-failure.Completion; !errors.Is(outcome.Err, context.DeadlineExceeded) {
					t.Fatalf("late writer was able to replace the checkpoint: %+v", outcome)
				}
			})
			if body, err := os.ReadFile(path); err != nil || string(body) != "\"pending\"\n" {
				t.Fatalf("pending checkpoint was lost: %q %v", body, err)
			}
		})
	}
}

func TestWriteAdmissionDeadlineDuringReplacementPreservesUncertainty(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.json")
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		err := write(path, "dispatching", 2*time.Second, true, func(path string, body [][]byte, a *writeAttempt) error {
			staged := filepath.Join(root, "staged.json")
			if err := os.WriteFile(staged, body[0], 0600); err != nil {
				return err
			}
			return a.replace(func() error {
				<-release
				// The native call already started before the timeout.
				return renameStateFile(nil, staged, path)
			})
		})
		close(release)
		var failure *WriteError
		if !errors.As(err, &failure) || !errors.Is(err, context.DeadlineExceeded) || failure.Stage != "rename" || !failure.MayHavePublished || failure.Completion == nil {
			t.Fatalf("in-flight replacement lost its uncertainty: %v", err)
		}
		if outcome := <-failure.Completion; outcome.Err != nil {
			t.Fatal(outcome.Err)
		}
	})
	if body, err := os.ReadFile(path); err != nil || string(body) != "\"dispatching\"\n" {
		t.Fatalf("late replacement was lost: %q %v", body, err)
	}
}

func TestWriteAdmissionDistinguishesReplacementFailures(t *testing.T) {
	for _, tt := range []struct {
		name             string
		stage            int32
		cause            error
		mayHavePublished bool
	}{
		{"rename rejected", writeRename, syscall.EACCES, false},
		{"rename outcome uncertain", writeRename, syscall.EIO, true},
		{"parent sync after replacement", writeParent, syscall.EACCES, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			err := write(path, "claim", 2*time.Second, true, func(_ string, _ [][]byte, a *writeAttempt) error {
				if tt.stage == writeParent {
					if err := a.replace(func() error { return nil }); err != nil {
						return err
					}
					return a.run(writeParent, func() error { return tt.cause })
				}
				return a.replace(func() error { return &os.LinkError{Op: "rename", Err: tt.cause} })
			})
			var failure *WriteError
			if !errors.As(err, &failure) || !errors.Is(err, tt.cause) || failure.Stage != writeStages[tt.stage] || failure.MayHavePublished != tt.mayHavePublished {
				t.Fatalf("unexpected replacement classification: %+v; may have published = %t", err, failure != nil && failure.MayHavePublished)
			}
		})
	}
}

func TestWriteAdmissionDeadlineRacingRenameRejection(t *testing.T) {
	for _, rejectionKnown := range []bool{true, false} {
		name := "rename still in flight"
		if rejectionKnown {
			name = "rename rejected before writer completed"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				err := write(path, "claim", 2*time.Second, true, func(_ string, _ [][]byte, a *writeAttempt) error {
					err := a.replace(func() error {
						if !rejectionKnown {
							<-release
						}
						return &os.LinkError{Op: "rename", Err: syscall.EACCES}
					})
					if rejectionKnown {
						<-release
					}
					return err
				})
				close(release)
				var failure *WriteError
				if !errors.As(err, &failure) || !errors.Is(err, context.DeadlineExceeded) || failure.Stage != "rename" ||
					failure.MayHavePublished != !rejectionKnown || failure.Completion == nil {
					t.Fatalf("deadline lost the observed replacement result: %+v; may have published = %t", err, failure != nil && failure.MayHavePublished)
				}
				outcome := <-failure.Completion
				var rejected *WriteError
				if !errors.As(outcome.Err, &rejected) || !errors.Is(outcome.Err, os.ErrPermission) || rejected.MayHavePublished {
					t.Fatalf("writer completion lost the definitive rejection: %+v", outcome)
				}
			})
		})
	}
}

func TestReadAfterWritesSeesLateAtomicReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		if err := Write(path, 1); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		err := write(path, 2, 100*time.Millisecond, false, func(path string, body [][]byte, a *writeAttempt) error {
			<-release
			return writeBytes(path, body, a)
		})
		var timeout *WriteError
		if !errors.As(err, &timeout) || timeout.Completion == nil {
			close(release)
			t.Fatalf("expected a writer that survived the deadline: %v", err)
		}
		type readResult struct {
			body []byte
			err  error
		}
		reader := make(chan readResult, 1)
		go func() {
			body, err := ReadAfterWrites(path)
			reader <- readResult{body, err}
		}()
		synctest.Wait()
		if len(reader) != 0 {
			t.Error("read overtook original writer")
		}
		close(release)
		result := <-reader
		if result.err != nil || string(result.body) != "2\n" {
			t.Fatalf("did not read original writer's replacement: %+v", result)
		}
	})
}

func TestWriteAdmissionParentCancellationBeforeReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := WriteConfirmed(path, "original"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var rename atomic.Bool
	result := make(chan error, 1)
	go func() {
		result <- writeContext(ctx, path, "new intent", time.Second, true, func(_ string, _ [][]byte, attempt *writeAttempt) error {
			attempt.stage.Store(writeSync)
			close(entered)
			<-release
			return attempt.replace(func() error {
				rename.Store(true)
				return nil
			})
		})
	}()
	<-entered
	cancel()
	close(release)
	var failure *WriteError
	if err := <-result; !errors.As(err, &failure) || !errors.Is(err, context.Canceled) || failure.MayHavePublished {
		t.Fatalf("cancellation misclassified: %+v", err)
	}
	if failure.Completion != nil && !errors.Is((<-failure.Completion).Err, context.Canceled) {
		t.Fatal("late writer did not preserve the cancellation")
	}
	if rename.Load() {
		t.Fatal("the canceled write entered native replacement")
	}
}

func TestLateWriterOwnsOnlyItsDocumentUntilCompletion(t *testing.T) {
	root := t.TempDir()
	path, other := filepath.Join(root, "task.json"), filepath.Join(root, "notice.json")
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		err := write(path, 1, 2*time.Second, false, func(path string, body [][]byte, a *writeAttempt) error {
			a.stage.Store(writeSync)
			<-release
			return writeBytes(path, body, a)
		})
		var first *WriteError
		if !errors.As(err, &first) || first.Stage != "sync" || first.Completion == nil {
			close(release)
			t.Fatal("lost late writer", err)
		}
		if err := Write(other, 42); err != nil {
			t.Error(err)
		}
		if b, err := ReadAfterWrites(other); err != nil || string(b) != "42\n" {
			t.Errorf("independent document %q %v", b, err)
		}
		if err := Write(path, 0); !errors.Is(err, context.DeadlineExceeded) || DescribeFailure(err).Stage != "queue" {
			t.Error("same path admission", err)
		}
		if _, err := ReadAfterWrites(path); !errors.Is(err, context.DeadlineExceeded) || DescribeFailure(err).Stage != "readback_queue" {
			t.Error("same path recovery", err)
		}
		checkGateReferences(t, path, 1)
		second := make(chan error, 1)
		go func() {
			second <- Write(path, PrepareWrite(func() (any, error) {
				if b, err := os.ReadFile(path); err != nil || string(b) != "1\n" {
					return nil, errors.New("second writer overtook first")
				}
				return 2, nil
			}))
		}()
		synctest.Wait()
		close(release)
		if res := <-first.Completion; res.Err != nil {
			t.Fatal(res.Err)
		}
		if err := <-second; err != nil {
			t.Fatal(err)
		}
		if b, err := ReadAfterWrites(path); err != nil || string(b) != "2\n" {
			t.Fatalf("final checkpoint %q %v", b, err)
		}
		synctest.Wait()
		checkGateReferences(t, path, 0)
	})
}
