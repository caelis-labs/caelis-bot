package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"syscall"
	"testing"
)

func TestLaunchCausePreservesWrappedHRESULTWithoutParsingErrorText(t *testing.T) {
	const private = "private path 0xDEADBEEF"
	wrapped := fmt.Errorf("%s: %w", private, syscall.Errno(0x80070005))
	if cause := launchCause(wrapped); cause != "system_0x80070005" {
		t.Fatal("lost WebView2 HRESULT", cause)
	}
	if cause := launchCause(fmt.Errorf("%s", private)); cause != "operation_failed" {
		t.Fatal("untrusted text became a diagnostic code", cause)
	}
}

func TestLaunchLogIdentifiesExitWithoutPrivateText(t *testing.T) {
	root := t.TempDir()
	l := newLaunchTrace()
	if err := l.open(root); err != nil {
		t.Fatal(err)
	}
	l.note("native_ready", 0, nil)
	for range 20 {
		l.note("wails_error", 0, fmt.Errorf("private location: %w", syscall.Errno(5)))
	}
	l.stop("tray", nil)
	l.stop("wm_destroy", nil)
	l.note("wm_quit", 17, nil)
	l.note("exit", 1, fmt.Errorf("private token: %w", errNoInstanceAck))
	raw, err := os.ReadFile(l.path)
	if err != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatal("sensitive output", err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) != 5 {
		t.Fatal("missing or repeated stage", len(lines))
	}
	for i, b := range lines {
		var v launchRecord
		if err = json.Unmarshal(b, &v); err != nil || v.Launch != l.id || v.PID != os.Getpid() || v.Time.IsZero() {
			t.Fatal(v, err)
		}
		if i >= 2 && v.Source != "tray" || i == 1 && v.Cause != "system_0x00000005" || i == 3 && v.Code != 17 || i == 4 && v.Cause != "no_acknowledgement" {
			t.Fatal(v)
		}
	}
	if err = os.WriteFile(l.path, make([]byte, launchLogLimit), 0600); err != nil {
		t.Fatal(err)
	}
	next := newLaunchTrace()
	if err = next.open(root); err != nil || next.id == l.id {
		t.Fatal("launch did not rotate", err)
	}
	next.note("start", 0, nil)
	if info, err := os.Stat(next.path); err != nil || info.Size() >= launchLogLimit {
		t.Fatal("unbounded log", err)
	}
	if _, err = os.Stat(next.path + ".previous"); err != nil {
		t.Fatal(err)
	}
}
