package telegram

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net/url"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/mymmrac/telego"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	tableast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var telegramMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(gmhtml.WithXHTML(), renderer.WithNodeRenderers(util.Prioritized(literalHTMLRenderer{}, 500))),
)

// Goldmark drops raw HTML by default. Preserve it as literal text so the
// Telegram HTML adapter cannot silently remove model content such as <tag>.
type literalHTMLRenderer struct{}

func (literalHTMLRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindRawHTML, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			segments := node.(*ast.RawHTML).Segments
			for i := 0; i < segments.Len(); i++ {
				segment := segments.At(i)
				_, _ = w.WriteString(html.EscapeString(string(segment.Value(source))))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	reg.Register(ast.KindHTMLBlock, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		block := node.(*ast.HTMLBlock)
		if entering {
			lines := block.Lines()
			for i := 0; i < lines.Len(); i++ {
				segment := lines.At(i)
				_, _ = w.WriteString(html.EscapeString(string(segment.Value(source))))
			}
		} else if block.HasClosure() {
			_, _ = w.WriteString(html.EscapeString(string(block.ClosureLine.Value(source))))
		}
		return ast.WalkContinue, nil
	})
}

// Split on lines so links and table rows stay intact. Reopen fenced code in
// the next rich chunk; Text always retains the exact original source portion.
func assistantMessages(body string) []outgoingText {
	if body == "" {
		return nil
	}
	if utf16Length(body) <= 4000 {
		return []outgoingText{{Text: body, Markdown: body}}
	}
	const limit = 4000
	var result []outgoingText
	var raw, formatted strings.Builder
	fenceOpen, fenceClose := "", ""
	tableHeader, tableDivider, tableUntil := "", "", -1
	tableLines := markdownTableLines(body)
	flush := func() {
		if raw.Len() == 0 {
			return
		}
		markdown := formatted.String()
		if fenceClose != "" {
			markdown += "\n" + fenceClose + "\n"
		}
		result = append(result, outgoingText{Text: raw.String(), Markdown: markdown})
		raw.Reset()
		formatted.Reset()
		if fenceOpen != "" {
			formatted.WriteString(fenceOpen + "\n")
		}
	}
	lines := strings.SplitAfter(body, "\n")
	offset := 0
	for i, line := range lines {
		header, inTable := tableLines[offset]
		offset += len(line)
		if line == "" {
			continue
		}

		if header {
			tableHeader, tableDivider, tableUntil = line, lines[i+1], i+1
		} else if !inTable && i > tableUntil && tableUntil >= 0 {
			tableHeader, tableDivider, tableUntil = "", "", -1
		}
		lineUnits := len(utf16.Encode([]rune(line)))
		if lineUnits > limit-64 {
			flush()
			for _, part := range splitTextLimit(line, limit) {
				result = append(result, plainText(part))
			}
			continue
		}
		reserve := len(fenceClose) + 4
		if i == tableUntil-1 {
			// A header and its delimiter start the table together.
			reserve += utf16Length(tableDivider)
		}
		if raw.Len() > 0 && utf16Length(formatted.String())+lineUnits+reserve > limit {
			flush()
			if tableUntil >= 0 && i > tableUntil && utf16Length(tableHeader+tableDivider)+lineUnits+reserve <= limit {
				formatted.WriteString(tableHeader)
				formatted.WriteString(tableDivider)
			}
		}
		raw.WriteString(line)
		formatted.WriteString(line)
		marker := strings.TrimLeft(line, " ")
		if len(line)-len(marker) <= 3 && len(marker) >= 3 && (marker[0] == '`' || marker[0] == '~') {
			n := 0
			for n < len(marker) && marker[n] == marker[0] {
				n++
			}
			if n >= 3 {
				if fenceClose == "" {
					fenceOpen = strings.TrimRight(line, "\r\n")
					fenceClose = strings.Repeat(string(marker[0]), n)
				} else if marker[0] == fenceClose[0] && n >= len(fenceClose) {
					fenceOpen, fenceClose = "", ""
				}
			}
		}
	}
	flush()
	return result
}

// A generated short-reference card is UI text, not Markdown. Keep its option
// lines and copyable command intact on Telegram's rich-message transport.
func assistantOutboundMessages(body string) []outgoingText {
	if !asyncQuestionCard(body) {
		return assistantMessages(body)
	}
	var messages []outgoingText
	for _, part := range splitText(body) {
		messages = append(messages, plainText(part))
	}
	return messages
}

// Task titles are literal UI text. Reuse the existing chunks and UTF-16 entity
// contract without interpreting Markdown or adding visible formatting markers.
func taskOutboundMessages(body, title string) []outgoingText {
	messages := assistantOutboundMessages(body)
	start, offset := strings.Index(body, title), 0
	for i := range messages {
		part := &messages[i]
		part.Markdown = ""
		if title != "" && start >= 0 {
			from, to := max(start, offset), min(start+len(title), offset+len(part.Text))
			if from < to {
				part.Entities = []telego.MessageEntity{{Type: telego.EntityTypeUnderline, Offset: utf16Length(body[offset:from]), Length: utf16Length(body[from:to])}}
			}
		}
		offset += len(part.Text)
	}
	return messages
}

func asyncQuestionCard(body string) bool {
	if !strings.HasPrefix(body, "[Q") {
		return false
	}
	line, _, ok := strings.Cut(body, "\n")
	if !ok {
		return false
	}
	number, title, ok := strings.Cut(strings.TrimPrefix(line, "[Q"), "] ")
	if !ok || number == "" || title == "" {
		return false
	}
	for _, r := range number {
		if r < '0' || r > '9' && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return strings.Contains(body, "\n提示：发送 /answer ") || strings.Contains(body, "\n回答请输入") || strings.Contains(body, "\n回答已提交。") || strings.Contains(body, "\n回答投递结果待核对")
}

// Use the same grammar as the HTML adapter. Table rows can lack a pipe,
// and an aligned single-column delimiter can as well. In the returned map,
// a true value identifies a header and a false value identifies a data row.
func markdownTableLines(body string) map[int]bool {
	result := make(map[int]bool)
	doc := telegramMarkdown.Parser().Parse(text.NewReader([]byte(body)))
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		table, ok := node.(*tableast.Table)
		if !ok {
			continue
		}
		header := table.FirstChild()
		lineStart := strings.LastIndexByte(body[:header.Pos()], '\n') + 1
		result[lineStart] = true
		for row := header.NextSibling(); row != nil; row = row.NextSibling() {
			lineStart = strings.LastIndexByte(body[:row.Pos()], '\n') + 1
			result[lineStart] = false
		}
	}
	return result
}

func isFormatRejection(err error) bool {
	var transport *transportError
	return errors.As(err, &transport) && transport.formatRejected
}

// Rich Markdown accepts raw HTML and may consume literal model text such as
// <tag>. Use the escaped HTML adapter for those messages instead.
func hasRawHTML(markdown string) bool {
	doc := telegramMarkdown.Parser().Parse(text.NewReader([]byte(markdown)))
	found := false
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && (node.Kind() == ast.KindRawHTML || node.Kind() == ast.KindHTMLBlock) {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

// Telegram's Rich Markdown treats some paragraph-leading hashes as headings
// even when CommonMark does not (for example, "#147"). Escape only hashes
// that Goldmark parsed as paragraph text. The original source remains intact
// for delivery digests and the HTML/plain fallback paths.
func richMarkdown(markdown string) string {
	source := []byte(markdown)
	doc := telegramMarkdown.Parser().Parse(text.NewReader(source))
	var offsets []int
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || (node.Kind() != ast.KindParagraph && node.Kind() != ast.KindTextBlock) {
			return ast.WalkContinue, nil
		}
		lines := node.Lines()
		for i := 0; i < lines.Len(); i++ {
			segment := lines.At(i)
			if segment.Start < segment.Stop && source[segment.Start] == '#' {
				offsets = append(offsets, segment.Start)
			}
		}
		return ast.WalkContinue, nil
	})
	if len(offsets) == 0 {
		return markdown
	}
	sort.Ints(offsets)
	// Paragraph source lines also contain inline code. A hash inside a
	// multiline CodeSpan is literal code, so only escape offsets represented
	// by ordinary inline Text nodes.
	plain := make(map[int]bool, len(offsets))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || node.Kind() != ast.KindText {
			return ast.WalkContinue, nil
		}
		for parent := node.Parent(); parent != nil; parent = parent.Parent() {
			if parent.Kind() == ast.KindCodeSpan {
				return ast.WalkContinue, nil
			}
		}
		segment := node.(*ast.Text).Segment
		for i := sort.SearchInts(offsets, segment.Start); i < len(offsets) && offsets[i] < segment.Stop; i++ {
			plain[offsets[i]] = true
		}
		return ast.WalkContinue, nil
	})
	var out strings.Builder
	out.Grow(len(markdown) + len(plain))
	from := 0
	for _, at := range offsets {
		if at < from || !plain[at] {
			continue
		}
		out.WriteString(markdown[from:at])
		out.WriteString(`\`)
		from = at
	}
	out.WriteString(markdown[from:])
	return out.String()
}

// Telegram's legacy HTML mode accepts a small subset of HTML. Render CommonMark
// with GFM first, then allow only Bot API tags. Text and link attributes are
// escaped independently; raw HTML in the model response is never trusted.
func telegramHTML(markdown string) string {
	var rendered bytes.Buffer
	if telegramMarkdown.Convert([]byte(markdown), &rendered) != nil {
		return ""
	}
	z := xml.NewDecoder(&rendered)
	z.Strict = false
	var out strings.Builder
	inTable, cellCount := false, 0
	linkOpen := false
	for {
		value, err := z.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ""
		}
		switch tok := value.(type) {
		case xml.CharData:
			content := string(tok)
			if inTable {
				content = strings.TrimSpace(content)
			}
			out.WriteString(html.EscapeString(content))
		case xml.StartElement:
			switch tok.Name.Local {
			case "table":
				inTable = true
				out.WriteString("<pre>")
			case "tr":
				cellCount = 0
			case "td", "th":
				if cellCount > 0 {
					out.WriteString(" | ")
				}
				cellCount++
			case "h1", "h2", "h3", "h4", "h5", "h6", "strong", "b":
				if !inTable {
					out.WriteString("<b>")
				}
			case "em", "i":
				if !inTable {
					out.WriteString("<i>")
				}
			case "del", "s":
				if !inTable {
					out.WriteString("<s>")
				}
			case "code":
				if !inTable {
					out.WriteString("<code>")
				}
			case "pre":
				if !inTable {
					out.WriteString("<pre>")
				}
			case "blockquote":
				if !inTable {
					out.WriteString("<blockquote>")
				}
			case "li":
				out.WriteString("• ")
			case "a":
				if inTable {
					break
				}
				for _, a := range tok.Attr {
					if a.Name.Local != "href" {
						continue
					}
					u, err := url.Parse(a.Value)
					if err == nil && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "tg") {
						out.WriteString("<a href=\"")
						out.WriteString(html.EscapeString(a.Value))
						out.WriteString("\">")
						linkOpen = true
					}
				}
			case "br":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			switch tok.Name.Local {
			case "table":
				out.WriteString("</pre>\n")
				inTable = false
			case "tr":
				out.WriteByte('\n')
			case "h1", "h2", "h3", "h4", "h5", "h6":
				if !inTable {
					out.WriteString("</b>\n")
				}
			case "strong", "b":
				if !inTable {
					out.WriteString("</b>")
				}
			case "em", "i":
				if !inTable {
					out.WriteString("</i>")
				}
			case "del", "s":
				if !inTable {
					out.WriteString("</s>")
				}
			case "code":
				if !inTable {
					out.WriteString("</code>")
				}
			case "pre":
				if !inTable {
					out.WriteString("</pre>\n")
				}
			case "blockquote":
				if !inTable {
					out.WriteString("</blockquote>\n")
				}
			case "p", "li":
				out.WriteByte('\n')
			case "a":
				if linkOpen {
					out.WriteString("</a>")
					linkOpen = false
				}
			}
		}
	}
	return strings.TrimSpace(out.String())
}

func (s *sdkClient) sendFormatted(ctx context.Context, chat int64, message outgoingText, keys *telego.InlineKeyboardMarkup) (int, error) {
	if formatted := telegramHTML(message.Markdown); formatted != "" {
		params := &telego.SendMessageParams{ChatID: telego.ChatID{ID: chat}, Text: formatted, ParseMode: "HTML"}
		if keys != nil {
			params.ReplyMarkup = keys
		}
		if err := checkReplyDestination(ctx); err != nil {
			return 0, err
		}
		v, err := s.bot.SendMessage(ctx, params)
		safe := safeMethodError("sendMessage", err)
		reportDeliveryAttempt(ctx, "sendMessage", "html", safe, false)
		if safe == nil {
			return v.MessageID, nil
		}
		if !isFormatRejection(safe) {
			return 0, safe
		}
	}
	params := &telego.SendMessageParams{ChatID: telego.ChatID{ID: chat}, Text: message.Text}
	if keys != nil {
		params.ReplyMarkup = keys
	}
	if err := checkReplyDestination(ctx); err != nil {
		return 0, err
	}
	v, err := s.bot.SendMessage(ctx, params)
	safe := safeMethodError("sendMessage", err)
	reportDeliveryAttempt(ctx, "sendMessage", "plain", safe, true)
	if safe != nil {
		return 0, safe
	}
	return v.MessageID, nil
}

func (s *sdkClient) editFormatted(ctx context.Context, chat int64, id int, message outgoingText, keys *telego.InlineKeyboardMarkup) error {
	if formatted := telegramHTML(message.Markdown); formatted != "" {
		params := &telego.EditMessageTextParams{ChatID: telego.ChatID{ID: chat}, MessageID: id, Text: formatted, ParseMode: "HTML"}
		if keys != nil {
			params.ReplyMarkup = keys
		}
		if err := checkReplyDestination(ctx); err != nil {
			return err
		}
		_, err := s.bot.EditMessageText(ctx, params)
		safe := safeMethodError("editMessageText", err)
		reportDeliveryAttempt(ctx, "editMessageText", "html", safe, false)
		if safe == nil || issueOf(safe) == "unchanged" {
			return nil
		}
		if !isFormatRejection(safe) {
			return safe
		}
	}
	params := &telego.EditMessageTextParams{ChatID: telego.ChatID{ID: chat}, MessageID: id, Text: message.Text}
	if keys != nil {
		params.ReplyMarkup = keys
	}
	if err := checkReplyDestination(ctx); err != nil {
		return err
	}
	_, err := s.bot.EditMessageText(ctx, params)
	safe := safeMethodError("editMessageText", err)
	reportDeliveryAttempt(ctx, "editMessageText", "plain", safe, true)
	if issueOf(safe) == "unchanged" {
		return nil
	}
	return safe
}
