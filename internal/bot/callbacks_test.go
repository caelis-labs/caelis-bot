package bot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
	"github.com/caelis-labs/caelis-bot/internal/testsupport/callbackfixture"
)

func scheduleTick(t *testing.T, r *Runtime) {
	t.Helper()
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (r *Runtime) unreadCallbackCount() int {
	n, err := r.eventCallbackService().UnreadCount(r.provider)
	if err != nil {
		return -1
	}
	return n
}

func callbackFixture(t *testing.T) (*Runtime, *fakeEngine, func(time.Duration), map[string]callbackfixture.Ticket) {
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
	requests := []callbackfixture.Request{{ID: "other-pending"}}
	for i := 1; i <= 4; i++ {
		requests = append(requests, callbackfixture.Request{ID: fmt.Sprintf("evt-%d", i), Label: fmt.Sprintf("Event %d", i), Context: fmt.Sprintf("Handle event %d", i), TTLSeconds: 600})
	}
	tickets := callbackfixture.Seed(t, filepath.Dir(r.path), r.provider, *now, requests...)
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
	return r, engine, func(d time.Duration) { mu.Lock(); *now = now.Add(d); mu.Unlock() }, tickets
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
	r, engine, advance, regs := callbackFixture(t)

	ctxOut := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"context"}}`)
	if ctxOut.StructuredContent["eventCallbackAvailable"] != false || ctxOut.StructuredContent["unreadCallbacks"] != 0 {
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

	for _, raw := range []string{
		`{"request":{"type":"callback","id":"new"}}`,
		`{"request":{"type":"callback","id":"evt-1","ttlSeconds":601}}`,
		`{"request":{"type":"callback","id":"evt-1","seconds":3,"context":"not a timer"}}`,
	} {
		result := r.CallTool(t.Context(), "bot_schedule_update", []byte(raw))
		if !result.IsError || result.StructuredContent["delivery"] != nil {
			t.Fatal("stale request created or renewed a ticket")
		}
	}
	if _, ok, err := r.eventCallbackService().GetTicket(r.provider, "new"); err != nil || ok || len(r.events.Snapshot().Plans) != 0 {
		t.Fatal("rejected callback created an arrangement")
	}
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("evt-%d", i)
		// Duplicate registration returns duplicate=true without re-disclosing token.
		dup := invokeCompact(t, r, "bot_schedule_update", fmt.Sprintf(
			`{"request":{"type":"callback","id":%q,"label":"Event %d","context":"Handle event %d","ttlSeconds":600}}`, id, i, i,
		))
		if dup.StructuredContent["duplicate"] != true || dup.StructuredContent["delivery"] != nil || dup.StructuredContent["expiresAt"] != regs[id].ExpiresAt.Format(time.RFC3339) {
			t.Fatalf("duplicate registration leaked token: %+v", dup.StructuredContent)
		}
	}

	// Revoke evt-4 before delivery -> 410 Gone on HTTP POST.
	invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"remove","automation":"callback:evt-4"}}`)
	if code := post(regs["evt-4"].URL, "Bearer "+regs["evt-4"].DeliveryToken, `{"late":true}`); code != http.StatusGone {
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
		if code := post(regs[id].URL, "Bearer "+regs[id].DeliveryToken, payload); code != http.StatusOK {
			t.Fatalf("deliver %s status=%d", id, code)
		}
		// Exact retry returns 200 without duplicating unread count.
		if code := post(regs[id].URL, "Bearer "+regs[id].DeliveryToken, payload); code != http.StatusOK {
			t.Fatalf("retry %s status=%d", id, code)
		}
		advance(300 * time.Millisecond)
	}
	// After fixed 2s coalesce window while busy, no wake is sent and unread=3 is retained.
	advance(2 * time.Second)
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
	for _, d := range r.Definitions() {
		if strings.Contains(string(d.InputSchema), "read_callback") {
			t.Fatal("retired callback action advertised")
		}
	}
	okRead := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read","handle":"letter:evt-1"}}`)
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

	ticket := callbackfixture.Seed(t, root, "codex", now, callbackfixture.Request{ID: "paged-cb", Label: "Paged", Context: "Collect full body"})["paged-cb"]
	r1, _, svc1, b1 := openInstance()
	// Build a multi-page UTF-8 payload with a unique marker in page 2.
	payload := strings.Repeat("PAGE1-中文-", 60) + "MARKER_PAGE2_INTERRUPT" + strings.Repeat("-TAIL-🚀", 120)
	req, _ := http.NewRequest(http.MethodPost, ticket.URL, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+ticket.DeliveryToken)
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

	if svc2.Addr() != "" {
		t.Fatal("unread history reactivated ingress")
	}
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
	if svc2.Addr() != "" {
		t.Fatal("unread history reactivated ingress")
	}
	if n := r2.unreadCallbackCount(); n != 0 {
		t.Fatalf("letter was not auto-cleaned after final stdio confirmation: unread=%d", n)
	}
}

func TestEventCallbackWakeNotifierLifecycleSchemaAndConcurrency(t *testing.T) {
	root := t.TempDir()
	requests := []callbackfixture.Request{{ID: "wake-a", Label: "A", Context: "ctx-a"}, {ID: "wake-b", Label: "B", Context: "ctx-b"}}
	for i := range 20 {
		requests = append(requests, callbackfixture.Request{ID: fmt.Sprintf("race-cb-%d", i)})
	}
	tickets := callbackfixture.Seed(t, root, "codex", time.Now(), requests...)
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
	regA := tickets["wake-a"]
	if _, _, err := svc.Store().Deliver(regA.TicketID, regA.DeliveryToken, "text/plain", []byte("a")); err != nil {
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
	regB := tickets["wake-b"]
	if _, _, err := svc.Store().Deliver(regB.TicketID, regB.DeliveryToken, "text/plain", []byte("b")); err != nil {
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
	started := make(chan struct{})
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 50 {
			rRace.ConfigureEventCallbacks(svc)
			if i == 0 {
				close(started)
			}
			rRace.ConfigureEventCallbacks(nil)
		}
	}()
	go func() {
		defer wg.Done()
		<-started
		rRace.Stop()
		rRace.ConfigureEventCallbacks(svc)
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			id := fmt.Sprintf("race-cb-%d", i)
			reg := tickets[id]
			if _, _, err := svc.Store().Deliver(reg.TicketID, reg.DeliveryToken, "text/plain", []byte("x")); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Wait()
}

func TestCallbackRegistrationRetired(t *testing.T) {
	found := false
	for _, def := range scheduleDefinitions() {
		if def.Name != "bot_schedule_update" {
			continue
		}
		found = true
		data, err := json.Marshal(def.InputSchema)
		if err != nil || strings.Contains(string(data), `"callback"`) || strings.Contains(def.Description, "callback") {
			t.Fatal("schedule update still advertises callback creation")
		}
	}
	if !found {
		t.Fatal("schedule update missing")
	}
}

func TestReadOnlyCallbackHistoryKeepsTimersAndCalendar(t *testing.T) {
	r, engine, now := fixture(t)
	defer r.Close()
	root := filepath.Dir(r.path)
	ticket := callbackfixture.Seed(t, root, r.provider, *now, callbackfixture.Request{ID: "old"})["old"]
	initial := *now
	writable, err := eventcallback.Start(root, eventcallback.Options{Now: func() time.Time { return initial }})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := writable.Store().Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("old data")); err != nil {
		t.Fatal(err)
	}
	if err := writable.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "event-callbacks.sqlite")
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	svc, err := eventcallback.Start(root, eventcallback.Options{Now: r.now})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	r.ConfigureEventCallbacks(svc)
	page := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"read_callback","id":"old"}}`)
	if page.OnDelivery != nil || page.StructuredContent["readOnly"] != true {
		t.Fatal("promised to acknowledge read-only history")
	}
	if !r.CallTool(t.Context(), "bot_schedule_update", []byte(`{"request":{"type":"remove","automation":"callback:old"}}`)).IsError {
		t.Fatal("read-only removal succeeded")
	}
	invokeCompact(t, r, "bot_schedule_update", `{"request":{"type":"after","seconds":30,"id":"clock","context":"check"}}`)
	saveReminder(t, r, "calendar")
	for _, seconds := range []int{30, 60, 61} {
		*now = initial.Add(time.Duration(seconds) * time.Second)
		scheduleTick(t, r)
	}
	if len(engine.submissions) != 2 || engine.submissions[0].ID == engine.submissions[1].ID || r.State().Wake == nil || r.State().Wake.Status != "accepted" || r.unreadCallbackCount() != 1 {
		t.Fatal("read-only history blocked independent wakes or consumed a letter")
	}
}
