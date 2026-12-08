package weixin

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type mediaTransport func(*http.Request) (*http.Response, error)

func (f mediaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mediaResponse(status int, data []byte) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}
}

func mediaFixturePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 230, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mediaFixtureCiphertext(t *testing.T, data []byte) []byte {
	t.Helper()
	encrypted, err := encryptFile(data, []byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return encrypted
}

func mediaFixtureBatch(t *testing.T, b *Bridge, cursor, next string, msgs string) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	first := true
	p, err := newProtocol(defaultBase, "fake-bot-token", &http.Client{Transport: mediaTransport(func(r *http.Request) (*http.Response, error) {
		if !first {
			stop()
			return nil, context.Canceled
		}
		first = false
		if r.URL.Path != "/ilink/bot/getupdates" || r.Header.Get("Authorization") != "Bearer fake-bot-token" {
			t.Error("poll did not use its paired API")
		}
		var input struct {
			Cursor string `json:"get_updates_buf"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Cursor != cursor {
			t.Errorf("poll cursor %q, want %q (%v)", input.Cursor, cursor, err)
		}
		return mediaResponse(200, []byte(`{"ret":0,"get_updates_buf":"`+next+`","msgs":[`+msgs+`]}`)), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	b.receive(ctx, p)
	if b.state.Cursor != next {
		t.Fatalf("cursor %q, want %q", b.state.Cursor, next)
	}
}

func mediaFixtureMessage(id, owner, bot, group, items string) string {
	return `{"message_id":` + id + `,"from_user_id":"` + owner + `","to_user_id":"` + bot + `","group_id":"` + group +
		`","message_type":1,"context_token":"context-` + id + `","item_list":[` + items + `]}`
}

const mediaFixtureImageItem = `{"type":2,"image_item":{"aeskey":"30313233343536373839616263646566","media":{"aes_key":"wrong-duplicate-key","encrypt_query_param":"unused","full_url":"https://novac2c.cdn.weixin.qq.com/c2c/download?fixture=picture"}}}`

func TestWeixinInboundDownload(t *testing.T) {
	const plain = "synthetic file"
	key := []byte("0123456789abcdef")
	cipher := mediaFixtureCiphertext(t, []byte(plain))
	digest := md5.Sum([]byte(plain))
	valid := inboundMedia{Media: cdnMedia{QueryParam: "a+b=&?", AESKey: base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(key)))}, Length: "14", MD5: hex.EncodeToString(digest[:])}
	for _, tc := range []struct {
		name      string
		mutate    func(*inboundMedia)
		body      []byte
		status    int
		chunked   bool
		wantCalls int
		sizeError bool
	}{
		{name: "file base64 hex", body: cipher, wantCalls: 1},
		{name: "image base64 raw", mutate: func(m *inboundMedia) { m.Image = true; m.Media.AESKey = base64.StdEncoding.EncodeToString(key) }, body: cipher, wantCalls: 1},
		{name: "plain image transport", mutate: func(m *inboundMedia) { m.Image = true; m.Media.AESKey = "" }, body: []byte(plain), wantCalls: 1},
		{name: "foreign full URL", mutate: func(m *inboundMedia) {
			m.Media.FullURL = "https://novac2c.cdn.weixin.qq.com.example.org/c2c/download?x=1"
		}},
		{name: "userinfo", mutate: func(m *inboundMedia) { m.Media.FullURL = "https://user@novac2c.cdn.weixin.qq.com/c2c/download?x=1" }},
		{name: "encoded path", mutate: func(m *inboundMedia) { m.Media.FullURL = "https://novac2c.cdn.weixin.qq.com/c2c/%64ownload?x=1" }},
		{name: "missing file key", mutate: func(m *inboundMedia) { m.Media.AESKey = "" }},
		{name: "redirect", body: cipher, status: 302, wantCalls: 1},
		{name: "truncated ciphertext", body: cipher[:len(cipher)-1], wantCalls: 1},
		{name: "invalid padding", body: append(append([]byte(nil), cipher...), make([]byte, 16)...), wantCalls: 1},
		{name: "checksum mismatch", mutate: func(m *inboundMedia) { m.MD5 = strings.Repeat("0", 32) }, body: cipher, wantCalls: 1},
		{name: "length mismatch", mutate: func(m *inboundMedia) { m.Length = "15" }, body: cipher, wantCalls: 1},
		{name: "declared length too large", mutate: func(m *inboundMedia) { m.Length = "9000000" }, sizeError: true},
		{name: "chunked limit", body: make([]byte, maxInboundBytes+17), chunked: true, wantCalls: 1, sizeError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			if tc.mutate != nil {
				tc.mutate(&m)
			}
			calls := 0
			client := &http.Client{Transport: mediaTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "novac2c.cdn.weixin.qq.com" || r.URL.Path != "/c2c/download" || r.Method != "GET" ||
					r.URL.Query().Get("encrypted_query_param") != "a+b=&?" || r.Header.Get("Authorization") != "" || r.Header.Get("AuthorizationType") != "" ||
					r.Header.Get("X-WECHAT-UIN") != "" || r.Header.Get("Referer") != "" {
					t.Error("unexpected CDN destination, query, or credentials")
				}
				status := tc.status
				if status == 0 {
					status = 200
				}
				resp := mediaResponse(status, tc.body)
				if tc.chunked {
					resp.ContentLength = -1
				}
				resp.Header.Set("Location", "https://untrusted.example/")
				return resp, nil
			})}
			p, err := newProtocol("", "fake-bot-token", client)
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.downloadMedia(t.Context(), m)
			switch tc.name {
			case "file base64 hex", "image base64 raw", "plain image transport":
				if err != nil || string(got) != plain {
					t.Fatal("bad plaintext", got, err)
				}
			default:
				if err == nil || tc.sizeError != errors.Is(err, errInboundSize) {
					t.Fatalf("unexpected validation result: %v", err)
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("CDN calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
	for _, name := range []string{"../note.txt", `C:\note.txt`, `..\note.txt`, "a:stream", "line\n.txt", "NUL.txt", "LPT¹.txt", "file.", ".git", "a\u202etxt", strings.Repeat("a", 201)} {
		if safeInboundName(name) {
			t.Errorf("unsafe filename %q accepted", name)
		}
	}
	if !safeInboundName("季度汇总 12.csv") {
		t.Error("ordinary Unicode attachment name rejected")
	}
}

func TestWeixinInboundMediaFailureAndRecovery(t *testing.T) {
	root := t.TempDir()
	control, err := textchannel.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var inputs []textchannel.Inbound
	submits := 0
	ready := false
	h := Host{TextControl: control, ReplyRoutes: routes, Snapshot: func() api.Snapshot {
		if ready {
			return api.Snapshot{Connection: "ready"}
		}
		return api.Snapshot{Connection: "disconnected"}
	}, Recovery: func() api.RecoveryState { return api.RecoveryState{InProgress: !ready} },
		RecordInput: func(in textchannel.Inbound, _ bool) { inputs = append(inputs, in) },
		Submit: func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			submits++
			if len(files) != 1 {
				t.Fatalf("native input had %d files", len(files))
			}
			got, err := os.ReadFile(files[0].Path)
			if err != nil || len(got) == 0 {
				t.Fatalf("submit did not receive an accessible copy: %v", err)
			}
			return routes.Submit(ctx, routeReceiptEngine{}, in, files)
		}}
	b, err := Open(root, h)
	if err != nil {
		t.Fatal(err)
	}
	b.state.BotID, b.state.OwnerID, b.state.BaseURL = "bot", "owner", defaultBase
	img := func(id string) string { return mediaFixtureMessage(id, "owner", "bot", "", mediaFixtureImageItem) }
	bad := mediaFixtureMessage("1", "owner", "bot", "", `{"type":1,"text_item":{"text":"Caption with a broken image"}},`+strings.Replace(mediaFixtureImageItem, "fixture=picture", "fixture=bad", 1))
	// Other owners, groups, other recipients, and a quoted image are ignored.
	ignored := mediaFixtureMessage("90", "someone-else", "bot", "", mediaFixtureImageItem) + "," +
		mediaFixtureMessage("91", "owner", "bot", "group", mediaFixtureImageItem) + "," +
		mediaFixtureMessage("92", "owner", "other-bot", "", mediaFixtureImageItem) + "," +
		mediaFixtureMessage("93", "owner", "bot", "", `{"type":1,"ref_msg":{"message_item":`+mediaFixtureImageItem+`}}`)
	mediaFixtureBatch(t, b, "", "one", bad+","+img("2")+","+img("2")+","+ignored)
	if len(b.state.Inbox) != 2 {
		t.Fatal("unexpected durable queue count", len(b.state.Inbox))
	}
	ciphertext := mediaFixtureCiphertext(t, mediaFixturePNG(t))
	gets, badGets := 0, 0
	var loseConnection func()
	p := &protocol{client: &http.Client{Transport: mediaTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "novac2c.cdn.weixin.qq.com" {
			if r.URL.Query().Get("fixture") == "bad" {
				badGets++
				return mediaResponse(503, nil), nil
			}
			gets++
			if loseConnection != nil {
				loseConnection()
				return nil, context.Canceled
			}
			return mediaResponse(200, ciphertext), nil
		}
		if r.URL.Path == "/ilink/bot/sendmessage" {
			return mediaResponse(200, []byte(`{"ret":0}`)), nil
		}
		return nil, errors.New("unexpected fixture request")
	})}, base: defaultBase}
	b.dispatch(t.Context(), p)
	if gets != 0 || badGets != 0 || submits != 0 {
		t.Fatal("disconnected Runtime dispatched")
	}
	b.Close()
	b, err = Open(root, h)
	if err != nil {
		t.Fatal(err)
	}
	ready = true
	b.dispatch(t.Context(), p)
	if b.Status().Issue != mediaFailed || submits != 0 || badGets != 2 || b.state.Inputs["weixin:bot:1"] != "rejected" ||
		inputs[len(inputs)-1].InputStatus != "rejected" || len(control.Notices()) != 1 {
		t.Fatal("failed CDN read did not settle visibly", b.Status(), submits, badGets, control.Notices())
	}
	if _, ok := routes.Current("runtime", b.endpointLocked()); ok {
		t.Fatal("failed media acquired the reply destination")
	}
	ctx, cancel := context.WithCancel(t.Context())
	loseConnection = cancel
	b.dispatch(ctx, p)
	loseConnection = nil
	if submits != 0 || len(b.state.Inbox) != 1 || b.state.Inputs["weixin:bot:2"] != "" {
		t.Fatal("interrupted CDN read was consumed")
	}
	b.Close()
	b, err = Open(root, h)
	if err != nil || b.Status().Issue != mediaFailed {
		t.Fatal("failure disappeared after reopen", err)
	}
	mediaFixtureBatch(t, b, "one", "two", bad+","+img("2"))
	b.dispatch(t.Context(), p)
	mediaFixtureBatch(t, b, "two", "three", img("2"))
	if len(b.state.Inbox) != 0 || gets != 2 || submits != 1 {
		t.Fatal("expected one native delivery across reconnect and replay", gets, submits)
	}
	if token, ok := routes.Current("runtime", b.endpointLocked()); !ok || !routes.IsInput(token, "weixin:bot:2") {
		t.Fatal("accepted image-only prompt did not acquire the reply destination")
	}
	mediaFixtureBatch(t, b, "three", "four", img("3"))
	b.state.Inputs["weixin:bot:3"] = "dispatching"
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	b, err = Open(root, h)
	if err != nil {
		t.Fatal(err)
	}
	b.dispatch(t.Context(), p)
	mediaFixtureBatch(t, b, "four", "five", img("3"))
	if len(b.state.Inbox) != 0 || gets != 2 || submits != 1 || b.state.Inputs["weixin:bot:3"] != "unknown" {
		t.Fatal("interrupted native write was replayed")
	}
	matches, err := filepath.Glob(filepath.Join(root, ".weixin-incoming-*"))
	if err != nil || len(matches) != 0 {
		t.Fatal("temporary incoming bytes were left behind", matches, err)
	}
}
