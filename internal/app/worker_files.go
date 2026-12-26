package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

func (a *Application) configureTaskFiles(m *tasks.Manager) {
	if m == nil {
		return
	}
	backend.ConfigureWorkerInputs(a.Backend, filepath.Join(a.root, "WorkerInputs"))
	a.Backend.ConfigureUploadArtifactCopies(workerfiles.OpenOutputs(filepath.Join(a.root, "Tasks", ".files")))
	m.ConfigureNotebook(filepath.Join(a.root, notebook.DirectoryName))
	m.ConfigureInputResolver(a.residentWorkerFile)
}

func (a *Application) residentWorkerFile(ctx context.Context, id string) (api.WorkFileContent, error) {
	if err := ctx.Err(); err != nil {
		return api.WorkFileContent{}, err
	}
	if value, handled, err := backend.ReadWorkerInput(ctx, a.Backend, id); handled {
		return value, err
	}
	// Upload references above are Bot-wide. Native artifact IDs are scoped
	// to the resident that made this call, even after a provider switch.
	engine := a.currentEngine()
	invocation, bound := api.ToolInvocationFromContext(ctx)
	if bound {
		a.residentMu.RLock()
		entry := a.residents[invocation.Provider]
		a.residentMu.RUnlock()
		if entry == nil {
			return api.WorkFileContent{}, errors.New("resident_file_unavailable")
		}
		engine = entry.engine
	} else if invocation != (api.ToolInvocation{}) {
		return api.WorkFileContent{}, errors.New("resident_file_unavailable")
	}
	if !ownsResidentArtifact(engine.Snapshot(), invocation.ChatOwner, id) {
		return api.WorkFileContent{}, errors.New("resident_file_not_owned")
	}
	resolver, ok := engine.(api.ArtifactResolver)
	if !ok {
		return api.WorkFileContent{}, errors.New("resident_file_unavailable")
	}
	path, err := resolver.Artifact(id)
	if err != nil {
		return api.WorkFileContent{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return api.WorkFileContent{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, api.MaxWorkFileBytes+1))
	if err != nil || len(data) > api.MaxWorkFileBytes {
		return api.WorkFileContent{}, errors.New("worker_file_too_large")
	}
	return api.WorkFileContent{Name: filepath.Base(path), Data: data}, nil
}

func ownsResidentArtifact(snapshot api.Snapshot, owner, id string) bool {
	if owner != "" && snapshot.ChatOwner != owner {
		return false
	}
	for _, item := range snapshot.Items {
		if owner != "" && item.ChatOwner != "" && item.ChatOwner != owner {
			continue
		}
		for _, ref := range item.Artifacts {
			if ref.ID == id {
				return true
			}
		}
	}
	return false
}
