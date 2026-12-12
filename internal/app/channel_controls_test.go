package app

import (
	"context"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (e *routingEngine) ConversationExecution(context.Context) (api.WorkExecutionSettings, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return api.WorkModel(e.execution), nil
}

func TestChannelModelUsesDesktopCatalogAndOnlyChangesResident(t *testing.T) {
	a, engines := routingApp(t)
	ctx := t.Context()
	set := func(model string) {
		t.Helper()
		if err := a.Backend.SaveSelectedModel(ctx, "conversation", "codex", api.WorkExecutionSettings{Model: model}); err != nil {
			t.Fatal(err)
		}
	}
	set("codex-chat")
	e := engines["codex"]
	work := api.WorkExecutionSettings{Model: "codex-work"}
	if err := e.ChangeWorkExecution(ctx, work, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	r := a.channelControls()
	before, err := r.Current(ctx)
	if err != nil || before.Runtime != "codex" || before.Execution.Model != "codex-chat" {
		t.Fatal(before, err)
	}
	models, err := r.Models(ctx, before.Runtime)
	if err != nil || len(models) != 3 {
		t.Fatal(models, err)
	}
	if err := r.Apply(ctx, before, api.WorkExecutionSettings{Model: "removed"}); err == nil {
		t.Fatal("accepted a removed model")
	}
	if err := r.Apply(ctx, before, api.WorkExecutionSettings{Model: "codex-next"}); err != nil {
		t.Fatal(err)
	}
	after, err := r.Current(ctx)
	if err != nil || after.Execution.Model != "codex-next" || after.Revision == before.Revision {
		t.Fatal(after, err)
	}
	set("codex-chat")
	if err := r.Apply(ctx, after, before.Execution); err == nil {
		t.Fatal("overrode a newer desktop selection")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.work != work || len(e.inputs) != 0 || len(engines) != 1 {
		t.Fatal("worker, prompt or runtime changed", e.work)
	}
}
