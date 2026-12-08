package replyroute

import (
	"context"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type receiptFixture struct {
	view   api.Snapshot
	submit func(api.Submission) api.Receipt
}

func (e receiptFixture) Snapshot() api.Snapshot { return e.view }
func (e receiptFixture) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return e.submit(in), nil
}

func TestTakeoverOrderAndOriginalReceiptAcrossRestart(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	wx := Endpoint{Channel: "weixin", Binding: "pair-A"}
	tg := Endpoint{Channel: "telegram", Binding: "pair-B"}
	local := Endpoint{Channel: "local"}
	view := api.Snapshot{ChatOwner: "durable-session", RuntimeOwner: "connection-1"}
	engine := receiptFixture{view: view, submit: func(in api.Submission) api.Receipt {
		return api.Receipt{ID: in.ID, Outcome: "accepted"}
	}}
	submit := func(endpoint Endpoint, id string) api.Receipt {
		t.Helper()
		r, err := store.Submit(WithSource(t.Context(), endpoint), engine, api.Submission{ID: id, Text: "same text"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if _, ok := store.Current(view.ChatOwner, wx); ok {
		t.Fatal("upgrade routed before any accepted input")
	}
	submit(wx, "wx-initial")
	old, ok := store.Current(view.ChatOwner, wx)
	if !ok {
		t.Fatal("first input did not take over")
	}
	if _, err := store.beginInput("old-unresolved-tg", input{Session: view.ChatOwner, Endpoint: tg}, false); err != nil {
		t.Fatal(err)
	}
	if store.Matches(old) || store.Obsolete(old) {
		t.Fatal("unresolved cross-endpoint ingress must fence, without retiring the original generation")
	}
	submit(local, "desktop-newer")
	if store.Matches(old) || !store.Obsolete(old) {
		t.Fatal("local takeover did not obsolete the Weixin generation")
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	// A late native receipt for a genuinely accepted older input may be read
	// only on its native binding. Settlement never overtakes a newer prompt.
	store.Observe(api.Snapshot{ChatOwner: "other", RuntimeOwner: "connection-2", LastReceipt: api.Receipt{ID: "old-unresolved-tg", Outcome: "accepted"}})
	if original := submit(tg, "old-unresolved-tg"); original.Outcome != "unknown" {
		t.Fatal("foreign owner settled the original input", original)
	}
	store.Observe(api.Snapshot{ChatOwner: view.ChatOwner, RuntimeOwner: "connection-2", InputSources: []api.InputSource{{
		RuntimeOwner: "connection-2", TurnKey: "same-native-turn", RequestID: "old-unresolved-tg",
	}}})
	if original := submit(tg, "old-unresolved-tg"); original.Outcome != "accepted" {
		t.Fatal("native receipt did not settle the original", original)
	}
	if _, ok := store.Current(view.ChatOwner, tg); ok {
		t.Fatal("old acknowledgement regained the route")
	}
	submit(tg, "tg-new")
	token, ok := store.Current(view.ChatOwner, tg)
	if !ok || token.Generation <= old.Generation || store.Includes(token, "", old.Since-1) {
		t.Fatal("new destination did not fence previous transcript", token)
	}
	submit(tg, "tg-same-pair")
	current, ok := store.Current(view.ChatOwner, tg)
	if !ok || current != token || !store.IsInput(current, "tg-same-pair") {
		t.Fatal("same endpoint did not retain its queue while advancing the prompt", current)
	}
	if _, ok := store.Current(view.ChatOwner, Endpoint{Channel: "telegram", Binding: "re-paired"}); ok {
		t.Fatal("old receipt transferred to a new pairing")
	}
	if _, ok := store.Current("new-session", tg); ok {
		t.Fatal("old receipt transferred to a new native session")
	}
}

func TestReplyDestinationRequiresAcceptedHumanIngress(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	endpoint := Endpoint{Channel: "weixin", Binding: "owner"}
	outcome := "accepted"
	calls := 0
	engine := receiptFixture{view: api.Snapshot{RuntimeOwner: "sess"}, submit: func(in api.Submission) api.Receipt {
		calls++
		return api.Receipt{ID: in.ID, Outcome: outcome}
	}}
	remote := WithSource(t.Context(), endpoint)
	for _, in := range []api.Submission{
		{ID: "system", HostNotice: true},
		{ID: "schedule", Scheduled: true},
	} {
		_, _ = store.Submit(remote, engine, in, nil)
	}
	_, _ = store.Submit(t.Context(), engine, api.Submission{ID: "answer", ModelInputOverride: "original decision"}, nil)
	outcome = "rejected"
	_, _ = store.Submit(remote, engine, api.Submission{ID: "refused"}, nil)
	if _, ok := store.Current("sess", endpoint); ok {
		t.Fatal("a control or rejection took over")
	}
	outcome = "accepted"
	_, _ = store.Submit(remote, engine, api.Submission{ID: "human"}, nil)
	_, _ = store.Submit(remote, engine, api.Submission{ID: "human"}, nil)
	if _, ok := store.Current("sess", endpoint); !ok || calls != 5 {
		t.Fatalf("accepted prompt and its retry left %d native calls", calls)
	}
}
