package localstate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

type readWaitError struct {
	err     error
	elapsed time.Duration
}

func (e *readWaitError) Error() string {
	return fmt.Sprintf("local state read failed (stage=readback_queue elapsed=%s cause=%s)", e.elapsed.Truncate(time.Millisecond), writeErrorKind(e.err))
}
func (e *readWaitError) Unwrap() error { return e.err }

// Failure projects persistence errors for deduplicated diagnostics without paths,
// values, operation IDs or native error prose. It is not another error wrapper.
type Failure struct {
	Kind, Stage, Operation string
	OSCode                 uint64
	ElapsedMS              int64
}

func (f Failure) Reason() string {
	return fmt.Sprintf("kind=%s stage=%s operation=%s os_code=%d", f.Kind, f.Stage, f.Operation, f.OSCode)
}

func DescribeFailure(err error) Failure {
	if err == nil {
		return Failure{}
	}
	f := Failure{Kind: "other"}
	var write *WriteError
	var read *readWaitError
	if errors.As(err, &write) {
		f.Stage, f.ElapsedMS = write.Stage, write.Elapsed.Milliseconds()
	} else if errors.As(err, &read) {
		f.Stage, f.ElapsedMS = "readback_queue", read.elapsed.Milliseconds()
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		f.Kind = "deadline"
	case errors.Is(err, context.Canceled):
		f.Kind = "cancelled"
	case f.Stage == "encode":
		f.Kind = "encoding"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		f.Kind, f.OSCode = "filesystem", uint64(errno)
	}
	var path *os.PathError
	var link *os.LinkError
	if errors.As(err, &link) && link.Op == "rename" {
		f.Operation = "rename"
	} else if errors.As(err, &path) {
		// PathError.Op can also originate in a custom marshaler. Whitelist it.
		switch path.Op {
		case "mkdir", "open", "write", "sync", "close", "rename", "chmod":
			f.Operation = path.Op
		default:
			f.Operation = "other"
		}
	}
	return f
}
