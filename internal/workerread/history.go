package workerread

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

var ErrTurnTooLarge = errors.New("one Worker turn exceeds the history read limit")

type historyKey struct{}
type pageKey struct{}

// PageSize is measured in original turns. A long individual message remains whole.
const PageSize = 8

func WithPage(ctx context.Context, before string) context.Context {
	return context.WithValue(WithHistory(ctx), pageKey{}, before)
}

func Page(ctx context.Context) (before string, paged bool) {
	before, paged = ctx.Value(pageKey{}).(string)
	return
}

// WithHistory requests a workbench projection on the original transcript read.
// It shares the same pagination and owner checks as the messages read.
func WithHistory(ctx context.Context) context.Context {
	return context.WithValue(ctx, historyKey{}, &api.WorkerHistory{})
}

func History(ctx context.Context) *api.WorkerHistory {
	history, _ := ctx.Value(historyKey{}).(*api.WorkerHistory)
	return history
}
