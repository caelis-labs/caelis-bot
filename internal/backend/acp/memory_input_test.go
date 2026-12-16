package acp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestMemoryPerResidentSession(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			opts := fixtureOptions(t, "memory-input")
			if version == "v2" {
				opts.Agent.Args = []string{"--acp-draft-fixture"}
			}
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
			turns, reads := 0, 0
			open := func() *Engine {
				t.Helper()
				e := fixtureEngine(t, opts, false)
				tools := &api.ToolConnection{
					Command: opts.Agent.Command, NotebookDirectory: opts.Notebook,
					PublishCaelisMCP: func(string) (string, error) { return filepath.Join(opts.Directory, "fixture-mcp.json"), nil },
					PrepareTurn:      func(context.Context) error { turns++; return nil },
					PrepareContext: func(ctx context.Context) (api.ContextSeed, error) {
						reads++
						return vault.PrepareContext(ctx)
					},
				}
				if err := e.ConfigureBotTools(tools); err != nil {
					t.Fatal(err)
				}
				if err := e.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
				return e
			}
			e := open()
			reopen := func() {
				t.Helper()
				owner := e.Snapshot().RuntimeOwner
				if err := e.Close(t.Context()); err != nil {
					t.Fatal(err)
				}
				e = open()
				if e.Snapshot().RuntimeOwner != owner {
					t.Fatal("lost session")
				}
			}
			rotate := func(id string) {
				t.Helper()
				owner := e.Snapshot().RuntimeOwner
				if err := e.RenewIdleConversation(t.Context(), id, e.ConversationState()); err != nil {
					t.Fatal(err)
				}
				if e.Snapshot().RuntimeOwner == owner {
					t.Fatal("unchanged session")
				}
			}
			echoPrefix := func(id, body string) string {
				t.Helper()
				v := waitFor(t, e, func(v api.Snapshot) bool { return v.LastReceipt.ID == id && v.Phase == "completed" })
				for _, i := range v.Items {
					if i.Kind == "assistant" && i.ChatOwner == v.RuntimeOwner && strings.HasSuffix(i.Text, body) {
						return strings.TrimSuffix(i.Text, body)
					}
				}
				t.Fatalf("missing echo for %s", id)
				return ""
			}
			send := func(id string) string {
				t.Helper()
				in := api.Submission{ID: id, Text: "fixture-resident-input " + id}
				if r, err := e.Submit(t.Context(), in, nil); err != nil || r.Outcome == "rejected" {
					t.Fatal(r, err)
				}
				return echoPrefix(id, in.Text)
			}
			seed := func() string {
				t.Helper()
				s, err := vault.PrepareContext(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				return s.Text + "\n"
			}
			write(strings.Repeat("x", 1024))
			expected := seed()
			total, count := 0, 0
			for n := range 10 {
				if n == 5 {
					reopen()
				}
				prefix := send(fmt.Sprintf("turn-%d", n))
				if prefix != "" {
					if prefix != expected {
						t.Fatalf("unexpected prefix of %d bytes", len(prefix))
					}
					count++
					total += len(prefix)
				} else if n == 0 {
					t.Fatal("missing first seed")
				}
			}
			t.Logf("10 prompts: injections=%d, bytes=%d including ACP separators, PrepareContext=%d, PrepareTurn=%d", count, total, reads, turns)
			if count != 1 || reads != 1 || turns != 10 {
				t.Error("unexpected context or turn preparation count")
			}
			write("edited memory")
			if send("edited") != "" {
				t.Error("edit reseeded current session")
			}
			rotate("next")
			if send("renewed") != seed() {
				t.Fatal("new session missed edit")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if send("deleted") != "" {
				t.Error("deletion reseeded current session")
			}
			rotate("empty")
			if send("empty-first") != seed() {
				t.Fatal("missing empty memory context")
			}
			write("restored")
			if send("restored") != "" || reads != 3 {
				t.Error("empty memory reopened first prompt")
			}
			rotate("refusal")
			checkReceipt := func(id, outcome string) {
				t.Helper()
				in := api.Submission{ID: id, Text: "fixture-resident-input " + id}
				if _, err := e.Submit(t.Context(), in, nil); err != nil {
					t.Fatal(err)
				}
				waitFor(t, e, func(v api.Snapshot) bool {
					return v.LastReceipt.ID == id && !v.LastReceipt.Pending && v.LastReceipt.Outcome == outcome
				})
			}
			beforeRefusal := reads
			checkReceipt("memory-refuse", "rejected")
			if reads != beforeRefusal+1 {
				t.Fatal("first attempt skipped memory")
			}
			reopen()
			if send("after-refusal") != seed() || reads != beforeRefusal+2 {
				t.Fatal("rejection consumed first prompt")
			}
			rotate("lost")
			beforeLost := reads
			checkReceipt("memory-disconnect", "unknown")
			if reads != beforeLost+1 {
				t.Fatal("lost attempt skipped memory")
			}
			preparedTurns := turns
			reopen()
			if r := e.ReadSubmissionReceipt("memory-disconnect"); r.Outcome != "unknown" || r.Pending {
				t.Fatal(r)
			}
			checkReceipt("memory-disconnect", "unknown")
			if turns != preparedTurns {
				t.Fatal("duplicate ID entered turn preparation")
			}
			if send("after-disconnect") != "" || reads != beforeLost+1 || turns != preparedTurns+1 {
				t.Fatalf("uncertain prompt replayed or reseeded: reads=%d turns=%d", reads, turns)
			}

			// System and user prompts share the same first-prompt slot, including
			// across load/resume. Check the actual stdio echo in both orders.
			sendEvent := func(m api.SystemMessage) string {
				t.Helper()
				if r, err := e.SubmitSystem(t.Context(), m); err != nil || r.Outcome == "rejected" {
					t.Fatal(r, err)
				}
				return echoPrefix(m.ID, m.NativeInput().Text)
			}
			event := api.SystemMessage{ID: "event-first", Source: api.SystemReminder,
				Reminders: []api.ReminderEvent{{Label: "check", Purpose: "fixture-resident-input original"}}}
			rotate("event-first-session")
			beforeReads, beforeTurns := reads, turns
			if sendEvent(event) != seed() {
				t.Fatal("first system prompt missed memory")
			}
			reopen()
			event.Text = "changed display"
			if r, err := e.SubmitSystem(t.Context(), event); err != nil || r.Outcome != "accepted" {
				t.Fatal("lost event receipt", r, err)
			}
			changed := event
			changed.Reminders = []api.ReminderEvent{{Label: "check", Purpose: "different purpose"}}
			if r, err := e.SubmitSystem(t.Context(), changed); err == nil || r.Outcome != "rejected" {
				t.Fatal("changed purpose reused the event receipt", r, err)
			}
			if send("after-event") != "" || reads != beforeReads+1 || turns != beforeTurns+2 {
				t.Fatal("event replayed or user prompt reseeded after restart")
			}
			rotate("user-first-session")
			if send("before-event") != seed() {
				t.Fatal("new session missed memory")
			}
			legacy := api.SystemMessage{ID: "legacy-reminder", Source: api.SystemReminder, Text: "fixture-resident-input old reminder"}
			if sendEvent(legacy) != "" {
				t.Fatal("legacy notice reseeded after user prompt")
			}
			reopen()
			event.ID = legacy.ID
			if r, err := e.SubmitSystem(t.Context(), event); err != nil || r.Outcome != "accepted" {
				t.Fatal("lost legacy receipt", r, err)
			}
			event.ID = "fresh-reminder"
			if sendEvent(event) != "" || reads != beforeReads+2 || turns != beforeTurns+5 {
				t.Fatalf("legacy replay or unexpected memory injection: reads=%d turns=%d", reads-beforeReads, turns-beforeTurns)
			}
		})
	}
}

// Old and new sessions use the same operation journal. Only the original
// submit outcome can release an uncertain attempt, even with no seed text.
func TestResidentContextUsesOriginalReceipt(t *testing.T) {
	opts := fixtureOptions(t, "resident-input")
	e := fixtureEngine(t, opts, false)
	reads := 0
	tools := &api.ToolConnection{
		Command: opts.Agent.Command, NotebookDirectory: opts.Notebook,
		PublishCaelisMCP: func(string) (string, error) { return filepath.Join(opts.Directory, "fixture-mcp.json"), nil },
		PrepareContext:   func(context.Context) (api.ContextSeed, error) { reads++; return api.ContextSeed{}, nil },
	}
	if err := e.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	s := e.resident
	s.Operations["decision"] = operation{Kind: "decision", Outcome: "accepted"}
	s.Operations["original"] = operation{Kind: "submit", Outcome: "unknown"}
	held := s.contextAttemptedLocked()
	s.Operations["original"] = operation{Kind: "submit", Outcome: "rejected"}
	e.mu.Unlock()
	if !held {
		t.Fatal("unknown prompt lost its reservation")
	}
	for _, id := range []string{"first", "second"} {
		if r, err := e.Submit(t.Context(), api.Submission{ID: id, Text: id}, nil); err != nil || r.Outcome == "rejected" {
			t.Fatal(r, err)
		}
		waitFor(t, e, func(v api.Snapshot) bool { return v.LastReceipt.ID == id && v.Phase == "completed" })
		if reads != 1 {
			t.Fatalf("after %s: PrepareContext=%d", id, reads)
		}
	}
}
