package textchannel

import (
	"bytes"
	"path"
	"regexp"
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

// ProjectReply preserves Markdown block ownership and the order of inline and
// published cards. Ordinary file delivery still uses the caller's own ledger.
func (p *CardProjector) ProjectReply(item api.Item, resolve func(string) (string, error), chinese bool) string {
	if item.Kind != "assistant" && item.Kind != "tool" {
		return item.Text
	}
	receiving := item.Status == "inProgress"
	var links map[string]api.Artifact
	for _, link := range item.Links {
		if links == nil {
			links = make(map[string]api.Artifact)
		}
		links[markdownfile.Decode(link.Destination)] = link.File
	}
	source := item.Text
	for _, link := range links {
		if IsCardArtifact(link) && item.ChatText != "" {
			source = item.ChatText
			break
		}
	}
	if source == item.Text {
		for destination, file := range links {
			if !IsCardArtifact(file) {
				delete(links, destination)
			}
		}
	}
	body := p.projectReplyBody(source, links, receiving, resolve, chinese)
	if receiving {
		return body
	}
	for _, file := range item.Artifacts {
		if !IsCardArtifact(file) {
			continue
		}
		linked := false
		for _, link := range links {
			if link.ID != "" && link.ID == file.ID {
				linked = true
				break
			}
		}
		if !linked {
			body = strings.TrimRight(body, "\r\n")
			if body != "" {
				body += "\n\n"
			}
			body += cardMarkdown(p.projectArtifact(file, resolve, chinese), chinese)
		}
	}
	return body
}

func (p *CardProjector) projectArtifact(file api.Artifact, resolve func(string) (string, error), chinese bool) string {
	if !file.A2UI {
		return ""
	}
	return p.projectFile(file.ID, resolve, chinese)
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

func (p *CardProjector) projectReplyBody(source string, links map[string]api.Artifact, receiving bool, resolve func(string) (string, error), chinese bool) string {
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
	end, count := 0, 0
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if block, ok := node.(*previewBlock); ok {
			prose.WriteString(source[end:block.start])
			if block.close >= 0 || !receiving {
				value := ""
				if block.close >= 0 && count < 6 {
					value = p.project(strings.TrimSpace(source[block.body:block.close]), chinese)
				}
				prose.WriteString(cardMarkdown(value, chinese))
				if block.end < len(source) && source[block.end] != '\r' && source[block.end] != '\n' {
					prose.WriteString("\n\n")
				}
			}
			end = block.end
			count++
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
				prose.WriteString(cardMarkdown(p.projectArtifact(file, resolve, chinese), chinese))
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
