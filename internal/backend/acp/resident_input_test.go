package acp

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
)

func TestACPResidentInputAcrossTurnsAndReconnect(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			options := fixtureOptions(t, "resident-input")
			if version == "v2" {
				options.Agent.Args = []string{"--acp-draft-fixture"}
			}
			const seed = "Notebook fixture\n"
			contextAvailable := true
			tools := &api.ToolConnection{
				Command:           options.Agent.Command,
				NotebookDirectory: options.Notebook,
				Instructions:      botskills.Bootstrap(),
				PublishCaelisMCP: func(string) (string, error) {
					return filepath.Join(options.Directory, "fixture-mcp.json"), nil
				},
				PrepareContext: func(context.Context) (api.ContextSeed, error) {
					if contextAvailable {
						contextAvailable = false
						return api.ContextSeed{Text: seed}, nil
					}
					return api.ContextSeed{}, nil
				},
			}
			open := func() *Engine {
				t.Helper()
				e := fixtureEngine(t, options, false)
				if err := e.ConfigureBotTools(tools); err != nil {
					t.Fatal(err)
				}
				if err := e.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
				return e
			}
			e := open()
			owner := e.Snapshot().RuntimeOwner
			submit := func(id, contextText string) {
				t.Helper()
				in := api.Submission{ID: id, Text: "fixture-resident-input " + id}
				if receipt, err := e.Submit(t.Context(), in, nil); err != nil || receipt.Outcome == "rejected" {
					t.Fatal(receipt, err)
				}
				view := waitFor(t, e, func(v api.Snapshot) bool {
					return v.Phase == "completed" && v.LastReceipt.ID == id
				})
				want := tools.Instructions + "\n\n" + contextText + "\n" + in.Text
				if view.LastReceipt.Outcome != "accepted" || !slices.ContainsFunc(view.Items, func(item api.Item) bool {
					return item.Kind == "assistant" && item.Text == want
				}) {
					t.Fatalf("synthetic Agent did not receive exact native prompt %q: %+v", want, view.Items)
				}
				if !slices.ContainsFunc(view.Items, func(item api.Item) bool {
					return item.Kind == "user" && item.RequestID == id && item.Text == in.Text
				}) {
					t.Fatal("resident context leaked into the displayed input")
				}
			}
			submit("first", seed)
			submit("second", "")
			if err := e.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			e = open()
			if e.Snapshot().RuntimeOwner != owner {
				t.Fatal("reconnect lost the original native session")
			}
			submit("after-reconnect", "")
		})
	}
}

func TestACPV1ResidentSubmitHasNoWorkerPendingRowOnDisk(t *testing.T) {
	options := fixtureOptions(t, "receipt")
	e := fixtureEngine(t, options, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	in := api.Submission{ID: "resident-original", Text: "fixture-input-receipt:resident"}
	got, err := e.Submit(t.Context(), in, nil)
	if err != nil || got.Outcome != "unknown" {
		t.Fatalf("unexpected pre-response resident receipt: %+v %v", got, err)
	}
	waitReceiptMarker(t, filepath.Join(options.Notebook, "resident.entered"))
	state, err := readSession(filepath.Join(options.Directory, "acp-resident.json"))
	if err != nil {
		t.Fatal(err)
	}
	if state.Phase != "unknown" || state.Operations[in.ID].Kind != "submit" ||
		slices.ContainsFunc(state.Items, func(item api.Item) bool { return item.RequestID == in.ID }) {
		t.Fatalf("resident input was written as a Worker follow-up: %+v", state.LastReceipt)
	}
	releaseReceipt(t, options.Notebook, "resident", "accept")
	waitFor(t, e, func(snapshot api.Snapshot) bool {
		return snapshot.Phase == "completed" && snapshot.LastReceipt.Outcome == "accepted"
	})
}
