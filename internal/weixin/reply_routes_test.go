package weixin

import (
	"context"
	"os"
	"path/filepath"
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

type routeAdmissionFixture struct {
	view   api.Snapshot
	submit func(api.Submission) api.Receipt
}

func (e routeAdmissionFixture) Snapshot() api.Snapshot { return e.view }
func (e routeAdmissionFixture) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	if e.submit != nil {
		return e.submit(in), nil
	}
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestRoutedWeixinQueueWaitsForReadableAndDurableDestination(t *testing.T) {
	for _, failure := range []string{"corrupt", "unreadable", "rotate-write"} {
		t.Run(failure, func(t *testing.T) {
			f := newDeliveryFixture(t)
			routes, err := replyroute.Open(f.root)
			if err != nil {
				t.Fatal(err)
			}
			f.b.host.ReplyRoutes = routes
			wx := f.b.endpointLocked()
			target := routeAdmissionFixture{view: f.snapshot}
			if _, err := routes.Submit(replyroute.WithSource(t.Context(), wx), target, api.Submission{ID: "wx-original"}, nil); err != nil {
				t.Fatal(err)
			}
			f.advance(time.Second)
			f.b.state.Window.Used = windowSendLimit
			f.add("delayed", "keep in the original queue", resultPriority)
			f.snapshot.Items[0].ChatOwner = "runtime"
			f.poll()
			if len(f.b.state.Delivery.Queue) != 1 {
				t.Fatal("fixture did not persist a queue")
			}
			path := filepath.Join(f.root, "reply-destinations.json")
			backup := path + ".fixture"
			obstruct := func() {
				t.Helper()
				if err := os.Rename(path, backup); err != nil {
					t.Fatal(err)
				}
				if failure == "corrupt" {
					if err := os.WriteFile(path, []byte("{incomplete"), 0600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			tg := replyroute.Endpoint{Channel: "telegram", Binding: "new-pair"}
			if failure == "rotate-write" {
				target.submit = func(in api.Submission) api.Receipt {
					obstruct()
					return api.Receipt{ID: in.ID, Outcome: "accepted"}
				}
				if r, err := routes.Submit(replyroute.WithSource(t.Context(), tg), target, api.Submission{ID: "switched"}, nil); err != nil || r.Outcome != "accepted" {
					t.Fatal(r, err)
				}
			} else {
				obstruct()
				routes, err = replyroute.Open(f.root)
				if err == nil {
					t.Fatal("invalid state loaded")
				}
				f.b.host.ReplyRoutes = routes
			}
			f.reopen()
			f.window("rotated-while-frozen")
			f.b.state.Window.Used = windowSendLimit
			f.poll()
			if len(f.sent()) != 0 || len(f.b.state.Delivery.Queue) != 1 || f.b.state.Outputs["item:delayed"].Reason == "destination_changed" {
				t.Fatal("unavailable route retired or dispatched the queue", f.b.state.Delivery.Queue, f.sent())
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(backup, path); err != nil {
				t.Fatal(err)
			}
			routes.Observe(f.snapshot)
			if failure != "rotate-write" {
				if _, ok := routes.Current("runtime", wx); !ok {
					t.Fatal("same destination failed to recover")
				}
				f.poll()
				if len(f.b.state.Delivery.Queue) != 1 {
					t.Fatal("recovered original queue was retired")
				}
				return
			}
			f.poll()
			f.reopen()
			if _, ok := routes.Current("runtime", tg); !ok || len(f.b.state.Delivery.Queue) != 0 ||
				f.b.state.Outputs["item:delayed"].Reason != "destination_changed" || len(f.sent()) != 0 {
				t.Fatal("durably switched destination did not silently retire the old queue")
			}
		})
	}
}

func TestRoutedWeixinTerminalItemUsesOriginalOwnerAndPublication(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	wx := f.b.endpointLocked()
	engine := routeAdmissionFixture{view: api.Snapshot{ChatOwner: "runtime", Items: []api.Item{
		{ID: "old-history", ChatOwner: "runtime", Kind: "assistant", SeenAt: time.Now().Add(time.Minute).UnixMicro()},
	}}}
	if _, err := routes.Submit(replyroute.WithSource(t.Context(), wx), engine, api.Submission{ID: "weixin-prompt"}, nil); err != nil {
		t.Fatal(err)
	}
	token, ok := routes.Current("runtime", wx)
	if !ok {
		t.Fatal("fixture route unavailable")
	}
	f.snapshot.RuntimeOwner = "different-current-session"
	f.snapshot.CurrentTurn = ""
	for _, tc := range []struct{ id, owner, body string }{
		{"old-history", "runtime", "old same time"},
		{"foreign", "another-session", "old session"},
		{"unbound", "", "missing owner"},
		{"new-terminal", "runtime", "original Worker result"},
	} {
		f.add(tc.id, tc.body, resultPriority)
		item := &f.snapshot.Items[len(f.snapshot.Items)-1]
		item.ChatOwner, item.SeenAt = tc.owner, token.Since
	}
	f.poll()
	if got := f.sent(); len(got) != 1 || !strings.Contains(got[0], "original Worker result") {
		t.Fatal("wrong terminal output or replay", got)
	}
	f.snapshot.RuntimeOwner, f.snapshot.CurrentTurn = "runtime", "foreign-echo"
	f.advance(ordinaryDelay + time.Second)
	f.add("unowned-current-turn", "no session evidence", resultPriority)
	f.snapshot.Items[len(f.snapshot.Items)-1].TurnKey = f.snapshot.CurrentTurn
	f.add("restored-history", "untimed historical output", resultPriority)
	last := &f.snapshot.Items[len(f.snapshot.Items)-1]
	last.ChatOwner, last.ChatHistoryOnly = "runtime", true
	f.poll()
	if len(f.sent()) != 1 {
		t.Fatal("guessed owner or replayed restored history", f.sent())
	}
}

func TestWeixinRefreshTakesDesktopOutputWithoutRestoringHistory(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	take := func(endpoint replyroute.Endpoint, id string) {
		t.Helper()
		if _, err := routes.Submit(replyroute.WithSource(t.Context(), endpoint), routeReceiptEngine{}, api.Submission{ID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	take(replyroute.Endpoint{Channel: "local"}, "desktop")
	add := func(id string) {
		f.add(id, id, resultPriority)
		f.snapshot.Items[len(f.snapshot.Items)-1].ChatOwner = "runtime"
	}
	add("old")
	f.window("r1")
	f.b.handleLocalCommand(t.Context(), f.p, inbound{ID: "r1", Text: "/r"})
	token, ok := routes.Current("runtime", f.b.endpointLocked())
	if !ok || len(f.sent()) != 1 || !strings.Contains(f.sent()[0], "正在工作") {
		t.Fatal(token, f.sent())
	}
	f.advance(time.Second)
	add("new")
	f.poll()
	f.b.state.Window.Used = windowSendLimit
	add("held")
	f.poll()
	f.reopen()
	f.window("r2")
	f.b.handleLocalCommand(t.Context(), f.p, inbound{ID: "r2", Text: "/refresh"})
	if !routes.Matches(token) {
		t.Fatal("continuation lost the generation")
	}
	take(replyroute.Endpoint{Channel: "telegram", Binding: "tg"}, "other")
	add("tg-only")
	f.poll()
	got := strings.Join(f.sent(), "|")
	if strings.Contains(got, "old") || strings.Contains(got, "tg-only") || strings.Count(got, "new") != 1 || strings.Count(got, "held") != 1 {
		t.Fatal(got)
	}
}

func TestRefreshTakesDesktopStreamBeforeFirstWeixinWindow(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	f.snapshot.Items = []api.Item{
		{ID: "completed", Kind: "assistant", ChatOwner: "runtime", TurnKey: "work", Status: "completed", SeenAt: f.now.Add(-time.Minute).UnixMicro(), Text: "old reply"},
		{ID: "stream", Kind: "assistant", ChatOwner: "runtime", TurnKey: "work", Status: "inProgress", SeenAt: f.now.Add(-time.Minute).UnixMicro(), Text: "partial"},
	}
	f.b.state.Inbox = []inbound{{ID: "A", Text: "/r"}}
	f.b.dispatch(t.Context(), f.p)
	f.poll()
	f.snapshot.Items[1].Status, f.snapshot.Items[1].Text = "completed", "same item final"
	f.snapshot.Phase = "completed"
	f.poll()
	// The idle scheduling delay starts at enqueue, not at the last send.
	queue := f.b.state.Delivery.Queue
	if len(queue) != 1 || queue[0].Key != "item:stream" || queue[0].Held {
		t.Fatal("final was not admitted on the first owner window", queue)
	}
	f.advance(2 * time.Second)
	f.poll()
	f.reopen()
	f.poll()
	got := strings.Join(f.sent(), "|")
	if strings.Contains(got, "old reply") || strings.Contains(got, "partial") || strings.Count(got, "same item final") != 1 {
		t.Fatal(got)
	}
}

func TestBatchedRefreshBeforeStatusUsesLatestWeixinWindow(t *testing.T) {
	f := newDeliveryFixture(t)
	routes, err := replyroute.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.b.host.ReplyRoutes = routes
	tg := replyroute.Endpoint{Channel: "telegram", Binding: "tg"}
	if !routes.Refresh(f.snapshot, tg, "tg-before") {
		t.Fatal("missing previous destination")
	}
	f.window("status")
	cmd := inbound{ID: "refresh", ContextToken: "old-token", Text: "/r"}
	f.b.state.Inbox = []inbound{cmd, {ID: "status", Text: "/status", ContextToken: "context-status"}}
	f.b.dispatch(t.Context(), f.p)
	f.b.dispatch(t.Context(), f.p)
	if _, ok := routes.Current("runtime", f.b.endpointLocked()); !ok {
		t.Fatal("later status prevented earlier takeover", f.sent())
	}
	f.advance(ordinaryDelay + time.Second)
	f.add("new", "after handoff", resultPriority)
	f.snapshot.Items[0].ChatOwner = "runtime"
	f.poll()
	got := strings.Join(f.sent(), "|")
	if strings.Count(got, "after handoff") != 1 || strings.Contains(got, "暂未确认") || f.b.state.Window.InputID != "status" || f.used() != len(f.sent()) {
		t.Fatal(f.sent(), f.used())
	}
	for _, ctx := range f.contexts {
		if ctx != "context-status" {
			t.Fatal("spent old window")
		}
	}
	if !routes.Refresh(f.snapshot, tg, "tg-after") {
		t.Fatal("later Telegram takeover rejected")
	}
	f.reopen()
	f.b.state.Inbox = []inbound{cmd}
	f.b.dispatch(t.Context(), f.p)
	if _, ok := routes.Current("runtime", tg); !ok {
		t.Fatal("duplicate refresh undid later handoff")
	}
}
