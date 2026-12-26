package telegram

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestPrivateTelegramAnswerRequiresOriginalText(t *testing.T) {
	const secret = "SYNTHETIC_PRIVATE_ANSWER"
	for _, kind := range []string{"caption", "forwarded_caption", "forwarded_text", "reply_caption", "quoted_caption", "quoted_text", "excerpt", "external_quote", "text_with_media"} {
		t.Run(kind, func(t *testing.T) {
			var decisions []api.Decision
			control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
				decisions = append(decisions, d)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			card := api.Approval{ID: "request", Owner: "conversation", TurnKey: "turn", Status: "pending",
				Choices:   []api.Choice{{ID: "answer", Label: "Submit"}},
				Questions: []api.Question{{ID: "pin", Type: "text", Required: true, Secret: true}}}
			_, short, err := control.Card(card)
			if err != nil || short == "" {
				t.Fatal("missing private prompt", err)
			}
			if err := control.BindCard("telegram", "10", "17", card); err != nil {
				t.Fatal(err)
			}
			body := "/answer " + short + " " + secret
			recorded := 0
			b, c := testBridge(t, Host{
				TextControl: control,
				Snapshot:    func() api.Snapshot { return api.Snapshot{Connection: "ready", Approvals: []api.Approval{card}} },
				RecordInput: func(in textchannel.Inbound, private bool) {
					recorded++
					if !private && strings.Contains(in.Text, secret) {
						t.Error("private input exposed to IM")
					}
				},
				Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
					t.Error("private answer sent as ordinary input")
					return api.Receipt{}, nil
				},
			})
			paired(b)
			b.baselineReady = true
			u := message(18, 10, 20, "")
			m := u.Message
			switch kind {
			case "caption", "forwarded_caption", "reply_caption":
				m.Photo = []tg.PhotoSize{{FileID: "photo", FileSize: 19}}
				m.Caption = body
				if kind == "reply_caption" {
					m.ReplyToMessage = &tg.Message{MessageID: 17}
					m.Caption = secret
				}
			case "forwarded_text":
				m.Text = body
			case "text_with_media":
				m.Text = body
				m.Document = &tg.Document{FileID: "document", FileName: secret}
			case "quoted_caption", "quoted_text", "excerpt", "external_quote":
				m.Text = "What does this mean?"
				m.Quote = &tg.TextQuote{Text: body}
				if kind != "external_quote" {
					m.ReplyToMessage = &tg.Message{MessageID: 16, From: &tg.User{ID: 20}}
				}
				if kind == "quoted_caption" {
					m.ReplyToMessage.Caption, m.Quote.Text = body, secret
				}
				if kind == "quoted_text" {
					m.ReplyToMessage.Text, m.Quote.Text = body, secret
				}
			}
			if strings.HasPrefix(kind, "forwarded") {
				m.ForwardOrigin = &tg.MessageOriginHiddenUser{Type: "hidden_user", SenderUserName: "fixture"}
			}
			b.mu.Lock()
			queued := b.queuedUpdateLocked(u)
			b.state.Ingress = append(b.state.Ingress, queued)
			err = b.saveLocked()
			b.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(b.path); err != nil || strings.Contains(string(data), secret) {
				t.Error("sensitive content reached durable Telegram ingress", err)
			}
			if len(b.secretIngress) != 0 {
				t.Error("a forwarded or attached answer acquired submission authority")
			}
			if !b.input(t.Context(), c, queued) || !b.input(t.Context(), c, queued) || len(c.downloadIDs) != 0 || len(decisions) != 0 || recorded != 0 ||
				control.DecisionState(card.ID) != "" || b.state.Inputs["telegram:123:18"] != "rejected" || len(c.texts) != 1 ||
				!strings.Contains(c.texts[0], "not submitted") || strings.Contains(c.texts[0], secret) {
				t.Fatal("private input was downloaded, submitted or echoed")
			}
			if !b.input(t.Context(), c, message(19, 10, 20, body)) || len(decisions) != 1 ||
				decisions[0].ID != card.ID || len(decisions[0].Answers["pin"]) != 1 || decisions[0].Answers["pin"][0] != secret {
				t.Fatal("original standalone answer was no longer usable")
			}
		})
	}
}

func TestReopenQuarantinesLegacyPrivateCaption(t *testing.T) {
	const secret = "SYNTHETIC_OLD_CAPTION"
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, c := testBridge(t, Host{TextControl: control, Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		t.Fatal("legacy private answer entered ordinary input")
		return api.Receipt{}, nil
	}})
	paired(b)
	u := message(21, 10, 20, "")
	u.Message.Caption = "/answer Q99 " + secret // old, expired or unavailable metadata
	u.Message.Document = &tg.Document{FileID: "fixture", FileName: "private"}
	b.state.Ingress, b.state.Offset = []tg.Update{u}, 22
	b.state.Inputs["telegram:123:21"] = "unknown"
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	next, err := Open(filepath.Dir(b.path), b.host)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if data, err := os.ReadFile(b.path); err != nil || strings.Contains(string(data), secret) ||
		len(next.state.Ingress) != 1 || next.state.Offset != 22 || len(next.secretIngress) != 0 {
		t.Fatal("reopen retained private bytes or lost receive identity", err)
	}
	if !next.input(t.Context(), c, next.state.Ingress[0]) || len(c.downloadIDs) != 0 ||
		len(c.texts) != 0 || next.state.Inputs["telegram:123:21"] != "unknown" {
		t.Fatal("legacy private input was replayed or its uncertain receipt changed")
	}
}

func TestPrivateTelegramReplyRetainsOnlyConfirmedCardReference(t *testing.T) {
	const secret = "SYNTHETIC_CARD_REPLY"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var decisions []api.Decision
	control, err := textchannel.Open(t.TempDir(), func(_ context.Context, d api.Decision) error {
		decisions = append(decisions, d)
		cancel()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	card := api.Approval{ID: "original", Status: "pending", Owner: "conversation",
		Choices:   []api.Choice{{ID: "answer", Label: "Submit"}},
		Questions: []api.Question{{ID: "pin", Type: "text", Required: true, Secret: true}}}
	if _, _, err := control.Card(card); err != nil {
		t.Fatal(err)
	}
	if err := control.BindCard("telegram", "10", "17", card); err != nil {
		t.Fatal(err)
	}
	b, c := testBridge(t, Host{TextControl: control, Snapshot: func() api.Snapshot {
		return api.Snapshot{Connection: "ready", Approvals: []api.Approval{card}}
	}})
	paired(b)
	u := message(22, 10, 20, secret)
	u.Message.ReplyToMessage = &tg.Message{MessageID: 17, Text: "PIN?"}
	u.Message.Entities = []tg.MessageEntity{{Type: "text_link", URL: "https://fixture.invalid/" + secret}}
	queued := b.queuedUpdateLocked(u)
	b.state.Ingress = []tg.Update{queued}
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(b.path); err != nil || strings.Contains(string(data), secret) ||
		queued.Message.ReplyToMessage == nil || queued.Message.ReplyToMessage.MessageID != 17 || b.PrepareUpdate() == nil {
		t.Fatal("a live answer lost its reference, escaped to disk or was discarded during update")
	}
	b.processIngress(ctx, c, ingressKind(queued))
	if len(decisions) != 1 || decisions[0].ID != card.ID || len(decisions[0].Answers["pin"]) != 1 ||
		decisions[0].Answers["pin"][0] != secret || len(b.secretIngress) != 0 || len(b.state.Ingress) != 0 {
		t.Fatal("private direct reply did not reach the confirmed question exactly once")
	}
}

func TestTelegramPrivacyPreservesOrdinaryForwardedAttachment(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var inputs []api.Submission
	b, c := testBridge(t, Host{TextControl: control, Submit: func(_ context.Context, s api.Submission, files []api.InputFile) (api.Receipt, error) {
		inputs = append(inputs, s)
		if len(files) != 1 || files[0].Name != "photo.jpg" {
			t.Fatal("ordinary photo was lost")
		}
		return api.Receipt{ID: s.ID, Outcome: "accepted"}, nil
	}})
	paired(b)
	u := message(23, 10, 20, "")
	u.Message.Photo = []tg.PhotoSize{{FileID: "original", FileSize: 4}}
	u.Message.Caption = "/status" // A caption stays ordinary input even when it resembles a command.
	u.Message.ForwardOrigin = &tg.MessageOriginHiddenUser{Type: "hidden_user", SenderUserName: "fixture"}
	c.download = []byte("data")
	queued := b.queuedUpdateLocked(u)
	if !b.input(t.Context(), c, queued) || len(inputs) != 1 || inputs[0].ID != "telegram:123:23" ||
		inputs[0].Text != "/status" || len(c.downloadIDs) != 1 || c.downloadIDs[0] != "original" {
		t.Fatal("ordinary attachment changed identity or became a command")
	}
}

func TestTelegramPrivacyPreservesCallbackIdentityAcrossUpdate(t *testing.T) {
	const secret = "SYNTHETIC_QUOTED_CALLBACK"
	b, _ := testBridge(t, Host{})
	paired(b)
	q := recoveryQuery("original", "choice", 25)
	m := q.Message.(*tg.Message)
	m.Date = 5 // Telegram requires a nonzero date to decode an accessible message.
	m.ReplyToMessage = &tg.Message{MessageID: 24, Caption: "/answer Q1 " + secret}
	m.Quote = &tg.TextQuote{Text: secret}
	b.state.Ingress = []tg.Update{b.queuedUpdateLocked(tg.Update{UpdateID: 26, CallbackQuery: q})}
	if err := b.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(b.path); err != nil || strings.Contains(string(data), secret) {
		t.Fatal("callback preserved a quoted answer", err)
	}
	next, err := Open(filepath.Dir(b.path), b.host)
	if err != nil || len(next.state.Ingress) != 1 {
		t.Fatal("missing callback", err)
	}
	defer next.Close()
	restored := next.state.Ingress[0].CallbackQuery
	if restored == nil || restored.ID != q.ID || restored.Data != q.Data || restored.From.ID != q.From.ID {
		t.Fatal("callback identity changed")
	}
	card, ok := restored.Message.(*tg.Message)
	if !ok || card.MessageID != m.MessageID || card.Chat.ID != m.Chat.ID || card.Chat.Type != m.Chat.Type {
		t.Fatal("native callback target changed")
	}
}

func TestPrivateInputRejectionRetriesOnlyAfterCheckpoint(t *testing.T) {
	for _, prior := range []string{"", "unknown"} {
		b, c := testBridge(t, Host{})
		paired(b)
		const request = "private-input-original"
		if prior != "" {
			b.state.Inputs[request] = prior
		}
		path := b.path
		b.path = t.TempDir()
		for range 2 {
			if b.rejectPrivateInput(t.Context(), c, 10, request) {
				t.Fatal("failed checkpoint confirmed rejection")
			}
			if got, ok := b.state.Inputs[request]; got != prior || ok != (prior != "") {
				t.Fatalf("failed save changed original receipt from %q to %q", prior, got)
			}
		}
		b.path = path
		if !b.rejectPrivateInput(t.Context(), c, 10, request) {
			t.Fatal("rejection was not saved after repair")
		}
		restored, err := Open(filepath.Dir(path), Host{})
		if err != nil || restored.state.Inputs[request] != "rejected" {
			t.Fatal("missing durable rejection", err)
		}
	}
}
