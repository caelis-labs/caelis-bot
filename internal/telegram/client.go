// Package telegram mirrors the existing conversation to one paired private chat.
// It owns transport and presentation only; the resident Bot remains unchanged.
package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	tg "github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
)

const maxInputBytes = 8 << 20 // Accepted by both current backend adapters.
const maxOutputBytes = 50 << 20

type client interface {
	Me(context.Context) (*tg.BotFullInfo, error)
	Webhook(context.Context) (bool, error)
	TakeOver(context.Context) error
	Updates(context.Context, int) ([]tg.Update, error)
	Send(context.Context, int64, outgoingText, *tg.InlineKeyboardMarkup) (int, error)
	Edit(context.Context, int64, int, outgoingText, *tg.InlineKeyboardMarkup) error
	EditMarkup(context.Context, int64, int, *tg.InlineKeyboardMarkup) error
	Document(context.Context, int64, string) error
	Download(context.Context, string, string) error
	Answer(context.Context, string, string) error
	ChatAction(context.Context, int64) error
	Commands(context.Context) error
}

// outgoingText keeps display entities in the Telegram adapter. Its Text is the
// exact visible text; entity offsets and lengths use UTF-16 code units.
type outgoingText struct {
	Text     string
	Entities []tg.MessageEntity
	Markdown string // Assistant-only rich content; Text remains the original visible source.
}

func plainText(text string) outgoingText { return outgoingText{Text: text} }

type transportError struct {
	issue          string
	code, retry    int
	category       string
	detail         string // Locally classified Bot API description; never the raw text.
	formatRejected bool
}

func (e *transportError) Error() string { return e.issue }
func safeError(err error) error         { return safeMethodError("", err) }

// Only an explicit Bot API rejection can authorize another send format. In
// particular, an HTTP/JSON/transport failure without a Bot API error remains
// unknown even if its text happens to mention a method or markup.
func safeMethodError(method string, err error) error {
	if err == nil {
		return nil
	}
	var prior *transportError
	if errors.As(err, &prior) {
		return prior
	}
	var e *telegoapi.Error
	if errors.As(err, &e) {
		if e.ErrorCode == 0 {
			return &transportError{issue: "network", category: "unknown"}
		}
		issue := "telegram_error"
		category := "api_rejected"
		description := strings.ToLower(strings.TrimSpace(e.Description))
		if e.ErrorCode == 400 && strings.Contains(description, "message is not modified") {
			issue = "unchanged"
			category = "unchanged"
		}
		switch e.ErrorCode {
		case 401:
			issue = "invalid_token"
			category = "authentication"
		case 403:
			issue = "blocked"
			category = "forbidden"
		case 409:
			issue = "occupied"
			category = "conflict"
		case 429:
			issue = "rate_limited"
			category = "rate_limited"
		}
		retry := 0
		if e.Parameters != nil {
			retry = e.Parameters.RetryAfter
		}
		formatRejected := false
		if issue != "unchanged" && method != "" && (e.ErrorCode == 400 && (contentFormatRejection(description) || richParseRejection(method, description) || richMethodUnsupported(method, description)) ||
			e.ErrorCode == 404 && richMethodUnsupported(method, description)) {
			formatRejected, category = true, "format_rejected"
		}
		detail := ""
		if e.ErrorCode == 400 && category == "api_rejected" {
			detail = safeDescriptionClass(e.Description)
		}
		return &transportError{issue: issue, code: e.ErrorCode, retry: retry, category: category, detail: detail, formatRejected: formatRejected}
	}
	return &transportError{issue: "network", code: 0, category: "unknown"}
}

// A Bot API description can contain untrusted content. Keep only a bounded
// locally generated class, so a live rejection can be diagnosed without ever
// logging the description, request body, chat or credential.
func safeDescriptionClass(description string) string {
	description = strings.TrimSpace(description)
	if len(description) >= len("bad request:") && strings.EqualFold(description[:len("bad request:")], "bad request:") {
		description = strings.TrimSpace(description[len("bad request:"):])
	}
	if description != "" && len(description) <= 64 {
		code := true
		for _, r := range description {
			if r != '_' && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
				code = false
				break
			}
		}
		if code {
			return "telegram_code"
		}
	}
	description = strings.ToLower(description)
	switch {
	case strings.Contains(description, "method") && (strings.Contains(description, "unsupported") || strings.Contains(description, "not supported") || strings.Contains(description, "not available")):
		return "method_unsupported"
	case strings.Contains(description, "unsupported") || strings.Contains(description, "not supported") || strings.Contains(description, "not available"):
		return "unsupported"
	case strings.Contains(description, "empty"):
		return "empty"
	case strings.Contains(description, "parse"):
		return "parse"
	case strings.Contains(description, "invalid"):
		return "invalid"
	case strings.Contains(description, "not found"):
		return "not_found"
	case strings.Contains(description, "too long"):
		return "too_long"
	default:
		return "other"
	}
}

func contentFormatRejection(description string) bool {
	for _, marker := range []string{
		"parse entities", "parse_mode", "parse mode", "html", "can't find end of the entity",
	} {
		if strings.Contains(description, marker) {
			return true
		}
	}
	return false
}
func richParseRejection(method, description string) bool {
	return (method == "sendRichMessage" || method == "editMessageText") && strings.Contains(description, "parse rich message")
}
func richMethodUnsupported(method, description string) bool {
	return method == "sendRichMessage" && strings.Contains(description, "method") &&
		(strings.Contains(description, "not found") || strings.Contains(description, "unsupported") || strings.Contains(description, "not supported") || strings.Contains(description, "not available"))
}
func issueOf(err error) string {
	var e *transportError
	if errors.As(err, &e) {
		return e.issue
	}
	return "storage"
}

type sdkClient struct {
	bot  *tg.Bot
	http *http.Client
}

func newClient(token string) (client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = systemProxy
	h := &http.Client{Timeout: 40 * time.Second, Transport: transport}
	bot, err := tg.NewBot(token, tg.WithHTTPClient(h), tg.WithDiscardLogger())
	if err != nil {
		return nil, &transportError{issue: "invalid_token"}
	}
	return &sdkClient{bot, h}, nil
}
func (s *sdkClient) Me(ctx context.Context) (*tg.BotFullInfo, error) {
	v, e := s.bot.GetMe(ctx)
	return v, safeError(e)
}
func (s *sdkClient) Webhook(ctx context.Context) (bool, error) {
	v, e := s.bot.GetWebhookInfo(ctx)
	if e != nil {
		return false, safeError(e)
	}
	return v.URL != "", nil
}
func (s *sdkClient) TakeOver(ctx context.Context) error {
	return safeError(s.bot.DeleteWebhook(ctx, &tg.DeleteWebhookParams{DropPendingUpdates: true}))
}
func (s *sdkClient) Updates(ctx context.Context, offset int) ([]tg.Update, error) {
	v, e := s.bot.GetUpdates(ctx, &tg.GetUpdatesParams{Offset: offset, Timeout: 25, AllowedUpdates: []string{"message", "callback_query"}})
	return v, safeError(e)
}
func (s *sdkClient) Send(ctx context.Context, chat int64, message outgoingText, keys *tg.InlineKeyboardMarkup) (int, error) {
	if err := checkReplyDestination(ctx); err != nil {
		return 0, err
	}
	if message.Markdown != "" {
		if hasRawHTML(message.Markdown) {
			return s.sendFormatted(ctx, chat, message, keys)
		}
		p := &tg.SendRichMessageParams{ChatID: tg.ChatID{ID: chat}, RichMessage: tg.InputRichMessage{Markdown: richMarkdown(message.Markdown)}}
		if keys != nil {
			p.ReplyMarkup = keys
		}
		v, e := s.bot.SendRichMessage(ctx, p)
		err := safeMethodError("sendRichMessage", e)
		reportDeliveryAttempt(ctx, "sendRichMessage", "rich", err, false)
		if err == nil {
			return v.MessageID, nil
		}
		if !isFormatRejection(err) {
			return 0, err
		}
		return s.sendFormatted(ctx, chat, message, keys)
	}
	p := &tg.SendMessageParams{ChatID: tg.ChatID{ID: chat}, Text: message.Text, Entities: message.Entities}
	if keys != nil {
		p.ReplyMarkup = keys
	}
	v, e := s.bot.SendMessage(ctx, p)
	err := safeMethodError("sendMessage", e)
	reportDeliveryAttempt(ctx, "sendMessage", "plain", err, false)
	if err != nil {
		return 0, err
	}
	return v.MessageID, nil
}
func (s *sdkClient) Edit(ctx context.Context, chat int64, id int, message outgoingText, keys *tg.InlineKeyboardMarkup) error {
	if err := checkReplyDestination(ctx); err != nil {
		return err
	}
	if message.Markdown != "" {
		if hasRawHTML(message.Markdown) {
			return s.editFormatted(ctx, chat, id, message, keys)
		}
		p := &tg.EditMessageTextParams{ChatID: tg.ChatID{ID: chat}, MessageID: id, RichMessage: &tg.InputRichMessage{Markdown: richMarkdown(message.Markdown)}}
		if keys != nil {
			p.ReplyMarkup = keys
		}
		_, e := s.bot.EditMessageText(ctx, p)
		err := safeMethodError("editMessageText", e)
		reportDeliveryAttempt(ctx, "editMessageText", "rich", err, false)
		if err == nil || issueOf(err) == "unchanged" {
			return nil
		}
		if !isFormatRejection(err) {
			return err
		}
		return s.editFormatted(ctx, chat, id, message, keys)
	}
	p := &tg.EditMessageTextParams{ChatID: tg.ChatID{ID: chat}, MessageID: id, Text: message.Text, Entities: message.Entities}
	if keys != nil {
		p.ReplyMarkup = keys
	}
	_, e := s.bot.EditMessageText(ctx, p)
	err := safeMethodError("editMessageText", e)
	reportDeliveryAttempt(ctx, "editMessageText", "plain", err, false)
	if err != nil && issueOf(err) == "unchanged" {
		return nil
	}
	return err
}
func (s *sdkClient) EditMarkup(ctx context.Context, chat int64, id int, keys *tg.InlineKeyboardMarkup) error {
	if err := checkReplyDestination(ctx); err != nil {
		return err
	}
	_, e := s.bot.EditMessageReplyMarkup(ctx, &tg.EditMessageReplyMarkupParams{ChatID: tg.ChatID{ID: chat}, MessageID: id, ReplyMarkup: keys})
	err := safeMethodError("editMessageReplyMarkup", e)
	reportDeliveryAttempt(ctx, "editMessageReplyMarkup", "markup", err, false)
	if err != nil && issueOf(err) == "unchanged" {
		return nil
	}
	return err
}
func (s *sdkClient) Document(ctx context.Context, chat int64, path string) error {
	f, e := os.Open(path)
	if e != nil {
		return errors.New("file_unavailable")
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > maxOutputBytes {
		return errors.New("file_too_large")
	}
	if err := checkReplyDestination(ctx); err != nil {
		return err
	}
	_, e = s.bot.SendDocument(ctx, &tg.SendDocumentParams{ChatID: tg.ChatID{ID: chat}, Document: tg.InputFile{File: f}})
	return safeError(e)
}
func (s *sdkClient) Download(ctx context.Context, id, path string) error {
	v, e := s.bot.GetFile(ctx, &tg.GetFileParams{FileID: id})
	if e != nil {
		return safeError(e)
	}
	if v.FileSize > maxInputBytes || v.FilePath == "" {
		return errors.New("file_too_large")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, s.bot.FileDownloadURL(v.FilePath), nil)
	if e != nil {
		return errors.New("download_failed")
	}
	res, e := s.http.Do(req)
	if e != nil {
		return safeError(e)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("download_failed")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return errors.New("storage")
	}
	n, e := io.Copy(f, io.LimitReader(res.Body, maxInputBytes+1))
	closeErr := f.Close()
	if e != nil || closeErr != nil || n > maxInputBytes {
		os.Remove(path)
		return errors.New("download_failed")
	}
	return nil
}
func (s *sdkClient) Answer(ctx context.Context, id, text string) error {
	return safeError(s.bot.AnswerCallbackQuery(ctx, &tg.AnswerCallbackQueryParams{CallbackQueryID: id, Text: text}))
}
func (s *sdkClient) ChatAction(ctx context.Context, chat int64) error {
	return safeError(s.bot.SendChatAction(ctx, &tg.SendChatActionParams{ChatID: tg.ChatID{ID: chat}, Action: tg.ChatActionTyping}))
}
func (s *sdkClient) Commands(ctx context.Context) error {
	return safeError(s.bot.SetMyCommands(ctx, &tg.SetMyCommandsParams{Commands: []tg.BotCommand{
		{Command: "r", Description: "Receive new replies here / 接回后续消息"},
		{Command: "status", Description: "Check status / 查看状态"},
		{Command: "model", Description: "Choose Bot model / 选择主 Bot 模型"},
		{Command: "stop", Description: "Stop current work / 停止当前工作"},
		{Command: "help", Description: "Quick help / 简明帮助"},
	}}))
}
