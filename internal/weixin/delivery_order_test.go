package weixin

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

func (f *deliveryFixture) prompt(turn string) {
	id := "input-" + turn
	f.window(id)
	f.snapshot.CurrentTurn, f.snapshot.Phase = turn, "working"
	f.snapshot.Items = append(f.snapshot.Items, api.Item{
		ID: id, RequestID: id, TurnKey: turn, ChatOwner: "runtime", Kind: "user",
		Status: "accepted", SeenAt: f.now.UnixMicro(),
	})
	f.snapshot.InputSources = append(f.snapshot.InputSources, api.InputSource{
		ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: turn, RequestID: id,
	})
}

func (f *deliveryFixture) reply(id, body string, final bool) {
	f.snapshot.Phase = "working"
	if final {
		f.snapshot.Phase = "completed"
	}
	f.snapshot.Items = append(f.snapshot.Items, api.Item{
		ID: id, TurnKey: f.snapshot.CurrentTurn, ChatOwner: "runtime", Kind: "assistant",
		Status: "completed", Text: body, SeenAt: f.now.UnixMicro() + int64(len(f.snapshot.Items)),
	})
	f.poll()
}

func TestWeixinOrderRefreshSkipsOlderDecisionAfterNewProgress(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	route := replyroute.WithSource(t.Context(), f.b.endpointLocked())
	admit := func(id string) {
		t.Helper()
		if receipt, err := routes.Submit(route, routeReceiptEngine{}, api.Submission{ID: id}, nil); err != nil || receipt.Outcome != "accepted" {
			t.Fatal(receipt, err)
		}
	}
	admit("input-plan")
	f.advance(time.Second)
	f.prompt("plan")
	f.b.state.Window.Used = windowSendLimit
	f.reply("decision", "Use the first plan", true)
	f.add("worker-report", "Independent completion report", resultPriority)
	f.snapshot.Items[len(f.snapshot.Items)-1].ChatOwner = "runtime"
	f.poll()
	if len(f.sent()) != 0 {
		t.Fatal("original window was exhausted", f.sent())
	}

	for _, turn := range []string{"revise", "confirm"} {
		admit("input-" + turn)
		f.advance(time.Second)
		f.prompt(turn)
		f.reply(turn, "New progress: "+turn, false)
	}
	assertDeliveryTexts(t, f, "New progress: revise", "New progress: confirm")

	// The next process may see neither the former decision nor the delivered
	// progress in its bounded shared snapshot.
	f.reopen()
	f.snapshot.Items, f.snapshot.InputSources = nil, nil
	recoverDelivery(f, "refresh")
	assertDeliveryTexts(t, f, "New progress: revise", "New progress: confirm", "Independent completion report")

	f.advance(time.Second)
	f.reopen()
	recoverDelivery(f, "refresh-again")
	if sent := strings.Join(f.sent(), "\n"); strings.Contains(sent, "Use the first plan") || strings.Count(sent, "Independent completion report") != 1 {
		t.Fatal("refresh after restart replayed old output", f.sent())
	}
}

func TestWeixinOrderNormalSendSkipsLateObservationOfOlderDecision(t *testing.T) {
	f := newDeliveryFixture(t)
	f.prompt("old")
	f.poll()
	decision := api.Item{
		ID: "decision", TurnKey: "old", ChatOwner: "runtime", Kind: "assistant",
		Status: "completed", Text: "Late observation of an earlier decision", SeenAt: f.now.UnixMicro() + 1,
	}
	f.advance(time.Second)
	f.prompt("new")
	f.reply("progress", "Accepted progress from the next prompt", false)
	f.reopen()
	f.advance(ordinaryDelay)
	f.snapshot.Items = append(f.snapshot.Items, decision)
	f.b.recordTurnPhaseLocked("old", "completed")
	f.poll()
	assertDeliveryTexts(t, f, "Accepted progress from the next prompt")
}

func TestWeixinOrderKeepsStartedReplyAfterNewProgress(t *testing.T) {
	f := newDeliveryFixture(t)
	f.prompt("original")
	body := strings.Repeat("a", 1500) + "\n\n" + strings.Repeat("b", 1500)
	parts := chunks(body)
	if len(parts) != 2 {
		t.Fatal("fixture requires two parts")
	}
	f.hook = func(text string) string {
		if text == parts[0] {
			// The send is already reserved. A new inbound window arrives before
			// this attempt returns and cannot rewrite its original receipt.
			f.window("between-parts")
			f.b.mu.Lock()
			f.b.state.Window.Used = windowSendLimit
			f.b.mu.Unlock()
		}
		return `{"ret":0}`
	}
	f.reply("multipart", body, true)
	assertDeliveryTexts(t, f, parts[0])
	original := f.b.state.Outputs["item:multipart:0"]
	if original.State != "accepted" || original.ContextToken != "context-input-original" {
		t.Fatal("missing original part receipt", original)
	}

	f.advance(time.Second)
	f.prompt("followup")
	f.reply("latest", "Progress on follow-up", false)
	f.reopen()
	recoverDelivery(f, "refresh-parts")
	assertDeliveryTexts(t, f, parts[0], "Progress on follow-up", parts[1])
	if !reflect.DeepEqual(original, f.b.state.Outputs["item:multipart:0"]) {
		t.Fatal("original receipt changed")
	}
}

func TestWeixinOrderDoesNotRefreshExpiredUnattemptedResult(t *testing.T) {
	f := newDeliveryFixture(t)
	f.prompt("plan")
	f.b.state.Window.Used = windowSendLimit
	f.reply("expired", "Old beyond the recovery window", true)
	f.advance(windowMaxAge + time.Second)
	f.reopen()
	recoverDelivery(f, "refresh-expired")
	if strings.Contains(strings.Join(f.sent(), "\n"), "Old beyond the recovery window") {
		t.Fatal("refresh sent an expired result", f.sent())
	}
}
