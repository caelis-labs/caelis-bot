//go:build darwin

package hostfixture

import (
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDarwinProcessMatchesStore(t *testing.T) {
	root := "/private/tmp/bot-host-fixture-1"
	store := filepath.Join(root, "store")
	otherStore := filepath.Join(root, "store-other")
	for _, tc := range []struct {
		name     string
		execPath string
		args     []string
		want     bool
	}{
		{"managed host separate flag", "/usr/local/bin/caelis", []string{"caelis", "serve", "--store-dir", store, "--listen", "127.0.0.1:0"}, true},
		{"managed host equals flag", "/usr/local/bin/caelis", []string{"caelis", "serve", "--store-dir=" + store}, true},
		{"private executable", filepath.Join(store, "builtin-plugins/desktop-world/abc/bin/dtw"), []string{"./bin/dtw", "mcp"}, true},
		{"other store prefix", "/usr/local/bin/caelis", []string{"caelis", "serve", "--store-dir", otherStore}, false},
		{"non-serve command", "/usr/local/bin/caelis", []string{"caelis", "service", "stop", "--store-dir", store}, false},
		{"unrelated process", "/bin/sleep", []string{"/bin/sleep", "60"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := darwinProcessMatchesStore(tc.execPath, tc.args, root, store); got != tc.want {
				t.Fatalf("darwinProcessMatchesStore(%q, %v) = %t, want %t", tc.execPath, tc.args, got, tc.want)
			}
		})
	}
}

func TestDarwinCaptureFindsStoreProcess(t *testing.T) {
	fixture := New(t, "/bin/sh", "store")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// A shell can exec its last external command, losing the Store arguments.
	// Signal readiness and block in a builtin so kern.procargs2 sees the shell
	// itself, without registering it in s.foreground or s.observed.
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "printf R; read -r line", "sh", "serve", "--store-dir", fixture.Path)
	hold, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	var signal [1]byte
	if _, err := io.ReadFull(ready, signal[:]); err != nil || signal[0] != 'R' {
		t.Fatalf("Store process did not signal readiness: %q, %v", signal, err)
	}
	unrelated := exec.Command("/bin/sleep", "60")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = unrelated.Process.Kill()
		_ = unrelated.Wait()
	}()
	pids, err := fixture.ActivePIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(pids, cmd.Process.Pid) {
		t.Fatalf("ActivePIDs(%v) did not discover Store process PID %d", pids, cmd.Process.Pid)
	}
	if slices.Contains(pids, unrelated.Process.Pid) {
		t.Fatalf("ActivePIDs(%v) unexpectedly matched unrelated PID %d", pids, unrelated.Process.Pid)
	}
}
