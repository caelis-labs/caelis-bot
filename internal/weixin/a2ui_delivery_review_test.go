package weixin

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func installCardFixture(f *deliveryFixture, script string) {
	f.b.host.Cards = textchannel.NewCardProjector(fstest.MapFS{"a2ui-channel.js": {Data: []byte(script)}})
}

func addToolCard(f *deliveryFixture, id, source string) {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "owned.a2ui")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		f.t.Fatal(err)
	}
	f.add(id, "文件已生成", progressPriority)
	item := &f.snapshot.Items[len(f.snapshot.Items)-1]
	item.Kind = "tool"
	item.Artifacts = []api.Artifact{{ID: id, Name: "owned.a2ui", A2UI: true}}
	f.b.host.Artifact = func(string) (string, error) { return path, nil }
}

const echoCardFixture = `var A2uiChannel = {projectChannelCard: source => source};`

func TestPublishedA2UIWirePreservesOrdinaryFile(t *testing.T) {
	f := newDeliveryFixture(t)
	server := newFileFixture(t)
	f.p = server.protocol()
	fileWindow(f)
	installCardFixture(f, echoCardFixture)
	addToolCard(f, "card", "Visible card")
	resolveCard := f.b.host.Artifact
	ordinary := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(ordinary, []byte("kept ordinary bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	f.snapshot.Items[0].Artifacts = append(f.snapshot.Items[0].Artifacts, api.Artifact{ID: "plain", Name: "report.txt"})
	f.b.host.Artifact = func(id string) (string, error) {
		if id == "plain" {
			return ordinary, nil
		}
		return resolveCard(id)
	}
	f.poll()
	f.advance(ordinaryDelay)
	f.poll()
	waitFileTurn(t, f.b, "turn-card", "plain")
	f.poll()
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.items) != 2 || server.uploads != 1 || server.items[0].Text == nil ||
		server.items[0].Text.Text != "**卡片**\n\nVisible card" || server.items[1].File == nil || server.items[1].File.Name != "report.txt" {
		t.Fatalf("publish should send just the card and ordinary file: %+v", server.items)
	}
}

func TestA2UILegacyProjectionUsesFinalSizeBeforeBatching(t *testing.T) {
	f := newDeliveryFixture(t)
	installCardFixture(f, `var A2uiChannel = {projectChannelCard: source => "Expanded detail ".repeat(106)};`)
	const raw = "<a2ui>\nshort source\n</a2ui>"
	lead := strings.Repeat("A", 1100)
	f.b.mu.Lock()
	f.b.state.Window.Used = windowSendLimit - 1
	f.b.enqueueDeliveryLocked(queuedDelivery{Key: "item:lead", Priority: resultPriority, Body: lead})
	f.b.enqueueDeliveryLocked(queuedDelivery{Key: "item:legacy-card", Priority: resultPriority, Body: raw})
	f.b.mu.Unlock()
	f.poll()
	assertDeliveryTexts(t, f, lead)
	if f.used() != windowSendLimit || f.b.state.Outputs["item:lead"].State != "accepted" ||
		f.b.deliveryAttemptedLocked("item:legacy-card") {
		t.Fatalf("oversize combined delivery changed member receipts: %+v", f.b.state.Outputs)
	}
	recoverDelivery(f, "recover")
	if len(f.sent()) != 2 || !strings.Contains(f.sent()[1], "Expanded detail") ||
		strings.Contains(f.sent()[1], "short source") || f.used() != 1 {
		t.Fatalf("independent card did not recover: sends=%d uses=%d", len(f.sent()), f.used())
	}
}

type blockedCardAssets struct {
	fs.FS
	entered chan struct{}
	resume  chan struct{}
}

func (a blockedCardAssets) Open(name string) (fs.File, error) {
	close(a.entered)
	<-a.resume
	return a.FS.Open(name)
}

func TestA2UILegacyProjectionDoesNotHoldIngressOrReuseOldWindow(t *testing.T) {
	f := newDeliveryFixture(t)
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(resume) })
	f.b.host.Cards = textchannel.NewCardProjector(blockedCardAssets{
		FS: fstest.MapFS{"a2ui-channel.js": {Data: []byte(echoCardFixture)}}, entered: started, resume: resume,
	})
	f.b.mu.Lock()
	f.b.enqueueDeliveryLocked(queuedDelivery{Key: "item:old-prose", Priority: progressPriority, Body: "old prose"})
	f.b.enqueueDeliveryLocked(queuedDelivery{Key: "item:old-card", Priority: progressPriority, Body: "<a2ui>\nold card\n</a2ui>"})
	f.b.mu.Unlock()

	observed := make(chan struct{})
	f.b.host.RecordInput = func(textchannel.Inbound, bool) { close(observed) }
	var calls atomic.Int32
	stopPolling := make(chan struct{})
	incoming := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"ret":0,"get_updates_buf":"new-cursor","msgs":[{"message_id":"new","from_user_id":"owner","to_user_id":"bot","message_type":1,"context_token":"new-token","item_list":[{"type":1,"text_item":{"text":"next input"}}]}]}`))
			return
		}
		select {
		case <-r.Context().Done():
		case <-stopPolling:
		}
	}))
	defer func() {
		close(stopPolling)
		incoming.Close()
	}()
	sent := make(chan struct{})
	go func() { defer close(sent); f.poll() }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("legacy projection did not start")
	}
	ctx, stop := context.WithCancel(t.Context())
	received := make(chan struct{})
	go func() {
		defer close(received)
		f.b.receive(ctx, &protocol{base: incoming.URL, client: incoming.Client(), token: "fixture"})
	}()
	defer func() { stop(); <-received }()
	select {
	case <-observed:
	case <-time.After(5 * time.Second):
		release.Do(func() { close(resume) })
		<-sent
		t.Fatal("authenticated ingress could not durably replace the window while projection was blocked")
	}
	stop()
	release.Do(func() { close(resume) })
	<-sent
	if len(f.sent()) != 0 || f.used() != 0 || f.b.state.Window.ContextToken != "new-token" {
		t.Fatalf("old plan used the new window: sends=%q window=%+v", f.sent(), f.b.state.Window)
	}
	for _, key := range []string{"item:old-prose", "item:old-card"} {
		if got := f.b.state.Outputs[key]; got.State != "superseded" || got.Attempts != 0 {
			t.Fatalf("old candidate acquired a receipt or was batched: key=%s output=%+v", key, got)
		}
	}
}

func TestA2UIHistoryWaitsForFirstWindowButKeepsBoundFinal(t *testing.T) {
	f := newDeliveryFixture(t)
	installCardFixture(f, echoCardFixture)
	addToolCard(f, "history", "prior card")
	read := f.b.host.Artifact
	calls := 0
	f.b.host.Artifact = func(id string) (string, error) { calls++; return read(id) }
	f.b.mu.Lock()
	f.b.state.Window = sendWindow{}
	f.b.mu.Unlock()
	f.poll()
	if calls != 0 || len(f.sent()) != 0 || f.b.state.Outputs["item:history"].State != "skip" {
		t.Fatalf("history was fetched before first input: calls=%d outputs=%+v", calls, f.b.state.Outputs)
	}
	f.window("first")
	f.poll()
	if len(f.sent()) != 0 || calls != 0 {
		t.Fatal("initial window replayed previously filtered history")
	}

	g := newDeliveryFixture(t)
	installCardFixture(g, echoCardFixture)
	g.add("bound", "<a2ui>\noriginal bound result\n</a2ui>", resultPriority)
	g.snapshot.Items[0].SeenAt = 0 // legacy shared IM item without a presentation cursor
	g.b.state.PendingFinal = "bound"
	g.b.state.Delivery.StartAt = 0
	g.b.state.Window.InputAt = 0 // preserve the bound original window even without timestamps
	g.poll()
	if len(g.sent()) != 0 {
		t.Fatal("bound pending final should wait for explicit recovery")
	}
	recoverDelivery(g, "recover")
	assertDeliveryTexts(t, g, "**卡片**\n\noriginal bound result")
}

func TestA2UIRefreshRestoresRetiredToolCardOnlyWhileUseful(t *testing.T) {
	for _, covered := range []bool{false, true} {
		name := "uncovered"
		if covered {
			name = "covered"
		}
		t.Run(name, func(t *testing.T) {
			f := newDeliveryFixture(t)
			installCardFixture(f, echoCardFixture)
			f.add("first", "first reply", resultPriority)
			f.poll()
			addToolCard(f, "tool-card", "Useful tool card")
			f.poll()
			f.window("ordinary-input")
			f.poll()
			if out := f.b.state.Outputs["item:tool-card"]; out.State != "superseded" || out.Reason != "new_input" || out.Attempts != 0 {
				t.Fatalf("fixture didn't retire actual queued tool card: %+v", out)
			}
			if covered {
				f.add("complete", "the result", resultPriority)
				f.snapshot.Items[1].TurnKey = f.snapshot.Items[2].TurnKey
				f.poll()
			}
			f.reopen()
			recoverDelivery(f, "recover")
			f.reopen()
			recoverDelivery(f, "again")
			want := 1
			if covered {
				want = 0
			}
			body := strings.Join(f.sent(), "\n")
			if strings.Count(body, "Useful tool card") != want || strings.Contains(body, "文件已生成") ||
				strings.Count(body, "first reply") != 1 || covered && strings.Count(body, "the result") != 1 {
				t.Fatalf("recovery lost valid card or replayed a result: %q", body)
			}
		})
	}
}

func TestA2UIRefreshContinuesFrozenToolParts(t *testing.T) {
	f := newDeliveryFixture(t)
	installCardFixture(f, `var A2uiChannel = {projectChannelCard: source => source + " " + "a".repeat(1900) + "\n\n" + "b".repeat(1900) + " tail"};`)
	addToolCard(f, "tool-card", "start")
	f.hook = func(body string) string {
		if strings.Contains(body, "start") {
			f.window("during-send")
		}
		return `{"ret":0}`
	}
	f.poll()
	key := "item:tool-card"
	if len(f.sent()) != 1 || len(f.b.state.Delivery.Queue) != 1 || !f.b.state.Delivery.Queue[0].Held ||
		f.b.state.Outputs[key+":0"].State != "accepted" {
		t.Fatalf("fixture didn't freeze a partially accepted tool card: %v %+v", f.b.state.Outputs, f.b.state.Delivery.Queue)
	}
	original := f.b.state.Outputs[key+":0"]
	f.reopen()
	recoverDelivery(f, "recover-frozen")
	if len(f.sent()) != 2 || !strings.HasSuffix(f.sent()[1], " tail") ||
		f.b.state.Outputs[key+":1"].State != "accepted" || f.b.state.Outputs[key+":0"].ClientID != original.ClientID || f.b.state.Outputs[key+":0"].Attempts != original.Attempts || f.b.state.Outputs[key+":0"].ContextToken != original.ContextToken {
		t.Fatalf("frozen recovery must send only the original second part: sends=%d outputs=%+v", len(f.sent()), f.b.state.Outputs)
	}
}

func TestWeixinChunkDistinguishesPipeLessDelimiterFromSetextAndProse(t *testing.T) {
	row := strings.Repeat("行", 410) + "\n"
	for _, tc := range []struct {
		header string
		table  bool
	}{
		{"| 选项 |\n:---:\n", true},
		{"| 选项 |\n| --- |\n", true},
		{"| 选项 |\n---\n", false},
		{"| 一 | 二 |\n:---:\n", false},
		{"普通正文\n这行不是表格\n", false},
	} {
		t.Run(strings.TrimSpace(tc.header), func(t *testing.T) {
			source := tc.header + strings.Repeat(row, 12)
			parts := chunks(source)
			if len(parts) < 2 {
				t.Fatal("fixture should split")
			}
			var original strings.Builder
			for i, part := range parts {
				if !fitsText(part) {
					t.Fatalf("part %d exceeded quota", i)
				}
				if tc.table && i > 0 {
					if !strings.HasPrefix(part, tc.header) {
						t.Fatalf("part %d lost the table header", i)
					}
					part = strings.TrimPrefix(part, tc.header)
				}
				original.WriteString(part)
			}
			if original.String() != source {
				t.Fatal("chunking changed the original Markdown")
			}
		})
	}
}

func TestSettledCardFallbackDoesNotReadAgain(t *testing.T) {
	f := newDeliveryFixture(t)
	installCardFixture(f, `var A2uiChannel = {projectChannelCard: () => { for (;;) {} }};`)
	addToolCard(f, "card", "owned source")
	resolve := f.b.host.Artifact
	reads := 0
	f.b.host.Artifact = func(id string) (string, error) {
		reads++
		return resolve(id)
	}
	f.poll()
	f.advance(ordinaryDelay)
	f.poll()
	assertDeliveryTexts(t, f, "**卡片** · 暂无法显示")
	if f.used() != 1 {
		t.Fatalf("card fallback consumed %d slots, want 1", f.used())
	}
	atSend := reads
	// A new projector has no memory of this card. The durable receipt fences it.
	installCardFixture(f, echoCardFixture)
	f.reopen()
	f.poll()
	assertDeliveryTexts(t, f, "**卡片** · 暂无法显示")
	if reads != atSend {
		t.Fatalf("settled card was resolved again: before reopen=%d after=%d", atSend, reads)
	}
	if atSend != 1 {
		t.Fatalf("file reads = %d, want one read across both attempts", atSend)
	}
}

func TestSettledCardKeepsOrdinaryFileDisposition(t *testing.T) {
	f := newDeliveryFixture(t)
	installCardFixture(f, echoCardFixture)
	f.b.state.Window.Used = windowSendLimit - 1
	path := filepath.Join(t.TempDir(), "owned.a2ui")
	if err := os.WriteFile(path, []byte("Visible card"), 0600); err != nil {
		t.Fatal(err)
	}
	f.b.host.Artifact = func(id string) (string, error) {
		if id != "owned" {
			t.Fatalf("unexpected file read: %q", id)
		}
		return path, nil
	}
	f.add("reply", "", resultPriority)
	item := &f.snapshot.Items[0]
	item.Artifacts = []api.Artifact{{ID: "owned", Name: "owned.a2ui", A2UI: true}, {ID: "report", Name: "report.txt"}}
	f.poll()
	if sent := f.sent(); len(sent) != 1 || !strings.Contains(sent[0], "Visible card") || f.used() != windowSendLimit {
		t.Fatalf("card was not delivered in the last slot: sends=%v uses=%d", sent, f.used())
	}
	f.reopen()
	f.poll()
	for _, q := range f.b.state.Delivery.Queue {
		if q.Key == outputKey(*item)+":files" {
			t.Fatal("settled card created a new file-list reply")
		}
	}
}
