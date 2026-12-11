//go:build !windows

package taskterminal

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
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
	readyPath, releasePath := filepath.Join(dir, "ready.fifo"), filepath.Join(dir, "release.fifo")
	for _, path := range []string{readyPath, releasePath} {
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ready, err := os.OpenFile(readyPath, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	release, err := os.OpenFile(releasePath, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer release.Close()
	releaseChild := sync.OnceValue(func() error {
		_, err := io.WriteString(release, "start\n")
		return err
	})
	defer releaseChild()

	binary := filepath.Join(dir, "fake-runtime")
	script := "#!/bin/sh\nprintf 'ready\n' > " + quote(readyPath) +
		"\nIFS= read -r release < " + quote(releasePath) + " || exit 1\nprintf 'exiting\n' > " + quote(readyPath) + "\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	observations := make(chan string, 2)
	go func() {
		reader := bufio.NewReader(ready)
		for range 2 {
			line, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			observations <- line
		}
		close(observations)
	}()
	expectChild := func(want string) {
		t.Helper()
		select {
		case got := <-observations:
			if got != want {
				t.Fatalf("synthetic Runtime reported %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("synthetic Runtime did not report %q", want)
		}
	}

	launcher := New(filepath.Join(dir, "launch"), func(ctx context.Context, path string) error {
		return LaunchCustom(ctx, "/bin/sh {script}", path)
	})
	receipt := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		receipt <- launcher.Open(ctx, "owned", api.TerminalTarget{Runtime: "codex", Binary: binary, Directory: dir, Endpoint: "unix:///tmp/local.sock", Thread: "owned"})
	}()
	expectChild("ready\n")
	select {
	case err := <-receipt:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("LaunchCustom waited for the gated Runtime after the one-use receipt was available")
		if err := releaseChild(); err != nil {
			t.Fatal(err)
		}
		expectChild("exiting\n")
		select {
		case <-receipt:
		case <-time.After(5 * time.Second):
			t.Error("launcher did not return after releasing the synthetic Runtime")
		}
		return
	}
	cancel()
	if err := releaseChild(); err != nil {
		t.Fatal(err)
	}
	expectChild("exiting\n")
}
