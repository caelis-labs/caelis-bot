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
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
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

func TestReview433UpgradeDeliversNativeReplacementOfAttributedMainCard(t *testing.T) {
	f := newDeliveryFixture(t)
	f.loadMainLedger("question-unknown")
	original := api.Item{
		ID: "review433-main-questions", TurnKey: "question-turn", Kind: "assistant",
		Status: "completed", AsyncCallID: "review433-question-call",
		AsyncQuestions: []api.AsyncQuestion{{Title: "Q1 " + strings.Repeat("a", 1200)}, {Title: "Q2 " + strings.Repeat("b", 1200)}},
	}
	publish := func(item api.Item) api.Item {
		t.Helper()
		card, err := f.b.host.TextControl.AsyncCard(item, "runtime")
		if err != nil {
			t.Fatal(err)
		}
		card.SeenAt = f.now.UnixMicro() + 1
		f.snapshot.Items = []api.Item{card}
		return card
	}
	publish(original)
	f.window("attribute-main-card")
	f.poll()
	f.reopenQuestionLedger()
	first := f.b.state.Outputs[questionAttemptKey("Q1")]
	second := f.b.state.Outputs[questionAttemptKey("Q2")]
	key, linked := strings.CutPrefix(first.Reason, "delivery:")
	prior := f.b.state.Outputs[key+":0"]
	if !linked || first.State != "attempted" || first.QuestionBinding == "" || !reflect.DeepEqual(first, second) || prior.State != "unknown" || prior.ClientID == "" {
		t.Fatal("fixture must first attribute the real main receipt to Q1 and Q2", first, second, prior)
	}
	assertDeliveryTexts(t, f)

	replacement := original
	replacement.AsyncCallID = "replacement-native-call"
	replacement.AsyncQuestions = []api.AsyncQuestion{{Title: "Replacement on the same chat item"}}
	card := publish(replacement)
	questions := f.b.host.TextControl.ChannelQuestions(card.ID)
	if card.ID != original.ID || len(questions) != 1 || questions[0].ShortID != "Q3" || questions[0].Fingerprint == first.QuestionBinding {
		t.Fatal("controller did not replace the original native binding", questions)
	}
	f.reopenQuestionLedger()
	recoverDelivery(f, "refresh-replacement")
	// The native source can replay its old snapshot after the replacement.
	publish(original)
	f.reopenQuestionLedger()
	recoverDelivery(f, "refresh-again")

	var answers []string
	for _, text := range f.sent() {
		if strings.Contains(text, "/answer") {
			answers = append(answers, text)
		}
	}
	if len(answers) != 1 || !strings.Contains(answers[0], "/answer Q3") || len(f.sent()) != 2 || slices.Contains(f.clients, prior.ClientID) {
		t.Fatalf("replacement must send exactly once without replaying Q1/Q2: %v", f.sent())
	}
	f.reopen()
	claim := f.b.state.Outputs[questionAttemptKey("Q3")]
	current, ok := strings.CutPrefix(claim.Reason, "delivery:")
	out := f.b.state.Outputs[current+":0"]
	if !ok || claim.QuestionBinding != questions[0].Fingerprint || out.State != "accepted" || out.ClientID == "" || out.ClientID != f.clients[0] {
		t.Fatal("missing separate durable receipt for Q3", claim, out)
	}
	if !reflect.DeepEqual(f.b.state.Outputs[key+":0"], prior) || !reflect.DeepEqual(f.b.state.Outputs[questionAttemptKey("Q1")], first) ||
		!reflect.DeepEqual(f.b.state.Outputs[questionAttemptKey("Q2")], second) {
		t.Fatal("original send receipt or field attribution changed")
	}
}

func TestReview433UpgradeRetiresOnlyEntirelyStaleMainBatches(t *testing.T) {
	for _, tc := range []struct {
		name, ledger                             string
		mixed, missing, current, started, retire bool
	}{
		{name: "same-stale", ledger: "routed-batch", retire: true},
		{name: "mixed-stale", ledger: "routed-batch", mixed: true, retire: true},
		{name: "missing-member", ledger: "routed-batch", missing: true},
		{name: "mixed-current", ledger: "routed-batch", mixed: true, current: true},
		{name: "mixed-started", ledger: "started-batch", mixed: true, started: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.loadMainLedger(tc.ledger)
			routeBytes, err := os.ReadFile(filepath.Join("testdata", "433-main-batch-route.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.root, "reply-destinations.json"), routeBytes, 0600); err != nil {
				t.Fatal(err)
			}
			routes, err := replyroute.Open(f.root)
			if err != nil {
				t.Fatal(err)
			}
			f.b.host.ReplyRoutes = routes
			legacy := f.b.state.Delivery.Queue[0]
			if legacy.PromptAt != 0 || len(legacy.Members) != 2 || len(legacy.Parts) != 1 || legacy.Route.Generation == 0 ||
				!f.b.replyCurrentLocked(legacy) || tc.started == legacy.Held {
				t.Fatal("expected a frozen batch on the original live route", legacy)
			}
			partKey := legacy.Key + ":0"
			prior := f.b.state.Outputs[partKey]
			if tc.started && (prior.State != "unknown" || prior.ClientID == "" || prior.Attempts != 1) || !tc.started && prior.State != "" {
				t.Fatal("incorrect main body receipt", prior)
			}
			f.now = time.UnixMilli(f.b.state.Window.InputAt)
			at := legacy.At * 1000
			input := api.Item{ID: "prior-prompt", RequestID: "prior-prompt", ChatOwner: "runtime",
				TurnKey: "batch-old", Kind: "user", Status: "accepted", SeenAt: at + 1}
			first := api.Item{ID: "review433-batch-a", ChatOwner: "runtime", TurnKey: "batch-old",
				Kind: "assistant", Status: "failed", Text: "first old decision", SeenAt: at + 2}
			second := first
			second.ID, second.Text, second.SeenAt = "review433-batch-b", "second old decision", at+4
			f.snapshot.Items = []api.Item{input, first}
			f.snapshot.InputSources = []api.InputSource{{ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: input.TurnKey, RequestID: input.RequestID}}
			if tc.mixed {
				input.ID, input.RequestID, input.SeenAt = "prior-steer", "prior-steer", at+3
				f.snapshot.Items = append(f.snapshot.Items, input)
				f.snapshot.InputSources = append(f.snapshot.InputSources, api.InputSource{ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: input.TurnKey, RequestID: input.RequestID})
			}
			if !tc.missing {
				f.snapshot.Items = append(f.snapshot.Items, second)
			}
			f.poll()
			wantSecond := input.SeenAt
			if tc.missing {
				wantSecond = 0
			}
			seen := f.b.state.Delivery.Seen
			if seen[legacy.Members[0]].PromptAt != at+1 || seen[legacy.Members[1]].PromptAt != wantSecond {
				t.Fatal("member prompt evidence did not match the synthetic native input sources", seen)
			}
			f.advance(time.Second)
			wantLatest := f.now.UnixMicro()
			if tc.current {
				f.window("continued")
				f.snapshot.CurrentTurn = input.TurnKey
				wantLatest = wantSecond
			} else {
				f.prompt("new")
			}
			f.reply("review433-batch-latest", "New confirmed progress", false)
			assertDeliveryTexts(t, f, "New confirmed progress")
			newer := f.b.state.Outputs["item:review433-batch-latest:0"]
			if newer.State != "accepted" || newer.ClientID == "" || newer.ClientID != f.clients[0] {
				t.Fatal("missing the confirmed newer progression", newer)
			}
			if latest := f.b.state.Delivery.DeliveredPrompts[legacy.Route.Session]; latest.Generation != legacy.Route.Generation || latest.At != wantLatest {
				t.Fatal("new progress did not advance the original route", latest)
			}
			f.reopen()
			if tc.started {
				if len(f.b.state.Delivery.Queue) != 1 {
					t.Fatal("new progress prematurely retired the started batch", f.b.state.Delivery.Queue)
				}
				held := f.b.state.Delivery.Queue[0]
				if held.Key != legacy.Key || !slices.Equal(held.Parts, legacy.Parts) || !held.Held {
					t.Fatal("started batch lost its original frozen identity", held)
				}
			}
			f.snapshot.Items, f.snapshot.InputSources = nil, nil
			recoverDelivery(f, "refresh-batch")
			f.reopen()
			got := f.sent()
			if tc.retire || tc.started {
				if len(got) != 2 || strings.Contains(got[1], "old decision") || !reflect.DeepEqual(f.b.state.Outputs[partKey], prior) ||
					tc.started && slices.Contains(f.clients, prior.ClientID) {
					t.Fatal("refresh attempted the stale main batch", got)
				}
				for _, member := range legacy.Members {
					state, why := "superseded", "newer_reply_delivered"
					if tc.started {
						state, why = "unknown", "delivery:"+legacy.Key
					}
					if out := f.b.state.Outputs[member]; out.State != state || out.Reason != why || out.Attempts != 0 {
						t.Fatal("wrong body receipt for a batch member", member, out)
					}
				}
			} else {
				assertDeliveryTexts(t, f, "New confirmed progress", legacy.Parts[0])
				if out := f.b.state.Outputs[partKey]; out.State != "accepted" || out.ClientID == "" || out.ClientID != f.clients[1] || out.ClientID == newer.ClientID {
					t.Fatal("the original batch identity was not preserved", out)
				}
				for _, member := range legacy.Members {
					if out := f.b.state.Outputs[member]; out.State != "accepted" || out.Reason != "delivery:"+legacy.Key ||
						f.b.state.Outputs[member+":0"].State != "" {
						t.Fatal("a preserved member was sent outside its original batch", member, out)
					}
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
