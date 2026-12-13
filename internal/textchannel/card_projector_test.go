package textchannel

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/dop251/goja"
)

const fixtureCardScript = `var A2uiChannel = {projectChannelCard: source => source};`

type failCardAssets struct {
	fs.FS
	opens int
}

func (f *failCardAssets) Open(name string) (fs.File, error) {
	f.opens++
	if f.opens == 1 {
		return nil, errors.New("temporary read failure")
	}
	return f.FS.Open(name)
}

func TestCardProjectorRetriesInitialization(t *testing.T) {
	assets := &failCardAssets{FS: fstest.MapFS{"a2ui-channel.js": {Data: []byte(fixtureCardScript)}}}
	projector := NewCardProjector(assets)
	item := api.Item{Kind: "assistant", Status: "completed", Text: "<a2ui>\nretained\n</a2ui>"}
	if body := projector.ProjectReply(item, nil, false); body != "**Card** · Unavailable" {
		t.Fatalf("temporary failure body = %q", body)
	}
	if body := projector.ProjectReply(item, nil, false); body != "**Card**\n\nretained" || assets.opens != 2 {
		t.Fatalf("same card did not recover: body=%q opens=%d", body, assets.opens)
	}
}

func TestCardProjectorTimeoutDoesNotPoisonInlineOrFile(t *testing.T) {
	for _, fromFile := range []bool{false, true} {
		name := "inline"
		if fromFile {
			name = "file"
		}
		t.Run(name, func(t *testing.T) {
			projector := NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(fixtureCardScript)}})
			vm := goja.New()
			value, err := vm.RunString(`(function () { for (;;) {} })`)
			if err != nil {
				t.Fatal(err)
			}
			projector.vm = vm
			projector.render, _ = goja.AssertFunction(value)
			// Seed the current VM so its first real interpreter execution times out.
			item := api.Item{Kind: "assistant", Status: "completed", Text: "<a2ui>\nretained\n</a2ui>"}
			var open func(string) (string, error)
			reads := 0
			if fromFile {
				item.Text = ""
				item.Artifacts = []api.Artifact{{ID: "owned", Name: "retained.a2ui", A2UI: true}}
				path := filepath.Join(t.TempDir(), "retained.a2ui")
				if err := os.WriteFile(path, []byte("retained"), 0600); err != nil {
					t.Fatal(err)
				}
				open = func(id string) (string, error) {
					reads++
					return path, nil
				}
			}
			want := "**Card** · Unavailable"
			if fromFile {
				want = "**Card**\n\nretained"
			}
			if body := projector.ProjectReply(item, open, false); body != want {
				t.Fatalf("interrupted projection body = %q, want %q", body, want)
			}
			for range 2 {
				if body := projector.ProjectReply(item, open, false); body != "**Card**\n\nretained" {
					t.Fatalf("interrupted source did not recover: %q", body)
				}
			}
			if fromFile && reads != 1 {
				t.Fatalf("file reads = %d, want one read across projection recovery", reads)
			}
		})
	}
}

func TestCardNumberFormatDefaults(t *testing.T) {
	vm := goja.New()
	got, err := vm.RunString(cardPrelude + `new Intl.NumberFormat().format(1234.5)`)
	if err != nil || got.String() != "1,234.5" {
		t.Fatalf("NumberFormat default: %v, %v", got, err)
	}
}

func TestCardProjectorStandardFormatting(t *testing.T) {
	assets := os.DirFS("../../frontend/dist")
	if _, err := fs.Stat(assets, "a2ui-channel.js"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("build frontend assets for the production projector")
	}
	source := `$/count = 2
root = Column([
 Text(formatString("Count: ${/count}")),
 Text(formatCurrency(1234.5,"USD")),
 Text(formatDate("2026-06-10","EEEE, MMMM d, yyyy")),
 Text(pluralize(value=$/count,one="one item",other="many items")),
 Button(Icon("home"),label="Open guide",action=openUrl("https://example.invalid/guide"))
])`
	got, complete := NewCardProjector(assets).project(source, false)
	want := "Count: 2\n\n$1,234.50\n\nWednesday, June 10, 2026\n\nmany items\n\n**Button label** · Open guide"
	if !complete || got != want {
		t.Fatalf("projection complete=%v, result=%q", complete, got)
	}
}

func TestCardProjectionOnlyDeduplicatesProjectedLinks(t *testing.T) {
	file := api.Artifact{ID: "owned", Name: "published.a2ui", A2UI: true}
	link := api.ChatLink{Destination: "published.a2ui", File: file}
	path := filepath.Join(t.TempDir(), file.Name)
	if err := os.WriteFile(path, []byte("Visible card"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, kind, body, chatText string }{
		{"missing chat text", "assistant", "Before", ""},
		{"missing destination", "assistant", "Before", "Before [ordinary](other.md)"},
		{"literal link", "assistant", "Before", "Before\n\n```md\n[example](published.a2ui)\n```"},
		{"matched link", "assistant", "Before", "Before\n\n[example](published.a2ui)\n\nAfter"},
		{"publish artifact", "tool", "文件已生成", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projector := NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(fixtureCardScript)}})
			reads := 0
			body := projector.ProjectReply(api.Item{Kind: tc.kind, Status: "completed", Text: tc.body, ChatText: tc.chatText,
				Links: []api.ChatLink{link}, Artifacts: []api.Artifact{file}}, func(id string) (string, error) {
				reads++
				if id != file.ID {
					t.Fatalf("unexpected file lookup %q", id)
				}
				return path, nil
			}, true)
			if strings.Count(body, "Visible card") != 1 || strings.Contains(body, "文件已生成") || reads != 1 {
				t.Fatalf("card omitted, duplicated or exposed tool text: body=%q reads=%d", body, reads)
			}
			if tc.name == "literal link" && !strings.Contains(body, "[example](published.a2ui)\n```\n\n**卡片**") {
				t.Fatalf("projection mutated fenced example: %q", body)
			}
			if tc.name == "matched link" && !strings.HasSuffix(body, "Visible card\n\nAfter") {
				t.Fatalf("linked card lost original position: %q", body)
			}
		})
	}
}

func TestCardProjectionSharesBudgetAcrossSources(t *testing.T) {
	reads := 0
	assets := fstest.MapFS{"a2ui-channel.js": {Data: []byte(`var calls = 0;
var A2uiChannel = {projectChannelCard: source => source + "-" + (++calls)};`)}}
	projector := NewCardProjector(assets)
	path := filepath.Join(t.TempDir(), "card.a2ui")
	if err := os.WriteFile(path, []byte("owned-card"), 0600); err != nil {
		t.Fatal(err)
	}
	files := []api.Artifact{{ID: "link1", Name: "one.a2ui", A2UI: true}, {ID: "link2", Name: "two.a2ui", A2UI: true},
		{ID: "attached1", Name: "three.a2ui", A2UI: true}, {ID: "attached2", Name: "four.a2ui", A2UI: true}}
	body := "<a2ui>\ninline-a\n</a2ui>\n\n[One](one.a2ui)\n\n<a2ui>\ninline-b\n</a2ui>\n\n[Two](two.a2ui)\n\n<a2ui>\ninline-c\n</a2ui>\n\nTail"
	body = strings.Repeat("<a2ui>\nintro\n</a2ui>\n\n", replyCardLimit-6) + body
	item := api.Item{Kind: "assistant", Status: "completed", Text: body, Artifacts: files,
		Links: []api.ChatLink{{Destination: "one.a2ui", File: files[0]}, {Destination: "two.a2ui", File: files[1]}}}
	got := projector.ProjectReply(item, func(string) (string, error) { reads++; return path, nil }, false)
	if reads != 3 || strings.Count(got, "owned-card") != 3 || !strings.Contains(got, "Tail") {
		t.Fatalf("an excess card was read or preceding content was lost: reads=%d body=%q", reads, got)
	}
}
func TestCanceledFileProjectionRetainsAuthorizedBytes(t *testing.T) {
	projector := NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(fixtureCardScript)}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	vm := goja.New()
	if err := vm.Set("entered", cancel); err != nil {
		t.Fatal(err)
	}
	value, err := vm.RunString(`(function () { entered(); for (;;) {} })`)
	if err != nil {
		t.Fatal(err)
	}
	projector.vm = vm
	projector.render, _ = goja.AssertFunction(value)
	path := filepath.Join(t.TempDir(), "owned.a2ui")
	if err := os.WriteFile(path, []byte("authorized original"), 0600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	resolve := func(string) (string, error) {
		reads++
		return path, nil
	}
	item := api.Item{Kind: "assistant", Status: "completed", Artifacts: []api.Artifact{{ID: "owned", Name: "owned.a2ui", A2UI: true}}}
	result := projector.ProjectReplyContext(ctx, item, resolve, false, ProjectionProgress{})
	if result.Complete || result.Body != "" || len(result.Progress.Cards) != 0 || reads != 1 {
		t.Fatalf("canceled projection published or reread: complete=%t body=%q progress=%v reads=%d", result.Complete, result.Body, result.Progress, reads)
	}
	if err := os.WriteFile(path, []byte("later replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	result = projector.ProjectReplyContext(t.Context(), item, resolve, false, result.Progress)
	if !result.Complete || result.Body != "**Card**\n\nauthorized original" || reads != 1 {
		t.Fatalf("recovery changed the authorized input: complete=%t body=%q reads=%d", result.Complete, result.Body, reads)
	}
}
