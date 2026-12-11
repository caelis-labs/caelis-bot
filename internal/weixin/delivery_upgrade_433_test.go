package weixin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// These documents were captured from main at 0e1cf6cd, through the old
// bridge's pre-HTTP save, scheduler and result checkpoint.
func (f *deliveryFixture) loadMainLedger(name string) {
	f.t.Helper()
	bytes, err := os.ReadFile(filepath.Join("testdata", "433-main-"+name+".json"))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.b.path, bytes, 0600); err != nil {
		f.t.Fatal(err)
	}
	f.reopen()
}

func TestReview433UpgradeNeverRegroupsAnAttemptedMainQuestionCard(t *testing.T) {
	for _, tc := range []struct {
		ledger   string
		waiting  bool
		onlyPart bool
	}{
		{ledger: "question-intent"},
		{ledger: "question-intent", onlyPart: true},
		{ledger: "question-unknown"},
		{ledger: "question-unknown", waiting: true},
	} {
		t.Run(fmt.Sprintf("%s/waiting=%t/only-part=%t", tc.ledger, tc.waiting, tc.onlyPart), func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.loadMainLedger(tc.ledger)
			if tc.onlyPart {
				// Recover from the same durable intent after the legacy queue
				// entry is gone, without inventing an aggregate receipt.
				f.b.state.Delivery.Queue = nil
				if err := f.b.saveLocked(); err != nil {
					t.Fatal(err)
				}
				f.reopen()
			}
			item := api.Item{
				ID: "review433-main-questions", TurnKey: "question-turn", Kind: "assistant",
				Status: "completed", AsyncCallID: "review433-question-call",
				AsyncQuestions: []api.AsyncQuestion{{Title: "Q1 " + strings.Repeat("a", 1200)}, {Title: "Q2 " + strings.Repeat("b", 1200)}},
			}
			card, err := f.b.host.TextControl.AsyncCard(item, "runtime")
			if err != nil {
				t.Fatal(err)
			}
			card.SeenAt = f.now.UnixMicro() + 1
			f.snapshot.Items = []api.Item{card}
			var originalKey string
			var original outbound
			var receipts = make(map[string]outbound)
			for key, out := range f.b.state.Outputs {
				if strings.HasPrefix(key, "question:"+item.ID+":") {
					receipts[key] = out
					if strings.HasSuffix(key, ":0") {
						originalKey, original = key, out
					}
				}
			}
			if original.State != "unknown" || original.ClientID == "" || original.Attempts != 1 {
				t.Fatal("main did not record the original uncertain HTTP attempt", original)
			}
			if tc.waiting {
				store := f.b.host.TextControl
				store.SetAsyncAnswerer(func(context.Context, textchannel.Inbound, string) (api.Receipt, error) {
					return api.Receipt{Outcome: "unknown"}, nil
				})
				store.Handle(t.Context(), textchannel.Inbound{
					Channel: "desktop", Conversation: "local", ID: "synthetic-answer", Text: "/answer Q1 yes",
				}, f.snapshot)
				if got := store.ChannelQuestions(item.ID); got[0].State != "unknown" || got[1].State != "" {
					t.Fatal("missing waiting and pending fields in fixture", got)
				}
			}
			f.window("upgraded")
			f.poll()
			f.reopenQuestionLedger()
			recoverDelivery(f, "refresh-question")
			if sent := f.sent(); len(sent) != 1 || strings.Contains(strings.Join(sent, "\n"), "/answer") {
				t.Fatalf("the old multipart card was regrouped into new HTTP sends (%d)", len(sent))
			}
			f.reopen()
			for key, want := range receipts {
				if got := f.b.state.Outputs[key]; !reflect.DeepEqual(got, want) {
					t.Fatal("original card receipt changed", key, got)
				}
			}
			if f.clients[0] == "" || slices.Contains(f.clients, original.ClientID) {
				t.Fatal("original client_id was reused", originalKey, f.clients)
			}
			// An independently published question is provably outside the old
			// card even when its first attempt could not be attributed by field.
			fresh := item
			fresh.ID, fresh.AsyncCallID = "review433-independent-question", "different-call"
			fresh.AsyncQuestions = []api.AsyncQuestion{{Title: "A new question"}}
			published, err := f.b.host.TextControl.AsyncCard(fresh, "runtime")
			if err != nil {
				t.Fatal(err)
			}
			published.SeenAt = f.now.UnixMicro() + 2
			f.snapshot.Items = append(f.snapshot.Items, published)
			f.poll()
			if sent := f.sent(); len(sent) != 2 || !strings.Contains(sent[1], "/answer Q3") || f.clients[1] == "" || f.clients[1] == original.ClientID {
				t.Fatal("a provably new question was not sent once under a new identity", f.clients)
			}
		})
	}
}

func TestReview433UpgradeBackfillsOnlySamePromptMainBatch(t *testing.T) {
	for _, evidence := range []string{"same", "mixed", "missing"} {
		t.Run(evidence, func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.loadMainLedger("frozen-batch")
			legacy := f.b.state.Delivery.Queue[0]
			if legacy.PromptAt != 0 || len(legacy.Members) != 2 || len(legacy.Parts) != 1 || !legacy.Held {
				t.Fatal("expected an unattempted main batch", legacy)
			}
			f.now = time.UnixMilli(f.b.state.Window.InputAt)
			at := f.now.UnixMicro()
			input := api.Item{ID: "prior-prompt", RequestID: "prior-prompt", ChatOwner: "runtime",
				TurnKey: "batch-old", Kind: "user", Status: "accepted", SeenAt: at + 1}
			first := api.Item{ID: "review433-batch-a", ChatOwner: "runtime", TurnKey: "batch-old",
				Kind: "assistant", Status: "failed", Text: "first old decision", SeenAt: at + 2}
			second := first
			second.ID, second.Text, second.SeenAt = "review433-batch-b", "second old decision", at+4
			f.snapshot.Items = []api.Item{input, first}
			f.snapshot.InputSources = []api.InputSource{{ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: input.TurnKey, RequestID: input.RequestID}}
			if evidence == "mixed" {
				input.ID, input.RequestID, input.SeenAt = "prior-steer", "prior-steer", at+3
				f.snapshot.Items = append(f.snapshot.Items, input)
				f.snapshot.InputSources = append(f.snapshot.InputSources, api.InputSource{ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: input.TurnKey, RequestID: input.RequestID})
			}
			if evidence != "missing" {
				f.snapshot.Items = append(f.snapshot.Items, second)
			}
			f.poll()
			f.advance(time.Second)
			f.prompt("new")
			f.reply("review433-batch-latest", "New confirmed progress", false)
			assertDeliveryTexts(t, f, "New confirmed progress")
			newer := f.b.state.Outputs["item:review433-batch-latest:0"]
			if newer.State != "accepted" || newer.ClientID == "" || newer.ClientID != f.clients[0] {
				t.Fatal("missing the confirmed newer progression", newer)
			}
			f.reopen()
			f.snapshot.Items, f.snapshot.InputSources = nil, nil
			recoverDelivery(f, "refresh-batch")
			f.reopen()
			got := f.sent()
			if evidence == "same" {
				if len(got) != 2 || strings.Contains(got[1], "old decision") || f.b.state.Outputs[legacy.Key+":0"].State != "" {
					t.Fatal("refresh attempted the stale main batch", got)
				}
				for _, member := range legacy.Members {
					if out := f.b.state.Outputs[member]; out.State != "superseded" || out.Reason != "newer_reply_delivered" || out.Attempts != 0 {
						t.Fatal("the untouched batch member got a false receipt", member, out)
					}
				}
			} else {
				assertDeliveryTexts(t, f, "New confirmed progress", legacy.Parts[0])
				if out := f.b.state.Outputs[legacy.Key+":0"]; out.State != "accepted" || out.ClientID == "" || out.ClientID != f.clients[1] || out.ClientID == newer.ClientID {
					t.Fatal("the original batch identity was not preserved", out)
				}
			}
		})
	}
}

func TestReview433UpgradeRecoversOrderingFromMainPreviewReceipts(t *testing.T) {
	f := newDeliveryFixture(t)
	f.loadMainLedger("previews")
	f.now = time.UnixMilli(f.b.state.Window.InputAt)
	older, newer := f.b.state.Delivery.Queue[0], f.b.state.Delivery.Queue[1]
	for _, q := range []queuedDelivery{older, newer} {
		turn := strings.TrimPrefix(q.Key, "item:review433-")
		id := "input-" + turn
		f.snapshot.Items = append(f.snapshot.Items,
			api.Item{ID: id, RequestID: id, TurnKey: turn, ChatOwner: "runtime", Kind: "user", Status: "accepted", SeenAt: q.At * 1000},
			api.Item{ID: strings.TrimPrefix(q.Key, "item:"), TurnKey: turn, ChatOwner: "runtime", Kind: "assistant", Status: "completed", Text: q.Body, SeenAt: q.At*1000 + 1})
		f.snapshot.InputSources = append(f.snapshot.InputSources, api.InputSource{RequestID: id, TurnKey: turn, ChatOwner: "runtime", RuntimeOwner: "runtime"})
	}
	f.b.output(t.Context(), nil)
	f.reopen()
	if got := f.b.state.Delivery.DeliveredPrompts[newer.Route.Session]; got.At != newer.At*1000 {
		t.Errorf("main's accepted preview did not restore the durable prompt cursor: %v", got)
	}
	verifyPreviewRefresh(t, f, older.Key, newer.Key, newer.Parts, 0)
}

func TestReview433AcceptedPreviewAdvancesOrderingBeforeRestart(t *testing.T) {
	f := newDeliveryFixture(t)
	for _, output := range []struct{ turn, unique, first, second string }{
		{"live-old", "item:live-old-result", "a", "b"},
		{"live-new", "item:live-new-result", "c", "d"},
	} {
		f.advance(time.Second)
		f.prompt(output.turn)
		f.b.state.Window.Used = windowSendLimit - 1
		f.reply(strings.TrimPrefix(output.unique, "item:"), strings.Repeat(output.first, 1500)+"\n\n"+strings.Repeat(output.second, 1500), true)
	}
	if len(f.sent()) != 2 {
		t.Fatal("test must reserve only its two previews", len(f.sent()))
	}
	for i, key := range []string{"item:live-old-result:preview", "item:live-new-result:preview"} {
		if out := f.b.state.Outputs[key]; out.State != "accepted" || out.ClientID != f.clients[i] || out.ClientID == "" {
			t.Fatal("missing exact HTTP preview receipt", key, out)
		}
	}
	f.reopen()
	newer := f.b.state.Delivery.Seen["item:live-new-result"]
	if got := f.b.state.Delivery.DeliveredPrompts[""]; newer.PromptAt == 0 || got.At != newer.PromptAt {
		t.Errorf("accepting only a preview did not persist the latest prompt: %v", got)
	}
	verifyPreviewRefresh(t, f, "item:live-old-result", "item:live-new-result",
		chunks(strings.Repeat("c", 1500)+"\n\n"+strings.Repeat("d", 1500)), 2)
}

func verifyPreviewRefresh(t *testing.T, f *deliveryFixture, oldKey, newKey string, wantParts []string, sendsBefore int) {
	t.Helper()
	oldPreview, newPreview := f.b.state.Outputs[oldKey+":preview"], f.b.state.Outputs[newKey+":preview"]
	if oldPreview.State != "accepted" || oldPreview.ClientID == "" || newPreview.State != "accepted" || newPreview.ClientID == "" {
		t.Fatal("fixture missing either accepted preview")
	}
	f.reopen()
	f.snapshot.Items, f.snapshot.InputSources = nil, nil
	recoverDelivery(f, "refresh-after-previews")
	f.reopen()
	got := f.sent()
	if len(got) != sendsBefore+len(wantParts) || !slices.Equal(got[sendsBefore:], wantParts) {
		t.Fatalf("refresh sent %d parts after its previews; expected only the %d newer body parts", len(got)-sendsBefore, len(wantParts))
	}
	if out := f.b.state.Outputs[oldKey]; out.State != "superseded" || out.Reason != "newer_reply_delivered" || out.Attempts != 0 {
		t.Fatal("preview-only body was given a false or missing retirement receipt", out)
	}
	if f.b.state.Outputs[oldKey+":0"].State != "" || !reflect.DeepEqual(oldPreview, f.b.state.Outputs[oldKey+":preview"]) ||
		!reflect.DeepEqual(newPreview, f.b.state.Outputs[newKey+":preview"]) {
		t.Fatal("preview receipt changed or the old body was attempted")
	}
	clients := f.clients[sendsBefore:]
	for i, client := range clients {
		out := f.b.state.Outputs[fmt.Sprintf("%s:%d", newKey, i)]
		if out.State != "accepted" || out.ClientID != client || client == "" || client == oldPreview.ClientID || client == newPreview.ClientID ||
			slices.Contains(clients[:i], client) {
			t.Fatal("new body did not keep its separate original part identity", out)
		}
	}
}
