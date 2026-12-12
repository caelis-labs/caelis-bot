package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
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

type projectedReplyEngine struct {
	replyReceiptEngine
	view api.Snapshot
}

func (e projectedReplyEngine) Snapshot() api.Snapshot { return e.view }

func TestRoutedTelegramTerminalItemUsesOriginalOwnerAndPublication(t *testing.T) {
	root := t.TempDir()
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(root, Host{ReplyRoutes: routes})
	if err != nil {
		t.Fatal(err)
	}
	paired(b)
	b.state.Binding = "isolated"
	engine := projectedReplyEngine{view: api.Snapshot{ChatOwner: "scope", Items: []api.Item{
		{ID: "earlier", ChatOwner: "scope", Kind: "assistant", SeenAt: time.Now().Add(time.Minute).UnixMicro()},
	}}}
	if _, err := routes.Submit(replyroute.WithSource(t.Context(), b.endpointLocked()), engine, api.Submission{ID: "telegram-first"}, nil); err != nil {
		t.Fatal(err)
	}
	token, ok := routes.Current("scope", b.endpointLocked())
	if !ok {
		t.Fatal("fixture route unavailable")
	}
	snapshot := api.Snapshot{RuntimeOwner: "different-current-session", Items: []api.Item{
		{ID: "earlier", ChatOwner: "scope", SeenAt: token.Since, Kind: "assistant", Status: "completed", Text: "old same time"},
		{ID: "foreign", ChatOwner: "another-session", SeenAt: token.Since, Kind: "assistant", Status: "completed", Text: "old other session"},
		{ID: "unbound", SeenAt: token.Since, Kind: "assistant", Status: "completed", Text: "unproven owner"},
		{ID: "new-terminal", ChatOwner: "scope", SeenAt: token.Since, Kind: "assistant", Status: "completed", Text: "original Worker result"},
	}}
	c := new(fakeClient)
	b.mirror(t.Context(), c, snapshot)
	if c.sends != 1 || !strings.Contains(c.texts[0], "original Worker result") {
		t.Fatal("wrong terminal item or history replay", c.texts)
	}
	snapshot.ChatOwner, snapshot.RuntimeOwner, snapshot.CurrentTurn = "scope", "scope", "foreign-echo"
	snapshot.Items = []api.Item{
		{ID: "unowned-current-turn", TurnKey: snapshot.CurrentTurn, SeenAt: token.Since + 1, Kind: "assistant", Status: "completed", Text: "no session evidence"},
		{ID: "restored-history", ChatOwner: "scope", ChatHistoryOnly: true, SeenAt: token.Since + 1, Kind: "assistant", Status: "completed", Text: "untimed historical output"},
	}
	b.mirror(t.Context(), c, snapshot)
	if c.sends != 1 {
		t.Fatal("guessed owner or replayed restored history", c.texts)
	}
}

func TestTelegramConfirmedQuestionAfterTakeoverEditsOnlyOriginalMarkup(t *testing.T) {
	for _, surface := range []string{"desktop", "weixin"} {
		t.Run(surface, func(t *testing.T) {
			root := t.TempDir()
			routes, err := replyroute.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			control, err := textchannel.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			var snapshot = api.Snapshot{ChatOwner: "scope", RuntimeOwner: "scope", Connection: "ready", CanSend: true}
			host := Host{ReplyRoutes: routes, TextControl: control, Snapshot: func() api.Snapshot { return snapshot }}
			b, err := Open(root, host)
			if err != nil {
				t.Fatal(err)
			}
			paired(b)
			b.state.Binding = "original-pair"
			if _, err := routes.Submit(replyroute.WithSource(t.Context(), b.endpointLocked()), replyReceiptEngine{}, api.Submission{ID: "tg-first"}, nil); err != nil {
				t.Fatal(err)
			}
			item := api.Item{ID: "original-item", ChatOwner: "scope", Kind: "assistant", TurnKey: "original-turn", AsyncCallID: "native-call", SeenAt: time.Now().UnixMicro(),
				AsyncQuestions: []api.AsyncQuestion{{Title: "Original decision", Options: []string{"A", "B"}}}}
			card, err := control.AsyncCard(item, "scope")
			if err != nil {
				t.Fatal(err)
			}
			card.ID = api.ChatID(card.ChatOwner, card.ID) // IM exposes the owner-scoped display ID.
			snapshot.Items = []api.Item{card}
			initial := new(fakeClient)
			b.reflectOutput(t.Context(), initial)
			record := b.state.Messages[itemKey(card)]
			if initial.sends != 1 || record.Keyboard == "" || len(record.IDs) != 1 {
				t.Fatal("initial question did not get confirmed", record)
			}
			ep := replyroute.Endpoint{Channel: surface, Binding: "other"}
			if surface == "desktop" {
				ep = replyroute.Endpoint{Channel: "local"}
			}
			if _, err := routes.Submit(replyroute.WithSource(t.Context(), ep), replyReceiptEngine{}, api.Submission{ID: "takeover"}, nil); err != nil {
				t.Fatal(err)
			}
			nativeCalls := 0
			control.SetAsyncAnswerer(func(_ context.Context, in textchannel.Inbound, model string) (api.Receipt, error) {
				nativeCalls++
				if in.RuntimeOwner != "scope" || !strings.Contains(model, "native-call") {
					t.Errorf("wrong native question: %+v", in)
				}
				return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
			})
			q := card.QuestionCards[0]
			if surface == "desktop" {
				control.HandleDesktopQuestion(t.Context(), q.AnswerScope+".fixture-answer", q.ShortID, q.Binding, "1", snapshot)
			} else {
				control.Handle(t.Context(), textchannel.Inbound{Channel: "weixin", Conversation: "synthetic-phone", ID: "answer-on-weixin", Text: "/answer " + q.ShortID + " 1"}, snapshot)
			}
			if nativeCalls != 1 {
				t.Fatal("cross-surface answer did not settle original", nativeCalls)
			}

			var requests atomic.Int32
			client := testSDK(t, func(w http.ResponseWriter, r *http.Request) {
				count := requests.Add(1)
				if !strings.HasSuffix(r.URL.Path, "/editMessageReplyMarkup") {
					t.Error("old destination attempted to send or change text", r.URL.Path)
				}
				var params struct {
					Chat   int64                   `json:"chat_id"`
					ID     int                     `json:"message_id"`
					Markup tg.InlineKeyboardMarkup `json:"reply_markup"`
				}
				if err := json.NewDecoder(r.Body).Decode(&params); err != nil || params.Chat != 10 || params.ID != record.IDs[0] || len(params.Markup.InlineKeyboard) != 0 {
					t.Errorf("edit lost its original Telegram receipt: %+v, %v", params, err)
				}
				if count == 1 {
					reply(w, http.StatusInternalServerError, `{"ok":false,"error_code":500,"description":"transient"}`)
					return
				}
				reply(w, http.StatusOK, `{"ok":true,"result":true}`)
			})
			b.reflectOutput(t.Context(), client)
			if requests.Load() != 1 || b.state.Messages[itemKey(card)].Keyboard == "" {
				t.Fatal("uncertain edit discarded its retry identity")
			}
			b, err = Open(root, host)
			if err != nil {
				t.Fatal(err)
			}
			b.state.Binding = "replacement-pair"
			b.reflectOutput(t.Context(), client)
			if requests.Load() != 1 {
				t.Fatal("old message edited in replacement pairing")
			}
			b.state.Binding = "original-pair"
			b.reflectOutput(t.Context(), client)
			b.reflectOutput(t.Context(), client)
			if requests.Load() != 2 || b.state.Messages[itemKey(card)].Keyboard != "" || nativeCalls != 1 {
				t.Fatal("original edit was not idempotent", requests.Load(), nativeCalls)
			}
		})
	}
}

func TestTelegramDoesNotCreateClosedWorkerQuestionMessage(t *testing.T) {
	for _, terminal := range []string{"dismissed", "expired"} {
		t.Run(terminal, func(t *testing.T) {
			control, err := textchannel.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			b, err := Open(t.TempDir(), Host{TextControl: control})
			if err != nil {
				t.Fatal(err)
			}
			paired(b)
			original := api.Item{ID: "worker-question:fixture", Kind: "assistant", TurnKey: "original-turn", AsyncCallID: "original-call",
				AsyncQuestions: []api.AsyncQuestion{{Title: "Original choice", Options: []string{"Exact first", "Exact second"}}}}
			if _, err := control.AsyncWorkCard(original, "codex", "original-worker"); err != nil {
				t.Fatal(err)
			}
			card, err := control.PresentWorkerQuestion("Q1", nil, "fixture-resident")
			if err != nil {
				t.Fatal(err)
			}
			if terminal == "dismissed" {
				control.DismissQuestion(t.Context(), "fixture-dismiss", "Q1", card.QuestionCards[0].Binding)
			} else {
				err := control.ReconcileAsync(api.Snapshot{}, []api.WorkState{
					{Task: api.Task{ID: "original-worker"}, Runtime: "codex", StopRequested: true, AsyncQuestions: []api.Item{original}},
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			c := new(fakeClient)
			b.mirror(t.Context(), c, api.Snapshot{Items: []api.Item{card}})
			if _, ok := b.state.Messages[itemKey(card)]; ok || c.sends != 0 {
				t.Fatalf("closed question created a Telegram output: sends=%d", c.sends)
			}
		})
	}
}

func TestPairedRefreshDuringDesktopTurn(t *testing.T) {
	root := t.TempDir()
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := routes.Submit(replyroute.FromLocal(ctx), replyReceiptEngine{}, api.Submission{ID: "desktop"}, nil); err != nil {
		t.Fatal(err)
	}
	s := api.Snapshot{Connection: "ready", RuntimeOwner: "scope", Phase: "working", CurrentTurn: "desktop-turn", LastReceipt: api.Receipt{ID: "desktop", Outcome: "accepted"}}
	add := func(id string, history bool) {
		s.Items = append(s.Items, api.Item{ID: id, TurnKey: s.CurrentTurn, Kind: "assistant", ChatOwner: "scope", SeenAt: time.Now().UnixMicro(), Status: "completed", Text: id, ChatHistoryOnly: history})
	}
	add("old", false)
	control, err := textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	host := Host{ReplyRoutes: routes, Snapshot: func() api.Snapshot { return s }, TextControl: control}
	b, err := Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	paired(b)
	c := new(fakeClient)
	b.input(ctx, c, message(4, 10, 21, "/r"))
	b.input(ctx, c, message(5, 10, 20, "/help"))
	if _, ok := routes.Current("scope", b.endpointLocked()); ok {
		t.Fatal("unpaired sender or help redirected output")
	}
	b.input(ctx, c, message(6, 10, 20, "/refresh"))
	b.input(ctx, c, message(6, 10, 20, "/refresh"))
	token, ok := routes.Current("scope", b.endpointLocked())
	if !ok || routes.IsInput(token, "desktop") || routes.IsInput(token, b.inputIDLocked(6)) {
		t.Fatal("wrong route or native input attribution")
	}
	add("restored", true)
	add("unique-business-output", false)
	b.mirror(ctx, c, s)
	routes, err = replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	host.ReplyRoutes = routes
	b, err = Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	b.mirror(ctx, c, s)
	if !routes.Matches(token) {
		t.Fatal("lost takeover across restart")
	}
	_, err = routes.Submit(replyroute.FromLocal(ctx), replyReceiptEngine{}, api.Submission{ID: "desktop-next"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.input(ctx, c, message(6, 10, 20, "/refresh"))
	add("local-only", false)
	b.mirror(ctx, c, s)
	got := strings.Join(c.texts, "|")
	if strings.Contains(got, "old") || strings.Contains(got, "restored") || strings.Contains(got, "local-only") || strings.Count(got, "正在工作") != 1 || strings.Count(got, "unique-business-output") != 1 || routes.Matches(token) {
		t.Fatalf("unexpected output: %s", got)
	}
	s.Phase = "completed"
	b.input(ctx, c, message(7, 10, 20, "/r"))
	b.mirror(ctx, c, s)
	if !strings.Contains(c.texts[len(c.texts)-1], "空闲") {
		t.Fatal(c.texts)
	}
}

func TestRefreshTakesOnlyFinalVersionOfLiveDesktopStream(t *testing.T) {
	root := t.TempDir()
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute).UnixMicro()
	stream := api.Item{ID: api.ChatID("scope", "stream"), Kind: "assistant", TurnKey: "turn", ChatOwner: "scope", Status: "inProgress", SeenAt: old, Text: "partial"}
	s := api.Snapshot{RuntimeOwner: "scope", CurrentTurn: stream.TurnKey, Phase: "working", Connection: "ready", Items: []api.Item{stream}}
	for _, id := range []string{"finished", "past", "restored", "other"} {
		item := stream
		item.ID, item.Text = id, "not live"
		switch id {
		case "finished":
			item.Status = "completed"
		case "past":
			item.TurnKey = "previous"
		case "restored":
			item.ChatHistoryOnly = true
		case "other":
			item.ChatOwner = "other"
		}
		s.Items = append(s.Items, item)
	}
	host := Host{Snapshot: func() api.Snapshot { return s }, ReplyRoutes: routes}
	b, err := Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	paired(b)
	c := new(fakeClient)
	b.input(t.Context(), c, message(7, 10, 20, "/r"))
	b.mirror(t.Context(), c, s)
	host.ReplyRoutes, err = replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err = Open(root, host)
	if err != nil {
		t.Fatal(err)
	}
	s.CurrentTurn, s.Phase = "", "completed"
	for i := range s.Items {
		s.Items[i].Status = "completed"
	}
	s.Items[0].Text = "same item final"
	b.mirror(t.Context(), c, s)
	b.mirror(t.Context(), c, s)
	got := strings.Join(c.texts, "|")
	if strings.Contains(got, "not live") || strings.Contains(got, "partial") || strings.Count(got, "same item final") != 1 {
		t.Fatal(got)
	}
}
