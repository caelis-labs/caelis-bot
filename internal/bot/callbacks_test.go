package bot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
)

func scheduleTick(t *testing.T, r *Runtime) {
	t.Helper()
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func callbackFixture(t *testing.T) (*Runtime, *fakeEngine, *time.Time, *eventcallback.Service) {
	t.Helper()
	r, engine, now := fixture(t)
	t.Cleanup(r.Close)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return *now
	}
	r.now = clock
	svc, err := eventcallback.Start(filepath.Dir(r.path), eventcallback.Options{
		Now:             clock,
		CoalesceWindow:  2 * time.Second,
		MinWakeInterval: 15 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	r.ConfigureEventCallbacks(svc)
	return r, engine, now, svc
}

func TestClockOnlyUsesDistinctOccurrences(t *testing.T) {
	r, engine, now := fixture(t)
	t.Cleanup(r.Close)
	start := *now
	invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"after","id":"one","seconds":30,"context":"Once"}}`)
	invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"interval","id":"periodic","seconds":60,"context":"Periodic"}}`)
	*now = start.Add(29 * time.Second)
	scheduleTick(t, r)
	if len(engine.submissions) != 0 || len(r.events.Snapshot().Occurrences) != 0 {
		t.Fatal("early clock wake")
	}
	for i, seconds := range []int{30, 60, 120} {
		*now = start.Add(time.Duration(seconds) * time.Second)
		for range 4 {
			scheduleTick(t, r)
		}
		if len(engine.submissions) != i+1 {
			t.Fatalf("at %ds: got %d wakes", seconds, len(engine.submissions))
		}
	}
	if engine.submissions[1].ID == engine.submissions[2].ID {
		t.Fatal("periodic clock reused an occurrence ID")
	}
}

func TestRetiredShellAndEventRegistrationsRejected(t *testing.T) {
	r, _, _ := fixture(t)
	t.Cleanup(r.Close)
	ctxOut := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"context"}}`)
	body := string(encoded(ctxOut.StructuredContent))
	if strings.Contains(body, "shellObservationAvailable") || !strings.Contains(body, `"eventCallbackAvailable":false`) {
		t.Fatalf("unexpected context payload: %s", body)
	}
	for name, raw := range map[string]string{
		"bot_schedule":        `{"request":{"type":"test","when":"true","sample":{}}}`,
		"bot_schedule_update": `{"request":{"type":"dry_run","observe":"echo {}","when":"true"}}`,
		"bot_event":           `{"request":{"type":"script","id":"old","label":"Old","interpreter":"/bin/sh","script":"echo {}","outputSchema":{"type":"object"}}}`,
	} {
		if !r.CallTool(t.Context(), name, []byte(raw)).IsError {
			t.Fatalf("retired tool request was accepted: %s %s", name, raw)
		}
	}
	for _, raw := range []string{
		`{"request":{"type":"after","id":"no-shell","seconds":1,"context":"Report","observe":"echo {}","when":"true"}}`,
		`{"request":{"type":"interval","id":"no-retain","seconds":60,"retain":true}}`,
		`{"request":{"type":"save","id":"old","label":"Old","prompt":"Wake","trigger":{"type":"event","sources":["clock.minute"],"condition":"true","timeZone":"UTC"}}}`,
	} {
		if !r.CallTool(t.Context(), "bot_schedule_update", []byte(raw)).IsError {
			t.Fatalf("retired schedule registration was accepted: %s", raw)
		}
	}
	if !r.CallTool(t.Context(), "bot_schedule", []byte(`{"request":{"type":"events"}}`)).IsError {
		t.Fatal("retired events list was accepted")
	}
	if len(r.events.Snapshot().Plans) != 0 || len(r.events.Snapshot().Events) != 0 {
		t.Fatal("rejected requests persisted plans")
	}
}

func TestLocalEventCallbackEndToEndToolsCoalescingBusyAndCleanup(t *testing.T) {
	r, engine, now, _ := callbackFixture(t)

	ctxOut := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"context"}}`)
	if ctxOut.StructuredContent["eventCallbackAvailable"] != true || ctxOut.StructuredContent["unreadCallbacks"] != 0 {
		t.Fatalf("unexpected context: %+v", ctxOut.StructuredContent)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	post := func(url, auth, payload string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(payload))
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	type regInfo struct {
		url, auth string
	}
	regs := map[string]regInfo{}
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("evt-%d", i)
		out := invokeCompact(t, r, "bot_schedule_update", fmt.Sprintf(
			`{"request":{"type":"callback","id":%q,"label":"Event %d","context":"Handle event %d","ttlSeconds":600}}`, id, i, i,
		))
		delivery := out.StructuredContent["delivery"].(map[string]any)
		headers := delivery["headers"].(map[string]string)
		regs[id] = regInfo{url: delivery["url"].(string), auth: headers["Authorization"]}

		// Duplicate registration returns duplicate=true without re-disclosing token.
		dup := invokeCompact(t, r, "bot_schedule_update", fmt.Sprintf(
			`{"request":{"type":"callback","id":%q,"label":"Event %d","context":"Handle event %d","ttlSeconds":600}}`, id, i, i,
		))
		if dup.StructuredContent["duplicate"] != true || dup.StructuredContent["delivery"] != nil {
			t.Fatalf("duplicate registration leaked token: %+v", dup.StructuredContent)
		}
	}

	// Revoke evt-4 before delivery -> 410 Gone on HTTP POST.
	invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"remove","automation":"callback:evt-4"}}`)
	if code := post(regs["evt-4"].url, regs["evt-4"].auth, `{"late":true}`); code != http.StatusGone {
		t.Fatalf("revoked callback status=%d want=410", code)
	}

	// List and read metadata must never expose bearer tokens.
	listOut := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"list","kind":"callback"}}`)
	readMeta := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read","handle":"callback:evt-1"}}`)
	for _, raw := range []string{string(encoded(listOut.StructuredContent)), string(encoded(readMeta.StructuredContent))} {
		if strings.Contains(raw, "cbsec_") {
			t.Fatalf("delivery token leaked into read/list output: %s", raw)
		}
	}

	// Burst-deliver evt-1, evt-2, evt-3 while Bot is busy (CanSend=false).
	engine.view.CanSend = false
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("evt-%d", i)
		payload := fmt.Sprintf(`{"index":%d,"secret":"BODY_%d"}`, i, i)
		if code := post(regs[id].url, regs[id].auth, payload); code != http.StatusOK {
			t.Fatalf("deliver %s status=%d", id, code)
		}
		// Exact retry returns 200 without duplicating unread count.
		if code := post(regs[id].url, regs[id].auth, payload); code != http.StatusOK {
			t.Fatalf("retry %s status=%d", id, code)
		}
		*now = now.Add(300 * time.Millisecond)
	}
	// After fixed 2s coalesce window while busy, no wake is sent and unread=3 is retained.
	*now = now.Add(2 * time.Second)
	scheduleTick(t, r)
	if len(engine.submissions) != 0 {
		t.Fatalf("woke busy Bot: %+v", engine.submissions)
	}

	// Bot becomes idle -> one coalesced English wake reporting exact count 3!
	engine.view.CanSend = true
	scheduleTick(t, r)
	if len(engine.submissions) != 1 {
		t.Fatalf("expected 1 coalesced wake, got %d", len(engine.submissions))
	}
	wake := engine.submissions[0]
	if wake.SystemSource != api.SystemCallback || !wake.Scheduled || !wake.HostNotice ||
		!strings.Contains(wake.Text, "You have 3 unread local event callbacks.") ||
		strings.Contains(wake.Text, "BODY_") || strings.Contains(wake.Text, "Event 1") {
		t.Fatalf("unexpected wake message: %+v", wake)
	}

	// Inbox lists 3 items without consuming them.
	inboxOut := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"inbox"}}`)
	inboxData := inboxOut.StructuredContent["data"].(map[string]any)
	if inboxData["total"] != 3 {
		t.Fatalf("unexpected inbox total: %+v", inboxData)
	}

	// Read evt-1 with failed transport delivery -> stays unread; retry with OnDelivery(true) -> auto-cleaned!
	failedRead := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read_callback","id":"evt-1"}}`)
	if failedRead.OnDelivery == nil {
		t.Fatal("read_callback did not attach OnDelivery hook")
	}
	failedRead.OnDelivery(false)
	if r.unreadCallbackCount() != 3 {
		t.Fatalf("failed delivery consumed letter: unread=%d", r.unreadCallbackCount())
	}
	okRead := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read_callback","id":"evt-1"}}`)
	okRead.OnDelivery(true)
	if r.unreadCallbackCount() != 2 {
		t.Fatalf("confirmed read did not auto-clean letter: unread=%d", r.unreadCallbackCount())
	}
	// Reading already-cleaned evt-1 returns callback_not_unread.
	if again := r.CallTool(t.Context(), "bot_schedule", []byte(`{"request":{"type":"read_callback","id":"evt-1"}}`)); !again.IsError {
		t.Fatal("already-read callback returned success")
	}
}

type failOnSubstringWriter struct {
	io.Writer
	match string
}

func (w failOnSubstringWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(w.match)) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(p)
}

func TestPrivateBridgeCallbackPaginationInterruptAndRestartRecovery(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }

	openInstance := func() (*Runtime, *fakeEngine, *eventcallback.Service, *Bridge) {
		r, err := NewForRuntime(filepath.Join(root, "bot.json"), "codex", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.now = clock
		engine := &fakeEngine{view: api.Snapshot{Connection: "ready", Phase: "idle", CanSend: true}, outcome: "accepted"}
		r.BindEngine(engine)
		svc, err := eventcallback.Start(root, eventcallback.Options{
			Now:             clock,
			CoalesceWindow:  time.Second,
			MinWakeInterval: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		r.ConfigureEventCallbacks(svc)
		bridge, err := Serve(r)
		if err != nil {
			t.Fatal(err)
		}
		return r, engine, svc, bridge
	}

	// Stdio writes a delivery marker without waiting for the server to record
	// it. Close intake and join the admitted handlers while their contexts are
	// still live, so restart and assertions follow actual delivery settlement.
	drainBridge := func(b *Bridge) {
		t.Helper()
		if err := b.listener.Close(); err != nil {
			t.Fatal(err)
		}
		<-b.done
		b.wg.Wait()
	}

	r1, _, svc1, b1 := openInstance()
	regOut := invokeCompact(t, r1, "bot_schedule_update", `{"request":{"type":"callback","id":"paged-cb","label":"Paged","context":"Collect full body"}}`)
	delivery := regOut.StructuredContent["delivery"].(map[string]any)
	headers := delivery["headers"].(map[string]string)

	// Build a multi-page UTF-8 payload with a unique marker in page 2.
	payload := strings.Repeat("PAGE1-中文-", 60) + "MARKER_PAGE2_INTERRUPT" + strings.Repeat("-TAIL-🚀", 120)
	req, _ := http.NewRequest(http.MethodPost, delivery["url"].(string), strings.NewReader(payload))
	req.Header.Set("Authorization", headers["Authorization"])
	req.Header.Set("Content-Type", "text/plain")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("deliver failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	callMCP := func(env map[string]string, argsJSON string, writer io.Writer) (map[string]any, error) {
		frames := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_schedule","arguments":%s}}`, argsJSON) + "\n"
		err := runStdio(strings.NewReader(frames), writer, func(key string) string { return env[key] })
		if err != nil {
			return nil, err
		}
		buf := writer.(*bytes.Buffer)
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		var envelope struct {
			Result struct {
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil {
			return nil, err
		}
		return envelope.Result.StructuredContent, nil
	}

	env1 := b1.Config("fixture").Env
	// Page 1 succeeds over the real stdio bridge (small maxBytes=512 to force >=3 pages).
	var p1Buf bytes.Buffer
	p1Res, err := callMCP(env1, `{"request":{"type":"read_callback","id":"paged-cb","maxBytes":512}}`, &p1Buf)
	if err != nil {
		t.Fatal(err)
	}
	p1Data := p1Res["data"].(map[string]any)
	nextCursor := p1Data["nextCursor"].(string)
	if p1Data["complete"] == true || nextCursor == "" {
		t.Fatalf("expected multi-page letter, got %+v", p1Data)
	}

	// Page 2 is interrupted mid-stdio-write -> OnDelivery(false) -> letter stays unread!
	var p2Buf bytes.Buffer
	_, err = callMCP(env1, fmt.Sprintf(`{"request":{"type":"read_callback","id":"paged-cb","cursor":%q,"maxBytes":512}}`, nextCursor),
		failOnSubstringWriter{Writer: &p2Buf, match: "MARKER_PAGE2_INTERRUPT"})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected interrupted page 2 write, got %v", err)
	}

	// Restart Bot and the callback service on the same root after delivery settles.
	drainBridge(b1)
	b1.Close()
	r1.Close()
	if err := svc1.Close(); err != nil {
		t.Fatal(err)
	}

	r2, engine2, svc2, b2 := openInstance()
	defer func() {
		b2.Close()
		r2.Close()
		_ = svc2.Close()
	}()

	if n := r2.unreadCallbackCount(); n != 1 {
		t.Fatalf("unread callback lost on restart: %d", n)
	}
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	scheduleTick(t, r2)
	if len(engine2.submissions) != 1 || !strings.Contains(engine2.submissions[0].Text, "You have 1 unread local event callback.") {
		t.Fatalf("restarted Bot did not receive unread reminder: %+v", engine2.submissions)
	}

	// Resume from nextCursor across restart over the real stdio bridge until complete=true!
	env2 := b2.Config("fixture").Env
	var rebuilt strings.Builder
	rebuilt.WriteString(p1Data["body"].(string))
	cursor := nextCursor
	for range 30 {
		var buf bytes.Buffer
		res, err := callMCP(env2, fmt.Sprintf(`{"request":{"type":"read_callback","id":"paged-cb","cursor":%q,"maxBytes":512}}`, cursor), &buf)
		if err != nil {
			t.Fatal(err)
		}
		data := res["data"].(map[string]any)
		piece := data["body"].(string)
		if !utf8.ValidString(piece) {
			t.Fatal("invalid UTF-8 page")
		}
		rebuilt.WriteString(piece)
		if data["complete"] == true {
			break
		}
		cursor = data["nextCursor"].(string)
	}
	if rebuilt.String() != payload {
		t.Fatalf("rebuilt body mismatch: len=%d want=%d", rebuilt.Len(), len(payload))
	}

	drainBridge(b2)
	if n := r2.unreadCallbackCount(); n != 0 {
		t.Fatalf("letter was not auto-cleaned after final stdio confirmation: unread=%d", n)
	}
}

func TestEventCallbackWakeNotifierLifecycleSchemaAndConcurrency(t *testing.T) {
	root := t.TempDir()
	svc, err := eventcallback.Start(root, eventcallback.Options{
		CoalesceWindow:  20 * time.Millisecond,
		MinWakeInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	newResident := func(name string) (*Runtime, *fakeEngine) {
		r, err := NewForRuntime(filepath.Join(root, name+"-bot.json"), "codex", nil)
		if err != nil {
			t.Fatal(err)
		}
		e := &fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"}
		r.BindEngine(e)
		return r, e
	}

	// Case A: Old instance Stop must NOT clear a newer same-provider instance's notifier.
	rOld, _ := newResident("old")
	rNew, _ := newResident("new")
	defer rNew.Close()
	rOld.ConfigureEventCallbacks(svc)
	rNew.ConfigureEventCallbacks(svc)
	rOld.Stop()
	select {
	case <-rNew.wakeup:
	default:
	}
	regA, err := svc.Store().Register("codex", eventcallback.RegisterRequest{ID: "wake-a", Label: "A", Context: "ctx-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Store().Deliver(regA.Ticket.TicketID, regA.DeliveryToken, "text/plain", []byte("a")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rNew.wakeup:
	case <-time.After(time.Second):
		t.Fatal("old Runtime.Stop cleared new same-provider Runtime wake notifier")
	}

	// Case B: Candidate registration fails and calls Close -> original active instance must STILL receive wakes!
	rCand, _ := newResident("cand")
	rCand.ConfigureEventCallbacks(svc)
	rCand.Close()
	select {
	case <-rNew.wakeup:
	default:
	}
	regB, err := svc.Store().Register("codex", eventcallback.RegisterRequest{ID: "wake-b", Label: "B", Context: "ctx-b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Store().Deliver(regB.Ticket.TicketID, regB.DeliveryToken, "text/plain", []byte("b")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rNew.wakeup:
	case <-time.After(time.Second):
		t.Fatal("candidate Runtime.Close dropped original active Runtime wake notifier")
	}

	// Case C: Verify actual list/inbox/read/read_callback schema & output contract matches events.md.
	if badKind := rNew.CallTool(t.Context(), "bot_schedule", json.RawMessage(`{"request":{"type":"list","kind":"schedule"}}`)); !badKind.IsError {
		t.Fatalf("unexpectedly accepted invalid list kind 'schedule': %+v", badKind)
	}
	for _, validKind := range []string{"registered", "calendar", "callback"} {
		res := rNew.CallTool(t.Context(), "bot_schedule", json.RawMessage(fmt.Sprintf(`{"request":{"type":"list","kind":%q}}`, validKind)))
		if res.IsError {
			t.Fatalf("list kind %q rejected: %+v", validKind, res)
		}
	}
	inbox := invokeCompact(t, rNew, "bot_schedule", `{"request":{"type":"inbox"}}`)
	inboxItems := inbox.StructuredContent["data"].(map[string]any)["items"].([]eventcallback.LetterSummary)
	rawInbox, _ := json.Marshal(inboxItems)
	if strings.Contains(string(rawInbox), `"context"`) {
		t.Fatalf("inbox summary unexpectedly contained context: %s", string(rawInbox))
	}
	meta := invokeCompact(t, rNew, "bot_schedule", `{"request":{"type":"read","handle":"callback:wake-a"}}`)
	rawMeta, _ := json.Marshal(meta.StructuredContent)
	if !strings.Contains(string(rawMeta), `"context":"ctx-a"`) || strings.Contains(string(rawMeta), regA.DeliveryToken) {
		t.Fatalf("read callback metadata mismatch or leaked token: %s", string(rawMeta))
	}
	page := invokeCompact(t, rNew, "bot_schedule", `{"request":{"type":"read_callback","id":"wake-a"}}`)
	rawPage, _ := json.Marshal(page.StructuredContent)
	if !strings.Contains(string(rawPage), `"context":"ctx-a"`) || !strings.Contains(string(rawPage), `"body":"a"`) {
		t.Fatalf("read_callback output mismatch: %s", string(rawPage))
	}

	// Case D: Concurrent ConfigureEventCallbacks / Stop / Deliver must be race-free and never wake stopped runtimes.
	rRace, _ := newResident("race")
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for range 50 {
			rRace.ConfigureEventCallbacks(svc)
			rRace.ConfigureEventCallbacks(nil)
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(time.Millisecond)
		rRace.Stop()
		rRace.ConfigureEventCallbacks(svc)
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			id := fmt.Sprintf("race-cb-%d", i)
			if reg, err := svc.Store().Register("codex", eventcallback.RegisterRequest{ID: id, Label: id}); err == nil {
				_, _, _ = svc.Store().Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte("x"))
			}
		}
	}()
	wg.Wait()
}
