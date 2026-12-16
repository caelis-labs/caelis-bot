package acp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

// A loadable ACP session can discard history between any two prompts without
// telling the client. Neither acceptance nor the session ID proves retention.
func TestMemoryWithoutRetentionEvidence(t *testing.T) {
	opts := fixtureOptions(t, "memory-input")
	opts.Agent.nativeWorkspaceDiscovery = true
	vault, err := notebook.OpenVault(opts.Notebook)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	path := filepath.Join(opts.Notebook, "MEMORY.md")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	open := func() *Engine {
		t.Helper()
		e := fixtureEngine(t, opts, false)
		if err := e.ConfigureBotTools(&api.ToolConnection{Command: opts.Agent.Command, NotebookDirectory: opts.Notebook,
			PublishCaelisMCP: func(string) (string, error) { return filepath.Join(opts.Directory, "fixture-mcp.json"), nil },
			PrepareContext:   vault.PrepareContext}); err != nil {
			t.Fatal(err)
		}
		if err := e.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	send := func(id string) {
		t.Helper()
		expected, err := vault.PrepareContext(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		in := api.Submission{ID: id, Text: "body-" + id}
		if r, err := e.Submit(t.Context(), in, nil); err != nil || r.Outcome == "rejected" {
			t.Fatal(r, err)
		}
		v := waitFor(t, e, func(v api.Snapshot) bool { return v.LastReceipt.ID == id && v.Phase == "completed" })
		if v.LastReceipt.Outcome != "accepted" || !slices.ContainsFunc(v.Items, func(i api.Item) bool {
			return i.Kind == "assistant" && i.Text == expected.Text+"\n"+in.Text && i.ChatOwner == v.RuntimeOwner
		}) {
			t.Fatal(id, v.Items)
		}
	}
	write("initial")
	send("first")
	send("lost-history")
	write("changed")
	send("edited")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	send("deleted")
	write("restored")
	gate := func(id, action, outcome string) {
		t.Helper()
		in := api.Submission{ID: id, Text: "fixture-input-receipt:" + id}
		if r, err := e.Submit(t.Context(), in, nil); err != nil || r.Outcome != "unknown" {
			t.Fatal(r, err)
		}
		waitReceiptMarker(t, filepath.Join(opts.Notebook, id+".entered"))
		releaseReceipt(t, opts.Notebook, id, action)
		waitFor(t, e, func(v api.Snapshot) bool {
			return v.LastReceipt.ID == id && !v.LastReceipt.Pending && v.LastReceipt.Outcome == outcome
		})
	}
	gate("refused", "reject", "rejected")
	send("after-refusal")
	gate("lost", "disconnect", "unknown")
	owner := e.Snapshot().RuntimeOwner
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	e = open()
	if e.Snapshot().RuntimeOwner != owner {
		t.Fatal("lost session")
	}
	if r := e.ReadSubmissionReceipt("lost"); r.Outcome != "unknown" {
		t.Fatal(r)
	}
	send("reconnected")
	if err := e.RenewIdleConversation(t.Context(), "rotate", e.ConversationState()); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().RuntimeOwner == owner {
		t.Fatal("unchanged session")
	}
	send("renewed")
}
