package telegram

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestReadableReplyReportsActualCardFallback(t *testing.T) {
	const placeholder = "**Card** · Unavailable"
	b, _ := testBridge(t, Host{
		Cards: textchannel.NewCardProjector(fstest.MapFS{}),
		Artifact: func(string) (string, error) {
			return "", errors.New("fixture artifact unavailable")
		},
	})
	text := api.Item{ID: "authored", Kind: "assistant", Text: placeholder}
	reply := b.readableReply(t.Context(), text)
	if !reply.Complete || reply.HasFallback || reply.Body != placeholder {
		t.Fatalf("authored prose was classified as an unavailable card: %+v", reply)
	}
	text.ID = "linked"
	text.Text = "[" + placeholder + "](owned.a2ui)"
	text.ChatText = text.Text
	text.Links = []api.ChatLink{{Destination: "owned.a2ui", File: api.Artifact{ID: "owned", Name: "owned.a2ui", A2UI: true}}}
	reply = b.readableReply(t.Context(), text)
	if !reply.Complete || !reply.HasFallback || reply.Body != placeholder {
		t.Fatalf("link labelled with the placeholder concealed a real projection failure: %+v", reply)
	}
}
