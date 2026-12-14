package localstate

import (
	"context"
	"os"
	"path/filepath"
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
// Input admission must not publish after caller cancellation, or discard
// the input just because a reader briefly owned the previous document.
func TestWindowsSubmissionDuringReceiptReader(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		name := "released"
		if cancelled {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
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
				if err := <-done; err == nil {
					t.Fatal("cancelled write reported success")
				}
				want = "\"prior\"\n"
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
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
