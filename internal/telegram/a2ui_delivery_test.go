package telegram

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

const (
	a2uiStreamMessageID = 81
	a2uiDocumentID      = 82
	a2uiFileMessageID   = 83
	a2uiOrdinaryBytes   = "ordinary synthetic file"
)

type a2uiWireRequest struct {
	method      string
	ChatID      int64  `json:"chat_id"`
	MessageID   int    `json:"message_id"`
	ParseMode   string `json:"parse_mode"`
	Text        string `json:"text"`
	RichMessage struct {
		Markdown string `json:"markdown"`
	} `json:"rich_message"`
	ReplyMarkup json.RawMessage `json:"reply_markup"`
}

type a2uiWireFixture struct {
	bridge         *Bridge
	client         *sdkClient
	requests       []a2uiWireRequest
	rejectRich     bool
	publishedReads int
}

func newA2UIWireFixture(t *testing.T, assets fs.FS, publishedPath string) *a2uiWireFixture {
	t.Helper()
	ordinaryPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(ordinaryPath, []byte(a2uiOrdinaryBytes), 0600); err != nil {
		t.Fatal(err)
	}

	f := &a2uiWireFixture{}
	f.bridge, _ = testBridge(t, Host{Cards: textchannel.NewCardProjector(assets), Artifact: func(id string) (string, error) {
		switch id {
		case "plain":
			return ordinaryPath, nil
		case "published":
			f.publishedReads++
			return publishedPath, nil
		default:
			t.Fatalf("unexpected artifact read %q", id)
			return "", fs.ErrNotExist
		}
	}})
	paired(f.bridge)
	httpClient := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		request := a2uiWireRequest{method: filepath.Base(r.URL.Path)}
		response := httptest.NewRecorder()
		id := a2uiStreamMessageID
		if request.method == "sendDocument" {
			if err := r.ParseMultipartForm(1024); err != nil {
				return nil, err
			}
			defer r.MultipartForm.RemoveAll()
			file, header, err := r.FormFile("document")
			if err != nil {
				return nil, err
			}
			defer file.Close()
			data, err := io.ReadAll(file)
			if err != nil || header.Filename != "report.txt" || string(data) != a2uiOrdinaryBytes ||
				r.FormValue("chat_id") != "10" || r.FormValue("caption") != "" {
				t.Errorf("ordinary attachment changed: filename=%q data=%q error=%v", header.Filename, data, err)
			}
			id = a2uiDocumentID
		} else {
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				return nil, err
			}
			if request.ChatID != 10 || request.ReplyMarkup != nil {
				t.Errorf("static card reached the wrong chat or gained buttons: %+v", request)
			}
			switch request.method {
			case "sendMessage":
				id = a2uiFileMessageID
			case "editMessageText":
				id = request.MessageID
			}
		}
		f.requests = append(f.requests, request)
		if f.rejectRich && request.method == "sendRichMessage" {
			reply(response, 404, `{"ok":false,"error_code":404,"description":"Method sendRichMessage not found"}`)
		} else {
			reply(response, 200, fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"date":0,"chat":{"id":10,"type":"private"}}}`, id))
		}
		return response.Result(), nil
	})}
	bot, err := tg.NewBot("123:"+strings.Repeat("a", 35), tg.WithAPIServer("https://telegram.fixture.invalid"),
		tg.WithHTTPClient(httpClient), tg.WithDiscardLogger())
	if err != nil {
		t.Fatal(err)
	}
	f.client = &sdkClient{bot: bot, http: httpClient}
	return f
}

func (f *a2uiWireFixture) wantMethods(t *testing.T, want ...string) {
	t.Helper()
	methods := make([]string, 0, len(f.requests))
	for _, request := range f.requests {
		methods = append(methods, request.method)
	}
	if !slices.Equal(methods, want) {
		t.Fatalf("Telegram methods = %v, want %v", methods, want)
	}
}

func TestRoutedA2UIPlaceholderKeepsStreamEditableAfterReopen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		assets := fstest.MapFS{"a2ui-channel.js": {Data: []byte(`var A2uiChannel = {projectChannelCard: () => ""};`)}}
		f := newA2UIWireFixture(t, assets, "")
		routes, err := replyroute.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		snapshot := api.Snapshot{ChatOwner: "scope", RuntimeOwner: "scope", Connection: "ready", CanSend: true}
		b := f.bridge
		b.host.ReplyRoutes = routes
		b.host.Snapshot = func() api.Snapshot { return snapshot }
		endpoint := b.endpointLocked()
		if _, err := routes.Submit(replyroute.WithSource(t.Context(), endpoint), replyReceiptEngine{}, api.Submission{ID: "synthetic-input"}, nil); err != nil {
			t.Fatal(err)
		}
		token, ok := routes.Current("scope", endpoint)
		if !ok || token.Generation == 0 {
			t.Fatal("no current Telegram reply route")
		}
		b.reflectOutput(t.Context(), f.client)
		f.wantMethods(t)

		const opening = "Opening prose."
		const fallback = "**Card** · Unavailable"
		const privateBlock = "\n\n<a2ui>\nSYNTHETIC_PRIVATE_CARD_SOURCE"
		snapshot.Items = []api.Item{{ID: "reply", Kind: "assistant", Status: "inProgress", ChatOwner: "scope", SeenAt: token.Since + 1, Text: opening + privateBlock}}
		item := &snapshot.Items[0]
		b.reflectOutput(t.Context(), f.client)
		item.Text += "\n</a2ui>"
		b.reflectOutput(t.Context(), f.client)
		f.wantMethods(t, "sendRichMessage", "editMessageText")

		b.Close()
		host := b.host
		host.Cards = textchannel.NewCardProjector(assets)
		b, err = Open(filepath.Dir(b.path), host)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		const streamed = "More streamed prose."
		item.Text += "\n\n" + streamed + privateBlock + "\n</a2ui>"
		b.reflectOutput(t.Context(), f.client)
		const final = "Final result."
		item.Text += "\n\n" + final
		item.Status = "completed"
		b.reflectOutput(t.Context(), f.client)
		b.reflectOutput(t.Context(), f.client)
		f.wantMethods(t, "sendRichMessage", "editMessageText", "editMessageText", "editMessageText")
		for i, want := range []string{
			opening,
			opening + "\n\n" + fallback,
			opening + "\n\n" + fallback + "\n\n" + streamed + "\n\n" + fallback,
			opening + "\n\n" + fallback + "\n\n" + streamed + "\n\n" + fallback + "\n\n" + final,
		} {
			got := f.requests[i]
			if got.RichMessage.Markdown != want || i > 0 && got.MessageID != a2uiStreamMessageID {
				t.Fatalf("request %d = %+v, want body %q on the original message", i, got, want)
			}
		}
	})
}

func a2uiPublishedFileItem() api.Item {
	return api.Item{
		ID: "artifact", Kind: "tool", Text: "文件已生成", Status: "completed",
		Artifacts: []api.Artifact{{ID: "published", A2UI: true, Name: "source.a2ui"}, {ID: "plain", Name: "report.txt"}},
	}
}

func TestA2UICardsSerializeOriginalTelegramReply(t *testing.T) {
	const assets = "../../frontend/dist"
	if _, err := os.Stat(assets + "/a2ui-channel.js"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("build frontend assets first")
	} else if err != nil {
		t.Fatal(err)
	}
	// Keep the real projector and its watchdog on the test clock so
	// interpreter speed cannot change the successful delivery sequence.
	synctest.Test(t, func(t *testing.T) {
		f := newA2UIWireFixture(t, os.DirFS(assets), "../../script/fixtures/a2ui/channel-comparison.a2ui")
		const lead = "A comparison follows."
		s := api.Snapshot{Items: []api.Item{{ID: "stream", Kind: "assistant", Status: "inProgress", Text: lead + "\n\n<a2ui>\nroot = Text("}}}
		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage")
		if markdown := f.requests[0].RichMessage.Markdown; markdown != lead {
			t.Fatalf("unfinished projection reached the wire: %q", markdown)
		}

		s.Items[0].Text = lead + "\n\n<a2ui>\nroot = Text(\"First card\",\"title\")\n</a2ui>\n\nBetween cards.\n\n<a2ui>\nroot = Text(\"Second card\",\"title\")\n</a2ui>\n\nAfter the cards."
		s.Items[0].Status = "completed"
		f.bridge.mirror(t.Context(), f.client, s)
		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage", "editMessageText")
		edit := f.requests[1]
		projected := edit.RichMessage.Markdown
		if edit.MessageID != a2uiStreamMessageID ||
			!strings.Contains(projected, "**First card**\n\nBetween cards.\n\n**Card**\n\n**Second card**\n\nAfter the cards.") {
			t.Fatalf("stream edit lost the original message or card order: %+v", edit)
		}

		f.rejectRich = true
		s.Items = append(s.Items, a2uiPublishedFileItem())
		f.bridge.mirror(t.Context(), f.client, s)
		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage", "editMessageText", "sendRichMessage", "sendMessage", "sendDocument")
		rich := f.requests[2].RichMessage.Markdown
		html := f.requests[3].Text
		if f.publishedReads != 1 || f.requests[3].ParseMode != "HTML" || !strings.Contains(rich, "| 方案 | 路程 | 费用 |") ||
			!strings.Contains(html, "<b>Card</b>") || !strings.Contains(html, "<pre>方案 | 路程 | 费用") ||
			!strings.Contains(rich, "**Done** · 报名") || !strings.Contains(rich, "**In progress** · 准备") ||
			!strings.Contains(html, "32%") || !strings.Contains(html, "自带水杯") ||
			!strings.Contains(html, "✓ 地铁") || !strings.Contains(html, "<b>Button label</b>") {
			t.Fatalf("unexpected published card: reads=%d rich=%q html=%q", f.publishedReads, rich, html)
		}
		for _, leak := range []string{"<a2ui>", "SYNTHETIC_OBSCURED", "source.a2ui", "Event(", "desktop", "文件已生成"} {
			if strings.Contains(rich+html+projected, leak) {
				t.Fatalf("static card exposed %q", leak)
			}
		}
		t.Logf("TELEGRAM_EDIT_BODY=%q\nTELEGRAM_RICH_BODY=%q\nTELEGRAM_HTML_BODY=%q", projected, rich, html)
	})
}

func TestA2UIFileCardRecoversOriginalTelegramMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const recovered = "| Route | Cost |\n| --- | --- |\n| Train | 20 |"
		path := filepath.Join(t.TempDir(), "source.a2ui")
		if err := os.WriteFile(path, []byte(recovered), 0600); err != nil {
			t.Fatal(err)
		}
		// Script the unavailable projection returned after both attempts time out
		// in #458. The next observation projects the same file successfully.
		assets := fstest.MapFS{"a2ui-channel.js": {Data: []byte(`
var projections = 0;
var A2uiChannel = {projectChannelCard: source => {
	if (++projections === 1) throw new Error("fixture: file projection retry exhausted");
	return source;
}};
`)}}
		f := newA2UIWireFixture(t, assets, path)
		f.rejectRich = true
		s := api.Snapshot{Items: []api.Item{a2uiPublishedFileItem()}}
		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage", "sendMessage", "sendDocument")
		if f.publishedReads != 1 || f.requests[0].RichMessage.Markdown != "**Card** · Unavailable" ||
			f.requests[1].ParseMode != "HTML" || f.requests[1].Text != "<b>Card</b> · Unavailable" {
			t.Fatalf("exhausted projection did not send exactly the placeholder: reads=%d requests=%+v", f.publishedReads, f.requests)
		}

		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage", "sendMessage", "sendDocument", "editMessageText")
		edit := f.requests[3]
		if f.publishedReads != 2 || edit.MessageID != a2uiFileMessageID || edit.RichMessage.Markdown != "**Card**\n\n"+recovered {
			t.Fatalf("recovered card did not edit the original placeholder: reads=%d edit=%+v", f.publishedReads, edit)
		}

		f.bridge.mirror(t.Context(), f.client, s)
		f.wantMethods(t, "sendRichMessage", "sendMessage", "sendDocument", "editMessageText")
		if f.publishedReads != 2 {
			t.Fatalf("unchanged recovered file was read again: reads=%d", f.publishedReads)
		}
	})
}
