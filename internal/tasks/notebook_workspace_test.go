package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestNotebookWorkspaceChecksResolvedDirectoryAncestors(t *testing.T) {
	root := t.TempDir()
	notebook := filepath.Join(root, "Notebook")
	nested := filepath.Join(notebook, "notes")
	external := filepath.Join(root, "Notebook-project", "src")
	for _, path := range []string{nested, external} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	m.ConfigureNotebook(notebook)
	check := func(t *testing.T, path string, reject bool) {
		t.Helper()
		err := m.checkNotebookWorkspace(path)
		var rejection *api.WorkMessageRejection
		if reject && (!errors.As(err, &rejection) || rejection.Code != "workspace_invalid") || !reject && err != nil {
			t.Fatalf("workspace %q rejected = %t, want %t (%v)", path, err != nil, reject, err)
		}
	}
	check(t, notebook, true)
	check(t, nested, true)
	check(t, filepath.Join(nested, "not-created", "child"), true)
	check(t, external, false)
	check(t, filepath.Join(external, "not-created", "child"), false)
	check(t, root, false)
	check(t, file, true)
	check(t, filepath.Join(file, "child"), true)

	t.Run("directory links", func(t *testing.T) {
		alias, outward, dangling := filepath.Join(root, "alias"), filepath.Join(notebook, "external"), filepath.Join(root, "dangling")
		loop := filepath.Join(root, "loop")
		for _, link := range [][2]string{{nested, alias}, {external, outward}, {filepath.Join(root, "missing"), dangling}, {loop, loop}} {
			if err := os.Symlink(link[0], link[1]); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("directory link fixture is unavailable: %v", err)
				}
				t.Fatal(err)
			}
		}
		check(t, alias, true)
		check(t, filepath.Join(alias, "not-created", "child"), true)
		check(t, alias+string(filepath.Separator)+".."+string(filepath.Separator)+"not-created", true)
		check(t, outward, false)
		check(t, filepath.Join(outward, "not-created", "child"), false)
		check(t, dangling, true)
		check(t, filepath.Join(dangling, "child"), true)
		check(t, filepath.Join(loop, "child"), true)
		m.ConfigureNotebook(dangling)
		check(t, external, true)
	})

	m.ConfigureNotebook(filepath.Join(root, "unavailable-notebook"))
	check(t, external, false)
	check(t, filepath.Join(external, "not-created"), false)
	check(t, file, true)
	m.ConfigureNotebook(file)
	check(t, external, true)
}
