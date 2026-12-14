// Package localstate persists small private product documents atomically.
package localstate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var writers sync.Map // One in-flight OS write per product document.

func writerGate(path string) chan struct{} {
	entry, _ := writers.LoadOrStore(path, make(chan struct{}, 1))
	return entry.(chan struct{})
}

// ReadAfterWrites reads a checkpoint after any writer that outlived its caller.
// A reopening owner must not rebuild state from a file about to be replaced.
func ReadAfterWrites(path string) ([]byte, error) {
	return ReadAfterWritesWith(path, os.ReadFile)
}

// ReadAfterWritesWith keeps owner-specific validation and size limits inside
// the same document gate. The deadline bounds queueing, not the read itself.
func ReadAfterWritesWith(path string, read func(string) ([]byte, error)) ([]byte, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	gate := writerGate(path)
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
		return read(path)
	case <-ctx.Done():
		return nil, &readWaitError{err: ctx.Err(), elapsed: time.Since(started)}
	}
}

func Write(path string, value any) error {
	return write(path, value, 2*time.Second, false, writeBytes)
}

// WriteAdmission is a bounded write for an intent that must precede dispatch.
// Its timeout prevents replacement if the writer has yet to enter that boundary.
func WriteAdmission(path string, value any) error {
	return WriteAdmissionContext(context.Background(), path, value)
}

// WriteAdmissionContext also fences a caller cancellation before replacement.
func WriteAdmissionContext(ctx context.Context, path string, value any) error {
	return writeContext(ctx, path, value, 2*time.Second, true, writeBytes)
}

// PrepareWrite supplies a value to Write or WriteAdmission after older
// writes on the same path finish. It runs in the caller within the same
// write budget. The caller still owns the value until encoding completes.
type PrepareWrite func() (any, error)

// EncodeDocument constructs a complete private JSON document synchronously
// under the owner's lock. Its segments must be immutable, including after
// timeout, since the disk writer can outlive the caller. All segments are
// written to one private staging file with the usual replacement fence.
type EncodeDocument func() ([][]byte, error)

func encodeDocument(value any) ([][]byte, error) {
	if encode, ok := value.(EncodeDocument); ok {
		parts, err := encode()
		if err != nil {
			return nil, err
		}
		return append(parts, []byte{'\n'}), nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return [][]byte{append(data, '\n')}, nil
}

func write(path string, value any, timeout time.Duration, guardPublication bool, commit func(string, [][]byte, *writeAttempt) error) error {
	return writeContext(context.Background(), path, value, timeout, guardPublication, commit)
}

func writeContext(parent context.Context, path string, value any, timeout time.Duration, guardPublication bool, commit func(string, [][]byte, *writeAttempt) error) error {
	if path == "" {
		return parent.Err()
	}
	// Encode under the owner's lock; a timed-out disk writer never reads its
	// mutable maps later. Disk timeout is not a successful durable receipt.
	attempt := &writeAttempt{started: time.Now()}
	if guardPublication {
		attempt.publication.Store(publicationPending)
	}
	prepare, deferred := value.(PrepareWrite)
	var body [][]byte
	if !deferred {
		encoded, err := encodeDocument(value)
		if err != nil {
			return attempt.failure(err)
		}
		body = encoded
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if guardPublication {
		attempt.ctx = ctx
	}
	gate := writerGate(path)
	attempt.stage.Store(writeQueue)
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return attempt.failure(ctx.Err())
	}
	if deferred && ctx.Err() == nil {
		attempt.stage.Store(writeEncode)
		prepared, err := prepare()
		if err != nil {
			<-gate
			return attempt.failure(err)
		}
		body, err = encodeDocument(prepared)
		if err != nil {
			<-gate
			return attempt.failure(err)
		}
	}
	if err := ctx.Err(); err != nil {
		<-gate
		return attempt.failure(err)
	}
	attempt.stage.Store(writeDispatch)
	done := make(chan WriteCompletion, 1)
	go func() {
		defer func() { <-gate }()
		err := commit(path, body, attempt)
		done <- WriteCompletion{Err: err, Elapsed: time.Since(attempt.started)}
	}()
	select {
	case result := <-done:
		return result.Err
	case <-ctx.Done():
		// Cancellation and replacement compete for the same pending attempt.
		attempt.publication.CompareAndSwap(publicationPending, publicationCancelled)
		failure := attempt.failure(ctx.Err())
		failure.Completion = done
		return failure
	}
}

// WriteConfirmed waits for the durable filesystem result. Use it for a
// publication boundary that must not release admission while a timed-out
// writer could still commit later. The caller owns the wait if storage stalls.
func WriteConfirmed(path string, value any) error {
	if path == "" {
		return nil
	}
	attempt := &writeAttempt{started: time.Now()}
	body, err := encodeDocument(value)
	if err != nil {
		return attempt.failure(err)
	}
	gate := writerGate(path)
	attempt.stage.Store(writeQueue)
	gate <- struct{}{}
	defer func() { <-gate }()
	return writeBytes(path, body, attempt)
}

func writeBytes(path string, body [][]byte, attempt *writeAttempt) error {
	if err := attempt.run(writeDirectory, func() error { return EnsurePrivateDirectory(filepath.Dir(path)) }); err != nil {
		return err
	}
	attempt.stage.Store(writeCreate)
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return attempt.failure(err)
	}
	defer os.Remove(f.Name())
	err = attempt.run(writeProtect, func() error { return ProtectOpenFile(f) })
	if err == nil {
		err = attempt.run(writeContent, func() error {
			for _, part := range body {
				if _, err := f.Write(part); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err == nil {
		err = attempt.run(writeSync, f.Sync)
	}
	closed := attempt.run(writeClose, f.Close)
	if err == nil {
		err = closed
	}
	if err == nil {
		err = attempt.replace(func() error { return renameStateFile(attempt.ctx, f.Name(), path) })
	}
	if err == nil {
		err = attempt.run(writeParent, func() error { return SyncParent(path) })
	}
	return err
}
