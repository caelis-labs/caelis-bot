//go:build windows

package localstate

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// MoveFileEx with WRITE_THROUGH is the Windows rename durability boundary.
// The temporary file has already been flushed and closed by Write.
func renameStateFile(ctx context.Context, from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// Ordinary Windows readers (including os.ReadFile) need not share DELETE
	// access. Their short-lived handles must not turn a receipt poll into a lost
	// durable update. Retry only native sharing/access conflicts, with a budget
	// below Write's timeout. Never remove the original or fall back to truncation.
	var cancelled <-chan struct{}
	if ctx != nil {
		cancelled = ctx.Done()
	}
	deadline := time.Now().Add(time.Second)
	for {
		// The check in replace precedes path conversion. Fence every call,
		// including the first one. Windows cannot revoke an in-flight move.
		if ctx != nil && ctx.Err() != nil {
			return errors.Join(errRenameBusy, ctx.Err())
		}
		err = windows.MoveFileEx(source, target, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if err == nil || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
			return err
		}
		if time.Now().After(deadline) {
			return errors.Join(errRenameBusy, err)
		}
		select {
		case <-cancelled:
			return errors.Join(errRenameBusy, ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// SyncParent is part of the common durable storage contract. Windows performs its
// write-through at the rename itself; directory File.Sync is unsupported.
func SyncParent(string) error { return nil }
