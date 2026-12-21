package tasks

import (
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelectedMissingWorkspaceIsCreatedAndBound(t *testing.T) {
	f := &terminalFixture{fixtureRuntime: newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(root, "new", "project")
	in := input("selected-missing-project")
	in.Workspace = selected
	v, err := m.StartTask(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(selected)
	if err != nil || v.Workspace != canonical || f.lastStart.Workspace != canonical {
		t.Fatalf("workspace was not created and canonically bound: task=%q start=%q err=%v", v.Workspace, f.lastStart.Workspace, err)
	}
	info, err := os.Stat(selected)
	if err != nil || !info.IsDir() {
		t.Fatalf("selected workspace was not created: %v", err)
	}
	if _, err := os.Stat(m.root); !os.IsNotExist(err) {
		t.Fatal("allocated an unrelated private workspace")
	}
}

func TestSelectedWorkspaceCreationFailureDoesNotDispatch(t *testing.T) {
	f := &terminalFixture{fixtureRuntime: newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(parent, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	in := input("selected-uncreatable-project")
	in.Workspace = filepath.Join(parent, "child")
	if _, err := m.StartTask(t.Context(), in); err == nil || f.starts != 0 {
		t.Fatalf("workspace creation failure dispatched: err=%v starts=%d", err, f.starts)
	}
}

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
			for _, bad := range []string{"relative", filepath.Join(selected, "sentinel")} {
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
