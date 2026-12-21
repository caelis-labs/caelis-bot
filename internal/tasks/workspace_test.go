package tasks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestSelectedMissingWorkspaceIsCreatedAndBound(t *testing.T) {
	f := &terminalFixture{fixtureRuntime: newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	m.ConfigureNotebook(t.TempDir())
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

func TestSelectedMissingNotebookWorkspaceRejectedBeforeCreation(t *testing.T) {
	root := t.TempDir()
	notebook := filepath.Join(root, "Notebook")
	if err := os.Mkdir(notebook, 0700); err != nil {
		t.Fatal(err)
	}
	f := &terminalFixture{fixtureRuntime: newRuntime()}
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	m.ConfigureNotebook(notebook)
	check := func(t *testing.T, parent, name string) {
		t.Helper()
		in := input("prohibited-" + name)
		in.Workspace = filepath.Join(parent, name, "project")
		task, err := m.StartTask(t.Context(), in)
		var rejection *api.WorkMessageRejection
		if !errors.As(err, &rejection) || rejection.Code != "workspace_invalid" || task.Outcome != "rejected" || f.starts != 0 {
			t.Fatalf("unexpected admission: outcome=%q err=%v starts=%d", task.Outcome, err, f.starts)
		}
		if _, err := os.Lstat(filepath.Join(notebook, name)); !os.IsNotExist(err) {
			t.Fatalf("rejected workspace left a directory in the Notebook: %v", err)
		}
	}
	check(t, notebook, "direct")
	t.Run("alias", func(t *testing.T) {
		alias := filepath.Join(root, "alias")
		if err := os.Symlink(notebook, alias); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("directory link fixture unavailable: %v", err)
			}
			t.Fatal(err)
		}
		check(t, alias, "linked")
	})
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
