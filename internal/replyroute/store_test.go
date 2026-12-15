package replyroute

import (
	"context"
	"testing"
	"time"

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
	if _, err := store.beginInput(t.Context(), "old-unresolved-tg", input{Session: view.ChatOwner, Endpoint: tg}, false); err != nil {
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

func TestRefreshAcrossChannelsOrdersLateReceiptsAndTies(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now()
	store.now = func() time.Time { return stamp }
	s := api.Snapshot{ChatOwner: "resident", CurrentTurn: "running", Items: []api.Item{{ID: "old", ChatOwner: "resident", Kind: "assistant", SeenAt: stamp.UnixMicro()}}}
	wx := Endpoint{Channel: "weixin", Binding: "paired-a"}
	tg := Endpoint{Channel: "telegram", Binding: "paired-b"}
	local := Endpoint{Channel: "local"}
	if _, err := store.beginInput(t.Context(), "uncertain-desktop", input{Session: s.ChatOwner, Endpoint: local}, false); err != nil {
		t.Fatal(err)
	}
	if !store.Refresh(s, tg, "telegram:1") {
		t.Fatal("initial refresh failed")
	}
	token, ok := store.Current(s.ChatOwner, tg)
	if !ok || store.Includes(token, "old", stamp.UnixMicro()) || !store.Includes(token, "new", stamp.UnixMicro()) {
		t.Fatal("incorrect publication boundary", token)
	}
	s.LastReceipt = api.Receipt{ID: "uncertain-desktop", Outcome: "accepted", ChatOwner: s.ChatOwner}
	store.Observe(s)
	if !store.Matches(token) || store.IsInput(token, s.LastReceipt.ID) {
		t.Fatal("late receipt reassigned the original request")
	}
	if !store.Refresh(s, wx, "weixin:1") || !store.Obsolete(token) {
		t.Fatal("cross-channel takeover failed")
	}
	wxToken, ok := store.Current(s.ChatOwner, wx)
	if !ok || !store.Refresh(s, wx, "weixin:2") || !store.Matches(wxToken) {
		t.Fatal("continuation changed generation")
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if store.Refresh(s, tg, "telegram:1") || !store.Matches(wxToken) {
		t.Fatal("duplicate refresh changed delivery after restart")
	}
	if !store.Refresh(s, tg, "telegram:2") || !store.Obsolete(wxToken) {
		t.Fatal("return takeover failed")
	}
	var submitted int
	engine := receiptFixture{view: s, submit: func(in api.Submission) api.Receipt { submitted++; return api.Receipt{ID: in.ID, Outcome: "accepted"} }}
	if _, err := store.Submit(WithSource(t.Context(), wx), engine, api.Submission{ID: "ordinary"}, nil); err != nil {
		t.Fatal(err)
	}
	fresh, ok := store.Current(s.ChatOwner, wx)
	if !ok || !store.IsInput(fresh, "ordinary") || submitted != 1 {
		t.Fatal("ordinary submission failed to switch destinations")
	}
}

func TestRefreshStreamFollowsOnlyTheActiveGeneration(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "item", ChatOwner: "scope", TurnKey: "turn", Kind: "assistant", Status: "inProgress", SeenAt: time.Now().Add(-time.Minute).UnixMicro()}
	view := api.Snapshot{ChatOwner: item.ChatOwner, Phase: "working", CurrentTurn: item.TurnKey, Items: []api.Item{item}}
	tg := Endpoint{Channel: "telegram", Binding: "tg"}
	wx := Endpoint{Channel: "weixin", Binding: "wx"}
	if !store.Refresh(view, tg, "first") {
		t.Fatal("missing first route")
	}
	first, ok := store.Current("scope", tg)
	if !ok || !store.Refresh(view, wx, "second") {
		t.Fatal("missing handoff")
	}
	second, ok := store.Current("scope", wx)
	if !ok {
		t.Fatal("missing second route")
	}
	item.Status = "completed"
	item.ID = api.ChatID("scope", item.ID)
	if _, ok := store.ItemPublication(first, item); ok {
		t.Fatal("old destination retained the stream")
	}
	for _, edit := range []func(*api.Item){
		func(i *api.Item) { i.TurnKey = "different" },
		func(i *api.Item) { i.ChatHistoryOnly = true },
		func(i *api.Item) { i.ChatOwner = "different" },
		func(i *api.Item) { i.Kind = "tool" },
		func(i *api.Item) { i.Status = "inProgress" },
	} {
		other := item
		edit(&other)
		if _, ok := store.ItemPublication(second, other); ok {
			t.Fatal("unrelated or unfinished item followed the handoff")
		}
	}
	if at, ok := store.ItemPublication(second, item); !ok || at != second.Since {
		t.Fatal("final did not follow handoff")
	}
	engine := receiptFixture{view: view, submit: func(in api.Submission) api.Receipt { return api.Receipt{ID: in.ID, Outcome: "accepted"} }}
	if _, err := store.Submit(WithSource(t.Context(), tg), engine, api.Submission{ID: "prompt"}, nil); err != nil {
		t.Fatal(err)
	}
	current, ok := store.Current("scope", tg)
	if !ok {
		t.Fatal("missing prompt route")
	}
	if _, ok := store.ItemPublication(current, item); ok {
		t.Fatal("unrelated prompt inherited a previous stream exception")
	}
}
