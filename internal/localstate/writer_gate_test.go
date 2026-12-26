package localstate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func checkGateReferences(t *testing.T, path string, want int) {
	t.Helper()
	writersMu.Lock()
	defer writersMu.Unlock()
	gate, exists := writers[path]
	if exists != (want > 0) {
		t.Errorf("document gate present = %v, want %d active references", exists, want)
	} else if exists && gate.refs != want {
		t.Errorf("document gate has %d references, want %d", gate.refs, want)
	}
}

func TestWriterGateRetiresImmutableDocuments(t *testing.T) {
	root := t.TempDir()
	for i := range 8 {
		path := filepath.Join(root, fmt.Sprintf("%064x.json", i))
		if err := WriteConfirmed(path, i); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadAfterWrites(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := Write(path, PrepareWrite(func() (any, error) { return nil, os.ErrPermission })); !errors.Is(err, os.ErrPermission) {
			t.Fatal("preparation failure was lost", err)
		}
		checkGateReferences(t, path, 0)
	}
}

func TestWriterGateCancellationKeepsOtherWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const path = "shared"
		release := HoldWriterForTest(path)
		ctx, cancel := context.WithCancel(t.Context())
		cancelled := make(chan error, 1)
		go func() { cancelled <- WriteAdmissionContext(ctx, path, 1) }()
		reader := make(chan error, 1)
		finish := make(chan struct{})
		go func() {
			_, err := ReadAfterWritesWith(path, func(string) ([]byte, error) {
				<-finish
				return nil, nil
			})
			reader <- err
		}()
		synctest.Wait()
		checkGateReferences(t, path, 3)
		cancel()
		if err := <-cancelled; !errors.Is(err, context.Canceled) || DescribeFailure(err).Stage != "queue" {
			t.Error("lost queued cancellation", err)
		}
		checkGateReferences(t, path, 2)
		release()
		synctest.Wait()
		later := make(chan struct{}, 1)
		go func() {
			done := HoldWriterForTest(path)
			later <- struct{}{}
			done()
		}()
		synctest.Wait()
		checkGateReferences(t, path, 2)
		if len(later) != 0 {
			t.Error("new writer bypassed the waiting reader")
		}
		close(finish)
		if err := <-reader; err != nil {
			t.Fatal(err)
		}
		<-later
		synctest.Wait()
		checkGateReferences(t, path, 0)
	})
}

func TestWriterGateLastReleaseRacesNewArrival(t *testing.T) {
	var group sync.WaitGroup
	var active [4]atomic.Int32
	for range 8 {
		group.Go(func() {
			for i := range 128 {
				slot := i % len(active)
				_, err := ReadAfterWritesWith(fmt.Sprintf("race-%d", slot), func(string) ([]byte, error) {
					if active[slot].Add(1) != 1 {
						t.Error("one document had concurrent owners")
					}
					runtime.Gosched()
					active[slot].Add(-1)
					return nil, nil
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	group.Wait()
	for slot := range active {
		checkGateReferences(t, fmt.Sprintf("race-%d", slot), 0)
	}
}
