//go:build !windows

package taskterminal

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestCustomTerminalStartFailureCanBeRepaired(t *testing.T) {
	command := "/missing-terminal {script}"
	m := testManager(t, func(ctx context.Context, path string) (Window, error) {
		return nil, LaunchCustom(ctx, command, path)
	})
	if err := m.Click(t.Context(), "owned"); !errors.Is(err, ErrLaunchNotSubmitted) || !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed exec lost pre-launch evidence/cause", err)
	}
	command = "/bin/sh {script}"
	if err := m.Click(t.Context(), "owned"); err != nil {
		t.Fatal("repaired executable remained blocked", err)
	}
}

func TestCustomTerminalParsesArgvAndDoesNotInterpolateScript(t *testing.T) {
	script := "/private/folder with ' quotes/$(unexpected).command"
	args, err := CustomArgs(`"/Applications/My Terminal.app/Contents/MacOS/term" start --title 'Bot work' -- /bin/sh {script}`, script)
	want := []string{"/Applications/My Terminal.app/Contents/MacOS/term", "start", "--title", "Bot work", "--", "/bin/sh", script}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatal(args, err)
	}
	for _, bad := range []string{"", `term`, `term {script} {script}`, `term --file={script}`, `{script} arg`, `term "unfinished {script}`, `term \`, "term\x00 {script}"} {
		if _, err := CustomArgs(bad, script); err == nil {
			t.Fatal("bad template accepted", bad)
		}
	}
	if PreferenceForBundle("COM.GOOGLECODE.ITERM2") != "iterm2" || PreferenceForBundle("unknown") != "" {
		t.Fatal("unverified bundle mapping")
	}
}

func TestCustomTerminalUsesTheSameExecutionReceipt(t *testing.T) {
	dir := canonicalTempDir(t)
	binary := filepath.Join(dir, "fake-runtime")
	marker := filepath.Join(dir, "ran")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nIFS= read -r release <&3 || exit 1\nprintf ready > "+quote(marker)+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ready, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	defer release.Close()

	var child *exec.Cmd
	t.Cleanup(func() {
		if child != nil && child.Process != nil && child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})
	l := New(filepath.Join(dir, "launch"), func(ctx context.Context, path string) error {
		cmd, err := customCommand(ctx, "/bin/sh {script}", path)
		if err != nil {
			return err
		}
		cmd.ExtraFiles = []*os.File{ready}
		child = cmd
		return child.Start()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := l.Open(ctx, "owned", api.TerminalTarget{Runtime: "codex", Binary: binary, Directory: dir, Endpoint: "unix:///tmp/local.sock", Thread: "owned"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("receipt must be readable while the synthetic Runtime is gated", err)
	}
	if _, err := io.WriteString(release, "start\n"); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal("synthetic Runtime exited unsuccessfully", err)
	}
	if body, err := os.ReadFile(marker); err != nil || string(body) != "ready" {
		t.Fatalf("synthetic Runtime did not publish readiness: %q %v", body, err)
	}
	if err := LaunchCustom(t.Context(), "/missing-terminal {script}", "/tmp/probe"); err == nil {
		t.Fatal("missing executable accepted")
	}
}
