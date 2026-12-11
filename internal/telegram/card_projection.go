package telegram

import (
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type assistantCardProjectionKey struct{}

type assistantCardProjection struct {
	rendered    bool
	unavailable bool
}

func (b *Bridge) readableReply(item api.Item) (string, assistantCardProjection) {
	chinese := b.host.Chinese != nil && b.host.Chinese()
	body := b.host.Cards.ProjectReply(item, b.host.Artifact, chinese)
	source := item.Text
	if item.Kind == "tool" {
		source = ""
	} else if item.ChatText != "" && slices.ContainsFunc(item.Links, func(link api.ChatLink) bool {
		return textchannel.IsCardArtifact(link.File)
	}) {
		source = item.ChatText
	}
	heading, unavailable := "**Card**", "**Card** · Unavailable"
	if chinese {
		heading, unavailable = "**卡片**", "**卡片** · 暂无法显示"
	}
	// Count the shared projector's presentation markers beyond those in the
	// authored Markdown. A literal placeholder in prose remains a normal edit.
	return body, assistantCardProjection{
		rendered:    strings.Count(body, heading+"\n\n") > strings.Count(source, heading+"\n\n"),
		unavailable: strings.Count(body, unavailable) > strings.Count(source, unavailable),
	}
}

func (p assistantCardProjection) wouldDowngrade(record delivery) bool {
	// Older receipts have no card bit. Preserve confirmed content on an
	// incomplete projection until we have a successful view of the reply.
	return p.unavailable && (record.RenderedCard == nil || *record.RenderedCard) &&
		slices.ContainsFunc(record.IDs, func(id int) bool { return id > 0 })
}
