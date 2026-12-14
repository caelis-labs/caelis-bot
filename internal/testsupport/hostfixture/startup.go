package hostfixture

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// StartupExitError reports an already exited foreground Host before cleanup.
// Never forward CLI output, filesystem errors or private fixture identifiers.
func (s *Store) StartupExitError(p *Process) error {
	s.earlyExit = true
	code := p.cmd.ProcessState.ExitCode()
	marker, stage, class := "unknown", "unknown", "unreadable"
	if root, err := os.OpenRoot(s.Root); err == nil {
		defer root.Close()
		marker = startupMarker(root, filepath.Base(s.Path))
		stage, class = startupFailure(root)
	}
	return fmt.Errorf("foreground Host exited before readiness (exit=%d marker=%s stage=%s class=%s)", code, marker, stage, class)
}

// New Stores only. The furthest observed file indicates progress, not success.
// Inspect metadata only, including for the two managed credentials.
func startupMarker(root *os.Root, store string) string {
	for _, m := range []struct{ file, name string }{
		{"runtime/service/discovery.json", "discovery"},
		{"runtime/service/acp-ingress.token", "ingress"},
		{"runtime/service/auth.token", "control-auth"},
		{"control/control.sqlite", "control-db"},
		{"control/cursor.key", "cursor"},
		{"runtime/service/authority.lock", "ownership"},
	} {
		info, err := root.Lstat(filepath.Join(store, m.file))
		if err == nil && info.Mode().IsRegular() {
			return m.name
		}
	}
	return "none-observed"
}

func startupFailure(root *os.Root) (stage, class string) {
	info, err := root.Lstat("host.log")
	if err != nil || !info.Mode().IsRegular() {
		return "unknown", "unreadable"
	}
	f, err := root.Open("host.log")
	if err != nil {
		return "unknown", "unreadable"
	}
	defer f.Close()
	// The pinned CLI prints its terminal error last. Bound even a noisy exit.
	var buf [8192]byte
	n, err := f.ReadAt(buf[:], max(0, info.Size()-int64(len(buf))))
	if err != nil && err != io.EOF {
		return "unknown", "unreadable"
	}
	tail := strings.TrimSpace(string(buf[:n]))
	if tail == "" {
		return "unknown", "empty"
	}
	line := strings.ToLower(tail[strings.LastIndexByte(tail, '\n')+1:])
	// Core can join an unavailable MXC probe and a restricted-token failure.
	// Classify the latter on its own so the probe cannot supply its cause.
	if first, last, ok := strings.Cut(line, "; windows: "); ok && strings.Contains(first, "windows-mxc: ") {
		line = last
	}
	// Keep the wrapping stage separate from an underlying Windows error.
	stage = startupLabel(line, [][2]string{
		{"resolve current workspace", "workspace"},
		{"product host ownership", "ownership"},
		{"already owns this store", "ownership"},
		{"control client cursor", "cursor"},
		{"builtin desktop-world", "desktop-world"},
		{"win32: resolve localappdata known folder:", "sandbox-localappdata"},
		{"resolve host acl receipt authority:", "sandbox-authority"},
		{`sandbox: required backend "windows-mxc"`, "sandbox-mxc"},
		{"sandbox: required backend", "sandbox"},
		{"impl/sandbox/windows:", "sandbox"},
		{"bearer token", "control-auth"},
		{"listen tcp", "listen"},
		{"publish listener readiness", "discovery"},
	})
	class = startupLabel(line, [][2]string{
		{"mxc workspace overlaps", "workspace-overlap"},
		{"inside the protected host store", "workspace-overlap"},
		{"access is denied", "access-denied"},
		{"permission denied", "access-denied"},
		{"privilege is not held", "privilege"},
		{"being used by another process", "sharing-violation"},
		{"handle is invalid", "invalid-handle"},
		{"filename or extension is too long", "path-length"},
		{"cannot find the path", "path-not-found"},
		{"cannot find the file", "file-not-found"},
		{"context deadline exceeded", "deadline"},
		{"database is locked", "database-locked"},
		{"dacl", "acl"},
		{"sandbox: required backend", "backend-unavailable"},
	})
	return stage, class
}

func startupLabel(line string, rules [][2]string) string {
	for _, rule := range rules {
		if strings.Contains(line, rule[0]) {
			return rule[1]
		}
	}
	return "unknown"
}
