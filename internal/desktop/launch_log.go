package desktop

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

var errNoInstanceWindow = errors.New("no activation receiver")
var errNoInstanceAck = errors.New("activation not acknowledged")

const launchLogLimit = 256 << 10

// Separate from the asynchronous activity log. A startup failure can precede
// assembly and Wails fatal exits can bypass every deferred flush.
type launchTrace struct {
	mu               sync.Mutex
	id, path, source string
	failure          error
	seen             map[string]bool
}

type launchRecord struct {
	Time                  time.Time
	PID                   int
	Launch, Stage, Source string
	Code                  int
	Cause                 string
}

func newLaunchTrace() *launchTrace { return &launchTrace{id: rand.Text(), seen: make(map[string]bool)} }

// Never persist err.Error(), arguments, window titles, environment or paths.
func launchCause(err error) string {
	if err == nil {
		return ""
	}
	if n, ok := errors.AsType[syscall.Errno](err); ok && n != 0 {
		return fmt.Sprintf("system_0x%08X", uint32(n))
	}
	switch {
	case errors.Is(err, errNoInstanceWindow):
		return "receiver_unavailable"
	case errors.Is(err, errNoInstanceAck):
		return "no_acknowledgement"
	case errors.Is(err, os.ErrPermission):
		return "access_denied"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrInvalid):
		return "invalid"
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "timeout"
	}
	return "operation_failed"
}

func (t *launchTrace) open(root string) error {
	dir := filepath.Join(root, "Logs")
	if err := localstate.EnsurePrivateDirectory(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "startup.jsonl")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || !localstate.HasPrivateMode(path, info, 0600) {
			return os.ErrPermission
		}
		if info.Size() > launchLogLimit-8192 {
			if err = os.Rename(path, path+".previous"); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = errors.Join(localstate.ProtectOpenFile(f), f.Close()); err != nil {
		return err
	}
	t.path = path
	return nil
}

func (t *launchTrace) note(stage string, code int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.write(stage, code, err)
}

func (t *launchTrace) stop(source string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.source == "" {
		t.source = source
	}
	if err != nil && t.failure == nil {
		t.failure = err
	}
	if err != nil {
		t.write("quit_requested", 1, err)
	} else {
		t.write("quit_requested", 0, nil)
	}
}
func (t *launchTrace) outcome() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.source, t.failure
}
func (t *launchTrace) write(stage string, code int, err error) {
	if t.path == "" || t.seen[stage] {
		return
	}
	body, _ := json.Marshal(launchRecord{time.Now().UTC(), os.Getpid(), t.id, stage, t.source, code, launchCause(err)})
	if info, err := os.Lstat(t.path); err != nil || !info.Mode().IsRegular() || !localstate.HasPrivateMode(t.path, info, 0600) {
		return
	}
	f, e := os.OpenFile(t.path, os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		return
	}
	defer f.Close()
	if info, e := f.Stat(); e == nil && info.Size()+int64(len(body))+1 <= launchLogLimit {
		if _, e = f.Write(append(body, '\n')); e == nil {
			t.seen[stage] = true
		}
	}
}
