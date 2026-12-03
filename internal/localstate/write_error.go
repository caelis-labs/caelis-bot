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
	// MayHavePublished is set for WriteAdmission after atomic replacement begins.
	MayHavePublished bool
	// Completion is set only when the wait expired after starting the writer.
	// The original error remains a timeout even if this result confirms a
	// later commit. This channel has one result and is for diagnostics only.
	Completion <-chan WriteCompletion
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
)

type writeAttempt struct {
	started     time.Time
	stage       atomic.Int32
	publication atomic.Uint32
}

func (a *writeAttempt) replace(operation func() error) error {
	if a.publication.Load() != publicationUnrestricted && !a.publication.CompareAndSwap(publicationPending, publicationStarted) {
		return a.failure(context.DeadlineExceeded)
	}
	return a.run(writeRename, operation)
}

func (a *writeAttempt) failure(err error) *WriteError {
	return &WriteError{
		Stage:            writeStages[a.stage.Load()],
		Elapsed:          time.Since(a.started),
		Err:              err,
		MayHavePublished: a.publication.Load() == publicationStarted,
	}
}

func (a *writeAttempt) run(stage int32, operation func() error) error {
	a.stage.Store(stage)
	if err := operation(); err != nil {
		return a.failure(err)
	}
	return nil
}
