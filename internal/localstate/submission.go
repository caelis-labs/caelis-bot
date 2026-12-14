package localstate

import (
	"context"
	"errors"
	"sync"
	"time"
)

// SubmissionWriter journals a foreground message before native dispatch.
// Retry a transient failure once only after cancellation fenced replacement
// or the OS refused every attempt. An in-flight rename owns the only receipt.
// The caller keeps ownership of value and must serialize all newer writes.
func SubmissionWriter(ctx context.Context) func(string, any) error {
	return func(path string, value any) error {
		err := writeSubmission(ctx, func() error { return WriteAdmissionContext(ctx, path, value) })
		if err == nil && ctx.Err() != nil {
			// Completion and cancellation may both be ready. The intent
			// was made durable, but no dispatch was authorized.
			return &WriteError{Stage: writeStages[writeRename], Err: ctx.Err(), MayHavePublished: true}
		}
		return err
	}
}

// ReconcileUnsent repairs an intent that could reach disk after its caller
// abandoned admission without dispatching. Call with owner held, after
// undoing the reservation in memory. Restore must publish the current state
// under that same lock, never a saved copy or another network request.
func ReconcileUnsent(err error, owner sync.Locker, restore func()) {
	var failure *WriteError
	if !errors.As(err, &failure) || !failure.MayHavePublished {
		return
	}
	if failure.Completion == nil {
		restore()
		return
	}
	failure.ReconcileWriteCompletion(func(result WriteCompletion) {
		var final *WriteError
		if errors.As(result.Err, &final) && !final.MayHavePublished {
			return
		}
		owner.Lock()
		defer owner.Unlock()
		restore()
	})
}

func writeSubmission(ctx context.Context, write func() error) error {
	for attempt := 0; ; attempt++ {
		err := write()
		var failure *WriteError
		if err == nil || ctx.Err() != nil || !errors.As(err, &failure) {
			return err
		}
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, errRenameBusy) {
			return err
		}
		if !failure.MayHavePublished && attempt == 0 {
			continue
		}
		if !failure.MayHavePublished || failure.Completion == nil {
			return err
		}
		return waitForPublication(ctx, failure, err)
	}
}

func waitForPublication(ctx context.Context, failure *WriteError, err error) error {
	// Retain the completion for downstream diagnostics if this wait also expires.
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case result, ok := <-failure.Completion:
		if !ok {
			return err
		}
		return result.Err
	case <-ctx.Done():
		return err
	case <-timer.C:
		return err
	}
}
