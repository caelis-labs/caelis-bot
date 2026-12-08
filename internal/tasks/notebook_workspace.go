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
	if err != nil {
		return nil
	}
	// Compare directory identity, including on case-insensitive volumes and
	// through symlinks. Ancestor lookup can supply rules to a nested cwd.
	for dir := workspace; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(notebook, info) {
			return &api.WorkMessageRejection{Code: "workspace_invalid", Cause: errors.New("choose a workspace outside the private Bot Notebook")}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}
