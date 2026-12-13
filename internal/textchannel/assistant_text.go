package textchannel

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const assistantPreviewTag = "<a2ui>"

var (
	assistantPreviewKind = ast.NewNodeKind("AssistantDesktopPreview")
	markdownAfterPreview = regexp.MustCompile("^(?:#{1,6}[ \t]|[-+*][ \t]|[0-9]+[.)][ \t]|\\[[^\\]]+\\](?:\\(|:)|>|\x60{3}|~{3})")
	assistantMarkdown    = newAssistantMarkdownParser()
)

// IsCardArtifact also identifies older exports that predate the typed flag.
// Only a typed, owned artifact can be read as a card.
func IsCardArtifact(file api.Artifact) bool {
	return file.A2UI || cardDestination(file.Name)
}

// IsCardTool identifies a tool item whose published artifacts include a card.
func IsCardTool(item api.Item) bool {
	return item.Kind == "tool" && slices.ContainsFunc(item.Artifacts, IsCardArtifact)
}

func cardDestination(destination string) bool {
	name, _, _ := strings.Cut(markdownfile.Decode(destination), "#")
	name, _, _ = strings.Cut(name, "?")
	return strings.EqualFold(path.Ext(name), ".a2ui")
}

func newAssistantMarkdownParser() parser.Parser {
	inlines := parser.DefaultInlineParsers()
	for i, entry := range inlines {
		if entry.Value == parser.NewLinkParser() {
			inlines[i].Value = replyLinkParser{parser.NewLinkParser()}
		}
	}
	return parser.NewParser(
		parser.WithBlockParsers(append(parser.DefaultBlockParsers(), util.Prioritized(previewParser{}, 850))...),
		parser.WithInlineParsers(inlines...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
}

// Goldmark tracks the link start. Record its original closing label and end
// while the Markdown parser still owns the reader. This leaves code examples,
// fenced blocks and escaped syntax untouched.
type replyLinkParser struct{ parser.InlineParser }
type replyLinkRange struct{ labelEnd, stop int }

func (p replyLinkParser) Parse(parent ast.Node, reader text.Reader, ctx parser.Context) ast.Node {
	_, before := reader.Position()
	node := p.InlineParser.Parse(parent, reader, ctx)
	switch node.(type) {
	case *ast.Link, *ast.Image:
		_, after := reader.Position()
		node.SetAttributeString("reply-link-range", replyLinkRange{before.Start, after.Start})
	}
	return node
}

func (p replyLinkParser) CloseBlock(parent ast.Node, reader text.Reader, ctx parser.Context) {
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, reader, ctx)
}

// NeedsCardProjection identifies replies that must be normalized before delivery.
func NeedsCardProjection(item api.Item) bool {
	return strings.Contains(item.Text, "<a2") || strings.Contains(strings.ToLower(item.Text), "a2ui") ||
		slices.ContainsFunc(item.Artifacts, IsCardArtifact) ||
		slices.ContainsFunc(item.Links, func(link api.ChatLink) bool { return IsCardArtifact(link.File) })
}

// ProjectReply preserves Markdown block ownership and the order of inline and
// published cards. Ordinary file delivery still uses the caller's own ledger.
func (p *CardProjector) ProjectReply(item api.Item, resolve func(string) (string, error), chinese bool) string {
	return p.ProjectReplyContext(context.Background(), item, resolve, chinese, ProjectionProgress{}).Body
}

// ProjectionProgress belongs to one exact reply and locale. Cards retain the
// completed blocks so a later observation can resume in the original order.
type ProjectionProgress struct {
	Cards       []string `json:"cards,omitempty"`
	HasFallback bool     `json:"hasFallback,omitempty"`
	// HasRenderedCard retains successful renders across in-memory observations.
	HasRenderedCard bool `json:"-"`
}

// ReplyProjection reports the result of the renderer. HasFallback records a
// card that actually failed or was unavailable. Quoted text and the intentional
// card-count omission do not change that flag. Progress includes the card
// blocks emitted by a completed projection.
type ReplyProjection struct {
	Body        string
	Complete    bool
	HasFallback bool
	Progress    ProjectionProgress
}

func usesChatCardSource(item api.Item) bool {
	return item.ChatText != "" && slices.ContainsFunc(item.Links, func(link api.ChatLink) bool {
		return IsCardArtifact(link.File)
	})
}

// CardProjectionSource keeps only what ProjectReplyContext uses. A reply with
// an owned card link needs one Markdown representation and its link bindings.
func CardProjectionSource(item api.Item) api.Item {
	source := api.Item{Kind: item.Kind, Status: item.Status}
	useChatText := item.Kind == "assistant" && usesChatCardSource(item)
	if item.Kind == "assistant" {
		if useChatText {
			source.ChatText = item.ChatText
		} else {
			source.Text = item.Text
		}
		for _, link := range item.Links {
			if useChatText || IsCardArtifact(link.File) {
				source.Links = append(source.Links, api.ChatLink{Destination: link.Destination, File: link.File})
			}
		}
	}
	for _, file := range item.Artifacts {
		if IsCardArtifact(file) {
			source.Artifacts = append(source.Artifacts, file)
		}
	}
	return source
}

// ProjectReplyContext resumes this exact reply's completed cards. Cancellation
// returns progress and no deliverable body.
func (p *CardProjector) ProjectReplyContext(ctx context.Context, item api.Item, resolve func(string) (string, error), chinese bool, progress ProjectionProgress) ReplyProjection {
	cards := replyCards{ctx: ctx, projector: p, resolve: resolve, chinese: chinese, progress: progress, limit: replyCardLimit}
	return cards.projectReply(item)
}

// ProjectLegacyReplyContext reconstructs the six-card body for receipt matching.
// If cards were omitted, ProjectReplyContext can resume from the returned progress.
func (p *CardProjector) ProjectLegacyReplyContext(ctx context.Context, item api.Item, resolve func(string) (string, error), chinese bool, progress ProjectionProgress) (ReplyProjection, bool) {
	cards := replyCards{ctx: ctx, projector: p, resolve: resolve, chinese: chinese, progress: progress, limit: legacyReplyCardLimit}
	result := cards.projectReply(item)
	return result, cards.count > cards.limit
}

func (cards *replyCards) projectReply(item api.Item) ReplyProjection {
	ctx := cards.ctx
	if ctx.Err() != nil {
		return ReplyProjection{Progress: cards.progress, HasFallback: cards.progress.HasFallback}
	}
	if item.Kind != "assistant" && item.Kind != "tool" {
		return ReplyProjection{Body: item.Text, Complete: true}
	}
	cards.progress.Cards = slices.Clone(cards.progress.Cards)
	receiving := item.Status == "inProgress"
	body := ""
	if item.Kind == "assistant" {
		links := make(map[string]api.Artifact, len(item.Links))
		useChatText := usesChatCardSource(item)
		for _, link := range item.Links {
			if useChatText || IsCardArtifact(link.File) {
				links[markdownfile.Decode(link.Destination)] = link.File
			}
		}
		source := item.Text
		if useChatText {
			source = item.ChatText
		}
		body = cards.projectReplyBody(source, links, receiving)
	}
	if !receiving {
		for _, file := range item.Artifacts {
			if ctx.Err() != nil {
				break
			}
			if IsCardArtifact(file) {
				if card := cards.file(file); card != "" {
					if body != "" {
						body = strings.TrimRight(body, "\r\n") + "\n\n"
					}
					body += card
				}
			}
		}
	}
	if ctx.Err() != nil {
		return ReplyProjection{Progress: cards.progress, HasFallback: cards.progress.HasFallback}
	}
	return ReplyProjection{Body: body, Complete: true, HasFallback: cards.progress.HasFallback, Progress: cards.progress}
}

// Static channels share one delivery budget across inline and owned file cards.
const (
	replyCardLimit       = 12
	legacyReplyCardLimit = 6
)

type replyCards struct {
	ctx       context.Context
	progress  ProjectionProgress
	projector *CardProjector
	resolve   func(string) (string, error)
	chinese   bool
	limit     int
	count     int
	rendered  map[string]bool
}

func (r *replyCards) appendCard(render func() string) string {
	if r.ctx.Err() != nil {
		return ""
	}
	r.count++
	if r.count <= r.limit {
		if r.count <= len(r.progress.Cards) {
			return r.progress.Cards[r.count-1]
		}
		value := render()
		if r.ctx.Err() != nil {
			return ""
		}
		card := cardMarkdown(value, r.chinese)
		r.progress.Cards = append(r.progress.Cards, card)
		r.progress.HasFallback = r.progress.HasFallback || value == ""
		r.progress.HasRenderedCard = r.progress.HasRenderedCard || value != ""
		return card
	}
	if r.count != r.limit+1 {
		return ""
	}
	if r.limit == legacyReplyCardLimit {
		if r.chinese {
			return "**卡片** · 其余卡片已省略"
		}
		return "**Card** · Additional cards omitted"
	}
	if r.chinese {
		return fmt.Sprintf("**卡片** · 每条回复最多显示 %d 张卡片，其余卡片已省略。", r.limit)
	}
	return fmt.Sprintf("**Card** · Only the first %d cards are shown in each reply. Additional cards omitted.", r.limit)
}

func (r *replyCards) file(file api.Artifact) string {
	if file.ID != "" && r.rendered[file.ID] {
		return ""
	}
	// The first replacement still owns this artifact when replaying completed
	// cards after a bounded observation. Omitted cards never advance ownership.
	if file.ID != "" && r.count < r.limit {
		if r.rendered == nil {
			r.rendered = make(map[string]bool)
		}
		r.rendered[file.ID] = true
	}
	return r.appendCard(func() string {
		if !file.A2UI {
			return ""
		}
		return r.projector.projectFile(r.ctx, file.ID, r.resolve, r.chinese)
	})
}

func cardMarkdown(body string, chinese bool) string {
	if chinese {
		if body == "" {
			return "**卡片** · 暂无法显示"
		}
		return "**卡片**\n\n" + body
	}
	if body == "" {
		return "**Card** · Unavailable"
	}
	return "**Card**\n\n" + body
}

func (r *replyCards) projectReplyBody(source string, links map[string]api.Artifact, receiving bool) string {
	if !strings.Contains(source, "<a2") && !strings.Contains(strings.ToLower(source), "a2ui") && len(links) == 0 {
		return source
	}
	input := []byte(source)
	// Goldmark handles CRLF as-is; normalize lone CR without moving offsets.
	for i, b := range input {
		if b == '\r' && (i+1 == len(input) || input[i+1] != '\n') {
			input[i] = '\n'
		}
	}
	root := assistantMarkdown.Parse(text.NewReader(input))
	var prose strings.Builder
	end := 0
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if r.ctx.Err() != nil {
			return ast.WalkStop, nil
		}
		if !entering {
			return ast.WalkContinue, nil
		}
		if block, ok := node.(*previewBlock); ok {
			prose.WriteString(source[end:block.start])
			if block.close >= 0 || !receiving {
				prose.WriteString(r.appendCard(func() string {
					if block.close < 0 {
						return ""
					}
					value, _ := r.projector.projectCard(r.ctx, strings.TrimSpace(source[block.body:block.close]), r.chinese)
					return value
				}))
				if block.end < len(source) && source[block.end] != '\r' && source[block.end] != '\n' {
					prose.WriteString("\n\n")
				}
			}
			end = block.end
			return ast.WalkSkipChildren, nil
		}
		if definition, ok := node.(*ast.LinkReferenceDefinition); ok {
			destination, _ := markdownfile.LinkTarget(definition.Destination)
			if _, bound := links[markdownfile.Decode(destination)]; bound || cardDestination(destination) {
				lines := definition.Lines()
				start, stop := lines.At(0).Start, lines.At(lines.Len()-1).Stop
				if start >= end && stop <= len(source) {
					prose.WriteString(source[end:start])
					end = stop
				}
			}
			return ast.WalkSkipChildren, nil
		}
		var target []byte
		switch link := node.(type) {
		case *ast.Link:
			target = link.Destination
		case *ast.Image:
			target = link.Destination
		default:
			return ast.WalkContinue, nil
		}
		destination, _ := markdownfile.LinkTarget(target)
		file, bound := links[markdownfile.Decode(destination)]
		card := IsCardArtifact(file) || cardDestination(destination)
		if !card && !bound {
			return ast.WalkContinue, nil
		}
		at, ok := node.AttributeString("reply-link-range")
		if !ok {
			return ast.WalkContinue, nil
		}
		link := at.(replyLinkRange)
		start := node.Pos()
		if start < end || link.stop <= start || link.stop > len(source) {
			return ast.WalkContinue, nil
		}
		prose.WriteString(source[end:start])
		if card {
			if !receiving {
				// Insert a Markdown block even when the link was embedded in
				// a sentence. The prose and subsequent cards keep their order.
				standalone := node.Parent().Kind() == ast.KindParagraph && node.Parent().ChildCount() == 1
				if !standalone {
					prose.WriteString("\n\n")
				}
				prose.WriteString(r.file(file))
				if !standalone {
					prose.WriteString("\n\n")
				}
			}
		} else {
			labelStart := start + 1
			if node.Kind() == ast.KindImage {
				labelStart++
			}
			if labelStart <= link.labelEnd {
				prose.WriteString(source[labelStart:link.labelEnd])
			}
		}
		end = link.stop
		return ast.WalkSkipChildren, nil
	})
	prose.WriteString(source[end:])
	body := prose.String()
	if end != 0 && strings.TrimSpace(body) == "" {
		return ""
	}
	if end != 0 {
		return strings.Trim(body, "\r\n")
	}
	return body
}

type previewBlock struct {
	ast.BaseBlock
	start, body, close, end int
}

func (*previewBlock) Kind() ast.NodeKind { return assistantPreviewKind }
func (*previewBlock) IsRaw() bool        { return true }
func (b *previewBlock) Dump(source []byte, level int) {
	ast.DumpHelper(b, source, level, nil, nil)
}

type previewParser struct{}

func (previewParser) Trigger() []byte                             { return []byte{'<'} }
func (previewParser) CanInterruptParagraph() bool                 { return false }
func (previewParser) CanAcceptIndentedLine() bool                 { return false }
func (previewParser) Close(ast.Node, text.Reader, parser.Context) {}

func (previewParser) Open(parent ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, segment := reader.PeekLine()
	if parent.Kind() != ast.KindDocument || reader.LineOffset() != 0 {
		return nil, parser.NoChildren
	}
	end, closeAt := segment.Stop, -1
	switch {
	case string(bytes.TrimRight(line, " \t\r\n")) == assistantPreviewTag:
		end, closeAt = previewEnd(reader.Source(), end)
	case segment.Stop == len(reader.Source()) && len(line) >= 3 && bytes.HasPrefix([]byte(assistantPreviewTag), line):
		// A streamed prefix at EOF belongs to the preview.
	default:
		return nil, parser.NoChildren
	}
	reader.AdvanceToEOL()
	return &previewBlock{start: segment.Start, body: segment.Stop, close: closeAt, end: end}, parser.NoChildren
}

func (previewParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	_, segment := reader.PeekLine()
	if segment.Start >= node.(*previewBlock).end {
		return parser.Close
	}
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

// Match the desktop envelope. A complete block owns every line up to its
// close. A following opener or explicit Markdown boundary can recover a
// truncated block without interpreting any of its DSL.
func previewEnd(source []byte, start int) (end, closeAt int) {
	recovery := len(source)
	blank := false
	for start < len(source) {
		line, rest, found := bytes.Cut(source[start:], []byte{'\n'})
		line = bytes.TrimSuffix(line, []byte{'\r'})
		trimmed := bytes.TrimRight(line, " \t")
		switch string(trimmed) {
		case assistantPreviewTag:
			return min(recovery, start), -1
		case "</a2ui>":
			return start + len(line), start
		}
		if blank && markdownAfterPreview.Match(line) {
			recovery = min(recovery, start)
		}
		blank = len(trimmed) == 0
		if !found {
			break
		}
		start = len(source) - len(rest)
	}
	return recovery, -1
}
