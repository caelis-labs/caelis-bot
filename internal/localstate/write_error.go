package localstate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"time"
)

// WriteError preserves the cause without exposing a document path or contents.
// On timeout, Stage is an observation of the still-running writer, not proof
// that it stopped or that the operation had no effect. Elapsed is total wait.
type WriteError struct {
	Stage   string
	Elapsed time.Duration
	Err     error
	// MayHavePublished marks a WriteAdmission whose replacement succeeded or
	// whose replacement result is uncertain when this error is returned.
	MayHavePublished bool
	// Completion is set only when the wait expired after starting the writer.
	// The original error remains a timeout even if this result confirms a
	// later commit. The single result is sent before releasing the writer gate.
	Completion <-chan WriteCompletion
}

// ReconcileWriteCompletion publishes the writer result after the owner has
// reconciled a timed-out attempt. Call it before returning the WriteError.
func (e *WriteError) ReconcileWriteCompletion(reconcile func(WriteCompletion)) {
	if e.Completion == nil {
		return
	}
	original := e.Completion
	settled := make(chan WriteCompletion, 1)
	e.Completion = settled
	go func() {
		result := <-original
		reconcile(result)
		settled <- result
	}()
}

type WriteCompletion struct {
	Err     error
	Elapsed time.Duration
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("local state write failed (stage=%s elapsed=%s cause=%s)", e.Stage, e.Elapsed.Truncate(time.Millisecond), writeErrorKind(e.Err))
}

func (e *WriteError) Unwrap() error { return e.Err }

func writeErrorKind(err error) string {
	var errno syscall.Errno
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &errno):
		return fmt.Sprintf("os_error_%d", errno)
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrNotExist):
		return "not_exist"
	default:
		return "other"
	}
}

const (
	writeEncode = iota
	writeQueue
	writeDispatch
	writeDirectory
	writeCreate
	writeProtect
	writeContent
	writeSync
	writeClose
	writeRename
	writeParent
)

var writeStages = [...]string{"encode", "queue", "dispatch", "directory", "create", "protect", "write", "sync", "close", "rename", "parent_sync"}

const (
	publicationUnrestricted uint32 = iota
	publicationPending
	publicationStarted
	publicationCancelled
	publicationRejected
	publicationReplaced
)

// errRenameBusy means every attempted replacement was explicitly denied.
// It is never evidence about an in-flight system call.
var errRenameBusy = errors.New("document replacement busy")

type writeAttempt struct {
	started     time.Time
	ctx         context.Context
	stage       atomic.Int32
	publication atomic.Uint32
}

func (a *writeAttempt) replace(operation func() error) error {
	if a.publication.Load() == publicationUnrestricted {
		return a.run(writeRename, operation)
	}
	if a.ctx != nil && a.ctx.Err() != nil {
		a.publication.CompareAndSwap(publicationPending, publicationCancelled)
		return a.failure(a.ctx.Err())
	}
	if !a.publication.CompareAndSwap(publicationPending, publicationStarted) {
		if a.ctx != nil && a.ctx.Err() != nil {
			return a.failure(a.ctx.Err())
		}
		return a.failure(context.DeadlineExceeded)
	}
	return a.run(writeRename, func() error {
		if a.ctx != nil && a.ctx.Err() != nil {
			a.publication.Store(publicationCancelled)
			return a.ctx.Err()
		}
		err := operation()
		switch {
		case err == nil:
			a.publication.Store(publicationReplaced)
		case errors.Is(err, os.ErrPermission), errors.Is(err, errRenameBusy):
			// A native rejection at rename leaves the old entry intact.
			// Record it before cleanup or delivery of the write result.
			a.publication.Store(publicationRejected)
		}
		return err
	})
}

func (a *writeAttempt) failure(err error) *WriteError {
	publication := a.publication.Load()
	return &WriteError{
		Stage:            writeStages[a.stage.Load()],
		Elapsed:          time.Since(a.started),
		Err:              err,
		MayHavePublished: publication == publicationStarted || publication == publicationReplaced,
	}
}

func (a *writeAttempt) run(stage int32, operation func() error) error {
	a.stage.Store(stage)
	if err := operation(); err != nil {
		return a.failure(err)
	}
	return nil
}
