package telegram

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestTelegramCardReprojectionPreservesConfirmedContent(t *testing.T) {
	for _, mode := range []string{"complete", "localized complete", "legacy receipt", "placeholder"} {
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
				host := Host{Chinese: func() bool { return chinese }, Artifact: func(id string) (string, error) {
					switch id {
					case "owned":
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
					delete(state.Messages[itemKey(snapshot.Items[0])], "renderedCard")
					data, err = json.Marshal(state)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(b.path, data, 0600); err != nil {
						t.Fatal(err)
					}
				}

				b = reopen(false)
				for range 2 {
					b.mirror(t.Context(), client, snapshot)
				}
				if client.sends != 1 || client.edits != 0 || client.documents != 1 {
					t.Fatalf("cold incomplete projection changed the wire: sends=%d edits=%d documents=%d messages=%+v",
						client.sends, client.edits, client.documents, client.messages)
				}
				b.Close()

				b = reopen(true)
				defer b.Close()
				snapshot.Items[0].Text = "Updated prose"
				b.mirror(t.Context(), client, snapshot)
				b.mirror(t.Context(), client, snapshot)
				if client.sends != 1 || !slices.Equal(client.editIDs, []int{1}) || client.documents != 1 ||
					!strings.Contains(client.messages[1].Markdown, "Updated prose\n\n"+heading+"\n\n"+title) {
					t.Fatalf("complete update did not edit the original receipt: ids=%v sends=%d documents=%d messages=%+v",
						client.editIDs, client.sends, client.documents, client.messages)
				}

				// A literal placeholder in ordinary authored Markdown is not a projection failure.
				snapshot.Items[0].Artifacts = snapshot.Items[0].Artifacts[1:]
				snapshot.Items[0].Text = "Literal update\n\n" + placeholder
				b.mirror(t.Context(), client, snapshot)
				if client.sends != 1 || !slices.Equal(client.editIDs, []int{1, 1}) || client.documents != 1 ||
					client.messages[2].Markdown != snapshot.Items[0].Text {
					t.Fatalf("an authored update was blocked or resent: ids=%v messages=%+v", client.editIDs, client.messages)
				}
			})
		})
	}
}
