package tasks

import (
	"context"
	"errors"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelectedWorkspaceAndAutomaticPins(t *testing.T) {
	for _, provider := range []string{"codex", "caelis"} {
		t.Run(provider, func(t *testing.T) {
			f := &terminalFixture{fixtureRuntime: newRuntime()}
			root := t.TempDir()
			m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), provider, f, f, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			selected := filepath.Join(root, "existing-project")
			if err = os.Mkdir(selected, 0755); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(selected, "sentinel"), []byte("keep"), 0644)
			canonical, _ := filepath.EvalSymlinks(selected)
			changes := 0
			m.ObserveWatchlist(func(v []api.TaskPreview) {
				changes++

			})
			in := input("selected-project")
			in.Workspace = selected
			v, err := m.StartTask(t.Context(), in)
			if err != nil || v.Workspace != canonical || f.lastStart.Workspace != canonical || len(m.TaskPreviews()) != 1 || changes != 1 {
				t.Fatal(v, err, changes)
			}
			info, _ := os.Stat(selected)
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0755 {
				t.Fatal("changed project permissions")
			}
			if b, _ := os.ReadFile(filepath.Join(selected, "sentinel")); string(b) != "keep" {
				t.Fatal("changed project contents")
			}
			if _, err = os.Stat(m.root); !os.IsNotExist(err) {
				t.Fatal("allocated unnecessary private workspace")
			}
			if _, err = m.PinTask(v.ID, false); err != nil {
				t.Fatal(err)
			}
			reopened := openFixture(t, root, provider, f.fixtureRuntime)
			if _, err = reopened.StartTask(t.Context(), in); err != nil || f.starts != 1 {
				t.Fatal("retry redispatched", err)
			}
			page, _ := reopened.QueryTasks(api.TaskQuery{})
			if page.Tasks[0].Pinned {
				t.Fatal("retry repinned a manually removed task")
			}
			in.Workspace = t.TempDir()
			if _, err = m.StartTask(t.Context(), in); err == nil {
				t.Fatal("request retargeted another workspace")
			}
			f.complete(v.ID)
			for i := 0; i < 9; i++ {
				next := start(t, m, fmt.Sprintf("auto-pin-%d", i))
				f.complete(next.ID)
			}
			if len(m.TaskPreviews()) != 9 {
				t.Fatal("new work excluded by display capacity")
			}
			for _, bad := range []string{"relative", filepath.Join(root, "missing"), filepath.Join(selected, "sentinel")} {
				req := input("bad-workspace-" + hash(bad))
				req.Workspace = bad
				before := f.starts
				if _, err = m.StartTask(t.Context(), req); err == nil || f.starts != before {
					t.Fatal("invalid workspace dispatched", bad, err)
				}
			}
		})
	}
}

func TestLocalPreparedWorkspaceDispatchesSinglePathAndFailsBeforeDispatch(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "repo-worktree")
	if err := os.Mkdir(checkout, 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "repo-alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	actual, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	f := newRuntime()
	m := openFixture(t, root, "codex", f)

	selectedReq := input("local-prepared-checkout")
	selectedReq.Workspace = alias
	got, err := m.StartTask(t.Context(), selectedReq)
	if err != nil || got.Workspace != actual {
		t.Fatalf("selected workspace = %q, err=%v, want %q", got.Workspace, err, actual)
	}
	if f.lastStart.Workspace != actual || f.lastStart.TaskStart.Workspace != actual || f.lastStart.Prompt != selectedReq.Prompt {
		t.Fatalf("worker did not receive one prepared workspace or clean prompt: %+v", f.lastStart)
	}

	defaultReq := input("local-default-workspace")
	defaultTask, err := m.StartTask(t.Context(), defaultReq)
	if err != nil {
		t.Fatal(err)
	}
	resolvedDefault, err := filepath.EvalSymlinks(defaultTask.Workspace)
	if err != nil || defaultTask.Workspace != resolvedDefault {
		t.Fatalf("default workspace was not prepared actual path: got=%q resolved=%q err=%v", defaultTask.Workspace, resolvedDefault, err)
	}
	if f.lastStart.Workspace != defaultTask.Workspace || f.lastStart.TaskStart.Workspace != defaultTask.Workspace || f.lastStart.Prompt != defaultReq.Prompt {
		t.Fatalf("default worker dispatch diverged: %+v", f.lastStart)
	}

	// Colliding default workspace fails before ledger write and dispatch.
	failReq := input("local-default-collision")
	if err := os.WriteFile(filepath.Join(m.root, m.startTaskID(failReq)), []byte("collision"), 0600); err != nil {
		t.Fatal(err)
	}
	beforeStarts := f.starts
	rejected, err := m.StartTask(t.Context(), failReq)
	var rejection *api.WorkMessageRejection
	if !errors.As(err, &rejection) || rejection.Code != "workspace_preparation_failed" || rejected.Outcome != "rejected" || f.starts != beforeStarts {
		t.Fatalf("workspace failure was not rejected before dispatch: task=%+v err=%v starts=%d", rejected, err, f.starts)
	}
	if m.state.Records[m.startTaskID(failReq)] != nil {
		t.Fatal("pre-dispatch workspace failure left a ledger record")
	}
}

type failingRemoteWorkspaceFixture struct {
	*remoteFixture
	workspace string
	err       error
	prepares  int
}

func (f *failingRemoteWorkspaceFixture) PrepareRemoteWork(_ context.Context, _ api.TaskStart, _ string) (string, error) {
	f.prepares++
	return f.workspace, f.err
}

func TestRemoteWorkspacePreparationDispatchesPreparedPathAndFailsBeforeDispatch(t *testing.T) {
	root := t.TempDir()
	f := &failingRemoteWorkspaceFixture{remoteFixture: &remoteFixture{fixtureRuntime: newRuntime()}, workspace: "/remote/prepared/worktree"}
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	in := input("remote-prepared-worktree")
	in.Machine = "remote-build"
	got, err := m.StartTask(t.Context(), in)
	if err != nil || got.Workspace != f.workspace || f.starts != 1 || f.prepares != 1 {
		t.Fatalf("remote start failed: task=%+v err=%v starts=%d prepares=%d", got, err, f.starts, f.prepares)
	}
	if f.lastStart.Workspace != f.workspace || f.lastStart.TaskStart.Workspace != f.workspace || f.lastStart.Prompt != in.Prompt {
		t.Fatalf("remote worker did not receive one prepared workspace: %+v", f.lastStart)
	}

	for _, tc := range []struct {
		name      string
		workspace string
		err       error
	}{
		{"prepare-error", "", errors.New("remote checkout missing")},
		{"empty-workspace", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.workspace, f.err = tc.workspace, tc.err
			req := input("remote-fail-" + tc.name)
			req.Machine = "remote-build"
			before := f.starts
			task, err := m.StartTask(t.Context(), req)
			var rejection *api.WorkMessageRejection
			if !errors.As(err, &rejection) || rejection.Code != "workspace_preparation_failed" || task.Outcome != "rejected" || f.starts != before {
				t.Fatalf("remote preparation failure was not rejected before dispatch: task=%+v err=%v starts=%d", task, err, f.starts)
			}
			if m.state.Records[m.startTaskID(req)] != nil {
				t.Fatal("failed remote preparation persisted a task record")
			}
		})
	}
}

func TestContinuationAndRecoveryReusePreparedWorkspaceWithoutRewritingFingerprint(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "checkout")
	if err := os.Mkdir(checkout, 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "checkout-alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	actual, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	f := &remoteFixture{fixtureRuntime: newRuntime()}
	open := func() *Manager {
		m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	localReq := input("recover-local-worktree")
	localReq.Workspace = alias
	localTask, err := m.StartTask(t.Context(), localReq)
	if err != nil || localTask.Workspace != actual {
		t.Fatalf("local start: task=%+v err=%v", localTask, err)
	}
	originalFP := m.state.Records[localTask.ID].Fingerprint
	if originalFP != hash(localReq.Title, localReq.Prompt, alias) {
		t.Fatalf("historical request fingerprint changed: got=%q", originalFP)
	}

	remoteReq := input("recover-remote-worktree")
	remoteReq.Machine = "remote-build"
	remoteTask, err := m.StartTask(t.Context(), remoteReq)
	if err != nil || remoteTask.Workspace != "/remote/not-a-local-directory" {
		t.Fatalf("remote start: task=%+v err=%v", remoteTask, err)
	}

	reopened := open()
	if retry, err := reopened.StartTask(t.Context(), localReq); err != nil || retry.ID != localTask.ID || retry.Workspace != actual || f.starts != 2 {
		t.Fatalf("local retry after recovery diverged: task=%+v err=%v starts=%d", retry, err, f.starts)
	}
	if reopened.state.Records[localTask.ID].Fingerprint != originalFP {
		t.Fatal("recovery rewrote historical fingerprint")
	}
	readLocal, err := reopened.ReadTask(t.Context(), localTask.ID)
	if err != nil || readLocal.Workspace != actual {
		t.Fatalf("recovered local read lost workspace: %+v err=%v", readLocal, err)
	}
	continuedLocal, err := reopened.SendTask(t.Context(), api.TaskMessage{ID: localTask.ID, RequestID: "continue-local", Prompt: "Continue locally"})
	if err != nil || continuedLocal.Workspace != actual {
		t.Fatalf("local continuation lost workspace: %+v err=%v", continuedLocal, err)
	}
	continuedRemote, err := reopened.SendTask(t.Context(), api.TaskMessage{ID: remoteTask.ID, RequestID: "continue-remote", Prompt: "Continue remotely"})
	if err != nil || continuedRemote.Workspace != "/remote/not-a-local-directory" || continuedRemote.Machine != remoteReq.Machine {
		t.Fatalf("remote continuation lost prepared workspace: %+v err=%v", continuedRemote, err)
	}
}
