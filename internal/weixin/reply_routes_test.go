package weixin

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type routeReceiptEngine struct{}

func (routeReceiptEngine) Snapshot() api.Snapshot { return api.Snapshot{RuntimeOwner: "runtime"} }
func (routeReceiptEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestRoutedWeixinQueueKeepsQuotaAndRetiresOldGeneration(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	f.b.state.Binding = "wx-pair"
	wx := f.b.endpointLocked()
	takeOver := func(endpoint replyroute.Endpoint, id string) {
		t.Helper()
		receipt, err := routes.Submit(replyroute.WithSource(t.Context(), endpoint), routeReceiptEngine{}, api.Submission{ID: id}, nil)
		if err != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, err)
		}
	}
	add := func(id, body string) {
		f.add(id, body, resultPriority)
		f.snapshot.Items[len(f.snapshot.Items)-1].ChatOwner = "runtime"
	}
	takeOver(wx, "original-weixin")
	f.advance(time.Second)
	f.b.state.Window.Used = windowSendLimit
	add("held-by-quota", "only App/Web may view this queue item now")
	f.poll()
	if len(f.sent()) != 0 || len(f.b.state.Delivery.Queue) != 1 || !f.b.state.Delivery.Queue[0].Held {
		t.Fatal("exhausted quota did not hold the original destination", f.sent(), f.b.state.Delivery.Queue)
	}

	takeOver(replyroute.Endpoint{Channel: "telegram", Binding: "tg-pair"}, "telegram-takeover")
	// Restart before Weixin gets a chance to observe the destination change.
	routes, err = replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	f.reopen()
	f.window("B")
	f.b.state.Window.Recover = true
	f.b.recoverProgress()
	f.poll()
	if f.used() != 0 || len(f.sent()) != 0 || len(f.b.state.Delivery.Queue) != 0 || f.b.state.Outputs["item:held-by-quota"].Reason != "destination_changed" {
		t.Fatal("restart or refresh revived the former queue", f.sent(), f.b.state.Delivery.Queue)
	}

	f.b.state.Binding = "wx-new-pair"
	takeOver(wx, "old-pair")
	f.advance(time.Second)
	add("belongs-to-old-pair", "must not escape to a new pairing")
	f.poll()
	if len(f.sent()) != 0 {
		t.Fatal("re-pair received old binding output", f.sent())
	}
	takeOver(f.b.endpointLocked(), "new-pair")
	f.advance(time.Second)
	add("active", "fresh output bound to the new pair")
	f.poll()
	if got := f.sent(); len(got) != 1 || !strings.Contains(got[0], "fresh output") {
		t.Fatal("new pairing did not receive only its fresh output", got)
	}
}
