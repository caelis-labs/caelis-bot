package telegram

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func upgradeCardProjector() *textchannel.CardProjector {
	const script = `var A2uiChannel = {projectChannelCard: source => source.split('"')[1]};`
	return textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(script)}})
}

func TestTelegramCardBudgetUpgradePreservesOriginalAttempts(t *testing.T) {
	for _, tc := range []struct {
		name         string
		count, width int
		chinese      bool
	}{
		{"one part becomes two", 12, 400, false},
		{"localized omission", 7, 20, true},
		{"both budgets omit cards", 13, 20, false},
		{"shared first part", 12, 800, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			heading, omission := "**Card**", "**Card** · Additional cards omitted"
			if tc.chinese {
				heading, omission = "**卡片**", "**卡片** · 其余卡片已省略"
			}
			value := strings.Repeat("x", tc.width)
			block := "<a2ui>\nroot = Text(\"" + value + "\")\n</a2ui>\n\n"
			text := strings.Repeat(block, tc.count)
			card := heading + "\n\n" + value + "\n\n"
			legacy := assistantOutboundMessages(strings.Repeat(card, 6) + omission)
			current := strings.TrimSpace(strings.Repeat(card, tc.count))
			if tc.count > 12 {
				current = strings.Repeat(card, 12) + "**Card** · Only the first 12 cards are shown in each reply. Additional cards omitted."
			}
			b, client := testBridge(t, Host{})
			paired(b)
			var snapshot api.Snapshot
			for _, disposition := range []string{"confirmed", "rejected", "unknown", "rejected edit"} {
				item := api.Item{ID: disposition, Kind: "assistant", Status: "completed", Text: text}
				snapshot.Items = append(snapshot.Items, item)
				var record delivery
				for part, message := range legacy {
					record.IDs = append(record.IDs, 100*len(snapshot.Items)+part)
					record.Hashes = append(record.Hashes, outgoingDigest(message))
				}
				last := len(legacy) - 1
				switch disposition {
				case "rejected":
					record.IDs[last] = -2
				case "unknown":
					record.IDs[last], record.Hashes[last] = -1, ""
				case "rejected edit":
					record.Rejected = make([]string, len(legacy))
					record.Rejected[last] = record.Hashes[last] + ":"
					record.Hashes[last] = digest("earlier stream")
				}
				b.state.Messages[itemKey(item)] = record
			}
			if err := b.saveLocked(); err != nil {
				t.Fatal(err)
			}
			b.Close()
			restored, err := Open(filepath.Dir(b.path), Host{Cards: upgradeCardProjector(), Chinese: func() bool { return tc.chinese }})
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			for range 2 {
				restored.mirror(t.Context(), client, snapshot)
			}
			if client.sends+client.edits+client.markupEdits != 0 || !reflect.DeepEqual(restored.state.Messages, b.state.Messages) {
				t.Fatal("the larger card budget changed a retained attempt")
			}

			fresh := snapshot.Items[0]
			fresh.ID = "fresh"
			for range 2 {
				restored.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{fresh}})
			}
			if client.edits != 0 || client.sends != len(assistantOutboundMessages(current)) || strings.Join(client.texts, "") != current {
				t.Fatal("fresh reply did not use the current card budget exactly once")
			}
		})
	}
}

func TestTelegramCardBudgetUpgradePreservesContractedStream(t *testing.T) {
	b, client := testBridge(t, Host{Cards: upgradeCardProjector()})
	paired(b)
	const block = "<a2ui>\nroot = Text(\"ready\")\n</a2ui>\n\n"
	item := api.Item{ID: "contracted", Kind: "assistant", Status: "completed", Text: strings.Repeat(block, 12)}
	key := itemKey(item)
	// A long stream shrank to a single part, but the old sender retained both IDs.
	prior := &fakeClient{}
	b.sendAssistantText(t.Context(), prior, key, 10, strings.Repeat("x", 4500))
	b.sendAssistantText(t.Context(), prior, key, 10, strings.Repeat("**Card**\n\nready\n\n", 6)+"**Card** · Additional cards omitted")
	if len(b.state.Messages[key].IDs) != 2 || prior.edits != 2 {
		t.Fatal("expected two retained parts after contraction")
	}
	b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	if client.sends+client.edits != 0 {
		t.Fatal("the budget upgrade edited a contracted stream")
	}
}

func TestTelegramCardBudgetUpgradeChecksTheEntireSplitBeforeReadingOmittedFiles(t *testing.T) {
	file := api.Artifact{ID: "owned", Name: "owned.a2ui", A2UI: true}
	path := filepath.Join(t.TempDir(), file.Name)
	if err := os.WriteFile(path, []byte(`root = Text("File")`), 0600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	b, client := testBridge(t, Host{Cards: upgradeCardProjector(), Artifact: func(string) (string, error) {
		reads++
		return path, nil
	}})
	paired(b)
	value := strings.Repeat("x", 800)
	item := api.Item{ID: "mixed", Kind: "assistant", Status: "completed",
		ChatText: strings.Repeat("<a2ui>\nroot = Text(\""+value+"\")\n</a2ui>\n\n", 6) + "[file](owned.a2ui)\n\nAfter",
		Links:    []api.ChatLink{{Destination: file.Name, File: file}}, Artifacts: []api.Artifact{file}}
	prefix := strings.Repeat("**Card**\n\n"+value+"\n\n", 6)
	b.sendAssistantText(t.Context(), &fakeClient{}, itemKey(item), 10, prefix+"**Card** · Additional cards omitted\n\nAfter")
	b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	if reads != 0 || client.sends+client.edits != 0 {
		t.Fatal("a retained reply read or delivered a previously omitted file")
	}
	item.ChatText += " update"
	b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	want := assistantOutboundMessages(prefix + "**Card**\n\nFile\n\nAfter update")
	if reads != 1 || client.sends != 0 || !slices.Equal(client.editIDs, []int{2}) || !b.state.Messages[itemKey(item)].confirmsReply(want) {
		t.Fatal("an unchanged first part hid a real update to the second part")
	}
}

func TestTelegramCardBudgetUpgradeAllowsStreamAndFallbackRecovery(t *testing.T) {
	const block = "<a2ui>\nroot = Text(\"ready\")\n</a2ui>\n\n"
	const card = "**Card**\n\nready\n\n"
	const fallback = "**Card** · Unavailable\n\n"
	const omission = "**Card** · Additional cards omitted"
	b, client := testBridge(t, Host{})
	paired(b)
	item := api.Item{ID: "reply", Kind: "assistant", Status: "inProgress", Text: strings.Repeat(block, 7)}
	// The old placeholder is unchanged until the projector becomes available.
	body := strings.Repeat(fallback, 6) + omission
	b.state.Messages[itemKey(item)] = delivery{IDs: []int{41}, Hashes: []string{digest(body)}, TextOnlyReply: true, CardFallbackHash: digest(digest(body))}
	b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	if client.edits+client.sends != 0 {
		t.Fatal("omission wording alone reopened a placeholder")
	}
	b.host.Cards = upgradeCardProjector()
	b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	item.Text += "Final prose"
	item.Status = "completed"
	for range 2 {
		b.mirror(t.Context(), client, api.Snapshot{Items: []api.Item{item}})
	}
	full := strings.Repeat(card, 7)
	if client.sends != 0 || !slices.Equal(client.editIDs, []int{41, 41}) || !slices.Equal(client.texts, []string{strings.TrimSpace(full), full + "Final prose"}) {
		t.Fatal("recovery or a real stream update lost the original Telegram ID")
	}
}
