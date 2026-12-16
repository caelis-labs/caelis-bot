package backend

import (
	"context"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

// RunNotebookMaintenance shares the application lifetime. A busy tick can
// defer work; neither admission nor chat persistence waits on a sweep.
func (s *Service) RunNotebookMaintenance(ctx context.Context, path string, idle func() bool) {
	if s.chat == nil {
		return
	}
	maintenance := notebook.Maintenance{Messages: s.chat.NotebookMessages, Idle: idle, Resolve: func(id string) (string, error) {
		return ResolveRemoteArtifact(s, id)
	}}
	ticks := time.NewTicker(time.Hour)
	defer ticks.Stop()
	for {
		maintenance.Sweep(ctx, path, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
	}
}
