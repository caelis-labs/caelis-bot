package caelis

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func TestCoreACPBotWaitsForRealV2ForegroundSettlement(t *testing.T) {
	ctx, native, _, model := nativeResidentFixture(t, func(*bot.Runtime) {})
	const marker = "CASE_ACP_BOT_FOREGROUND"
	const request = "acp-core-foreground"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	closeGate := sync.OnceFunc(func() { close(release) })
	t.Cleanup(closeGate)
	model.set(marker, modelStep{Entered: entered, Block: release, Reply: "ACP_V2_DONE"})

	root := t.TempDir()
	engine, err := acp.New(acp.Options{
		Agent:     acp.Agent{ID: "fixture-core", Name: "Core", Command: native.settings.CLIPath, Args: []string{"acp", "--store-dir", native.settings.CaelisStore}},
		Directory: root, Notebook: filepath.Join(root, "Notebook"),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close(context.Background()) })
	if err := engine.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	before := engine.Snapshot().RuntimeOwner
	if receipt, err := engine.Submit(ctx, api.Submission{ID: request, Text: marker}, nil); err != nil || receipt.Outcome == "rejected" {
		t.Fatalf("submit: outcome=%s error=%v", receipt.Outcome, err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("isolated synthetic provider did not receive the prompt", ctx.Err())
	}
	view := engine.Snapshot()
	for view.LastReceipt.Outcome != "accepted" {
		next, err := engine.WaitSnapshot(ctx, view.Revision)
		if err != nil {
			t.Fatal("ACP insertion receipt was not observed", err)
		}
		view = next
	}
	if view.Phase != "working" || view.CanSend {
		t.Fatalf("receipt completed before provider release: phase=%s ready=%t", view.Phase, view.CanSend)
	}
	closeGate()
	for view.Phase == "working" {
		next, err := engine.WaitSnapshot(ctx, view.Revision)
		if err != nil {
			t.Fatal("ACP terminal state was not observed", err)
		}
		view = next
	}
	if view.Phase != "completed" || !slices.ContainsFunc(view.Items, func(i api.Item) bool {
		return i.Kind == "assistant" && i.Text == "ACP_V2_DONE"
	}) || len(model.seen(marker)) != 1 || view.RuntimeOwner != before {
		t.Fatalf("native foreground result phase=%s items=%d provider_calls=%d", view.Phase, len(view.Items), len(model.seen(marker)))
	}
	t.Log("real Core process accepted one insertion, stayed active while its synthetic provider was held, and ended with one matching result")
}
