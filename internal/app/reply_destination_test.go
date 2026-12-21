package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

const fixtureReplySession = "fixture-main-session"

type replyEngineFixture struct {
	*testEngine
	guard   sync.Mutex
	view    api.Snapshot
	work    []api.WorkState
	changed chan struct{}
	steered bool
	files   []string
}

func newReplyEngine(view api.Snapshot) *replyEngineFixture {
	return &replyEngineFixture{testEngine: newTestEngine(), view: view, changed: make(chan struct{})}
}

func (e *replyEngineFixture) WorkStates() []api.WorkState {
	e.guard.Lock()
	defer e.guard.Unlock()
	return slices.Clone(e.work)
}

func (e *replyEngineFixture) Snapshot() api.Snapshot {
	e.guard.Lock()
	defer e.guard.Unlock()
	return e.snapshot()
}

func (e *replyEngineFixture) snapshot() api.Snapshot {
	v := e.view
	v.Items = slices.Clone(v.Items)
	return v
}

func (e *replyEngineFixture) WaitSnapshot(ctx context.Context, revision uint64) (api.Snapshot, error) {
	for {
		e.guard.Lock()
		if e.view.Revision != revision {
			v := e.snapshot()
			e.guard.Unlock()
			return v, nil
		}
		changed := e.changed
		e.guard.Unlock()
		select {
		case <-ctx.Done():
			return api.Snapshot{}, ctx.Err()
		case <-changed:
		}
	}
}

func (e *replyEngineFixture) update() {
	e.view.Revision++
	close(e.changed)
	e.changed = make(chan struct{})
}

func (e *replyEngineFixture) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	e.guard.Lock()
	defer e.guard.Unlock()
	e.steered = e.view.CanSteer
	for _, file := range files {
		content, err := os.ReadFile(file.Path)
		if err != nil {
			return api.Receipt{}, err
		}
		e.files = append(e.files, string(content))
	}
	e.view.CanSend, e.view.CanSteer, e.view.Phase = false, true, "working"
	e.view.RuntimeOwner, e.view.ChatOwner = fixtureReplySession, fixtureReplySession
	e.view.CurrentTurn = "fixture-turn"
	e.view.Items = append(e.view.Items, api.Item{ID: "native:" + in.ID, ChatOwner: fixtureReplySession, RequestID: in.ID, Kind: "user", Text: in.Text, Status: "accepted"})
	e.view.LastReceipt = api.Receipt{ID: in.ID, Outcome: "accepted", ChatOwner: fixtureReplySession}
	e.update()
	return e.view.LastReceipt, nil
}

func (e *replyEngineFixture) reply(id, body string, idle bool) {
	e.guard.Lock()
	defer e.guard.Unlock()
	e.view.Items = append(e.view.Items, api.Item{ID: id, ChatOwner: fixtureReplySession, Kind: "assistant", Text: body, Status: "completed", SeenAt: time.Now().UnixMicro(), TurnKey: "fixture-turn"})
	if idle {
		e.view.CanSend, e.view.CanSteer, e.view.Phase = true, false, "completed"
		e.view.CurrentTurn = ""
	}
	e.update()
}

func (e *replyEngineFixture) SystemReceipt(string) api.Receipt { return api.Receipt{} }

func (e *replyEngineFixture) SubmitSystem(_ context.Context, in api.SystemMessage) (api.Receipt, error) {
	if in.Source != api.SystemWorkerResult {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, nil
	}
	e.reply("late-worker-reply", "late Worker result through Telegram", true)
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

type replyPhoneFixture struct {
	mu      sync.Mutex
	wxInput bool
	tgInput bool
	tgQuery bool
	wxSent  []string
	tgSent  []string
}

func (f *replyPhoneFixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	write := func(body string) { _, _ = fmt.Fprint(w, body) }
	switch {
	case strings.HasPrefix(r.Host, "ilinkai.weixin.qq.com"):
		switch filepath.Base(r.URL.Path) {
		case "getupdates":
			var in struct {
				Cursor string `json:"get_updates_buf"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			ready := f.wxInput
			f.mu.Unlock()
			if ready && in.Cursor == "" {
				write(`{"ret":0,"get_updates_buf":"first","msgs":[{"message_id":"100","from_user_id":"wx-owner","to_user_id":"wx-bot","message_type":1,"context_token":"fixture-window","item_list":[{"type":1,"text_item":{"text":"Weixin start"}}]}]}`)
				return
			}
			select {
			case <-r.Context().Done():
			case <-time.After(50 * time.Millisecond):
			}
			write(`{"ret":0}`)
		case "sendmessage":
			var message struct {
				Msg struct {
					Items []struct {
						Text struct {
							Body string `json:"text"`
						} `json:"text_item"`
					} `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&message)
			f.mu.Lock()
			for _, item := range message.Msg.Items {
				f.wxSent = append(f.wxSent, item.Text.Body)
			}
			f.mu.Unlock()
			write(`{"ret":0,"message_id":"500"}`)
		default:
			write(`{"ret":0}`)
		}
	case strings.HasPrefix(r.Host, "api.telegram.org"):
		switch filepath.Base(r.URL.Path) {
		case "getUpdates":
			var in struct{ Offset int }
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			ready, query := f.tgInput, f.tgQuery
			f.mu.Unlock()
			switch {
			case query && in.Offset <= 1:
				write(`{"ok":true,"result":[{"update_id":1,"message":{"message_id":1,"from":{"id":22,"first_name":"Fixture"},"chat":{"id":22,"type":"private"},"text":"/status"}}]}`)
			case ready && in.Offset <= 2:
				write(`{"ok":true,"result":[{"update_id":2,"message":{"message_id":2,"from":{"id":22,"first_name":"Fixture"},"chat":{"id":22,"type":"private"},"caption":"Telegram steer","document":{"file_id":"fixture-file","file_unique_id":"fixture","file_name":"report.txt","file_size":13}}}]}`)
			default:
				select {
				case <-r.Context().Done():
				case <-time.After(50 * time.Millisecond):
				}
				write(`{"ok":true,"result":[]}`)
			}
		case "getFile":
			write(`{"ok":true,"result":{"file_id":"fixture-file","file_unique_id":"fixture","file_size":13,"file_path":"report.txt"}}`)
		case "report.txt":
			write("fixture bytes")
		case "sendMessage", "sendRichMessage", "editMessageText":
			data, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.tgSent = append(f.tgSent, string(data))
			f.mu.Unlock()
			write(`{"ok":true,"result":{"message_id":99,"chat":{"id":22,"type":"private"}}}`)
		default:
			write(`{"ok":true,"result":true}`)
		}
	default:
		http.NotFound(w, r)
	}
}

func (f *replyPhoneFixture) messages() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.wxSent, "\n"), strings.Join(f.tgSent, "\n")
}

func waitReplyFixture(t *testing.T, message string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func pairedPhoneFixture(t *testing.T) (*replyPhoneFixture, string) {
	t.Helper()
	phone := new(replyPhoneFixture)
	server := httptest.NewTLSServer(http.HandlerFunc(phone.serve))
	t.Cleanup(server.Close)
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: server.Certificate().DNSNames[0], MinVersion: tls.VersionTLS12}
	transport.Proxy = nil
	dial := new(net.Dialer)
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	// Both production clients retain their real URLs, request parsing and
	// receipts. Every dial is confined to the isolated TLS fixture.
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original })

	root := t.TempDir()
	for name, data := range map[string]any{
		"runtime.json":  map[string]any{"runtime": "fixture"},
		"weixin.json":   map[string]any{"version": 1, "enabled": true, "binding": "wx-pair", "botId": "wx-bot", "ownerId": "wx-owner", "baseURL": "https://ilinkai.weixin.qq.com", "inputs": map[string]string{}, "outputs": map[string]string{}},
		"telegram.json": map[string]any{"version": 1, "enabled": true, "binding": "tg-pair", "botId": 11, "chatId": 22, "userId": 22, "inputs": map[string]string{}, "messages": map[string]string{}},
	} {
		if err := localstate.Write(filepath.Join(root, name), data); err != nil {
			t.Fatal(err)
		}
	}
	for name, token := range map[string]string{"weixin": "isolated-fixture", "telegram": "11:" + strings.Repeat("x", 35)} {
		secrets := &secretstore.FileStore{Root: filepath.Join(root, "Credentials"), Namespace: name}
		if err := secrets.Save(fmt.Sprintf("%x", sha256.Sum256([]byte(root))), token); err != nil {
			t.Fatal(err)
		}
	}
	return phone, root
}

func TestResidentReplyDestinationThroughPhoneAndMainChat(t *testing.T) {
	phone, root := pairedPhoneFixture(t)
	open := func(engine *replyEngineFixture) *Application {
		t.Helper()
		a, err := newApplication(root, Host{
			Locale:       func() i18n.Locale { return i18n.English },
			ResolveFiles: func([]string) ([]api.InputFile, error) { return nil, nil },
		}, func(id string) (providerFactory, error) {
			return providerFactory{ID: id, Open: func(providerConfig) (api.Engine, error) { return engine, nil }}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Start(); err != nil {
			_ = a.Close()
			t.Fatal(err)
		}
		return a
	}
	engine := newReplyEngine(api.Snapshot{Revision: 1, Connection: "ready", CanSend: true})
	a := open(engine)
	defer func() {
		if t.Failed() {
			wx, tg := phone.messages()
			t.Logf("fixture transport messages: Weixin=%q Telegram=%q Telegram status=%+v", wx, tg, a.Telegram.Status())
			data, _ := os.ReadFile(filepath.Join(root, "telegram.json"))
			t.Logf("fixture Telegram ledger: %s", data)
		}
		_ = a.Close()
	}()
	wx := replyroute.Endpoint{Channel: "weixin", Binding: "wx-pair"}
	tg := replyroute.Endpoint{Channel: "telegram", Binding: "tg-pair"}
	current := func(endpoint replyroute.Endpoint) bool {
		_, ok := a.replyRoutes.Current(fixtureReplySession, endpoint)
		return ok
	}

	engine.reply("upgrade-local", "pre-takeover in local history", true)
	phone.mu.Lock()
	phone.wxInput = true
	phone.mu.Unlock()
	waitReplyFixture(t, "Weixin ingress did not take over", func() bool { return current(wx) })
	engine.reply("wx-reply", "first reply through Weixin", false)
	waitReplyFixture(t, "first reply did not go to Weixin", func() bool {
		wx, _ := phone.messages()
		return strings.Contains(wx, "first reply through Weixin")
	})

	// Read the same shared chat operation used by the Web entry while a
	// phone owns pushes. A Telegram status command also stays on its origin.
	_ = a.Backend.ChatSnapshot(0, "", "")
	phone.mu.Lock()
	phone.tgQuery = true
	phone.mu.Unlock()
	waitReplyFixture(t, "Telegram status did not return to its origin", func() bool {
		_, tg := phone.messages()
		return strings.Contains(tg, "Caelis Bot is online")
	})
	if !current(wx) {
		t.Fatal("a read or command acquired the push destination")
	}
	engine.reply("queued-wx", "old Weixin queued reply", false)
	waitReplyFixture(t, "Weixin reply never reached the delayed queue", func() bool {
		body, _ := os.ReadFile(filepath.Join(root, "weixin.json"))
		return strings.Contains(string(body), "old Weixin queued reply")
	})
	phone.mu.Lock()
	phone.tgInput = true
	phone.mu.Unlock()
	waitReplyFixture(t, "Telegram attachment/steer did not take over", func() bool { return current(tg) })
	engine.guard.Lock()
	steered, files := engine.steered, slices.Clone(engine.files)
	engine.guard.Unlock()
	if !steered || !slices.Equal(files, []string{"fixture bytes"}) {
		t.Fatalf("Telegram update did not deliver its attachment on steer: %t %v", steered, files)
	}

	engine.reply("tg-reply", "Telegram reply before restart", true)
	waitReplyFixture(t, "Telegram did not deliver its reply", func() bool {
		_, tg := phone.messages()
		return strings.Contains(tg, "Telegram reply before restart")
	})
	// A Worker tool receipt only follows the authenticated resident's route.
	// The native item, optional sibling, and Telegram account are fixture data.
	originalCall := api.WithToolInvocation(t.Context(), api.ToolInvocation{
		Provider: "fixture", CallID: "present-fixture-question", Session: "fixture-thread",
		Turn: "fixture-turn", ChatOwner: fixtureReplySession,
	})
	question := api.Item{
		ID: "worker-question:fixture-phone", TurnKey: "original-worker-turn", Kind: "assistant",
		Status: "completed", AsyncCallID: "fixture-native-question",
		AsyncQuestions: []api.AsyncQuestion{
			{Title: "Which isolated candidate should run?", Options: []string{"First candidate", "Second candidate"}},
			{Title: "Unpresented sibling", Options: []string{"Private fixture option"}},
		},
	}
	engine.guard.Lock()
	engine.work = []api.WorkState{{Task: api.Task{ID: "fixture-worker", Status: "working"}, AsyncQuestions: []api.Item{question}}}
	engine.guard.Unlock()
	if _, err := a.textControl.AsyncWorkCard(question, engine.ProviderInfo().ID, "fixture-worker"); err != nil {
		t.Fatal(err)
	}
	receipt, err := a.PresentWorkerQuestion(originalCall, "Q1", nil)
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	waitReplyFixture(t, "presented card did not reach the shared IM under its original resident", func() bool {
		return slices.ContainsFunc(a.channelSnapshot().Items, func(item api.Item) bool {
			return item.ID == question.ID && item.ChatOwner == fixtureReplySession &&
				len(item.QuestionCards) == 1 && slices.Equal(item.QuestionCards[0].Options, question.AsyncQuestions[0].Options)
		})
	})
	waitReplyFixture(t, "Telegram did not confirm the original question", func() bool {
		body, err := os.ReadFile(filepath.Join(root, "telegram.json"))
		if err != nil {
			return false
		}
		var checkpoint struct {
			Messages map[string]struct {
				IDs          []int
				AsyncField   string
				AsyncButtons []string
			}
		}
		if json.Unmarshal(body, &checkpoint) != nil {
			return false
		}
		_, hasLegacySingleton := checkpoint.Messages["item:"+question.ID]
		got := checkpoint.Messages["item:"+question.ID+":q:0"]
		return !hasLegacySingleton && slices.Equal(got.IDs, []int{99}) && got.AsyncField == "Q1" && len(got.AsyncButtons) == 2
	})
	wxBody, tgBody := phone.messages()
	if strings.Contains(wxBody, "Which isolated candidate") ||
		!strings.Contains(tgBody, "First candidate") || !strings.Contains(tgBody, "Second candidate") ||
		strings.Contains(tgBody, "Unpresented sibling") || strings.Contains(tgBody, "Private fixture option") {
		t.Fatal("channel output did not preserve the presented question and its exact options")
	}

	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	engine = newReplyEngine(engine.Snapshot())
	a = open(engine)
	if !current(tg) {
		t.Fatal("restart lost the accepted destination")
	}
	waitReplyFixture(t, "reopened IM lost the presented card provenance", func() bool {
		return slices.ContainsFunc(a.channelSnapshot().Items, func(item api.Item) bool {
			return item.ID == question.ID && item.ChatOwner == fixtureReplySession && len(item.QuestionCards) == 1
		})
	})

	report := api.SystemMessage{ID: "original-worker-result", Source: api.SystemWorkerResult, ReportRuntime: "fixture", Text: "isolated original Worker receipt"}
	if receipt, err := a.SubmitSystem(t.Context(), report); err != nil || receipt.Outcome != "accepted" {
		t.Fatal("Worker result did not go through original system ingress", receipt, err)
	}
	waitReplyFixture(t, "late Worker result did not go to Telegram", func() bool {
		_, tg := phone.messages()
		return strings.Contains(tg, "late Worker result through Telegram")
	})
	_, tgBody = phone.messages()
	if strings.Count(tgBody, "Which isolated candidate should run?") != 1 {
		t.Fatal("confirmed Telegram question replayed after restart")
	}

	if receipt, err := a.Backend.Submit(t.Context(), api.Submission{ID: "desktop-takeover", Text: "Desktop speaks"}); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	if current(tg) || current(wx) {
		t.Fatal("desktop send did not take over locally")
	}
	engine.reply("local-reply", "last reply is local", true)
	want := []string{"pre-takeover in local history", "Weixin start", "first reply through Weixin", "old Weixin queued reply",
		"Telegram steer", "Telegram reply before restart", "late Worker result through Telegram", "Desktop speaks", "last reply is local"}
	waitReplyFixture(t, "shared App/Web main chat did not keep every input and reply", func() bool {
		items := a.Backend.ChatSnapshot(0, "", "").Snapshot.Items
		for _, expected := range want {
			if !slices.ContainsFunc(items, func(item api.Item) bool { return strings.Contains(item.Text, expected) }) {
				return false
			}
		}
		return true
	})
	waitReplyFixture(t, "superseded Weixin queue was not silently retired", func() bool {
		body, _ := os.ReadFile(filepath.Join(root, "weixin.json"))
		return strings.Contains(string(body), "destination_changed")
	})
	wxText, tgText := phone.messages()
	if strings.Contains(wxText, "old Weixin queued reply") || strings.Contains(wxText, "late Worker result") ||
		strings.Contains(tgText, "old Weixin queued reply") || strings.Contains(tgText, "first reply through Weixin") ||
		strings.Contains(wxText+tgText, "pre-takeover") || strings.Contains(wxText+tgText, "last reply is local") ||
		strings.Count(tgText, "Telegram reply before restart") != 1 {
		t.Fatalf("phone delivery replayed or crossed a takeover: Weixin=%q Telegram=%q", wxText, tgText)
	}
}
