package telegram

import (
	"errors"
	"testing"
	"testing/fstest"

	"encoding/json"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing/synctest"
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

func TestTelegramCardReprojectionPreservesConfirmedContent(t *testing.T) {
	for _, mode := range []string{"complete", "linked label matches placeholder", "localized complete", "legacy receipt", "placeholder"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				card := filepath.Join(root, "owned.a2ui")
				attachment := filepath.Join(root, "report.txt")
				const title = "**Delivered card**"
				const fileBytes = "ordinary report"
				for path, data := range map[string]string{card: title, attachment: fileBytes} {
					if err := os.WriteFile(path, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
				heading, placeholder := "**Card**", "**Card** · Unavailable"
				chinese := mode == "localized complete"
				if chinese {
					heading, placeholder = "**卡片**", "**卡片** · 暂无法显示"
				}
				cardReads := 0
				host := Host{Chinese: func() bool { return chinese }, Artifact: func(id string) (string, error) {
					switch id {
					case "owned":
						cardReads++
						return card, nil
					case "plain":
						return attachment, nil
					default:
						t.Fatalf("unexpected artifact %q", id)
						return "", os.ErrNotExist
					}
				}}
				reopen := func(projects bool) *Bridge {
					t.Helper()
					script := `var A2uiChannel = {projectChannelCard: source => source};`
					if !projects {
						script = `var A2uiChannel = {projectChannelCard: () => { throw new Error("fixture: projection remains unavailable"); }};`
					}
					host.Cards = textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(script)}})
					b, err := Open(root, host)
					if err != nil {
						t.Fatal(err)
					}
					return b
				}
				client := &fakeClient{}
				snapshot := api.Snapshot{Items: []api.Item{{
					ID: "card-reply", Kind: "assistant", Status: "completed", Text: "Original prose",
					Artifacts: []api.Artifact{{ID: "owned", Name: "owned.a2ui", A2UI: true}, {ID: "plain", Name: "report.txt"}},
				}}}
				item := &snapshot.Items[0]
				if mode == "linked label matches placeholder" {
					item.ChatText = item.Text + "\n\n[" + placeholder + "](owned.a2ui)"
					item.Links = []api.ChatLink{{Destination: "owned.a2ui", File: item.Artifacts[0]}}
				}
				b := reopen(mode != "placeholder")
				paired(b)
				b.mirror(t.Context(), client, snapshot)
				want := title
				if mode == "placeholder" {
					want = placeholder
				}
				if client.sends != 1 || client.edits != 0 || !slices.Equal(client.documentBytes, []string{fileBytes}) ||
					!strings.Contains(client.messages[0].Markdown, want) {
					t.Fatalf("first delivery = %+v, attachments = %v", client.messages, client.documentBytes)
				}
				b.Close()

				if mode == "legacy receipt" {
					data, err := os.ReadFile(b.path)
					if err != nil {
						t.Fatal(err)
					}
					var state struct {
						document
						Messages map[string]map[string]json.RawMessage `json:"messages"`
					}
					if err := json.Unmarshal(data, &state); err != nil {
						t.Fatal(err)
					}
					receipt := state.Messages[itemKey(snapshot.Items[0])]
					delete(receipt, "textOnlyReply")
					delete(receipt, "cardFallbackHash")
					data, err = json.Marshal(state)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(b.path, data, 0600); err != nil {
						t.Fatal(err)
					}
				}

				b = reopen(false)
				readsBeforeReopen := cardReads
				for range 2 {
					b.mirror(t.Context(), client, snapshot)
				}
				if cardReads == readsBeforeReopen {
					t.Fatal("cold reopen did not attempt to project the owned card")
				}
				if client.sends != 1 || client.edits != 0 || client.documents != 1 {
					t.Fatalf("cold incomplete projection changed the wire: sends=%d edits=%d documents=%d messages=%+v",
						client.sends, client.edits, client.documents, client.messages)
				}
				b.Close()

				b = reopen(true)
				defer b.Close()
				wantEdits := []int{}
				if mode == "placeholder" {
					b.mirror(t.Context(), client, snapshot)
					b.mirror(t.Context(), client, snapshot)
					wantEdits = append(wantEdits, 1)
					if client.sends != 1 || !slices.Equal(client.editIDs, wantEdits) || client.documents != 1 ||
						client.messages[1].Markdown != item.Text+"\n\n"+heading+"\n\n"+title {
						t.Fatalf("recovery did not edit the original placeholder: ids=%v sends=%d documents=%d messages=%+v",
							client.editIDs, client.sends, client.documents, client.messages)
					}
				}
				item.ChatText = strings.Replace(item.ChatText, item.Text, "Updated prose", 1)
				item.Text = "Updated prose"
				b.mirror(t.Context(), client, snapshot)
				b.mirror(t.Context(), client, snapshot)
				wantEdits = append(wantEdits, 1)
				if client.sends != 1 || !slices.Equal(client.editIDs, wantEdits) || client.documents != 1 ||
					client.messages[len(client.messages)-1].Markdown != item.Text+"\n\n"+heading+"\n\n"+title {
					t.Fatalf("complete update did not edit the original receipt: ids=%v sends=%d documents=%d messages=%+v",
						client.editIDs, client.sends, client.documents, client.messages)
				}

				// A literal placeholder in ordinary authored Markdown is not a projection failure.
				item.Artifacts = item.Artifacts[1:]
				item.Links, item.ChatText = nil, ""
				item.Text = "Literal update\n\n" + placeholder
				b.mirror(t.Context(), client, snapshot)
				wantEdits = append(wantEdits, 1)
				if client.sends != 1 || !slices.Equal(client.editIDs, wantEdits) || client.documents != 1 ||
					client.messages[len(client.messages)-1].Markdown != item.Text {
					t.Fatalf("an authored update was blocked or resent: ids=%v messages=%+v", client.editIDs, client.messages)
				}
			})
		})
	}
}
