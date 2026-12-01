package api

import "context"

type workerUserMessageKey struct{}

// WithWorkerUserMessage is scoped to one explicit human submission through the
// product UI. It does not authorize task creation or any resident tool call.
func WithWorkerUserMessage(ctx context.Context, in TaskMessage) context.Context {
	return context.WithValue(ctx, workerUserMessageKey{}, [2]string{in.ID, in.RequestID})
}

func IsWorkerUserMessage(ctx context.Context, in TaskMessage) bool {
	id, ok := ctx.Value(workerUserMessageKey{}).([2]string)
	return ok && id == [2]string{in.ID, in.RequestID}
}
