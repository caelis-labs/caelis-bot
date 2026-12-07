package eventcallback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestStoreSingleTicketConcurrentRetryAndPostReadIdempotency(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }

	dbPath := filepath.Join(t.TempDir(), "event-callbacks.sqlite")
	store, err := Open(dbPath, Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg, err := store.Register("codex", RegisterRequest{
		ID:      "pr-42",
		Label:   "PR 42 CI",
		Context: "Summarize CI result",
	})
	if err != nil {
		t.Fatal(err)
	}
	if reg.DeliveryToken == "" || reg.Duplicate {
		t.Fatalf("unexpected registration: %+v", reg)
	}
	// Secret token must never be stored in plaintext on disk.
	diskBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(diskBytes, []byte(reg.DeliveryToken)) {
		t.Fatal("delivery secret leaked in plaintext into SQLite file")
	}
	// Identical registration retry must not re-disclose the delivery secret.
	dupReg, err := store.Register("codex", RegisterRequest{
		ID:      "pr-42",
		Label:   "PR 42 CI",
		Context: "Summarize CI result",
	})
	if err != nil || !dupReg.Duplicate || dupReg.DeliveryToken != "" {
		t.Fatalf("duplicate registration disclosed secret or failed: %+v, err=%v", dupReg, err)
	}
	// Conflicting parameters on same ID fail closed.
	if _, err := store.Register("codex", RegisterRequest{ID: "pr-42", Label: "Changed"}); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("expected ErrIDConflict, got %v", err)
	}

	// Race 16 identical deliveries and 8 conflicting payloads concurrently.
	bodyA := []byte(`{"status":"passed","checks":12}`)
	bodyB := []byte(`{"status":"failed","checks":12}`)
	var wg sync.WaitGroup
	receipts := make(chan DeliveryReceipt, 24)
	conflicts := atomic.Int32{}
	var firstWin atomic.Int32

	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, dup, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", bodyA)
			if err != nil {
				if errors.Is(err, ErrTicketUsed) {
					conflicts.Add(1)
					return
				}
				t.Errorf("worker A %d unexpected err: %v", i, err)
				return
			}
			if !dup {
				firstWin.Add(1)
			}
			receipts <- r
		}(i)
	}
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, dup, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", bodyB)
			if err != nil {
				if errors.Is(err, ErrTicketUsed) {
					conflicts.Add(1)
					return
				}
				t.Errorf("worker B %d unexpected err: %v", i, err)
				return
			}
			if !dup {
				firstWin.Add(1)
			}
			receipts <- r
		}(i)
	}
	wg.Wait()
	close(receipts)

	if firstWin.Load() != 1 {
		t.Fatalf("expected exactly 1 primary commit, got %d", firstWin.Load())
	}
	var winner DeliveryReceipt
	winCount := 0
	for r := range receipts {
		if winCount == 0 {
			winner = r
		} else if r != winner {
			t.Fatalf("concurrent retry produced different receipt: %+v vs %+v", r, winner)
		}
		winCount++
	}
	if winCount != 16 && winCount != 8 {
		t.Fatalf("unexpected winner count %d (conflicts=%d)", winCount, conflicts.Load())
	}
	if int(conflicts.Load())+winCount != 24 {
		t.Fatalf("mismatched totals: wins=%d conflicts=%d", winCount, conflicts.Load())
	}
	if n, err := store.UnreadCount("codex"); err != nil || n != 1 {
		t.Fatalf("expected exactly 1 unread letter, got %d, %v", n, err)
	}

	// Read and confirm delivery -> auto-cleanup removes letter body.
	page, err := store.ReadLetterPage("codex", "pr-42", "", 4096)
	if err != nil || !page.Complete || page.ReceiptID != winner.ReceiptID {
		t.Fatalf("read page failed: %+v, %v", page, err)
	}
	cleaned, err := store.ConfirmLetterRange("codex", "pr-42", page.ReceiptID, page.Offset, page.End, page.TotalBytes, page.ResetRanges)
	if err != nil || !cleaned {
		t.Fatalf("expected cleanup on final page confirmation, cleaned=%v err=%v", cleaned, err)
	}
	if n, err := store.UnreadCount("codex"); err != nil || n != 0 {
		t.Fatalf("expected 0 unread after cleanup, got %d, %v", n, err)
	}

	// Late retry with exact original payload AFTER read & cleanup must still
	// return the exact original receipt without recreating an unread letter!
	winningBody := bodyA
	if winner.SHA256 == sha256Hex(bodyB) {
		winningBody = bodyB
	}
	late, dup, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", winningBody)
	if err != nil || !dup || late != winner {
		t.Fatalf("post-read idempotent retry mismatch: got=%+v dup=%v err=%v want=%+v", late, dup, err, winner)
	}
	if n, err := store.UnreadCount("codex"); err != nil || n != 0 {
		t.Fatalf("post-read retry recreated unread letter: %d, %v", n, err)
	}
	// Different body after read still gets ErrTicketUsed.
	otherBody := bodyB
	if bytes.Equal(winningBody, bodyB) {
		otherBody = bodyA
	}
	if _, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", otherBody); !errors.Is(err, ErrTicketUsed) {
		t.Fatalf("expected ErrTicketUsed for conflicting post-read body, got %v", err)
	}
}

func TestBurstCoalescingFixedWindowRateLimitAndActualUnreadCount(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	store, err := Open(filepath.Join(t.TempDir(), "event-callbacks.sqlite"), Options{
		Now:             clock,
		CoalesceWindow:  2 * time.Second,
		MinWakeInterval: 15 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	registerAndDeliver := func(id, label, body string) {
		t.Helper()
		reg, err := store.Register("codex", RegisterRequest{ID: id, Label: label, Context: "Do something secret"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}

	var wakes []Wake
	ready := true
	delivery := WakeDelivery{
		Ready: func() bool { return ready },
		Submit: func(_ context.Context, w Wake) (string, error) {
			wakes = append(wakes, w)
			return "accepted", nil
		},
	}

	// Burst of 4 arrivals across 1.8s: fixed 2s window from first arrival (t+0 -> t+2s).
	registerAndDeliver("e1", "SECRET_LABEL_1", "SECRET_BODY_1")
	now = now.Add(600 * time.Millisecond)
	registerAndDeliver("e2", "SECRET_LABEL_2", "SECRET_BODY_2")
	now = now.Add(600 * time.Millisecond)
	registerAndDeliver("e3", "SECRET_LABEL_3", "SECRET_BODY_3")
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 0 {
		t.Fatalf("woke before fixed coalesce window closed: %+v", wakes)
	}
	now = now.Add(600 * time.Millisecond) // t + 1.8s
	registerAndDeliver("e4", "SECRET_LABEL_4", "SECRET_BODY_4")
	// At t + 2.0s (NOT t + 3.8s — window is FIXED, not sliding!), wake must fire!
	now = now.Add(200 * time.Millisecond)
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 || wakes[0].UnreadCount != 4 {
		t.Fatalf("expected 1 coalesced wake with count=4, got %+v", wakes)
	}
	// Reminder text must be strictly English, show actual unread count only, and
	// never leak labels, IDs, or bodies.
	text := wakes[0].Text
	if !strings.Contains(text, "You have 4 unread local event callbacks.") {
		t.Fatalf("unexpected reminder text: %q", text)
	}
	for _, forbidden := range []string{"SECRET_LABEL", "SECRET_BODY", "e1", "e4", "Do something secret"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("reminder leaked %q: %q", forbidden, text)
		}
	}

	// Subsequent ticks without new arrivals must NOT re-wake.
	now = now.Add(20 * time.Second)
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 {
		t.Fatalf("duplicate wake for already-notified set: %d", len(wakes))
	}

	// Read 2 of the 4 letters; remaining 2 are already notified -> no wake.
	for _, id := range []string{"e1", "e2"} {
		p, err := store.ReadLetterPage("codex", id, "", 4096)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ConfirmLetterRange("codex", id, p.ReceiptID, p.Offset, p.End, p.TotalBytes, p.ResetRanges); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 {
		t.Fatalf("partial read triggered spurious wake: %d", len(wakes))
	}

	// New arrival e5 triggers wake rate-limiting check: first arrive at t+22s (past MinWakeInterval
	// from t+2s), so e5 waits only 2s coalesce window -> wakes at t+24s with actual unread count 3 (e3, e4, e5).
	registerAndDeliver("e5", "Fifth", "body5")
	now = now.Add(2 * time.Second)
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 || wakes[1].UnreadCount != 3 || !strings.Contains(wakes[1].Text, "You have 3 unread local event callbacks.") {
		t.Fatalf("expected second wake with actual unread=3, got %+v", wakes)
	}

	// Rapid arrival e6 right after Wake #2 (at +1s): even after 2s coalesce window
	// (+3s), MinWakeInterval (15s) holds it back until +15s!
	now = now.Add(1 * time.Second)
	registerAndDeliver("e6", "Sixth", "body6")
	now = now.Add(13 * time.Second) // +14s since wake #2 (< 15s)
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 {
		t.Fatalf("rate limit violated at +14s: %d wakes", len(wakes))
	}
	// Bot busy at +15s retains unread until idle!
	ready = false
	now = now.Add(1 * time.Second) // +15s
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 {
		t.Fatalf("woke while Bot busy: %d", len(wakes))
	}
	// Bot becomes idle -> wakes immediately with actual unread count 4 (e3, e4, e5, e6).
	ready = true
	if err := store.Tick(t.Context(), "codex", now, delivery); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 3 || wakes[2].UnreadCount != 4 {
		t.Fatalf("expected wake after idle with unread=4, got %+v", wakes)
	}
}

func TestPaginationInterruptionRestartRecoveryAndUTF8Budget(t *testing.T) {
	now := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	dbPath := filepath.Join(t.TempDir(), "event-callbacks.sqlite")

	store, err := Open(dbPath, Options{Now: clock, CoalesceWindow: time.Second, MinWakeInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}

	// Mix multi-byte UTF-8 and HTML-escaped chars to exercise both rune boundary
	// slicing and JSON output budget shrinking.
	payload := strings.Repeat("事件正文<&>🚀\n", 900)
	reg, err := store.Register("caelis", RegisterRequest{ID: "big-letter", Label: "Big report", Context: "Process full report"})
	if err != nil {
		t.Fatal(err)
	}
	receipt, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte(payload))
	if err != nil {
		t.Fatal(err)
	}

	// Page 1 succeeds and is confirmed delivered.
	p1, err := store.ReadLetterPage("caelis", "big-letter", "", 2048)
	if err != nil || p1.Complete || p1.NextCursor == "" || !utf8.ValidString(p1.Body) {
		t.Fatalf("page 1 invalid: %+v err=%v", p1, err)
	}
	cleaned, err := store.ConfirmLetterRange("caelis", "big-letter", p1.ReceiptID, p1.Offset, p1.End, p1.TotalBytes, p1.ResetRanges)
	if err != nil || cleaned {
		t.Fatalf("page 1 should not auto-clean: cleaned=%v err=%v", cleaned, err)
	}

	// Page 2 is read, BUT transport fails (ConfirmLetterRange NOT called!).
	p2, err := store.ReadLetterPage("caelis", "big-letter", p1.NextCursor, 2048)
	if err != nil || p2.Complete || p2.NextCursor == "" || !utf8.ValidString(p2.Body) {
		t.Fatalf("page 2 invalid: %+v err=%v", p2, err)
	}

	// Simulate crash/restart mid-pagination!
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Open(dbPath, Options{Now: clock, CoalesceWindow: time.Second, MinWakeInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()

	// Letter must still be unread after restart, and restarted runtime must wake once idle.
	if n, err := restarted.UnreadCount("caelis"); err != nil || n != 1 {
		t.Fatalf("letter lost on restart: unread=%d err=%v", n, err)
	}
	var restartedWakes []Wake
	now = now.Add(2 * time.Second)
	if err := restarted.Tick(t.Context(), "caelis", now, WakeDelivery{
		Ready: func() bool { return true },
		Submit: func(_ context.Context, w Wake) (string, error) {
			restartedWakes = append(restartedWakes, w)
			return "accepted", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(restartedWakes) != 1 || restartedWakes[0].UnreadCount != 1 || !strings.Contains(restartedWakes[0].Text, "You have 1 unread local event callback.") {
		t.Fatalf("expected restart wake with unread=1, got %+v", restartedWakes)
	}

	// Resume from p1.NextCursor across restart and collect the remaining pages!
	var rebuilt strings.Builder
	rebuilt.WriteString(p1.Body)
	cursor := p1.NextCursor
	for range 200 {
		page, err := restarted.ReadLetterPage("caelis", "big-letter", cursor, 2048)
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(page.Body) {
			t.Fatal("invalid UTF-8 slice")
		}
		rawPage, _ := json.Marshal(page)
		if len(rawPage) > MaxReadJSONBudgetBytes {
			t.Fatalf("page exceeded JSON budget: %d", len(rawPage))
		}
		rebuilt.WriteString(page.Body)
		cleaned, err := restarted.ConfirmLetterRange("caelis", "big-letter", page.ReceiptID, page.Offset, page.End, page.TotalBytes, page.ResetRanges)
		if err != nil {
			t.Fatal(err)
		}
		if page.Complete {
			if !cleaned {
				t.Fatal("final confirmed page did not auto-clean letter")
			}
			break
		}
		if cleaned {
			t.Fatal("intermediate page auto-cleaned letter prematurely")
		}
		cursor = page.NextCursor
	}
	if rebuilt.String() != payload {
		t.Fatalf("rebuilt payload length %d != original %d", rebuilt.Len(), len(payload))
	}
	if n, err := restarted.UnreadCount("caelis"); err != nil || n != 0 {
		t.Fatalf("expected 0 unread after complete resumed read, got %d, %v", n, err)
	}
	ticket, ok, err := restarted.GetTicket("caelis", "big-letter")
	if err != nil || !ok || ticket.Status != StatusRead || ticket.Unread || ticket.ReceiptID != receipt.ReceiptID {
		t.Fatalf("unexpected post-read ticket metadata: %+v ok=%v err=%v", ticket, ok, err)
	}
	if _, err := restarted.ReadLetterPage("caelis", "big-letter", "", 2048); !errors.Is(err, ErrNotUnread) {
		t.Fatalf("expected ErrNotUnread after auto-cleanup, got %v", err)
	}
}

func TestQuotasExpiryCleanupAndUnknownWakeReconciliation(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	dbPath := filepath.Join(t.TempDir(), "event-callbacks.sqlite")

	store, err := Open(dbPath, Options{
		Now:                   clock,
		MaxActiveTickets:      2,
		MaxUnreadLetters:      2,
		MaxUnreadBytes:        100,
		MaxBodyBytes:          64,
		DefaultTicketTTL:      time.Minute,
		UnreadLetterRetention: 2 * time.Minute,
		SettledRetention:      5 * time.Minute,
		CoalesceWindow:        time.Second,
		MinWakeInterval:       time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	r1, err := store.Register("codex", RegisterRequest{ID: "t1", TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := store.Register("codex", RegisterRequest{ID: "t2", TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	// Active ticket quota enforced.
	if _, err := store.Register("codex", RegisterRequest{ID: "t3", TTLSeconds: 60}); !errors.Is(err, ErrTicketLimit) {
		t.Fatalf("expected ErrTicketLimit, got %v", err)
	}
	// Oversized payload fails without consuming ticket.
	if _, _, err := store.Deliver(r1.Ticket.TicketID, r1.DeliveryToken, "text/plain", bytes.Repeat([]byte("a"), 65)); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
	// Deliver 60 bytes to t1 (succeeds).
	if _, _, err := store.Deliver(r1.Ticket.TicketID, r1.DeliveryToken, "text/plain", bytes.Repeat([]byte("a"), 60)); err != nil {
		t.Fatal(err)
	}
	// Deliver 50 bytes to t2 exceeds MaxUnreadBytes (100) without consuming t2.
	if _, _, err := store.Deliver(r2.Ticket.TicketID, r2.DeliveryToken, "text/plain", bytes.Repeat([]byte("b"), 50)); !errors.Is(err, ErrInboxStorageFull) {
		t.Fatalf("expected ErrInboxStorageFull, got %v", err)
	}
	// Smaller payload (30 bytes) succeeds on the still-unconsumed t2.
	if _, _, err := store.Deliver(r2.Ticket.TicketID, r2.DeliveryToken, "text/plain", bytes.Repeat([]byte("b"), 30)); err != nil {
		t.Fatal(err)
	}

	// Simulate an unknown wake receipt across restart: must reconcile original ID before sending any new wake.
	now = now.Add(2 * time.Second)
	var firstWakeID string
	if err := store.Tick(t.Context(), "codex", now, WakeDelivery{
		Ready: func() bool { return true },
		Submit: func(_ context.Context, w Wake) (string, error) {
			firstWakeID = w.ID
			return "unknown", errors.New("transport lost")
		},
	}); err == nil || firstWakeID == "" {
		t.Fatalf("expected unknown wake submit error, wakeID=%q err=%v", firstWakeID, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Open(dbPath, Options{
		Now:                   clock,
		MaxActiveTickets:      2,
		MaxUnreadLetters:      2,
		MaxUnreadBytes:        100,
		MaxBodyBytes:          64,
		DefaultTicketTTL:      time.Minute,
		UnreadLetterRetention: 2 * time.Minute,
		SettledRetention:      5 * time.Minute,
		CoalesceWindow:        time.Second,
		MinWakeInterval:       time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()

	var secondSubmits int
	var receiptOutcome = "unknown"
	var settledIDs []string
	d := WakeDelivery{
		Ready: func() bool { return true },
		Receipt: func(id string) string {
			if id != firstWakeID {
				t.Fatalf("reconciled wrong wake ID: %q != %q", id, firstWakeID)
			}
			return receiptOutcome
		},
		Submit: func(_ context.Context, w Wake) (string, error) {
			secondSubmits++
			return "accepted", nil
		},
		Settled: func(ids []string) { settledIDs = append(settledIDs, ids...) },
	}
	// While receipt is still unknown, must NOT send another wake!
	if err := restarted.Tick(t.Context(), "codex", now, d); err != nil || secondSubmits != 0 {
		t.Fatalf("replayed wake while original receipt unknown: submits=%d err=%v", secondSubmits, err)
	}
	// Once original receipt settles as accepted, settledIDs is notified and unread letters can wake after MinWakeInterval.
	receiptOutcome = "accepted"
	now = now.Add(2 * time.Second)
	if err := restarted.Tick(t.Context(), "codex", now, d); err != nil {
		t.Fatal(err)
	}
	if len(settledIDs) == 0 || settledIDs[0] != firstWakeID {
		t.Fatalf("expected original wake ID settled, got %v", settledIDs)
	}

	// Expire unread letters past UnreadLetterRetention -> auto-deleted!
	now = now.Add(3 * time.Minute)
	if err := restarted.Cleanup(now); err != nil {
		t.Fatal(err)
	}
	if n, err := restarted.UnreadCount("codex"); err != nil || n != 0 {
		t.Fatalf("expired unread letters not cleaned: %d, %v", n, err)
	}
	// Expire settled tombstones past SettledRetention -> completely drained!
	now = now.Add(6 * time.Minute)
	if err := restarted.Cleanup(now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := restarted.GetTicket("codex", "t1"); err != nil || ok {
		t.Fatalf("settled tombstone survived retention: ok=%v err=%v", ok, err)
	}
	if next := restarted.NextCheck("codex", now); !next.IsZero() {
		t.Fatalf("idle drained store still scheduled timer: %v", next)
	}
}

func TestLoopbackHTTPProtocolCapabilityIsolationAndRestartPortReuse(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	svc, err := Start(root, Options{Now: clock, MaxBodyBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	firstAddr := svc.Addr()

	regA, urlA, err := svc.Register("codex", RegisterRequest{ID: "alpha", Label: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	regB, urlB, err := svc.Register("codex", RegisterRequest{ID: "beta", Label: "Beta"})
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Delivery token CANNOT read, list, delete, or renew tickets via HTTP!
	for _, tc := range []struct {
		method, url string
		wantStatus  int
	}{
		{http.MethodGet, urlA, http.StatusMethodNotAllowed},
		{http.MethodDelete, urlA, http.StatusMethodNotAllowed},
		{http.MethodPut, urlA, http.StatusMethodNotAllowed},
		{http.MethodGet, "http://" + firstAddr + "/v1/callbacks", http.StatusNotFound},
		{http.MethodGet, "http://" + firstAddr + "/v1/inbox", http.StatusNotFound},
		{http.MethodPost, "http://" + firstAddr + "/v1/callbacks", http.StatusNotFound},
		{http.MethodPost, urlA + "/renew", http.StatusNotFound},
		{http.MethodPost, urlA + "/read", http.StatusNotFound},
	} {
		req, _ := http.NewRequest(tc.method, tc.url, nil)
		req.Header.Set("Authorization", "Bearer "+regA.DeliveryToken)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.url, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.wantStatus {
			t.Fatalf("%s %s: status=%d want=%d", tc.method, tc.url, resp.StatusCode, tc.wantStatus)
		}
	}

	// 2. Cross-ticket token rejected with 401; missing token rejected with 401.
	for _, header := range []string{"", "Bearer wrong", "Bearer " + regB.DeliveryToken} {
		req, _ := http.NewRequest(http.MethodPost, urlA, strings.NewReader(`{"x":1}`))
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("auth %q: status=%d want=401", header, resp.StatusCode)
		}
	}

	// 3. Browser Origin / Sec-Fetch-Site / spoofed Host rejected with 403.
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Host = "evil.example:80" },
	} {
		req, _ := http.NewRequest(http.MethodPost, urlA, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+regA.DeliveryToken)
		mutate(req)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", resp.StatusCode)
		}
	}

	// 4. Valid POST delivers once; exact retry returns same receipt; different body returns 409.
	post := func(url, token, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	code1, out1 := post(urlA, regA.DeliveryToken, `{"ok":1}`)
	code2, out2 := post(urlA, regA.DeliveryToken, `{"ok":1}`)
	code3, _ := post(urlA, regA.DeliveryToken, `{"ok":2}`)
	if code1 != http.StatusOK || code2 != http.StatusOK || code3 != http.StatusConflict {
		t.Fatalf("codes=%d,%d,%d", code1, code2, code3)
	}
	if out1["receiptId"] == "" || out1["receiptId"] != out2["receiptId"] {
		t.Fatalf("retry receipt mismatch: %+v vs %+v", out1, out2)
	}

	// 5. Restart service on same root: rebinds the exact saved loopback port, so
	// an in-flight watcher holding urlB from before restart can still deliver!
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Start(root, Options{Now: clock, MaxBodyBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if restarted.Addr() != firstAddr {
		t.Fatalf("restarted listener changed addr: %q -> %q", firstAddr, restarted.Addr())
	}
	codeB, outB := post(urlB, regB.DeliveryToken, `{"afterRestart":true}`)
	if codeB != http.StatusOK || outB["callbackId"] != "beta" {
		t.Fatalf("delivery to pre-restart URL failed: status=%d body=%+v", codeB, outB)
	}
	if n, err := restarted.UnreadCount("codex"); err != nil || n != 2 {
		t.Fatalf("expected 2 unread across restart, got %d, %v", n, err)
	}
}

func TestStandardExternalClientsPythonNodeCurlDeliver(t *testing.T) {
	root := t.TempDir()
	svc, err := Start(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	clients := []struct {
		name string
		bin  string
		run  func(url, token string) *exec.Cmd
	}{
		{
			name: "curl",
			bin:  "curl",
			run: func(url, token string) *exec.Cmd {
				return exec.Command("curl", "-fsS", "-X", "POST", url,
					"-H", "Authorization: Bearer "+token,
					"-H", "Content-Type: application/json",
					"--data", `{"client":"curl","ok":true}`)
			},
		},
		{
			name: "python3",
			bin:  "python3",
			run: func(url, token string) *exec.Cmd {
				script := `import os, urllib.request
req = urllib.request.Request(
    os.environ["CB_URL"],
    data=b'{"client":"python3","ok":true}',
    headers={"Authorization": "Bearer " + os.environ["CB_TOKEN"], "Content-Type": "application/json"},
    method="POST",
)
with urllib.request.urlopen(req, timeout=5) as resp:
    print(resp.read().decode())`
				cmd := exec.Command("python3", "-c", script)
				cmd.Env = append(os.Environ(), "CB_URL="+url, "CB_TOKEN="+token)
				return cmd
			},
		},
		{
			name: "node",
			bin:  "node",
			run: func(url, token string) *exec.Cmd {
				script := `fetch(process.env.CB_URL, {
  method: "POST",
  headers: { Authorization: "Bearer " + process.env.CB_TOKEN, "Content-Type": "application/json" },
  body: JSON.stringify({ client: "node", ok: true }),
}).then(async r => { if (!r.ok) process.exit(1); console.log(await r.text()); });`
				cmd := exec.Command("node", "-e", script)
				cmd.Env = append(os.Environ(), "CB_URL="+url, "CB_TOKEN="+token)
				return cmd
			},
		},
	}

	tested := 0
	for _, tc := range clients {
		if _, err := exec.LookPath(tc.bin); err != nil {
			t.Logf("skipping %s: %v", tc.name, err)
			continue
		}
		tested++
		reg, url, err := svc.Register("codex", RegisterRequest{ID: "client-" + tc.name, Label: tc.name})
		if err != nil {
			t.Fatal(err)
		}
		out, err := tc.run(url, reg.DeliveryToken).CombinedOutput()
		if err != nil {
			t.Fatalf("%s failed: %v\n%s", tc.name, err, string(out))
		}
		var receipt map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(out), &receipt); err != nil || receipt["ok"] != true || receipt["callbackId"] != "client-"+tc.name {
			t.Fatalf("%s unexpected response: %s", tc.name, string(out))
		}
		page, err := svc.ReadLetterPage("codex", "client-"+tc.name, "", 4096)
		if err != nil || !strings.Contains(page.Body, `"client":"`+tc.name+`"`) {
			t.Fatalf("%s delivered body mismatch: %+v err=%v", tc.name, page, err)
		}
	}
	if tested == 0 {
		t.Fatal("expected at least one standard client (curl/python3/node) on host")
	}
}
