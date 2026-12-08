package acp

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestACPResidentInputAcrossTurnsAndReconnect(t *testing.T) {
	for _, mode := range []string{"v1", "v2", "native discovery"} {
		t.Run(mode, func(t *testing.T) {
			options := fixtureOptions(t, "resident-input")
			if mode == "v2" {
				options.Agent.Args = []string{"--acp-draft-fixture"}
			}
			options.Agent.nativeWorkspaceDiscovery = mode == "native discovery"
			const seed = "Notebook fixture\n"
			const rules = "# Personal Agent\nA synthetic user rule.\n"
			contextAvailable := true
			rulesReads := 0
			tools := &api.ToolConnection{
				Command:           options.Agent.Command,
				NotebookDirectory: options.Notebook,
				SkillInstructions: "Synthetic on-demand skill metadata.",
				ReadWorkspaceRules: func() (string, error) {
					rulesReads++
					return rules, nil
				},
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
			submit := func(id, contextText string, expectRules bool) {
				t.Helper()
				in := api.Submission{ID: id, Text: "fixture-resident-input " + id}
				if receipt, err := e.Submit(t.Context(), in, nil); err != nil || receipt.Outcome == "rejected" {
					t.Fatal(receipt, err)
				}
				view := waitFor(t, e, func(v api.Snapshot) bool {
					return v.Phase == "completed" && v.LastReceipt.ID == id
				})
				if view.LastReceipt.Outcome != "accepted" || view.LastReceipt.ChatOwner != owner || view.CurrentTurn != "" || !slices.ContainsFunc(view.Items, func(item api.Item) bool {
					return item.Kind == "assistant" && item.ChatOwner == owner && strings.HasSuffix(item.Text, contextText+in.Text) &&
						(strings.Count(item.Text, rules) == 1) == expectRules &&
						strings.Contains(item.Text, tools.SkillInstructions) == expectRules
				}) {
					t.Fatalf("synthetic Agent received unexpected prompt content for %s: %+v", id, view.Items)
				}
				if !slices.ContainsFunc(view.Items, func(item api.Item) bool {
					return item.Kind == "user" && item.RequestID == id && item.Text == in.Text
				}) {
					t.Fatal("resident context leaked into the displayed input")
				}
			}
			submit("first", seed+"\n", mode != "native discovery")
			submit("second", "", false)
			if err := e.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			e = open()
			if e.Snapshot().RuntimeOwner != owner {
				t.Fatal("reconnect lost the original native session")
			}
			submit("after-reconnect", "", false)
			if mode == "native discovery" && rulesReads != 0 {
				t.Fatal("native workspace discovery also received host rule injection")
			}
			if mode == "v1" {
				const workerID, prompt = "isolated-worker", "Worker fixture input."
				in := api.WorkStart{ID: workerID, Workspace: t.TempDir(), TaskStart: api.TaskStart{RequestID: "worker-start", Prompt: prompt}}
				if task, err := e.StartWork(t.Context(), in); err != nil || task.Outcome == "rejected" {
					t.Fatalf("Worker start: %+v, %v", task, err)
				}
				waitFor(t, e, func(api.Snapshot) bool {
					task, _ := e.ReadWork(t.Context(), workerID)
					return task.Status == "completed"
				})
				view, err := e.ObserveWork(t.Context(), workerID)
				if err != nil || !slices.ContainsFunc(view.Items, func(item api.Item) bool {
					return item.Kind == "assistant" && item.Text == prompt
				}) {
					t.Fatalf("Worker did not receive only its own input: %+v, %v", view.Items, err)
				}
			}
		})
	}
}

func TestACPWorkspaceRulesUseReceiptAtDispatchAdmission(t *testing.T) {
	for _, tc := range []struct{ before, atDispatch string }{
		{before: "rejected", atDispatch: "accepted"},
		{before: "rejected", atDispatch: "unknown"},
		{before: "unknown", atDispatch: "rejected"},
	} {
		t.Run(tc.atDispatch, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			options := fixtureOptions(t, "resident-input")
			e := fixtureEngine(t, options, false)
			preparing, resume := make(chan struct{}), make(chan struct{})
			const rules = "Synthetic managed Notebook rules."
			tools := &api.ToolConnection{
				Command: options.Agent.Command, NotebookDirectory: options.Notebook,
				ReadWorkspaceRules: func() (string, error) { return rules, nil },
				PublishCaelisMCP:   func(string) (string, error) { return filepath.Join(options.Directory, "fixture-mcp.json"), nil },
				PrepareTurn: func(ctx context.Context) error {
					close(preparing)
					select {
					case <-resume:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				},
			}
			if err := e.ConfigureBotTools(tools); err != nil {
				t.Fatal(err)
			}
			if err := e.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			e.mu.Lock()
			e.resident.Operations["original"] = operation{Kind: "submit", Outcome: tc.before, WorkspaceRules: true}
			e.mu.Unlock()
			in := api.Submission{ID: "new-input", Text: "Read the current receipt."}
			type submitResult struct {
				receipt api.Receipt
				err     error
			}
			submitted := make(chan submitResult, 1)
			go func() {
				r, err := e.Submit(ctx, in, nil)
				submitted <- submitResult{r, err}
			}()
			select {
			case <-preparing:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			// Inject an updated journal observation at the host preparation
			// boundary. The fixture exercises admission without timing a real RPC.
			e.mu.Lock()
			prior := e.resident.Operations["original"]
			prior.Outcome = tc.atDispatch
			e.resident.Operations["original"] = prior
			e.mu.Unlock()
			close(resume)
			select {
			case got := <-submitted:
				if got.err != nil || got.receipt.Outcome == "rejected" {
					t.Fatalf("new input was rejected: %+v, %v", got.receipt, got.err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			view := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
			wantRules := tc.atDispatch == "rejected"
			wantCount := 0
			if wantRules {
				wantCount = 1
			}
			if !slices.ContainsFunc(view.Items, func(item api.Item) bool {
				return item.Kind == "assistant" && strings.HasSuffix(item.Text, in.Text) && strings.Count(item.Text, rules) == wantCount
			}) {
				t.Fatalf("native prompt did not reflect the receipt at admission: %+v", view.Items)
			}
			state, err := readSession(filepath.Join(options.Directory, "acp-resident.json"))
			if err != nil {
				t.Fatal(err)
			}
			if state.Operations[in.ID].WorkspaceRules != wantRules || state.Operations[in.ID].Outcome != "accepted" ||
				state.Operations["original"].Outcome != tc.atDispatch {
				t.Fatal("durable operation does not match the dispatched rules or changed the original receipt")
			}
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
