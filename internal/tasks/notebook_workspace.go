package tasks

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// ConfigureNotebook must be called before the host publishes the task manager.
func (m *Manager) ConfigureNotebook(path string) {
	m.notebook = path
}

func (m *Manager) checkNotebookWorkspace(workspace string) error {
	if m.notebook == "" || !filepath.IsAbs(workspace) {
		return nil
	}
	notebookDir, notebookExists, err := existingWorkspaceDirectory(m.notebook)
	if err != nil {
		return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("cannot verify the private Bot Notebook directory")}
	}
	dir, _, err := existingWorkspaceDirectory(workspace)
	if err != nil {
		return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("choose a workspace with a resolvable directory outside the private Bot Notebook")}
	}
	if !notebookExists {
		return nil // A Notebook that has not been created supplies no ancestor rules.
	}
	notebook, err := os.Stat(notebookDir)
	if err != nil || !notebook.IsDir() {
		return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("cannot verify the private Bot Notebook directory")}
	}
	// Compare directory identity, including on case-insensitive volumes and
	// through symlinks. Only the resolved cwd's ancestors supply its rules.
	for ; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("cannot verify the workspace directory")}
		}
		if os.SameFile(notebook, info) {
			return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("choose a workspace outside the private Bot Notebook")}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// A retained cwd can have a missing suffix. Resolve the longest present
// prefix before walking its real parents. The boolean reports whether the
// entire path exists. An unresolved link still returns an error.
func existingWorkspaceDirectory(workspace string) (string, bool, error) {
	rootLength := len(filepath.VolumeName(workspace)) + 1
	exists := true
	for {
		for len(workspace) > rootLength && os.IsPathSeparator(workspace[len(workspace)-1]) {
			workspace = workspace[:len(workspace)-1]
		}
		if _, err := os.Lstat(workspace); err == nil {
			directory, err := api.ResolveTaskWorkspace(workspace)
			return directory, exists, err
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", false, err
		}
		// Split without cleaning dot segments before resolving any links.
		parent, _ := filepath.Split(workspace)
		if parent == workspace || parent == "" {
			return "", false, os.ErrNotExist
		}
		exists = false
		workspace = parent
	}
}
