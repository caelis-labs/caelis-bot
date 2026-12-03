package workerread

import (
	"context"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type historyKey struct{}

// WithHistory requests a workbench projection on the original transcript read.
// It shares the same pagination and owner checks as the messages read.
func WithHistory(ctx context.Context) context.Context {
	return context.WithValue(ctx, historyKey{}, &api.WorkerHistory{})
}

func History(ctx context.Context) *api.WorkerHistory {
	history, _ := ctx.Value(historyKey{}).(*api.WorkerHistory)
	return history
}
