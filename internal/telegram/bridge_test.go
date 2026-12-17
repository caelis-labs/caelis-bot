package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestWeixinExceptionalControlReceiptAndUserMirrorOnTelegram(t *testing.T) {
	root := t.TempDir()
	control, err := textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	control.Publish(textchannel.Inbound{Channel: "weixin", Conversation: "ctx", ID: "msg"}, "决定已提交，等待 Runtime 确认。")
	control.Publish(textchannel.Inbound{Channel: "weixin", Conversation: "ctx", ID: "uncertain"}, "决定结果暂不确定，请核对原请求；不会重复提交。")
	if err := control.RecordOrigin("wx-user", textchannel.Origin{Channel: "weixin", Conversation: "owner\x00ctx"}); err != nil {
		t.Fatal(err)
	}
	snapshot := api.Snapshot{Connection: "ready", Items: []api.Item{{ID: "u", Kind: "user", RequestID: "wx-user", TurnKey: "t", Text: "hello", Status: "completed"}, {ID: "a", Kind: "assistant", TurnKey: "t", Text: "reply", Status: "completed"}}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	b.state.ChatID = 17
	b.state.UserID = 7
	b.baselineReady = true
	b.mirrorNotices(t.Context(), c)
	b.mirror(t.Context(), c, snapshot)
	if len(c.texts) != 3 || c.texts[0] != "决定结果暂不确定，请核对原请求；不会重复提交。" || !strings.Contains(c.texts[1], "用户\nhello") && !strings.Contains(c.texts[1], "User\nhello") || c.texts[2] != "reply" {
		t.Fatalf("mirror: %#v", c.texts)
	}
}
func TestOtherEntryClaimDisablesTelegramApprovalButton(t *testing.T) {
	root := t.TempDir()
	called := 0
	control, _ := textchannel.Open(root, func(_ context.Context, d api.Decision) error {
		called++
		if d.Choice != "allow" {
			t.Fatal(d)
		}
		return nil
	})
	a := api.Approval{ID: "native", Owner: "worker", TurnKey: "child", Status: "pending", Choices: []api.Choice{{ID: "allow", Label: "允许", Scope: "once"}, {ID: "deny", Label: "拒绝"}}}
	_, short, err := control.Card(a)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	control.Handle(t.Context(), textchannel.Inbound{Channel: "weixin", Conversation: "ctx", ID: "decision", Text: "/approve " + short + " 1"}, snapshot)
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control})
	b.state.ChatID = 17
	b.state.UserID = 7
	b.baselineReady = true
	b.mirror(t.Context(), c, snapshot)
	if called != 1 || len(c.texts) == 0 || strings.Contains(c.texts[len(c.texts)-1], "/approve") || c.keyboards[len(c.keyboards)-1] != nil {
		t.Fatalf("stale button remained: %d %#v %#v", called, c.texts, c.keyboards)
	}
}
func TestMarkedSecretTelegramAnswerGoesOnlyToOriginalNativeRequest(t *testing.T) {
	root := t.TempDir()
	const secret = "SENTINEL_PRIVATE_ANSWER"
	var decisions []api.Decision
	control, _ := textchannel.Open(root, func(_ context.Context, d api.Decision) error { decisions = append(decisions, d); return nil })
	a := api.Approval{ID: "native", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "answer", Label: "提交"}}, Questions: []api.Question{{ID: "credential", Title: "访问码", Type: "text", Required: true, Secret: true}}}
	_, id, _ := control.Card(a)
	submits := 0
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}} }, Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		submits++
		return api.Receipt{}, nil
	}, TextControl: control})
	paired(b)
	b.input(t.Context(), c, message(1, 10, 20, "/answer "+id+" "+secret))
	if len(decisions) != 1 || decisions[0].ID != "native" || decisions[0].Answers["credential"][0] != secret || submits != 0 || strings.Contains(strings.Join(c.texts, "\n"), secret) {
		t.Fatalf("secret leaked or wrong native target: %#v, submit=%d, texts=%#v", decisions, submits, c.texts)
	}
}

func TestTelegramReplyToConfirmedCardUsesNativeMessageID(t *testing.T) {
	root := t.TempDir()
	var decisions []api.Decision
	control, _ := textchannel.Open(root, func(_ context.Context, d api.Decision) error { decisions = append(decisions, d); return nil })
	a := api.Approval{ID: "native", Owner: "task", Status: "pending", Choices: []api.Choice{{ID: "deny", Label: "拒绝"}, {ID: "once", Label: "仅本次", Scope: "once"}}}
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	submits := 0
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control, Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		submits++
		return api.Receipt{}, nil
	}})
	paired(b)
	b.baselineReady = true
	b.mirror(t.Context(), c, snapshot)
	ids := b.state.Messages["approval:native"].IDs
	if len(ids) != 1 || ids[0] <= 0 {
		t.Fatalf("card not sent: %#v", ids)
	}
	u := message(51, 10, 20, "2")
	u.Message.ReplyToMessage = &tg.Message{MessageID: ids[0], Chat: tg.Chat{ID: 10, Type: "private"}, Text: "forged body ignored"}
	b.input(t.Context(), c, u)
	if submits != 0 || len(decisions) != 1 || decisions[0].ID != "native" || decisions[0].Choice != "once" {
		t.Fatalf("reply: submits=%d %#v", submits, decisions)
	}
	u = message(52, 10, 20, "1")
	u.Message.ReplyToMessage = &tg.Message{MessageID: ids[0], Chat: tg.Chat{ID: 10, Type: "private"}}
	b.input(t.Context(), c, u)
	if len(decisions) != 1 {
		t.Fatal("stale reference replayed native decision")
	}
}

func TestTelegramSecretIngressLedgerContainsNoAnswerText(t *testing.T) {
	root := t.TempDir()
	const secret = "PRIVATE_TG_SENTINEL"
	control, _ := textchannel.Open(root, nil)
	a := api.Approval{ID: "native", Owner: "task", Status: "pending", Questions: []api.Question{{ID: "pin", Type: "text", Required: true, Secret: true}}}
	_, id, _ := control.Card(a)
	b, _ := testBridge(t, Host{TextControl: control})
	paired(b)
	u := message(18, 10, 20, "/answer "+id+" "+secret)
	b.mu.Lock()
	b.state.Ingress = append(b.state.Ingress, b.queuedUpdateLocked(u))
	err := b.saveLocked()
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(b.path)
	if err != nil || strings.Contains(string(stored), secret) || b.state.Ingress[0].Message.Text != "" || b.secretIngress[u.UpdateID] != u.Message.Text {
		t.Fatalf("secret ledger: %v %s", err, stored)
	}
	b2, err := Open(filepath.Dir(b.path), Host{TextControl: control})
	if err != nil || b2.state.SecretPrompts[u.UpdateID] != id || len(b2.state.Ingress) != 1 || b2.state.Ingress[0].Message.Text != "" {
		t.Fatalf("recovery marker: %v %#v", err, b2.state.SecretPrompts)
	}
	if err := control.Reconcile(api.Snapshot{Connection: "ready"}); err != nil {
		t.Fatal(err)
	}
	stale := message(19, 10, 20, "/answer "+id+" "+secret+"_AFTER_SETTLEMENT")
	b.mu.Lock()
	b.state.Ingress = append(b.state.Ingress, b.queuedUpdateLocked(stale))
	err = b.saveLocked()
	b.mu.Unlock()
	stored, _ = os.ReadFile(b.path)
	if err != nil || strings.Contains(string(stored), secret) || b.state.Ingress[1].Message.Text != "" || b.state.SecretPrompts[stale.UpdateID] != id {
		t.Fatalf("stale secret answer entered durable inbox: %v %s", err, stored)
	}
}

func TestTelegramOrdinaryQuotedReplyCarriesContextWithoutWrappingVisibleBody(t *testing.T) {
	var submitted api.Submission
	b, c := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		submitted = in
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}})
	paired(b)
	b.baselineReady = true
	u := message(61, 10, 20, "本次问题")
	u.Message.ReplyToMessage = &tg.Message{MessageID: 60, Chat: tg.Chat{ID: 10}, From: &tg.User{ID: 20}, Text: "完整旧消息"}
	u.Message.Quote = &tg.TextQuote{Text: "选中的一段"}
	b.input(t.Context(), c, u)
	if submitted.Text != "本次问题" || submitted.Quoted == nil || submitted.Quoted.Text != "选中的一段" || !submitted.Quoted.Excerpt || submitted.Quoted.Role != "user" || submitted.Quoted.HostID != "60" || submitted.Quoted.LocalID != "telegram:123:60" {
		t.Fatalf("quoted transport: %#v", submitted)
	}
	if !strings.Contains(submitted.ModelInputText(), "选中的一段") || !strings.HasSuffix(submitted.ModelInputText(), "本次问题") {
		t.Fatal(submitted.ModelInputText())
	}
}

func TestTelegramQuotedBotReplyRecoversExactDeliveredTextWhenAPIOnlySendsID(t *testing.T) {
	var submitted api.Submission
	item := api.Item{ID: "assistant", Kind: "assistant", Text: "联调OK 42"}
	b, c := testBridge(t, Host{
		Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready", Items: []api.Item{item}} },
		Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
			submitted = in
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		},
	})
	paired(b)
	b.baselineReady = true
	b.state.Messages[itemKey(item)] = delivery{IDs: []int{60}, Hashes: []string{digest(item.Text)}}
	u := message(61, 10, 20, "引用内容末尾的数字是什么？")
	u.Message.ReplyToMessage = &tg.Message{MessageID: 60, Chat: tg.Chat{ID: 10}, From: &tg.User{ID: 123, IsBot: true}}
	b.input(t.Context(), c, u)
	if submitted.Quoted == nil || submitted.Quoted.Text != item.Text || submitted.Text != u.Message.Text || submitted.ModelInputText() != "<reference>\n联调OK 42\n</reference>\n\n引用内容末尾的数字是什么？" {
		t.Fatalf("exact quote did not reach native input: %#v", submitted)
	}
}

func TestTelegramQuotedUserMessageRecoversAcceptedTextWhenAPIOnlySendsID(t *testing.T) {
	var submitted api.Submission
	item := api.Item{ID: "user", Kind: "user", RequestID: "telegram:123:60", Text: "前一条用户消息"}
	b, c := testBridge(t, Host{
		Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready", Items: []api.Item{item}} },
		Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
			submitted = in
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		},
	})
	paired(b)
	b.baselineReady = true
	b.state.Inputs[item.RequestID] = "accepted"
	u := message(61, 10, 20, "继续解释")
	u.Message.ReplyToMessage = &tg.Message{MessageID: 60, Chat: tg.Chat{ID: 10}, From: &tg.User{ID: 20}}
	b.input(t.Context(), c, u)
	if submitted.Quoted == nil || submitted.Quoted.Text != item.Text || submitted.Quoted.LocalID != item.RequestID || submitted.ModelInputText() != "<reference>\n前一条用户消息\n</reference>\n\n继续解释" {
		t.Fatalf("accepted user quote did not reach native input: %#v", submitted)
	}
}

func TestTelegramUnavailableQuotedTextDoesNotBecomeEmptyReference(t *testing.T) {
	called := false
	item := api.Item{ID: "assistant", Kind: "assistant", Text: "edited after delivery"}
	b, c := testBridge(t, Host{
		Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "ready", Items: []api.Item{item}} },
		Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
			called = true
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		},
	})
	paired(b)
	b.baselineReady = true
	b.state.Messages[itemKey(item)] = delivery{IDs: []int{60}, Hashes: []string{digest("old delivered text")}}
	u := message(61, 10, 20, "请解释引用")
	u.Message.ReplyToMessage = &tg.Message{MessageID: 60, Chat: tg.Chat{ID: 10}, From: &tg.User{ID: 123, IsBot: true}}
	b.input(t.Context(), c, u)
	if called || len(c.texts) == 0 || !strings.Contains(c.texts[len(c.texts)-1], "quoted text is unavailable") {
		t.Fatal("unavailable quote was silently sent", called, c.texts)
	}
}

func TestTelegramQuoteOfMarkedSecretNeverEntersIngressOrModel(t *testing.T) {
	control, _ := textchannel.Open(t.TempDir(), nil)
	b, _ := testBridge(t, Host{TextControl: control})
	paired(b)
	b.state.SecretMessages[70] = true
	u := message(71, 10, 20, "说明用途")
	u.Message.ReplyToMessage = &tg.Message{MessageID: 70, Chat: tg.Chat{ID: 10}, From: &tg.User{ID: 20}, Text: "PRIVATE_QUOTE_SENTINEL"}
	b.mu.Lock()
	queued := b.queuedUpdateLocked(u)
	b.mu.Unlock()
	encoded, _ := json.Marshal(queued)
	if strings.Contains(string(encoded), "PRIVATE_QUOTE_SENTINEL") || b.quotedMessage(t.Context(), queued.Message, 123, 20) != nil {
		t.Fatal("marked secret quote re-entered ordinary input")
	}
}

type fakeClient struct {
	mu                                            sync.Mutex
	sends, edits, markupEdits, documents, answers int
	chatActions                                   []int64
	chatActionErr                                 error
	texts                                         []string
	messages                                      []outgoingText
	editIDs                                       []int
	keyboards                                     []*tg.InlineKeyboardMarkup
	documentBytes                                 []string
	sendErr, editErr, markupErr                   error
	webhook                                       bool
	takeovers                                     int
	updates                                       chan []tg.Update
	download                                      []byte
	downloadErr                                   error
	downloadIDs                                   []string
}

func (f *fakeClient) Me(context.Context) (*tg.BotFullInfo, error) {
	return &tg.BotFullInfo{ID: 123, Username: "test_bot"}, nil
}
func (f *fakeClient) Webhook(context.Context) (bool, error) { return f.webhook, nil }
func (f *fakeClient) TakeOver(context.Context) error        { f.takeovers++; return nil }
func (f *fakeClient) Updates(ctx context.Context, _ int) ([]tg.Update, error) {
	select {
	case v := <-f.updates:
		return v, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (f *fakeClient) Send(_ context.Context, _ int64, message outgoingText, keys *tg.InlineKeyboardMarkup) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends++
	f.texts = append(f.texts, message.Text)
	f.messages = append(f.messages, message)
	f.keyboards = append(f.keyboards, keys)
	if f.sendErr != nil {
		return 0, f.sendErr
	}
	return f.sends, nil
}
func (f *fakeClient) Edit(_ context.Context, _ int64, id int, message outgoingText, keys *tg.InlineKeyboardMarkup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits++
	f.editIDs = append(f.editIDs, id)
	f.texts = append(f.texts, message.Text)
	f.messages = append(f.messages, message)
	f.keyboards = append(f.keyboards, keys)
	return f.editErr
}
func (f *fakeClient) EditMarkup(_ context.Context, _ int64, _ int, keys *tg.InlineKeyboardMarkup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markupEdits++
	f.keyboards = append(f.keyboards, keys)
	return f.markupErr
}
func (f *fakeClient) Document(_ context.Context, _ int64, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.documents++
	f.documentBytes = append(f.documentBytes, string(data))
	return nil
}
func (f *fakeClient) Download(_ context.Context, id string, path string) error {
	f.downloadIDs = append(f.downloadIDs, id)
	if f.downloadErr != nil {
		return f.downloadErr
	}
	return os.WriteFile(path, f.download, 0600)
}
func (f *fakeClient) Answer(context.Context, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers++
	return nil
}
func (f *fakeClient) ChatAction(_ context.Context, chat int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chatActions = append(f.chatActions, chat)
	return f.chatActionErr
}
func (f *fakeClient) Commands(context.Context) error { return nil }
func testBridge(t *testing.T, h Host) (*Bridge, *fakeClient) {
	t.Helper()
	if h.Snapshot == nil {
		h.Snapshot = func() api.Snapshot { return api.Snapshot{Connection: "connected"} }
	}
	b, e := Open(t.TempDir(), h)
	if e != nil {
		t.Fatal(e)
	}
	f := &fakeClient{updates: make(chan []tg.Update, 10), download: []byte("attachment fixture")}
	b.newClient = func(string) (client, error) { return f, nil }
	b.secrets = secretstore.Functions{
		SaveFunc:   func(string, string) error { return nil },
		LoadFunc:   func(string) (string, error) { return "fixture-token", nil },
		DeleteFunc: func(string) error { return nil },
	}
	t.Cleanup(b.Close)
	return b, f
}
func message(id int, chat, user int64, text string) tg.Update {
	return tg.Update{UpdateID: id, Message: &tg.Message{MessageID: id, Chat: tg.Chat{ID: chat, Type: "private"}, From: &tg.User{ID: user, FirstName: "Owner"}, Text: text}}
}
func paired(b *Bridge) {
	b.state.ChatID, b.state.UserID, b.state.BotID, b.state.Enabled = 10, 20, 123, true
}
func TestPairingRequiresNoncePrivateChatAndDesktopConfirmation(t *testing.T) {
	b, f := testBridge(t, Host{})
	b.state.Bot = "test_bot"
	b.nonce = "secret-nonce"
	b.expires = time.Now().Add(time.Minute)
	b.input(t.Context(), f, message(1, 10, 20, "/start wrong"))
	if b.Status().Candidate != "" {
		t.Fatal("wrong nonce accepted")
	}
	group := message(2, 10, 20, "/start secret-nonce")
	group.Message.Chat.Type = "group"
	b.input(t.Context(), f, group)
	if b.Status().Candidate != "" {
		t.Fatal("group accepted")
	}
	b.input(t.Context(), f, message(3, 10, 20, "/start secret-nonce"))
	if b.Status().Paired || b.Status().Candidate == "" {
		t.Fatal("pairing did not wait for desktop")
	}
	b.input(t.Context(), f, message(4, 99, 88, "/start secret-nonce"))
	if b.candidate.From.ID != 20 {
		t.Fatal("candidate was replaced")
	}
	s, e := b.Confirm(b.Status().ConfirmationID)
	if e != nil || !s.Paired || b.state.UserID != 20 {
		t.Fatal("confirm failed", e)
	}
	if _, e = b.Confirm(b.Status().ConfirmationID); e == nil {
		t.Fatal("consumed nonce accepted")
	}
}
func TestOwnerInputUsesOriginalIDAndNeverReplaysUnknownAfterRestart(t *testing.T) {
	calls := 0
	var got api.Submission
	h := Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		calls++
		got = in
		return api.Receipt{ID: in.ID, Outcome: "unknown"}, errors.New("lost response")
	}}
	b, f := testBridge(t, h)
	paired(b)
	b.input(t.Context(), f, message(1, 10, 999, "ignored"))
	if calls != 0 {
		t.Fatal("unpaired sender reached Bot")
	}
	u := message(2, 10, 20, "original input")
	b.input(t.Context(), f, u)
	b.input(t.Context(), f, u)
	if calls != 1 || got.ID != "telegram:123:2" || got.Text != "original input" {
		t.Fatal("input identity or deduplication failed")
	}
	restored, e := Open(filepath.Dir(b.path), h)
	if e != nil {
		t.Fatal(e)
	}
	restored.input(t.Context(), f, u)
	if calls != 1 {
		t.Fatal("uncertain input replayed after restart")
	}
	data, _ := os.ReadFile(b.path)
	if strings.Contains(string(data), "original input") || strings.Contains(string(data), "fixture-token") {
		t.Fatal("private text or token persisted in bridge metadata")
	}
}
func TestStreamingEditsOneMessageAndChunksUnicode(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{{ID: "a", Kind: "assistant", Text: "first"}}})
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{{ID: "a", Kind: "assistant", Text: "first and final"}}})
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{{ID: "a", Kind: "assistant", Text: "first and final"}}})
	if f.sends != 1 || f.edits != 1 {
		t.Fatal("stream did not coalesce on stable message", f.sends, f.edits)
	}
	if f.messages[0].Text != "first" || f.messages[1].Text != "first and final" || len(f.messages[0].Entities) != 0 || len(f.messages[1].Entities) != 0 {
		t.Fatal("assistant stream gained a heading or leaked entities")
	}
	text := strings.Repeat("🦉你好", 1500)
	parts := splitText(text)
	if strings.Join(parts, "") != text {
		t.Fatal("text lost")
	}
	for _, p := range parts {
		if len(utf16.Encode([]rune(p))) > 4000 {
			t.Fatal("UTF16 Telegram limit exceeded")
		}
	}
}

func TestHostNoticeNeverMirrorsTextOrFilesButSameTextUserAndReportDo(t *testing.T) {
	artifactReads, imageReads := 0, 0
	b, f := testBridge(t, Host{
		Artifact:    func(string) (string, error) { artifactReads++; return "", errors.New("unexpected host file read") },
		ScreenImage: func(string) ([]byte, error) { imageReads++; return nil, errors.New("unexpected host image read") },
	})
	paired(b)
	const notice = "Task task-42 is completed."
	items := []api.Item{
		{ID: "internal", Kind: "hostNotice", Text: notice, Artifacts: []api.Artifact{{ID: "private-file", Name: "private.txt"}}, Screen: &api.ScreenPresentation{Images: []api.ScreenImage{{ID: "private-image"}}}},
		{ID: "report", Kind: "assistant", Text: "The requested work is ready."},
		{ID: "human", Kind: "user", RequestID: "desktop-human", Text: notice},
	}
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	if f.sends != 2 || f.edits != 0 || f.documents != 0 || artifactReads != 0 || imageReads != 0 {
		t.Fatalf("host notice leaked or visible replies lost: sends=%d edits=%d documents=%d artifactReads=%d imageReads=%d", f.sends, f.edits, f.documents, artifactReads, imageReads)
	}
	checkPlainAssistantMessage(t, f.messages[0], "The requested work is ready.")
	checkMacUserMessage(t, f.messages[1], "You · from Mac", notice)
	if _, exists := b.state.Messages["internal"]; exists {
		t.Fatal("host notice was journaled as a Telegram delivery")
	}
}

func TestMirroredMacIdentityAndPlainAssistantOnSendAndEdit(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		chinese     bool
	}{
		{"English", "You · from Mac", false},
		{"Chinese", "你 · 来自 Mac", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, f := testBridge(t, Host{Chinese: func() bool { return tc.chinese }})
			paired(b)
			body := "first 🦉 line\n`code` <tag> & https://example.com/a?x=1&y=2"
			reply := "Reply 🧭\n**literal Markdown**"
			items := []api.Item{{ID: "mac", Kind: "user", RequestID: "desktop:1", Text: body}, {ID: "reply", Kind: "assistant", Text: reply}}
			b.mirror(t.Context(), f, api.Snapshot{Items: items})
			b.mirror(t.Context(), f, api.Snapshot{Items: items})
			if f.sends != 2 || f.edits != 0 {
				t.Fatalf("duplicate role publication: sends=%d edits=%d", f.sends, f.edits)
			}
			checkMacUserMessage(t, f.messages[0], tc.title, body)
			checkPlainAssistantMessage(t, f.messages[1], reply)
			items[0].Text += "\nupdated"
			items[1].Text += "!"
			b.mirror(t.Context(), f, api.Snapshot{Items: items})
			if f.sends != 2 || f.edits != 2 {
				t.Fatalf("role edit changed identity: sends=%d edits=%d", f.sends, f.edits)
			}
			checkMacUserMessage(t, f.messages[2], tc.title, items[0].Text)
			checkPlainAssistantMessage(t, f.messages[3], items[1].Text)
		})
	}
}

func checkMacUserMessage(t *testing.T, message outgoingText, title, body string) {
	t.Helper()
	if message.Text != title+"\n"+body || len(message.Entities) != 2 {
		t.Fatalf("role text/entities changed: %#v", message)
	}
	if entity := message.Entities[0]; entity.Type != tg.EntityTypeBold || entity.Offset != 0 || entity.Length != utf16Length(title) {
		t.Fatalf("wrong title entity: %#v", entity)
	}
	entity := message.Entities[1]
	if entity.Type != tg.EntityTypeBlockquote || entity.Offset != utf16Length(title+"\n") || entity.Length != utf16Length(body) {
		t.Fatalf("wrong body entity: %#v", entity)
	}
	if utf16Length(message.Text) > 4000 {
		t.Fatalf("Telegram text limit exceeded: %d", utf16Length(message.Text))
	}
}

func checkPlainAssistantMessage(t *testing.T, message outgoingText, body string) {
	t.Helper()
	if message.Text != body || len(message.Entities) != 0 || utf16Length(message.Text) > 4000 {
		t.Fatalf("assistant body was decorated, truncated, or oversized: %#v", message)
	}
}

func TestLongMacPartsKeepIdentityAndAssistantPartsStayPlain(t *testing.T) {
	for _, tc := range []struct {
		role, title string
	}{
		{"user", "You · from Mac"},
		{"assistant", ""},
	} {
		t.Run(tc.role, func(t *testing.T) {
			b, f := testBridge(t, Host{})
			paired(b)
			body := strings.Repeat("🦉<>&`https://example.com`\n", 350)
			item := api.Item{ID: "long", Kind: tc.role, Text: body}
			b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
			if f.sends < 2 || f.edits != 0 {
				t.Fatalf("long message did not split: sends=%d edits=%d", f.sends, f.edits)
			}
			var restored strings.Builder
			for _, message := range f.messages {
				chunk := message.Text
				if tc.role == "user" {
					chunk = strings.TrimPrefix(message.Text, tc.title+"\n")
					checkMacUserMessage(t, message, tc.title, chunk)
				} else {
					checkPlainAssistantMessage(t, message, chunk)
				}
				restored.WriteString(chunk)
			}
			if restored.String() != body {
				t.Fatal("long body changed during role-aware splitting")
			}
			b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
			if f.sends != len(f.messages) || f.edits != 0 {
				t.Fatal("repeated long snapshot published again")
			}
		})
	}
}

func TestAssistantPlainUTF16BoundaryKeepsAllTextWithoutEntities(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	body := strings.Repeat("🦉", 2000) // Exactly 4000 UTF-16 units.
	item := api.Item{ID: "boundary", Kind: "assistant", Text: body}
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
	if f.sends != 1 || f.edits != 0 {
		t.Fatal("plain assistant body was split before its original limit")
	}
	checkPlainAssistantMessage(t, f.messages[0], body)
	item.Text += "尾"
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
	if f.sends != 2 || f.edits != 0 {
		t.Fatal("streaming across the original limit lost the first part identity")
	}
	checkPlainAssistantMessage(t, f.messages[1], "尾")
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
	if f.sends != 2 || f.edits != 0 {
		t.Fatal("unchanged assistant boundary was republished")
	}
}

func TestPreviouslyDecoratedAssistantPartsEditInPlaceWithoutLeavingHeader(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	body := strings.Repeat("🦉", 1995) // One plain part, two with the former heading.
	oldChunks := splitTextLimit(body, 4000-utf16Length("Caelis Bot\n"))
	if len(oldChunks) != 2 {
		t.Fatal("fixture does not cross former heading boundary")
	}
	record := delivery{IDs: []int{51, 52}}
	for _, chunk := range oldChunks {
		record.Hashes = append(record.Hashes, outgoingDigest(outgoingText{
			Text:     "Caelis Bot\n" + chunk,
			Entities: []tg.MessageEntity{{Type: tg.EntityTypeBold, Offset: 0, Length: utf16Length("Caelis Bot")}},
		}))
	}
	b.state.Messages["item:old-decorated"] = record
	item := api.Item{ID: "old-decorated", Kind: "assistant", Text: body}
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
	if f.sends != 0 || f.edits != 2 || f.editIDs[0] != 51 || f.editIDs[1] != 52 {
		t.Fatal("former assistant parts were recreated or left stale", f.sends, f.edits, f.editIDs)
	}
	var restored strings.Builder
	for _, message := range f.messages {
		checkPlainAssistantMessage(t, message, message.Text)
		restored.WriteString(message.Text)
	}
	if restored.String() != body {
		t.Fatal("former heading migration truncated assistant text")
	}
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{item}})
	if f.sends != 0 || f.edits != 2 {
		t.Fatal("migrated assistant history was republished")
	}
}

func TestLegacyRoleDigestDoesNotRepublishHistoryButChangedStreamEditsOriginal(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	b.state.Messages["input:desktop:old"] = delivery{IDs: []int{51}, Hashes: []string{digest("From Mac: unchanged")}}
	b.state.Messages["item:stream"] = delivery{IDs: []int{52}, Hashes: []string{digest("old reply")}}
	items := []api.Item{{ID: "old", Kind: "user", RequestID: "desktop:old", Text: "unchanged"}, {ID: "stream", Kind: "assistant", Text: "old reply"}}
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	if f.sends != 0 || f.edits != 0 {
		t.Fatal("unchanged pre-format history was republished")
	}
	items[1].Text = "old reply, now complete"
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	if f.sends != 0 || f.edits != 1 {
		t.Fatal("changed stream did not edit existing Telegram ID")
	}
	checkPlainAssistantMessage(t, f.messages[0], items[1].Text)
}
func TestUnknownTelegramCreateIsNotRetried(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	f.sendErr = &transportError{issue: "network"}
	b.sendText(t.Context(), f, "item:a", 10, "text", nil)
	b.sendText(t.Context(), f, "item:a", 10, "more", nil)
	restored, e := Open(filepath.Dir(b.path), b.host)
	if e != nil {
		t.Fatal(e)
	}
	restored.sendText(t.Context(), f, "item:a", 10, "more", nil)
	if f.sends != 1 || b.Status().Issue != "delivery_uncertain" {
		t.Fatal("unknown send duplicated")
	}
}

func TestPriorDefiniteRejectionIsNotBackfilledAfterUpgrade(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	old := api.Item{ID: "old-reply", Kind: "assistant", Text: "Previously rejected reply"}
	b.state.Messages[itemKey(old)] = delivery{IDs: []int{-2}, Hashes: []string{outgoingDigest(assistantMessages(old.Text)[0])}}
	b.mu.Lock()
	if err := b.saveLocked(); err != nil {
		b.mu.Unlock()
		t.Fatal(err)
	}
	b.mu.Unlock()
	restored, err := Open(filepath.Dir(b.path), Host{})
	if err != nil {
		t.Fatal(err)
	}
	newReply := api.Item{ID: "new-reply", Kind: "assistant", Text: "New reply after update"}
	restored.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{old, newReply}})
	if f.sends != 1 || len(f.messages) != 1 || f.messages[0].Text != newReply.Text {
		t.Fatalf("upgrade replayed old rejection or lost new reply: sends=%d messages=%#v", f.sends, f.messages)
	}
	if record := restored.state.Messages[itemKey(old)]; len(record.IDs) != 1 || record.IDs[0] != -2 {
		t.Fatalf("original rejection receipt changed: %#v", record)
	}
}

func TestApprovalDeliveryClassifiesBotRejectionAndUnknownResult(t *testing.T) {
	approval := api.Approval{ID: "delivery-original", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}}
	for _, tc := range []struct {
		name, issue string
		code        int
		initialID   int
	}{
		{"Bot API rejection", "telegram_error", 400, -2},
		{"network unknown", "delivery_uncertain", 0, -1},
		{"Bot API server unknown", "delivery_uncertain", 500, -1},
		{"Bot API timeout unknown", "delivery_uncertain", 408, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{approval}}
			b, f := testBridge(t, Host{})
			paired(b)
			f.sendErr = &transportError{issue: "telegram_error", code: tc.code}
			b.mirror(t.Context(), f, snapshot)
			record := b.state.Messages["approval:"+approval.ID]
			if f.sends != 1 || len(record.IDs) != 1 || record.IDs[0] != tc.initialID || b.Status().Issue != tc.issue {
				t.Fatal("delivery result was misclassified", f.sends, record, b.Status())
			}
			f.sendErr = nil
			b.mirror(t.Context(), f, snapshot)
			if f.sends != 1 {
				t.Fatal("original unconfirmed or rejected create was replayed", f.sends)
			}
			snapshot.Approvals[0].Choices[0].Label = "Runtime revised choice"
			b.mirror(t.Context(), f, snapshot)
			if tc.code == 400 && f.sends != 2 || tc.code != 400 && f.sends != 1 {
				t.Fatal("revised known rejection was not distinguishable from unknown create", f.sends)
			}
		})
	}
}

func TestUnknownApprovalMarkupEditRetriesOnlyOriginalMessage(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "edit-original", Title: "Computer Use", Status: "pending"}}}
	decisions := 0
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { decisions++; return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot) // Original text-only message is confirmed.
	snapshot.Approvals[0].Choices = []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}
	f.editErr = &transportError{issue: "network", code: 0}
	b.mirror(t.Context(), f, snapshot)
	record := b.state.Messages["approval:edit-original"]
	if f.sends != 1 || f.edits != 1 || record.Skip || record.IDs[0] != 1 || b.Status().Issue != "delivery_uncertain" {
		t.Fatal("uncertain edit did not retain the original receipt", f.sends, f.edits, record, b.Status())
	}
	f.editErr = nil
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 1 || f.sends != 1 {
		t.Fatal("unknown edit was replayed", f.sends, f.edits)
	}
	query := &tg.CallbackQuery{ID: "uncertain-edit-click", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: record.IDs[0], Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "accept")}
	b.callback(t.Context(), f, query)
	b.recoveryWait.Wait()
	if decisions != 0 || b.state.Inputs["approval-decision:edit-original"] != "" {
		t.Fatal("unknown edit allowed a callback", decisions, b.state.Inputs)
	}
	b.retryUntil = time.Time{}
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 2 || f.sends != 1 || b.state.Messages["approval:edit-original"].IDs[0] != record.IDs[0] {
		t.Fatal("original display edit did not recover")
	}
}

func TestRejectedApprovalMarkupEditRetriesOnlyAfterCorrection(t *testing.T) {
	chinese := false
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "rejected-edit", Title: "Computer Use", Status: "pending"}}}
	b, f := testBridge(t, Host{Chinese: func() bool { return chinese }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	snapshot.Approvals[0].Choices = []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}
	f.editErr = &transportError{issue: "telegram_error", code: 400}
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 1 || b.Status().Issue != "telegram_error" {
		t.Fatal("Bot API rejection was misclassified", f.edits, b.Status())
	}
	f.editErr = nil
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 1 {
		t.Fatal("identical rejected markup edit was retried", f.edits)
	}
	chinese = true
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 2 || f.markupEdits != 0 || f.sends != 1 || b.state.Messages["approval:rejected-edit"].Keyboard == "" || b.Status().Issue != "" {
		t.Fatal("corrected markup did not update original message", f.sends, f.edits, f.markupEdits, b.Status())
	}
}
func TestAttachmentDownloadIsBoundedAndFilenameCannotEscape(t *testing.T) {
	for _, name := range []string{".", "..", "../..", "\\..", "\x00"} {
		if !filepath.IsLocal(safeName(name)) || safeName(name) == "." {
			t.Fatalf("unsafe attachment filename %q", name)
		}
	}
	var input api.InputFile
	var inputBytes []byte
	b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		input = files[0]
		inputBytes, _ = os.ReadFile(input.Path)
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}})
	paired(b)
	u := message(1, 10, 20, "")
	u.Message.Document = &tg.Document{FileID: "file", FileName: "../../fixture.txt", FileSize: 12}
	b.input(t.Context(), f, u)
	if input.Name != "fixture.txt" || !strings.HasPrefix(input.Path, b.root+string(os.PathSeparator)) {
		t.Fatal("untrusted filename escaped storage")
	}
	if string(inputBytes) != "attachment fixture" {
		t.Fatal("attachment bytes lost")
	}
	u = message(2, 10, 20, "")
	u.Message.Document = &tg.Document{FileID: "large", FileName: "big.txt", FileSize: maxInputBytes + 1}
	if !b.input(t.Context(), f, u) || b.state.Inputs["telegram:123:2"] != "rejected" {
		t.Fatal("oversized attachment accepted")
	}
}
func TestStickerInputUsesImageBytesAndOriginalReceipt(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 12, 12))); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"static", "animated", "video"} {
		t.Run(format, func(t *testing.T) {
			visual := imageBytes.Bytes()
			if format == "animated" {
				var sample bytes.Buffer
				if err := jpeg.Encode(&sample, image.NewRGBA(image.Rect(0, 0, 12, 12)), nil); err != nil {
					t.Fatal(err)
				}
				visual = sample.Bytes()
			} else if format == "static" || format == "video" {
				var err error
				visual, err = os.ReadFile("../../frontend/public/portraits/caelis-sage-v3/focus.webp")
				if err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
				calls++
				if in.ID != "telegram:123:1" || len(files) != 1 {
					t.Fatal(in, files)
				}
				data, err := os.ReadFile(files[0].Path)
				if err != nil || !bytes.Equal(data, visual) {
					t.Fatal("visual bytes lost", err)
				}
				if format != "static" && !strings.Contains(in.Text, "单帧预览") {
					t.Fatal("motion limitation omitted", in.Text)
				}
				if !strings.Contains(in.Text, "🙂") {
					t.Fatal("emoji metadata omitted", in.Text)
				}
				return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
			}})
			paired(b)
			f.download = visual
			u := message(1, 10, 20, "")
			u.Message.Sticker = &tg.Sticker{FileID: "original", FileSize: len(visual), Emoji: "🙂", IsAnimated: format == "animated", IsVideo: format == "video"}
			if format != "static" {
				u.Message.Sticker.Thumbnail = &tg.PhotoSize{FileID: "preview", FileSize: imageBytes.Len()}
			}
			if !b.input(t.Context(), f, u) || calls != 1 || b.state.Inputs["telegram:123:1"] != "accepted" {
				t.Fatal("sticker not accepted")
			}
			want := "original"
			if format != "static" {
				want = "preview"
			}
			if len(f.downloadIDs) != 1 || f.downloadIDs[0] != want {
				t.Fatal("wrong Telegram visual source", f.downloadIDs)
			}
			b.input(t.Context(), f, u)
			if calls != 1 {
				t.Fatal("original sticker replayed")
			}
		})
	}
}
func TestTelegramPhotoWithCaptionKeepsVisualAndOriginalMessageID(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 7, 7))); err != nil {
		t.Fatal(err)
	}
	var got api.Submission
	b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		got = in
		if len(files) != 1 || files[0].Name != "photo.jpg" {
			t.Fatal(files)
		}
		data, err := os.ReadFile(files[0].Path)
		if err != nil || !bytes.Equal(data, picture.Bytes()) {
			t.Fatal(err)
		}
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}})
	paired(b)
	f.download = picture.Bytes()
	u := message(12, 10, 20, "")
	u.Message.Caption = "What is in this picture?"
	u.Message.Photo = []tg.PhotoSize{{FileID: "photo-small", FileSize: 40}, {FileID: "photo-large", FileSize: picture.Len()}}
	if !b.input(t.Context(), f, u) || got.ID != "telegram:123:12" || got.Text != u.Message.Caption || len(f.downloadIDs) != 1 || f.downloadIDs[0] != "photo-large" {
		t.Fatal(got, f.downloadIDs)
	}
}
func TestStickerWithoutFrameDownloadFailureAndSizeRejectBeforeSubmit(t *testing.T) {
	for _, issue := range []string{"missing", "download", "oversize"} {
		t.Run(issue, func(t *testing.T) {
			calls := 0
			b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
				calls++
				return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
			}})
			paired(b)
			u := message(1, 10, 20, "")
			u.Message.Sticker = &tg.Sticker{FileID: "animation", IsAnimated: true}
			if issue != "missing" {
				u.Message.Sticker.Thumbnail = &tg.PhotoSize{FileID: "preview", FileSize: 100}
			}
			if issue == "download" {
				f.downloadErr = errors.New("PRIVATE_TOKEN")
			}
			if issue == "oversize" {
				u.Message.Sticker.Thumbnail.FileSize = maxInputBytes + 1
			}
			if !b.input(t.Context(), f, u) || calls != 0 || b.state.Inputs["telegram:123:1"] != "rejected" {
				t.Fatal("invalid sticker dispatched")
			}
			if strings.Contains(strings.Join(f.texts, " "), "PRIVATE_TOKEN") {
				t.Fatal("private transport error shown")
			}
		})
	}
}
func TestTelegramSubmissionRefusalShowsOnlySafeReasonAndUnknownDoesNotReplay(t *testing.T) {
	for _, tc := range []struct{ message, outcome, want string }{
		{"当前无法发送，请先处理待确认事项或恢复连接", "rejected", "恢复 Codex 连接"},
		{"private /Users/example/token=secret", "rejected", "Bot 拒绝"},
		{"", "unknown", "结果暂不确定"},
	} {
		t.Run(tc.outcome+tc.want, func(t *testing.T) {
			calls := 0
			b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
				calls++
				return api.Receipt{ID: in.ID, Outcome: tc.outcome, Message: tc.message}, nil
			}, Chinese: func() bool { return true }})
			paired(b)
			u := message(1, 10, 20, "caption")
			b.input(t.Context(), f, u)
			b.input(t.Context(), f, u)
			if calls != 1 || b.state.Inputs["telegram:123:1"] != tc.outcome || !strings.Contains(strings.Join(f.texts, " "), tc.want) || strings.Contains(strings.Join(f.texts, " "), "secret") {
				t.Fatal(f.texts, b.state.Inputs, calls)
			}
		})
	}
}
func TestTelegramEarlyRejectedErrorIsNotPresentedAsUnknown(t *testing.T) {
	b, f := testBridge(t, Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("runtime setup required")
	}, Chinese: func() bool { return true }})
	paired(b)
	b.input(t.Context(), f, message(1, 10, 20, "hello"))
	if b.state.Inputs["telegram:123:1"] != "rejected" || !strings.Contains(strings.Join(f.texts, " "), "运行时连接设置") {
		t.Fatal(b.state.Inputs, f.texts)
	}
}
func TestApprovalUsesNativeChoiceAndStaleButtonDoesNotApprove(t *testing.T) {
	var decision api.Decision
	calls := 0
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "native-request", Status: "pending", Choices: []api.Choice{{ID: "once", Label: "Allow once"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(_ context.Context, d api.Decision) error { calls++; decision = d; return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	q := &tg.CallbackQuery{ID: "cb", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "once")}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if calls != 1 || decision.ID != "native-request" || decision.Choice != "once" {
		t.Fatal("native choice or dedupe lost")
	}
	snapshot.Approvals[0].Status = "resolved"
	q.ID = "cb2"
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if calls != 1 {
		t.Fatal("stale button approved")
	}
	snapshot.Approvals = nil
	snapshot.Reviews = []api.Review{{ID: "review", Status: "rejected"}}
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 {
		t.Fatal("automatic review exposed as approval")
	}
}

func TestNativeComputerUseChoiceKeysRenderAndDecideOriginalRequest(t *testing.T) {
	for _, tc := range []struct {
		name, once, session, always, refuse string
		chinese                             bool
	}{
		{"English", "Allow once", "Allow for this session", "Always allow", "Decline", false},
		{"Chinese", "允许这一次", "允许本次会话", "总是允许", "拒绝", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var decisions []api.Decision
			approval := api.Approval{ID: "native-cua-request", Title: "cua_repl", Description: "Allow Computer Use for the fixture?", Status: "pending", Choices: []api.Choice{
				{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"},
				{ID: "accept-session", LabelKey: "chat.allowSession", Scope: "session"},
				{ID: "accept-always", LabelKey: "chat.allowAlways", Scope: "always"},
				{ID: "cancel", LabelKey: "chat.decline", Scope: "deny"},
			}}
			snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{approval}}
			b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Chinese: func() bool { return tc.chinese },
				Decide: func(_ context.Context, d api.Decision) error { decisions = append(decisions, d); return nil }})
			paired(b)
			b.mirror(t.Context(), f, snapshot)
			if f.sends != 1 || len(f.keyboards) != 1 || f.keyboards[0] == nil || len(f.keyboards[0].InlineKeyboard) != 4 {
				t.Fatal("native choices did not reach Telegram keyboard", f.keyboards)
			}
			for i, expected := range []string{tc.once, tc.session, tc.always, tc.refuse} {
				button := f.keyboards[0].InlineKeyboard[i][0]
				if button.Text != expected || button.CallbackData != callbackID(approval, approval.Choices[i].ID) {
					t.Fatalf("native choice %d lost label or original identity: %+v", i, button)
				}
			}
			record := b.state.Messages["approval:"+approval.ID]
			if record.Keyboard == "" || len(record.IDs) != 1 || record.IDs[0] <= 0 {
				t.Fatal("actionable keyboard was not confirmed on its original message", record)
			}
			query := &tg.CallbackQuery{ID: "original-click", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: record.IDs[0], Chat: tg.Chat{ID: 10}}, Data: callbackID(approval, "accept")}
			b.callback(t.Context(), f, query)
			b.recoveryWait.Wait()
			query.ID, query.Data = "competing-click", callbackID(approval, "cancel")
			b.callback(t.Context(), f, query)
			b.recoveryWait.Wait()
			if len(decisions) != 1 || decisions[0].ID != approval.ID || decisions[0].Choice != "accept" {
				t.Fatal("native approval was replayed or changed", decisions)
			}
		})
	}
}

func TestApprovalSubmittedThenNativeResolvedClosesOriginalCard(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "native-once", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	decisions := 0
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(_ context.Context, d api.Decision) error {
		decisions++
		if d.ID != "native-once" || d.Choice != "accept" {
			t.Fatalf("native decision changed: %+v", d)
		}
		snapshot.Approvals[0].Status = "sent" // Wire write is not the native result.
		return nil
	}})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	card := b.state.Messages["approval:native-once"]
	q := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: card.IDs[0], Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "accept")}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	b.mirror(t.Context(), f, snapshot)
	if decisions != 1 || f.edits != 1 || f.keyboards[len(f.keyboards)-1] != nil || !strings.Contains(f.texts[len(f.texts)-1], "Submitted; waiting") || strings.Contains(f.texts[len(f.texts)-1], "Complete this request") {
		t.Fatalf("wire write was misreported as failure or final result: decisions=%d texts=%v", decisions, f.texts)
	}
	snapshot.Approvals[0].Status = "resolved"
	b.mirror(t.Context(), f, snapshot)
	card = b.state.Messages["approval:native-once"]
	if !card.Closed || card.Keyboard != "" || f.edits != 2 || f.editIDs[1] != card.IDs[0] || !strings.Contains(f.texts[len(f.texts)-1], "Computer Use\nHandled") {
		t.Fatalf("native resolution did not settle original card: %+v texts=%v", card, f.texts)
	}
	snapshot.Approvals = nil
	b.mirror(t.Context(), f, snapshot)
	if f.edits != 2 || f.sends != 1 {
		t.Fatal("disappearance republished a settled approval", f.edits, f.sends)
	}
	q.ID = "late"
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if decisions != 1 {
		t.Fatal("resolved card dispatched twice")
	}
}

func TestResolvedApprovalEditsOriginalCardWithVerifiedOutcome(t *testing.T) {
	for _, tc := range []struct{ name, outcome, scope, en, zh string }{
		{"once", "allowed", "once", "✅ Allowed (once)", "✅ 已允许（一次）"},
		{"session", "allowed", "session", "✅ Allowed (this session)", "✅ 已允许（本会话）"},
		{"always", "allowed", "always", "✅ Allowed (always)", "✅ 已允许（始终）"},
		{"deny", "declined", "deny", "❌ Declined", "❌ 已拒绝"},
		{"cancel", "cancelled", "deny", "🚫 Cancelled", "🚫 已取消"},
		{"external", "", "", "Handled", "已处理"},
	} {
		for _, chinese := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: "-zh", false: "-en"}[chinese], func(t *testing.T) {
				a := api.Approval{ID: "original-native", Title: "cua_repl", Description: "Allow Computer Use for the fixture?", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}
				s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
				b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }, Chinese: func() bool { return chinese }})
				paired(b)
				b.mirror(t.Context(), f, s)
				original := b.state.Messages["approval:"+a.ID]
				if len(original.IDs) != 1 || original.IDs[0] <= 0 || f.sends != 1 {
					t.Fatalf("original card missing: %+v", original)
				}
				s.Approvals[0].Status = "resolved"
				if tc.outcome != "" {
					s.Approvals[0].Resolution = &api.ApprovalResolution{ChoiceID: "original-choice", Outcome: tc.outcome, Scope: tc.scope}
				}
				b.mirror(t.Context(), f, s)
				want := tc.en
				if chinese {
					want = tc.zh
				}
				last := f.texts[len(f.texts)-1]
				if f.sends != 1 || f.edits != 1 || f.editIDs[0] != original.IDs[0] || last != "cua_repl\nAllow Computer Use for the fixture?\n"+want || f.keyboards[len(f.keyboards)-1] != nil {
					t.Fatalf("terminal card lost original context or native outcome: sends=%d edits=%v text=%q", f.sends, f.editIDs, last)
				}
				s.Approvals = nil
				b.mirror(t.Context(), f, s)
				restored, err := Open(filepath.Dir(b.path), b.host)
				if err != nil {
					t.Fatal(err)
				}
				restored.mirror(t.Context(), f, s)
				if f.sends != 1 || f.edits != 1 || !restored.state.Messages["approval:"+a.ID].Closed {
					t.Fatal("terminal edit replayed on restart", f.sends, f.edits)
				}
			})
		}
	}
}

func TestApprovalPendingAndUnknownNeverClaimPermission(t *testing.T) {
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "pending-native", Title: "cua_repl", Description: "Permission?", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }})
	paired(b)
	b.mirror(t.Context(), f, s)
	for _, status := range []string{"sent", "unknown"} {
		s.Approvals[0].Status = status
		b.mirror(t.Context(), f, s)
		got := f.texts[len(f.texts)-1]
		if !strings.Contains(got, "cua_repl\nPermission?") || strings.Contains(got, "✅") || strings.Contains(got, "❌") || f.sends != 1 {
			t.Fatalf("%s falsely settled or replaced card: %q", status, got)
		}
	}
}

func TestApprovalResolutionRaceUpgradesNeutralCardWithoutNewMessage(t *testing.T) {
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "race", Title: "Computer Use", Description: "Original request", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }})
	paired(b)
	b.mirror(t.Context(), f, s)
	s.Approvals[0].Status = "resolved"
	b.mirror(t.Context(), f, s)
	if got := f.texts[len(f.texts)-1]; got != "Computer Use\nOriginal request\nHandled" {
		t.Fatalf("premature decision inferred: %q", got)
	}
	s.Approvals[0].Resolution = &api.ApprovalResolution{ChoiceID: "accept", Outcome: "allowed", Scope: "once"}
	b.mirror(t.Context(), f, s)
	if got := f.texts[len(f.texts)-1]; got != "Computer Use\nOriginal request\n✅ Allowed (once)" || f.sends != 1 || f.edits != 2 || f.editIDs[0] != f.editIDs[1] {
		t.Fatalf("late native decision was not promoted on same card: %q sends=%d edits=%v", got, f.sends, f.editIDs)
	}
}

func TestVanishedApprovalAfterRestartKeepsStoredOriginalText(t *testing.T) {
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "vanished-restart", Title: "Computer Use", Description: "Original request", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }})
	paired(b)
	b.mirror(t.Context(), f, s)
	card := b.state.Messages["approval:vanished-restart"]
	s.Approvals = nil
	restored, err := Open(filepath.Dir(b.path), b.host)
	if err != nil {
		t.Fatal(err)
	}
	restored.mirror(t.Context(), f, s)
	if got := f.texts[len(f.texts)-1]; got != "Computer Use\nOriginal request\nHandled" || f.sends != 1 || f.editIDs[len(f.editIDs)-1] != card.IDs[0] || restored.state.Messages["approval:vanished-restart"].Keyboard != "" {
		t.Fatalf("recovered terminal lost original card or kept keyboard: %q sends=%d edits=%v", got, f.sends, f.editIDs)
	}
}

func TestOversizedApprovalKeepsOriginalAndOnlyRemovesKeyboard(t *testing.T) {
	s := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "oversized", Title: strings.Repeat("A", 16001), Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return s }})
	paired(b)
	b.mirror(t.Context(), f, s)
	before := f.sends
	if before < 2 || len(b.state.Messages["approval:oversized"].ApprovalBody) != 0 {
		t.Fatal("oversized payload was stored unbounded or not delivered")
	}
	s.Approvals[0].Status = "resolved"
	b.mirror(t.Context(), f, s)
	card := b.state.Messages["approval:oversized"]
	if !card.Closed || card.Keyboard != "" || f.sends != before || f.edits != 0 || f.markupEdits != 1 {
		t.Fatalf("large original card was replaced or regained buttons: %+v sends=%d edits=%d markup=%d", card, f.sends, f.edits, f.markupEdits)
	}
}

func TestVanishedApprovalFencesOldButtonAcrossRecovery(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "native-vanished", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	decisions := 0
	host := Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { decisions++; return nil }}
	b, f := testBridge(t, host)
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	card := b.state.Messages["approval:native-vanished"]
	q := &tg.CallbackQuery{ID: "old", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: card.IDs[0], Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "accept")}
	snapshot.Approvals = nil
	snapshot.Connection = "offline"
	b.mirror(t.Context(), f, snapshot)
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if b.state.Messages["approval:native-vanished"].Closed || decisions != 0 {
		t.Fatal("offline absence was treated as a native terminal result or allowed input")
	}
	snapshot.Connection = "ready"
	b.mirror(t.Context(), f, snapshot)
	card = b.state.Messages["approval:native-vanished"]
	if !card.Closed || card.Keyboard != "" || f.edits != 1 || f.editIDs[0] != card.IDs[0] {
		t.Fatalf("vanished request retained old keyboard: %+v", card)
	}
	snapshot.Approvals = []api.Approval{{ID: "native-vanished", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}
	b.callback(t.Context(), f, q) // Even a stale pending snapshot cannot reopen a terminal fence.
	b.mirror(t.Context(), f, snapshot)
	restored, err := Open(filepath.Dir(b.path), host)
	if err != nil {
		t.Fatal(err)
	}
	q.ID = "after-restart"
	restored.callback(t.Context(), f, q)
	if decisions != 0 || f.sends != 1 || f.edits != 1 {
		t.Fatal("old button regained authority after recovery", decisions, f.sends, f.edits)
	}
}

func TestApprovalChoiceScopeFingerprintRejectsOldButton(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "scope-change", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	decisions := 0
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { decisions++; return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	old := f.keyboards[0].InlineKeyboard[0][0].CallbackData
	snapshot.Approvals[0].Choices[0].Scope = "always" // Same ID and label, different native reach.
	q := &tg.CallbackQuery{ID: "old", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: old}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if decisions != 0 {
		t.Fatal("old scope was accepted before keyboard reconciliation")
	}
	b.mirror(t.Context(), f, snapshot)
	if f.markupEdits != 1 || f.keyboards[1].InlineKeyboard[0][0].CallbackData == old {
		t.Fatal("semantic scope change did not update original keyboard")
	}
	q.ID, q.Data = "current", f.keyboards[1].InlineKeyboard[0][0].CallbackData
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	q.ID = "repeat"
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if decisions != 1 {
		t.Fatal("current keyboard was not exact-once", decisions)
	}
}

func TestUnknownTerminalMarkupEditRecoversWithoutRestoringAuthority(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "uncertain-close", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}}
	calls := 0
	host := Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { calls++; return nil }}
	b, f := testBridge(t, host)
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	old := callbackID(snapshot.Approvals[0], "accept")
	f.editErr = &transportError{issue: "network", code: 0}
	snapshot.Approvals[0].Status = "resolved"
	b.mirror(t.Context(), f, snapshot)
	card := b.state.Messages["approval:uncertain-close"]
	if !card.Closed || card.Skip || card.IDs[0] != 1 || f.edits != 1 {
		t.Fatalf("unknown original edit was not fenced: %+v", card)
	}
	f.editErr = nil
	b.retryUntil = time.Time{}
	b.mirror(t.Context(), f, snapshot)
	snapshot.Approvals = nil
	b.mirror(t.Context(), f, snapshot)
	snapshot.Approvals = []api.Approval{{ID: "uncertain-close", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce", Scope: "once"}}}}
	q := &tg.CallbackQuery{ID: "stale", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: card.IDs[0], Chat: tg.Chat{ID: 10}}, Data: old}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	restored, err := Open(filepath.Dir(b.path), host)
	if err != nil {
		t.Fatal(err)
	}
	q.ID = "after-restart"
	restored.callback(t.Context(), f, q)
	if calls != 0 || f.edits != 2 || f.sends != 1 || b.state.Messages["approval:uncertain-close"].IDs[0] != card.IDs[0] {
		t.Fatal("terminal edit did not recover on original message or restored old authority", calls, f.edits, f.sends)
	}
}

func TestTerminalSweepDoesNotCreateUnknownApprovalPart(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready"}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }})
	paired(b)
	b.state.Messages["approval:partial"] = delivery{IDs: []int{12, 0}, Hashes: []string{"old", ""}, Keyboard: "old-keyboard"}
	b.mirror(t.Context(), f, snapshot)
	card := b.state.Messages["approval:partial"]
	if !card.Closed || f.sends != 0 || f.edits != 0 {
		t.Fatal("terminal sweep created a replacement for an unconfirmed approval part", card, f.sends, f.edits)
	}
}

func TestUnrenderableApprovalChoiceFailsClosedAndRepairsOriginalMessage(t *testing.T) {
	decisions := 0
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "original-approval", Title: "Computer Use", Status: "pending", Choices: []api.Choice{
		{ID: "accept", LabelKey: "chat.allowOnce"}, {ID: "decline", LabelKey: "chat.noSuchChoice"},
	}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { decisions++; return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	record := b.state.Messages["approval:original-approval"]
	if f.sends != 1 || f.keyboards[0] != nil || record.Keyboard != "" || b.Status().Issue != "approval_unavailable" ||
		!strings.Contains(f.texts[0], "Approval options are unavailable") {
		t.Fatal("unreadable choice was presented as actionable", f.keyboards, record, b.Status(), f.texts)
	}
	query := &tg.CallbackQuery{ID: "forged", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: record.IDs[0], Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "accept")}
	b.callback(t.Context(), f, query)
	b.recoveryWait.Wait()
	if decisions != 0 {
		t.Fatal("text-only approval accepted a callback")
	}
	snapshot.Approvals[0].Choices[1].LabelKey = "chat.decline"
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 1 || f.editIDs[0] != record.IDs[0] || f.keyboards[1] == nil || b.Status().Issue != "" {
		t.Fatal("readable native choices did not repair the original message", f.sends, f.edits, f.editIDs, b.Status())
	}
	query.ID = "valid"
	query.Data = callbackID(snapshot.Approvals[0], "accept") // The repaired keyboard has a new fingerprint.
	b.callback(t.Context(), f, query)
	b.recoveryWait.Wait()
	if decisions != 1 {
		t.Fatal("repaired original approval could not decide")
	}
}

func TestUnavailableApprovalIssueSurvivesAnotherValidApproval(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{
		{ID: "unavailable", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.missing"}}},
		{ID: "valid", Title: "Another decision", Status: "pending", Choices: []api.Choice{{ID: "decline", LabelKey: "chat.decline"}}},
	}}
	b, f := testBridge(t, Host{})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 2 || b.Status().Issue != "approval_unavailable" {
		t.Fatal("valid approval masked an unavailable native choice", f.sends, b.Status())
	}
	snapshot.Approvals = snapshot.Approvals[1:]
	b.mirror(t.Context(), f, snapshot)
	if b.Status().Issue != "" {
		t.Fatal("resolved unavailable approval left stale connection issue", b.Status())
	}
}

func TestApprovalChoiceLabelPreservesProviderTextAndRejectsInvisibleLabels(t *testing.T) {
	b, _ := testBridge(t, Host{})
	for _, choice := range []api.Choice{{ID: "provider", Label: "Provider's exact choice", LabelKey: "chat.allowOnce"}} {
		if label, ok := b.approvalChoiceText(choice); !ok || label != choice.Label {
			t.Fatal("provider label was translated", label, ok)
		}
	}
	for _, choice := range []api.Choice{{ID: "empty", Label: "\u200b"}, {ID: "line", Label: "Allow\nAlways"}, {ID: "unknown", LabelKey: "chat.notInCatalog"}, {ID: "", LabelKey: "chat.allowOnce"}} {
		if label, ok := b.approvalChoiceText(choice); ok {
			t.Fatal("unsafe native choice became a button", label)
		}
	}
	if _, ok := b.approvalKeyboard(api.Approval{ID: "duplicate", Choices: []api.Choice{{ID: "same", LabelKey: "chat.allowOnce"}, {ID: "same", LabelKey: "chat.decline"}}}); ok {
		t.Fatal("duplicate native choice IDs produced ambiguous callback buttons")
	}
}

func TestExpiredOrUnknownApprovalCannotUseOldTelegramButton(t *testing.T) {
	decisionCalls := 0
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "original", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { decisionCalls++; return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	query := &tg.CallbackQuery{ID: "stale", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "accept")}
	for _, status := range []string{"unknown", "sending", "resolved"} {
		snapshot.Approvals[0].Status = status
		b.callback(t.Context(), f, query)
		b.recoveryWait.Wait()
	}
	if decisionCalls != 0 || b.state.Inputs["approval-decision:original"] != "" {
		t.Fatal("expired or uncertain native approval was dispatched", decisionCalls, b.state.Inputs)
	}
}

func TestApprovalKeyboardLocaleChangeEditsMarkupAndReconnectDoesNotResend(t *testing.T) {
	chinese := false
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "locale-approval", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "accept", LabelKey: "chat.allowOnce"}}}}}
	host := Host{Snapshot: func() api.Snapshot { return snapshot }, Chinese: func() bool { return chinese }}
	b, f := testBridge(t, host)
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	chinese = true
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 0 || f.markupEdits != 1 || f.keyboards[1].InlineKeyboard[0][0].Text != "允许这一次" {
		t.Fatal("locale change resent text instead of editing original markup", f.sends, f.edits, f.markupEdits)
	}
	restored, err := Open(filepath.Dir(b.path), host)
	if err != nil {
		t.Fatal(err)
	}
	restored.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.markupEdits != 1 {
		t.Fatal("reconnect duplicated a confirmed approval keyboard", f.sends, f.markupEdits)
	}
}

func TestApprovalKeyboardAppearsOnExistingMessageAndOnlyOriginalButtonCanDecide(t *testing.T) {
	var got []api.Decision
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "computer-use-request", Title: "Computer Use", Status: "pending"}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(_ context.Context, d api.Decision) error { got = append(got, d); return nil }})
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.keyboards[0] != nil {
		t.Fatal("text-only approval must not send an empty keyboard")
	}
	snapshot.Approvals[0].Choices = []api.Choice{{ID: "once", Label: "Allow once", Scope: "allow_once"}, {ID: "session", Label: "Allow this session", Scope: "allow_always"}, {ID: "always", Label: "Always allow", Scope: "allow_always"}, {ID: "deny", Label: "Deny", Scope: "reject_once"}}
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 1 || f.markupEdits != 0 || f.keyboards[1] == nil || len(f.keyboards[1].InlineKeyboard) != 4 {
		t.Fatalf("native options were not attached to the existing message: sends=%d edits=%d markupEdits=%d keyboards=%+v", f.sends, f.edits, f.markupEdits, f.keyboards)
	}
	// A later choice correction with unchanged text edits markup only.
	snapshot.Approvals[0].Choices = snapshot.Approvals[0].Choices[:3]
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 1 || f.markupEdits != 1 || len(f.keyboards[2].InlineKeyboard) != 3 {
		t.Fatal("unchanged approval text was resent instead of updating its keyboard")
	}
	snapshot.Approvals[0].Choices = append(snapshot.Approvals[0].Choices, api.Choice{ID: "deny", Label: "Deny", Scope: "reject_once"})
	b.mirror(t.Context(), f, snapshot)
	invalid := &tg.CallbackQuery{ID: "invalid", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 100, Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "always")}
	b.callback(t.Context(), f, invalid)
	if len(got) != 0 {
		t.Fatal("foreign message granted permission")
	}
	q := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "session")}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	q.ID, q.Data = "competing", callbackID(snapshot.Approvals[0], "always")
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if len(got) != 1 || got[0].ID != "computer-use-request" || got[0].Choice != "session" {
		t.Fatalf("approval raced or changed native decision: %+v", got)
	}
	if b.state.Inputs["approval-decision:computer-use-request"] != "handled" {
		t.Fatal("original approval claim not durable")
	}
}

func TestRecoveryBaselinesHistoricalTerminalStatusAndKeepsCurrentReceipt(t *testing.T) {
	old := api.Snapshot{Connection: "ready", Phase: "failed", CurrentTurn: "old-turn", LastReceipt: api.Receipt{ID: "old-request", Outcome: "accepted"}, Items: []api.Item{{ID: "old-input", Kind: "user", RequestID: "old-request", TurnKey: "old-turn"}}}
	b, f := testBridge(t, Host{})
	paired(b)
	b.baselineLocked(old)
	b.mirror(t.Context(), f, old)
	if f.sends != 0 || !b.state.Messages["status:old-turn:failed"].Skip {
		t.Fatal("historical failure was republished after recovery")
	}
	current := api.Snapshot{Connection: "ready", Phase: "failed", CurrentTurn: "new-turn", LastReceipt: api.Receipt{ID: "new-request", Outcome: "accepted"}, Items: []api.Item{{ID: "new-input", Kind: "user", RequestID: "new-request", TurnKey: "new-turn"}}}
	b.mirror(t.Context(), f, current)
	if f.sends != 2 || b.state.Messages["status:new-turn:failed"].IDs[0] <= 0 {
		t.Fatalf("current failure lost or repeated: sends=%d state=%+v", f.sends, b.state.Messages)
	}
	b.mirror(t.Context(), f, current)
	if f.sends != 2 {
		t.Fatal("current terminal status sent twice")
	}
	current.CurrentTurn = "another-turn"
	b.mirror(t.Context(), f, current)
	if f.sends != 2 {
		t.Fatal("stale last receipt was attributed to a new turn")
	}
}

func TestRejectedAndUnknownLocalBubblesDoNotMirrorAsDeliveredInput(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	items := []api.Item{{ID: "outgoing:rejected", RequestID: "rejected", Kind: "user", Status: "rejected", Text: "old failed"}, {ID: "outgoing:unknown", RequestID: "unknown", Kind: "user", Status: "unknown", Text: "unconfirmed"}}
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	if f.sends != 0 {
		t.Fatal("unaccepted local bubbles were delivered as Mac messages")
	}
	items[1] = api.Item{ID: "native:unknown", RequestID: "unknown", Kind: "user", Status: "completed", Text: "confirmed"}
	b.mirror(t.Context(), f, api.Snapshot{Items: items})
	if f.sends != 1 || !strings.Contains(f.texts[0], "confirmed") {
		t.Fatal("later canonical original input was not mirrored once")
	}
}

func TestUnknownApprovalDecisionIsNeverRepeatedAfterBridgeRestart(t *testing.T) {
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "exact-approval", Title: "Computer Use", Status: "pending", Choices: []api.Choice{{ID: "once", Label: "Allow once"}}}}}
	calls := 0
	host := Host{Snapshot: func() api.Snapshot { return snapshot }, Decide: func(context.Context, api.Decision) error { calls++; return errors.New("lost decision response") }}
	b, f := testBridge(t, host)
	paired(b)
	b.mirror(t.Context(), f, snapshot)
	q := &tg.CallbackQuery{ID: "first", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 1, Chat: tg.Chat{ID: 10}}, Data: callbackID(snapshot.Approvals[0], "once")}
	b.callback(t.Context(), f, q)
	b.recoveryWait.Wait()
	if calls != 1 || b.state.Inputs["approval-decision:exact-approval"] != "unknown" {
		t.Fatal("unknown original decision was not retained")
	}
	restored, err := Open(filepath.Dir(b.path), host)
	if err != nil {
		t.Fatal(err)
	}
	q.ID = "second"
	restored.callback(t.Context(), f, q)
	if calls != 1 {
		t.Fatal("unknown approval was submitted again with a new callback")
	}
}
func TestExistingWebhookRequiresExplicitTakeoverAndCloseCancelsPolling(t *testing.T) {
	b, f := testBridge(t, Host{})
	f.webhook = true
	if _, e := b.Connect(t.Context(), "fixture-token", false); e == nil || f.takeovers != 0 {
		t.Fatal("silent webhook takeover")
	} else {
		var rejected *api.ActionRejectedError
		if !errors.As(e, &rejected) {
			t.Fatal("pre-effect refusal was not classified", e)
		}
	}
	if _, e := b.Connect(t.Context(), "fixture-token", true); e != nil || f.takeovers != 1 {
		t.Fatal("explicit takeover failed", e)
	}
	done := make(chan struct{})
	go func() { b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("polling did not cancel on quit")
	}
}
func TestDesktopFileCopiedBeforeComposerConsumesOriginal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, f, path := stagedDesktopAttachment(t)
		b.sendFile(t.Context(), f, "upload", path)
		if f.documents != 1 || len(f.documentBytes) != 1 || f.documentBytes[0] != "original bytes" {
			t.Fatalf("first upload sent %d documents and %d payloads, issue=%q", f.documents, len(f.documentBytes), b.Status().Issue)
		}
		b.sendFile(t.Context(), f, "upload", path)
		if f.documents != 1 {
			t.Fatalf("same upload was repeated: sends=%d", f.documents)
		}

		b.Close()
		reopened, err := Open(filepath.Dir(b.path), Host{})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		if reopened.state.ChatID != 10 || !reopened.state.Messages["upload"].Skip {
			t.Fatalf("reopened upload lost its delivery receipt: %+v", reopened.state.Messages["upload"])
		}
		reopened.sendFile(t.Context(), f, "upload", path)
		if f.documents != 1 {
			t.Fatalf("reopen replayed a delivered upload: sends=%d", f.documents)
		}
	})
}

func TestDesktopFileLedgerDeadlineDoesNotSendOrReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, f, path := stagedDesktopAttachment(t)
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		held := errors.New("synthetic writer released")
		go func() {
			done <- localstate.Write(b.path, localstate.PrepareWrite(func() (any, error) {
				close(entered)
				<-release
				return nil, held
			}))
		}()
		<-entered
		started := time.Now()
		b.sendFile(t.Context(), f, "upload", path)
		elapsed := time.Since(started)
		close(release)
		if err := <-done; !errors.Is(err, held) {
			t.Fatalf("could not release the staged writer: %v", err)
		}
		record := b.state.Messages["upload"]
		t.Logf("blocked ledger: elapsed=%s, sends=%d, issue=%q, receipt=%v", elapsed, f.documents, b.Status().Issue, record.IDs)
		if f.documents != 0 || b.Status().Issue != "storage" || len(record.IDs) != 1 || record.IDs[0] != -1 {
			t.Fatalf("ledger timeout reached transport or lost the reserved receipt: sends=%d, receipt=%+v", f.documents, record)
		}
		b.sendFile(t.Context(), f, "upload", path)
		if f.documents != 0 {
			t.Fatalf("reserved upload replayed after storage returned: sends=%d", f.documents)
		}
	})
}

func stagedDesktopAttachment(t *testing.T) (*Bridge, *fakeClient, string) {
	t.Helper()
	b, f := testBridge(t, Host{})
	paired(b)
	source := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(source, []byte("original bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	b.Accepted(api.Submission{ID: "desktop-1", Text: "input"}, []api.InputFile{{Name: "example.txt", Path: source}}, api.Receipt{Outcome: "accepted"})
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(b.root, b.state.PendingFiles["upload:desktop-1:0"])
	data, e := os.ReadFile(path)
	if e != nil || string(data) != "original bytes" {
		t.Fatalf("attachment copy was not ready: bytes=%d, error=%v", len(data), e)
	}
	return b, f, path
}

func TestReadyBackendLoopMirrorsNewOutputAndFailure(t *testing.T) {
	var mu sync.Mutex
	view := api.Snapshot{Connection: "ready", Items: []api.Item{{ID: "old", Kind: "assistant", Text: "private old history"}}}
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { mu.Lock(); defer mu.Unlock(); return view }})
	paired(b)
	b.launch(f)
	await := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("bridge loop did not deliver")
	}
	// Wait until startup has recorded its history boundary, then publish new output.
	await(func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.state.Messages["item:old"].Skip })
	mu.Lock()
	view.Items = append(view.Items, api.Item{ID: "new", Kind: "assistant", Text: "stream begin"})
	mu.Unlock()
	await(func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.sends == 1 })
	mu.Lock()
	view.Items[1].Text = "stream final"
	view.Phase = "failed"
	view.LastReceipt = api.Receipt{ID: "original", Outcome: "accepted"}
	mu.Unlock()
	await(func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.edits == 1 && f.sends == 1 })
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, text := range f.texts {
		if strings.Contains(text, "private old history") {
			t.Fatal("earlier history leaked")
		}
	}
}
func TestRateLimitHonorsServerDelayAndRetriesOnlyConfirmedRejection(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	f.sendErr = &transportError{issue: "rate_limited", code: 429, retry: 60}
	b.sendText(t.Context(), f, "new", 10, "stream", nil)
	b.sendText(t.Context(), f, "new", 10, "stream", nil)
	if f.sends != 1 || !b.backingOff() {
		t.Fatal("ignored Telegram retry_after")
	}
	b.mu.Lock()
	b.retryUntil = time.Time{}
	b.mu.Unlock()
	f.sendErr = nil
	b.sendText(t.Context(), f, "new", 10, "stream", nil)
	if f.sends != 2 {
		t.Fatal("known unaccepted send could not resume")
	}
}

func TestOwnedArtifactsExportOnceAndEarlierPaginationStaysPrivate(t *testing.T) {
	owned := filepath.Join(t.TempDir(), "result.txt")
	os.WriteFile(owned, []byte("result"), 0600)
	b, f := testBridge(t, Host{Artifact: func(id string) (string, error) {
		if id != "owned-result" {
			t.Fatal("unowned resolver input")
		}
		return owned, nil
	}})
	paired(b)
	b.state.Messages["item:known"] = delivery{Skip: true}
	s := api.Snapshot{Items: []api.Item{{ID: "earlier", Kind: "assistant", Text: "old private conversation"}, {ID: "known", Kind: "assistant", Text: "known"}, {ID: "new-file", Kind: "assistant", Text: "result", Artifacts: []api.Artifact{{ID: "owned-result", Name: "result.txt"}}}}}
	b.mirror(t.Context(), f, s)
	b.mirror(t.Context(), f, s)
	if f.sends != 1 || f.documents != 1 {
		t.Fatal("pagination leaked or artifact duplicated", f.sends, f.documents)
	}
}

func awaitBridge(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("bridge did not reach expected state")
}

func TestDelayedBackendRecoveryBaselinesBeforeQueuedInput(t *testing.T) {
	var mu sync.Mutex
	view := api.Snapshot{Connection: "connecting"}
	unready := make(chan struct{}, 1)
	b, f := testBridge(t, Host{
		Snapshot: func() api.Snapshot {
			mu.Lock()
			defer mu.Unlock()
			if !ready(view) {
				select {
				case unready <- struct{}{}:
				default:
				}
			}
			return view
		},
		Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
			mu.Lock()
			defer mu.Unlock()
			view.Items = append(view.Items, api.Item{ID: "fresh", Kind: "assistant", Text: "fresh reply"})
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		},
	})
	paired(b)
	f.updates <- []tg.Update{message(1, 10, 20, "new work")}
	b.launch(f)
	select {
	case <-unready:
	case <-time.After(2 * time.Second):
		t.Fatal("startup did not inspect backend")
	}
	b.mu.Lock()
	acceptedBeforeRecovery := len(b.state.Inputs) != 0
	b.mu.Unlock()
	if acceptedBeforeRecovery {
		t.Fatal("input was dispatched before recovery boundary")
	}
	mu.Lock()
	view = api.Snapshot{Connection: "ready", Items: []api.Item{{ID: "old", Kind: "assistant", Text: "private recovered history"}}}
	mu.Unlock()
	// Submit publishes its reply immediately, before the first output tick.
	awaitBridge(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.sends == 1 })
	b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.state.Messages["item:old"].Skip || b.state.Messages["item:fresh"].Skip || b.state.Inputs["telegram:123:1"] != "accepted" {
		t.Fatal("recovered history and fresh reply were not separated")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.texts) != 1 || f.texts[0] != "fresh reply" {
		t.Fatal("fresh reply missing or private history published")
	}
}

func TestDesktopSameNamedAttachmentsKeepSeparateBytesAndCleanup(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	files := make([]api.InputFile, 2)
	for index, data := range []string{"first report", "second report"} {
		path := filepath.Join(t.TempDir(), "report.txt")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		files[index] = api.InputFile{Name: "report.txt", Path: path}
	}
	b.Accepted(api.Submission{ID: "two-files"}, files, api.Receipt{Outcome: "accepted"})
	if len(b.state.PendingFiles) != 2 {
		t.Fatal("same-name attachments collapsed")
	}
	var staged []string
	for _, relative := range b.state.PendingFiles {
		staged = append(staged, filepath.Join(b.root, relative))
	}
	if staged[0] == staged[1] || filepath.Base(staged[0]) != "report.txt" || filepath.Base(staged[1]) != "report.txt" {
		t.Fatal("attachment identity or display name lost")
	}
	for _, file := range files {
		os.Remove(file.Path)
	}
	b.flushFiles(t.Context(), f)
	b.flushFiles(t.Context(), f)
	if f.documents != 2 || len(b.state.PendingFiles) != 0 {
		t.Fatal("attachments not delivered exactly once")
	}
	seen := map[string]bool{}
	for _, data := range f.documentBytes {
		seen[data] = true
	}
	if !seen["first report"] || !seen["second report"] {
		t.Fatal("same-name bytes overwritten")
	}
	for _, path := range staged {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("private upload copy was not cleaned")
		}
	}
}

type blockedDocumentClient struct {
	*fakeClient
	started, cancelled, release, finished chan struct{}
}

func (f *blockedDocumentClient) Document(ctx context.Context, _ int64, _ string) error {
	close(f.started)
	defer close(f.finished)
	<-ctx.Done()
	close(f.cancelled)
	<-f.release
	return ctx.Err()
}

func TestBlockedUploadDoesNotBlockControlsAndCloseJoinsWorkers(t *testing.T) {
	stopped := make(chan struct{}, 1)
	decided := make(chan api.Decision, 1)
	b, f := testBridge(t, Host{
		Snapshot: func() api.Snapshot {
			return api.Snapshot{Connection: "ready", Approvals: []api.Approval{{ID: "pending", Status: "pending", Choices: []api.Choice{{ID: "once", Label: "Allow once"}}}}}
		},
		Interrupt: func(context.Context) error { stopped <- struct{}{}; return nil },
		Decide:    func(_ context.Context, d api.Decision) error { decided <- d; return nil },
	})
	paired(b)
	b.state.Messages["approval:pending"] = delivery{IDs: []int{99}}
	source := filepath.Join(t.TempDir(), "upload.txt")
	os.WriteFile(source, []byte("fixture"), 0600)
	b.Accepted(api.Submission{ID: "desktop-upload"}, []api.InputFile{{Name: "upload.txt", Path: source}}, api.Receipt{Outcome: "accepted"})
	blocked := &blockedDocumentClient{fakeClient: f, started: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{})}
	// Release the fixture even if an earlier assertion aborts the test.
	releaseUpload := sync.OnceFunc(func() { close(blocked.release) })
	t.Cleanup(releaseUpload)
	b.launch(blocked)
	select {
	case <-blocked.started:
	case <-time.After(3 * time.Second):
		t.Fatal("upload did not start")
	}
	f.updates <- []tg.Update{
		message(1, 10, 20, "/stop"), message(2, 10, 20, "/status"),
		{UpdateID: 3, CallbackQuery: &tg.CallbackQuery{ID: "choice", From: tg.User{ID: 20}, Message: &tg.Message{MessageID: 99, Chat: tg.Chat{ID: 10}}, Data: callbackID(b.host.Snapshot().Approvals[0], "once")}},
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("slow upload blocked interrupt")
	}
	select {
	case d := <-decided:
		if d.ID != "pending" || d.Choice != "once" {
			t.Fatal("approval identity lost")
		}
	case <-time.After(time.Second):
		t.Fatal("slow upload blocked approval")
	}
	awaitBridge(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.answers >= 1 && f.sends >= 1 })
	// Drain control receipts before measuring cancellation. Native dispatch and
	// its Telegram receipt have separate completion boundaries.
	awaitBridge(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.state.Ingress) == 0 && b.state.Inputs["telegram:123:1"] == "handled" && b.state.Inputs["approval-decision:pending"] == "handled"
	})
	select {
	case <-blocked.finished:
		t.Fatal("upload finished before controls were handled")
	default:
	}
	done := make(chan struct{})
	go func() { b.Close(); close(done) }()
	select {
	case <-blocked.cancelled:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel the blocked upload")
	}
	select {
	case <-done:
		t.Fatal("Close returned before the cancelled upload exited")
	default:
	}
	releaseUpload()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		// This includes durable receipt writes and staged-file cleanup. Their
		// OS latency is independent of the cancellation/join contract above.
		t.Fatal("Close did not finish draining workers and storage")
	}
	select {
	case <-blocked.finished:
	default:
		t.Fatal("Close returned while upload was still running")
	}
	reopened, err := Open(filepath.Dir(b.path), b.host)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	upload := reopened.state.Messages["upload:desktop-upload:0"]
	if reopened.state.Offset != 4 || reopened.state.Inputs["telegram:123:1"] != "handled" || len(upload.IDs) != 1 || upload.IDs[0] != -1 || len(reopened.state.PendingFiles) != 0 {
		t.Fatal("durable control offset or uncertain upload receipt lost")
	}
}

func TestCloseCancelsWaitingForBackendRecovery(t *testing.T) {
	b, f := testBridge(t, Host{Snapshot: func() api.Snapshot { return api.Snapshot{Connection: "connecting"} }})
	b.launch(f)
	done := make(chan struct{})
	go func() { b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close blocked on backend recovery")
	}
}

func TestRemoteInputCannotEchoDuringConcurrentOutput(t *testing.T) {
	published := make(chan api.Submission, 1)
	recorded := make(chan textchannel.Inbound, 1)
	release := make(chan struct{})
	b, f := testBridge(t, Host{RecordInput: func(in textchannel.Inbound, secret bool) {
		if secret {
			t.Error("ordinary text marked secret")
		}
		recorded <- in
	}, Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		published <- in
		<-release
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}})
	paired(b)
	done := make(chan struct{})
	go func() { defer close(done); b.input(t.Context(), f, message(1, 10, 20, "remote input")) }()
	in := <-published
	b.mirror(t.Context(), f, api.Snapshot{Items: []api.Item{{ID: "user", Kind: "user", RequestID: in.ID, Text: in.Text}, {ID: "reply", Kind: "assistant", Text: "reply while submit completes"}}})
	close(release)
	<-done
	if got := <-recorded; got.ID != in.ID || got.Text != in.Text || got.Channel != "telegram" {
		t.Fatal("owner input was not journaled before native echo", got)
	}
	if f.sends != 1 || len(f.texts) != 1 || f.texts[0] != "reply while submit completes" {
		t.Fatal("concurrent output echoed Telegram input")
	}
}

func TestTelegramChatClassificationUsesOriginalTextAndKeepsStatusFeedback(t *testing.T) {
	var recorded []textchannel.Inbound
	var submitted []api.Submission
	b, f := testBridge(t, Host{
		RecordInput: func(in textchannel.Inbound, _ bool) { recorded = append(recorded, in) },
		Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
			submitted = append(submitted, in)
			return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
		},
	})
	paired(b)
	caption := message(3, 10, 20, "")
	caption.Message.Caption = "/status"
	for _, update := range []tg.Update{message(1, 10, 20, "/status"), message(2, 10, 20, "/usr/local/bin"), caption} {
		if !b.input(t.Context(), f, update) {
			t.Fatal("could not process fixture ingress")
		}
	}
	if len(recorded) != 3 || !recorded[0].ControlCommand || recorded[1].ControlCommand || recorded[2].ControlCommand || recorded[2].Text != "/status" {
		t.Fatalf("chat classification used the caption or generic slash routing: %+v", recorded)
	}
	if len(submitted) != 2 || submitted[0].ID != recorded[1].ID || submitted[0].Text != "/usr/local/bin" || submitted[1].ID != recorded[2].ID || len(f.texts) == 0 || !strings.Contains(f.texts[0], "online") {
		t.Fatalf("original status feedback or caption submission was lost: %+v / %v", submitted, f.texts)
	}
}

func TestOldControlNoticesAreSeededWithoutReplayingNewOnes(t *testing.T) {
	root := t.TempDir()
	control, err := textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	control.Publish(textchannel.Inbound{Channel: "weixin", Conversation: "owner", ID: "old"}, "old receipt")
	path := filepath.Join(root, "text-channel-control.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	delete(state, "ReplyTimes") // Simulate a persisted notice from before timestamps existed.
	data, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	control, err = textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := testBridge(t, Host{TextControl: control})
	if !b.seedNoticeBaseline() {
		t.Fatal("could not seed old notice delivery")
	}
	old := control.Notices()[0]
	if !b.state.Messages["notice:"+old.ID].Skip {
		t.Fatal("old cross-channel notice could replay")
	}
	control.Publish(textchannel.Inbound{Channel: "telegram", Conversation: "owner", ID: "new"}, "new receipt")
	if len(control.Notices()) != 2 {
		t.Fatal("new notice missing")
	}
	if _, exists := b.state.Messages["notice:"+control.Notices()[1].ID]; exists {
		t.Fatal("new notice was suppressed by migration")
	}
}

func TestInputFeedbackUsesOneMirroredLocalNotice(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var local []textchannel.Notice
	control.SetNoticeObserver(func(n textchannel.Notice) { local = append(local, n) })
	b, client := testBridge(t, Host{TextControl: control})
	paired(b)
	b.sendInputFeedback(t.Context(), client, 10, "input", "Runtime 暂不可用")
	b.sendInputFeedback(t.Context(), client, 10, "input", "different")
	if len(local) != 1 || len(client.texts) != 1 || client.texts[0] != "Runtime 暂不可用" || local[0].Text != client.texts[0] {
		t.Fatalf("feedback was not mirrored exactly once: local=%v sent=%v", local, client.texts)
	}
}

func TestRetiredSecretCardReplyIsPrivateAfterCacheCollectionAndRestart(t *testing.T) {
	root := t.TempDir()
	decisions, submits := 0, 0
	decide := func(context.Context, api.Decision) error { decisions++; return nil }
	control, err := textchannel.Open(root, decide)
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "original-secret", Owner: "task", TurnKey: "original-turn", Status: "pending", Questions: []api.Question{{ID: "secret-field", Type: "text", Required: true, Secret: true}}}
	snapshot := api.Snapshot{Connection: "ready", Approvals: []api.Approval{a}}
	b, c := testBridge(t, Host{Snapshot: func() api.Snapshot { return snapshot }, TextControl: control, Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
		submits++
		return api.Receipt{}, nil
	}})
	paired(b)
	b.mirror(t.Context(), c, snapshot)
	ids := b.state.Messages["approval:"+a.ID].IDs
	if len(ids) != 1 {
		t.Fatal("secret card was not sent")
	}
	// Use the real sent card and real on-disk schema. Age its display cache, then
	// exceed the bound with synthetic historical cards. No credential/account used.
	path := filepath.Join(root, "text-channel-control.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	cards := doc["Cards"].(map[string]any)
	for key, value := range cards {
		card := value.(map[string]any)
		card["issuedAt"] = time.Now().Add(-8 * 24 * time.Hour).Unix()
		cards[key] = card
	}
	for n := 0; n < 5000; n++ {
		cards[fmt.Sprint("synthetic-card-", n)] = map[string]any{"NativeID": "synthetic", "ShortID": "Q999", "Secret": true, "issuedAt": time.Now().Add(-8 * 24 * time.Hour).Unix()}
	}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	control, err = textchannel.Open(root, decide)
	if err != nil {
		t.Fatal(err)
	}
	b.host.TextControl = control
	const sentinel = "SYNTHETIC_PRIVATE_REPLY_MUST_NOT_PERSIST"
	u := message(50001, 10, 20, sentinel)
	u.Message.ReplyToMessage = &tg.Message{MessageID: ids[0], Chat: tg.Chat{ID: 10, Type: "private"}}
	b.mu.Lock()
	b.state.Ingress = append(b.state.Ingress, b.queuedUpdateLocked(u))
	err = b.saveLocked()
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(b.path)
	if strings.Contains(string(saved), sentinel) || b.state.Ingress[len(b.state.Ingress)-1].Message.Text != "" {
		t.Fatal("retired secret quote entered durable ingress")
	}
	b.input(t.Context(), c, u)
	if decisions != 0 || submits != 0 {
		t.Fatal("retired privacy marker became authority")
	}
}

func TestMalformedA2UIWireFallbackDoesNotExposeSource(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	const block = "<a2ui>\nroot = Text(\"desktop only\")\n</a2ui>"
	const example = "```text\n<a2ui>\nroot = Text(\"literal example\")\n</a2ui>\n```"
	items := []api.Item{{ID: "reply", Kind: "assistant", Status: "inProgress", Text: "Readable\n\n<a2ui>\nroot = Text("}}
	snapshot := api.Snapshot{Items: items}
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.messages[0].Text != "Readable" {
		t.Fatalf("unexpected streaming send: %#v", f.messages)
	}

	final := "Readable\n\n" + block + "\n\n" + example
	items[0].Text, items[0].Status = final, "completed"
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 1 || !strings.Contains(f.messages[1].Text, "literal example") || strings.Contains(f.messages[1].Text, "desktop only") {
		t.Fatalf("unexpected streamed edit: %#v", f.messages)
	}

	history := api.Snapshot{Items: []api.Item{{ID: "saved", Kind: "assistant", Status: "completed", Text: block}}}
	b.mirror(t.Context(), f, history)
	b.mirror(t.Context(), f, history)
	if f.sends != 2 || f.edits != 1 || f.messages[2].Text != "**Card** · Unavailable" {
		t.Fatalf("block-only history did not get a single readable send: %#v", f.messages)
	}
	if items[0].Text != final || history.Items[0].Text != block {
		t.Fatal("mirror changed stored source")
	}
}

func TestStreamedProseCanFinishWithCardFallbackAfterReopen(t *testing.T) {
	b, f := testBridge(t, Host{})
	paired(b)
	items := []api.Item{{ID: "reply", Kind: "assistant", Status: "inProgress", Text: "Draft prose\n\n<a2ui>\nroot = Text("}}
	snapshot := api.Snapshot{Items: items}
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.messages[0].Text != "Draft prose" {
		t.Fatalf("unexpected streaming send: %#v", f.messages)
	}

	b.Close()
	b, err := Open(filepath.Dir(b.path), Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.state.ChatID != 10 {
		t.Fatalf("reopened ledger lost its synthetic chat: %d", b.state.ChatID)
	}
	items[0].Status = "completed"
	items[0].Text = "Revised prose\n\n<a2ui>\nroot = Text(\"hidden source\")\n</a2ui>"
	b.mirror(t.Context(), f, snapshot)
	b.mirror(t.Context(), f, snapshot)
	if f.sends != 1 || f.edits != 1 || f.editIDs[0] != 1 ||
		f.messages[1].Text != "Revised prose\n\n**Card** · Unavailable" {
		t.Fatalf("unexpected completed edit: ids=%v messages=%#v", f.editIDs, f.messages)
	}
}
