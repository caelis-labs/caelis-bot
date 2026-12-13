package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/handofffixture"
)

func openRetirementResident(t *testing.T, options Options) (*Engine, *bot.Runtime) {
	t.Helper()
	e := fixtureEngine(t, options, false)
	r, err := bot.NewForRuntime(filepath.Join(options.Directory, "bot.json"), options.Agent.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	vault, err := notebook.OpenVault(options.Notebook)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	if err := r.ConfigureDream(vault, ""); err != nil {
		t.Fatal(err)
	}
	r.BindEngine(e)
	r.ConfigureIdleConversation(nil)
	bridge, err := bot.Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bridge.Close)
	config := bridge.Config(options.Agent.Command)
	config.NotebookDirectory = options.Notebook
	config.PrepareContext = func(ctx context.Context) (api.ContextSeed, error) {
		return r.PrepareHandoffContextFor(api.ContextSession(ctx)), nil
	}
	config.ConsumeContext = r.ConsumeHandoffContext
	if err := e.ConfigureBotTools(config); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	return e, r
}

// Use the resident's real scoped stdio catalog and local bridge while the
// fixture Agent holds an active turn at an original permission request.
func TestACPResidentRejectsRetiredDreamWithoutRotating(t *testing.T) {
	options := fixtureOptions(t, "bridge")
	e, _ := openRetirementResident(t, options)
	path := e.resident.connection.scopePath
	if _, err := e.Submit(t.Context(), api.Submission{ID: "first", Text: "needs-permission"}, nil); err != nil {
		t.Fatal(err)
	}
	before := waitFor(t, e, func(s api.Snapshot) bool { return len(s.Approvals) == 1 })
	in := `{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_dream","arguments":{"handoff":"Do not replace this turn."}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bot_schedule","arguments":{"request":{"type":"context"}}}}
`
	var out bytes.Buffer
	if err := bot.RunStdioArgs([]string{path}, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	for id := 1; id <= 3; id++ {
		var reply struct {
			ID     int
			Result json.RawMessage
		}
		if err := dec.Decode(&reply); err != nil || reply.ID != id || len(reply.Result) == 0 {
			t.Fatalf("missing MCP reply %d: %v", id, err)
		}
		if id == 1 {
			if bytes.Contains(reply.Result, []byte("bot_dream")) || !bytes.Contains(reply.Result, []byte("bot_schedule")) {
				t.Error("unexpected resident catalog")
			}
			continue
		}
		var result api.ToolResult
		if err := json.Unmarshal(reply.Result, &result); err != nil || result.IsError != (id == 2) || len(result.Content) == 0 {
			t.Errorf("unexpected tool disposition for request %d", id)
		}
	}
	after := e.Snapshot()
	if after.RuntimeOwner != before.RuntimeOwner || after.CurrentTurn != before.CurrentTurn || len(after.Approvals) != 1 || after.Approvals[0].ID != before.Approvals[0].ID {
		t.Error("retired call replaced the resident or changed a pending decision")
	}
	if _, err := os.Stat(filepath.Join(options.Directory, "handoff-"+options.Agent.ID+".json")); !os.IsNotExist(err) {
		t.Error("retired call wrote a handoff")
	}
	if err := e.Decide(t.Context(), api.Decision{ID: before.Approvals[0].ID, Choice: "allow-original"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(s api.Snapshot) bool { return s.Phase == "completed" })
}

// Simulate an upgrade after native adoption, before the private journal
// records its successor. The fixture Agent echoes what it receives.
func TestACPRecoverOriginalHandoffAfterNativeCommit(t *testing.T) {
	options := fixtureOptions(t, "resident-input")
	original := fixtureEngine(t, options, false)
	if err := original.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := original.Submit(t.Context(), api.Submission{ID: "prior", Text: "prior request"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, original, func(s api.Snapshot) bool { return s.Phase == "completed" })
	head := original.ConversationState()
	call := api.ToolInvocation{Provider: options.Agent.ID, Session: head.Session, Turn: head.Turn, CallID: "prior-call"}
	const summary = "Verify the original receipt before continuing."
	handofffixture.Pending(t, options.Directory, call, summary)
	destination, err := original.RenewAfterTool(t.Context(), call)
	if err != nil || destination == "" || destination == head.Session {
		t.Fatal("could not stage the pre-upgrade native receipt", err)
	}
	if err := original.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	e, r := openRetirementResident(t, options)
	if err := r.Tick(t.Context()); err != nil || r.PrepareHandoffContext().HandoffDigest == "" || r.PrepareHandoffContextFor(head.Session, call.CallID).Text != "" {
		t.Fatal("original receipt did not restore the handoff for the successor alone", err)
	}
	for _, tc := range []struct {
		id     string
		copies int
	}{{"first", 1}, {"second", 0}} {
		id := tc.id
		in := api.Submission{ID: id, Text: "continue " + id}
		if receipt, err := r.SubmitUser(t.Context(), in, nil); err != nil || receipt.Outcome == "rejected" {
			t.Fatal(receipt, err)
		}
		view := waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" && v.LastReceipt.ID == id })
		if view.LastReceipt.Outcome != "accepted" || e.ConversationState().Session != destination || !slices.ContainsFunc(view.Items, func(item api.Item) bool {
			return item.Kind == "assistant" && strings.HasSuffix(item.Text, in.Text) && strings.Count(item.Text, summary) == tc.copies
		}) {
			t.Fatal("handoff changed destination or was not delivered exactly once", id)
		}
	}
}

func TestHistoricalBindingPreservesACPOperations(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "acp-resident.json")
	legacy, err := json.Marshal(map[string]any{
		"Version": 1, "Session": "original", "Workspace": root,
		"Operations":          map[string]operation{"pending": {Kind: "send", Outcome: "unknown"}},
		"residentCompletions": map[string]any{"Session": "original", "Turns": map[string]bool{"old": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := readSession(path)
	if err != nil || s.Session != "original" || s.Operations["pending"].Outcome != "unknown" {
		t.Fatal("lost old binding or pending input", err)
	}
	if data, err := json.Marshal(s.savedSession); err != nil || bytes.Contains(data, []byte(`"residentCompletions"`)) {
		t.Fatal("obsolete data retained", err)
	}
}

func TestDailyACPRenewalAfterRestartKeepsReceipts(t *testing.T) {
	opts := fixtureOptions(t, "bridge")
	e, _ := openRetirementResident(t, opts)
	owner := e.Snapshot().ChatOwner
	if _, err := e.Submit(t.Context(), api.Submission{ID: "old-message", Text: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(v api.Snapshot) bool { return v.Phase == "completed" })
	callback := api.SystemMessage{Source: api.SystemCallback, ID: "original-callback", Text: "Synthetic callback", OriginRequests: []string{"old-message"}, Grants: []string{"schedule:registration"}}
	if out, err := e.SubmitSystem(t.Context(), callback); err != nil || out.Outcome == "rejected" {
		t.Fatal(out, err)
	}
	prior := waitFor(t, e, func(v api.Snapshot) bool { return v.LastReceipt.ID == callback.ID && v.Phase == "completed" })
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The IM outlives the connection. Only the user input is four days old.
	for i := range prior.Items {
		if prior.Items[i].RequestID == "old-message" {
			prior.Items[i].SeenAt = time.Now().Add(-4 * 24 * time.Hour).UnixMicro()
		}
	}
	log := chatlog.Open(filepath.Join(opts.Directory, "chat.sqlite"))
	log.Observe(prior.Items)
	log.Close()
	restarted, r := openRetirementResident(t, opts)
	log = chatlog.Open(filepath.Join(opts.Directory, "chat.sqlite"))
	defer log.Close()
	if a, err := log.ConversationActivity(t.Context(), "", owner, time.Time{}, nil); err != nil || a.First.IsZero() || !a.LastUser.Equal(a.First) {
		t.Fatal("callback displaced the last ordinary input", a, err)
	}
	r.ConfigureIdleConversation(func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
		return log.ConversationActivity(ctx, request, owner, cutoff, nil)
	})
	head := restarted.ConversationState()
	if head.ChatOwner == "" || head.ChatOwner != owner || restarted.SystemReceipt(callback.ID).Outcome != "accepted" {
		t.Fatal("lost original owner or callback receipt on restart")
	}
	in := api.Submission{ID: "first-after", Text: "work", NativeIngressFence: restarted.RecoveryState().Fence}
	if out, err := r.SubmitUser(t.Context(), in, nil); err != nil || out.Outcome == "rejected" {
		t.Fatal(out, err)
	}
	waitFor(t, restarted, func(v api.Snapshot) bool { return v.LastReceipt.ID == in.ID && v.Phase == "completed" })
	next := restarted.ConversationState()
	if next.Session == head.Session || next.ChatOwner == "" || next.ChatOwner == owner || next.Status != "completed" {
		t.Fatal("first input missed the replacement")
	}
	if restarted.ReadSubmissionReceipt("old-message").ChatOwner != owner || restarted.ReadSubmissionReceipt(callback.ID).ChatOwner != owner ||
		restarted.ReadSubmissionReceipt(in.ID).ChatOwner != next.ChatOwner {
		t.Fatal("receipt moved")
	}
	if out, err := r.SubmitUser(t.Context(), in, nil); err != nil || out.Outcome != "accepted" || restarted.ConversationState().Turn != next.Turn {
		t.Fatal("retry did not retain the original turn", out, err)
	}
}

func TestInvalidLoadDoesNotRebuildACP(t *testing.T) {
	opts := fixtureOptions(t, "invalid-load")
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := e.ConversationState().Session
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened := fixtureEngine(t, opts, false)
	if err := reopened.Connect(t.Context()); err == nil || reopened.ConversationState().Session != original {
		t.Fatal("invalid parameters are not proof of session loss")
	}
}
