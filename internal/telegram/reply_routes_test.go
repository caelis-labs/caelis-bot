package telegram

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type replyReceiptEngine struct{}

func (replyReceiptEngine) Snapshot() api.Snapshot { return api.Snapshot{RuntimeOwner: "scope"} }
func (replyReceiptEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestTelegramFormatFallbackRechecksDestination(t *testing.T) {
	root := t.TempDir()
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(root, Host{ReplyRoutes: routes})
	if err != nil {
		t.Fatal(err)
	}
	b.state.Binding, b.state.ChatID, b.state.Enabled = "pair", 123, true
	if _, err := routes.Submit(replyroute.WithSource(t.Context(), b.endpointLocked()), replyReceiptEngine{}, api.Submission{ID: "telegram-prompt"}, nil); err != nil {
		t.Fatal(err)
	}
	ctx, _, ok := b.replyContext(t.Context(), "scope")
	if !ok {
		t.Fatal("Telegram destination unavailable")
	}
	var requests atomic.Int32
	client := testSDK(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/sendRichMessage") {
			t.Error("unexpected fallback to the former destination")
		}
		if _, err := routes.Submit(replyroute.FromLocal(r.Context()), replyReceiptEngine{}, api.Submission{ID: "desktop-takeover"}, nil); err != nil {
			t.Error(err)
		}
		reply(w, http.StatusBadRequest, `{"ok":false,"error_code":400,"description":"Bad Request: can't parse rich message"}`)
	})
	b.sendAssistantText(ctx, client, "item:fixture", 123, "**reply**")
	if requests.Load() != 1 || b.issue != "" || b.state.Messages["item:fixture"].IDs[0] != 0 {
		t.Fatalf("stale fallback left an attempt or warning: %d %s %+v", requests.Load(), b.issue, b.state.Messages)
	}
}

func TestTelegramRePairScopesEqualMessageIDsToTheirOriginalChats(t *testing.T) {
	root := t.TempDir()
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	control, err := textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.RecordOrigin("telegram:123:9", textchannel.Origin{Channel: "telegram", Conversation: "10"}); err != nil {
		t.Fatal(err)
	}
	host := Host{
		ReplyRoutes: routes,
		TextControl: control,
		Snapshot: func() api.Snapshot {
			return api.Snapshot{RuntimeOwner: "scope", Connection: "ready", CanSteer: true}
		},
		Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			return routes.Submit(ctx, replyReceiptEngine{}, in, files)
		},
	}
	open := func(chat int64, binding string) *Bridge {
		t.Helper()
		b, err := Open(t.TempDir(), host)
		if err != nil {
			t.Fatal(err)
		}
		paired(b)
		b.state.Binding, b.state.ChatID = binding, chat
		return b
	}
	first := open(10, "first-pair")
	c := new(fakeClient)
	if !first.input(t.Context(), c, message(9, 10, 20, "legacy redelivery")) {
		t.Fatal("legacy original was not acknowledged")
	}
	if _, ok := routes.Current("scope", first.endpointLocked()); ok {
		t.Fatal("legacy redelivery took over after re-pairing")
	}
	second := open(11, "different-chat")
	if !second.input(t.Context(), c, message(9, 11, 20, "new chat, same message number")) {
		t.Fatal("message from the new chat was not acknowledged")
	}
	if token, ok := routes.Current("scope", second.endpointLocked()); !ok || !routes.IsInput(token, "telegram:123:11:9") {
		t.Fatal("new chat collided with the old chat's message number")
	}
	again := open(11, "same-chat-re-paired")
	if !again.input(t.Context(), c, message(9, 11, 20, "same original replayed")) {
		t.Fatal("message replay after re-pair was not acknowledged")
	}
	if _, ok := routes.Current("scope", again.endpointLocked()); ok {
		t.Fatal("original input became a different pairing's authority")
	}
}
