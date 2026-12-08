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
	notebook, err := os.Stat(m.notebook)
	if err != nil || !notebook.IsDir() {
		return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("cannot verify the private Bot Notebook directory")}
	}
	dir, err := existingWorkspaceDirectory(workspace)
	if err != nil {
		return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("choose a workspace with a resolvable directory outside the private Bot Notebook")}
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
// prefix before walking its real parents. A broken link is not a missing suffix.
func existingWorkspaceDirectory(workspace string) (string, error) {
	rootLength := len(filepath.VolumeName(workspace)) + 1
	for {
		for len(workspace) > rootLength && os.IsPathSeparator(workspace[len(workspace)-1]) {
			workspace = workspace[:len(workspace)-1]
		}
		if _, err := os.Lstat(workspace); err == nil {
			return api.ResolveTaskWorkspace(workspace)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		// Split without cleaning dot segments before resolving any links.
		parent, _ := filepath.Split(workspace)
		if parent == workspace || parent == "" {
			return "", os.ErrNotExist
		}
		workspace = parent
	}
}
