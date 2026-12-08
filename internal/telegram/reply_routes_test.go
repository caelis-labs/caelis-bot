package telegram

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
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
