package eventcallback

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestRegisterUntilIdempotentRetryAfterTTLShrinkAndConflictSemantics(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store, err := Open(filepath.Join(t.TempDir(), "event-callbacks.sqlite"), Options{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	until := now.Add(45 * time.Second).Format(time.RFC3339)
	req := RegisterRequest{ID: "until-job", Label: "Until Job", Context: "Check job", Until: until}
	first, err := store.Register("codex", req)
	if err != nil {
		t.Fatalf("initial until register failed: %v", err)
	}
	if first.Duplicate || first.DeliveryToken == "" {
		t.Fatalf("expected fresh ticket with token, got %+v", first)
	}

	// 20s later, remaining TTL is 25s (< MinTicketTTL 30s). Retrying the exact
	// original request must succeed idempotently without re-disclosing the token.
	now = now.Add(20 * time.Second)
	retry, err := store.Register("codex", req)
	if err != nil {
		t.Fatalf("idempotent until retry after 20s failed: %v", err)
	}
	if !retry.Duplicate || retry.DeliveryToken != "" || retry.Ticket.TicketID != first.Ticket.TicketID || !retry.Ticket.ExpiresAt.Equal(first.Ticket.ExpiresAt) || retry.Ticket.Status != StatusPending {
		t.Fatalf("unexpected idempotent retry result: %+v", retry)
	}

	// Same ID with changed until or context must still fail with ErrIDConflict.
	changedUntil := req
	changedUntil.Until = first.Ticket.ExpiresAt.Add(-time.Second).Format(time.RFC3339)
	if _, err := store.Register("codex", changedUntil); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("changed until on existing ID expected ErrIDConflict, got %v", err)
	}
	changedCtx := req
	changedCtx.Context = "different context"
	if _, err := store.Register("codex", changedCtx); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("changed context on existing ID expected ErrIDConflict, got %v", err)
	}

	// A brand-new ID with only 25s remaining must still be rejected by dynamic TTL bounds.
	freshShort := req
	freshShort.ID = "brand-new-short"
	if _, err := store.Register("codex", freshShort); !errors.Is(err, ErrInvalidArguments) {
		t.Fatalf("new ticket with 25s until expected ErrInvalidArguments, got %v", err)
	}

	// After expiry (t+50s), original retry preserves identity and reports StatusExpired
	// without re-disclosing the token; conflicting args still return ErrIDConflict.
	now = now.Add(30 * time.Second)
	expiredRetry, err := store.Register("codex", req)
	if err != nil {
		t.Fatalf("expired original retry failed: %v", err)
	}
	if !expiredRetry.Duplicate || expiredRetry.DeliveryToken != "" || expiredRetry.Ticket.Status != StatusExpired {
		t.Fatalf("expected idempotent expired ticket without token, got %+v", expiredRetry)
	}
	if _, err := store.Register("codex", changedCtx); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("conflicting retry on retained expired ID expected ErrIDConflict, got %v", err)
	}

	// Once settled retention elapses and the tombstone is pruned, the old past
	// until timestamp is treated as a new registration and rejected.
	now = now.Add(store.Options().SettledRetention + time.Minute)
	if _, err := store.Register("codex", req); !errors.Is(err, ErrInvalidArguments) {
		t.Fatalf("past until after tombstone retention expected ErrInvalidArguments, got %v", err)
	}
}

func TestUnknownToAcceptedReconciliationPreciseSetRestartWriteFailureAndLegacySQLite(t *testing.T) {
	t.Run("same-process-unknown-accepted-no-rewake-and-new-letter-wakes", func(t *testing.T) {
		now := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		store, err := Open(filepath.Join(t.TempDir(), "event-callbacks.sqlite"), Options{
			Now: clock, CoalesceWindow: 2 * time.Second, MinWakeInterval: 10 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		deliver := func(id, body string) {
			t.Helper()
			reg, err := store.Register("codex", RegisterRequest{ID: id, Label: id})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte(body)); err != nil {
				t.Fatal(err)
			}
		}

		// Case 1: L1 arrives -> W1 returns unknown -> reconciled accepted -> no duplicate wake for L1.
		deliver("L1", "body-1")
		now = now.Add(2 * time.Second)
		var wakes []Wake
		var settledIDs []string
		receiptOutcome := "unknown"
		d := WakeDelivery{
			Ready: func() bool { return true },
			Submit: func(_ context.Context, w Wake) (string, error) {
				wakes = append(wakes, w)
				if len(wakes) == 1 {
					return "unknown", nil
				}
				return "accepted", nil
			},
			Receipt: func(id string) string { return receiptOutcome },
			Settled: func(ids []string) { settledIDs = append(settledIDs, ids...) },
		}
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 1 || wakes[0].UnreadCount != 1 {
			t.Fatalf("expected W1 with unread=1, got %+v", wakes)
		}

		// Reconcile W1 as accepted without any new letters -> must NOT re-wake L1.
		receiptOutcome = "accepted"
		now = now.Add(time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(settledIDs) != 1 || settledIDs[0] != wakes[0].ID {
			t.Fatalf("expected W1 settled, got %+v", settledIDs)
		}
		now = now.Add(30 * time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 1 {
			t.Fatalf("old unread letter L1 was woken again after unknown->accepted: %+v", wakes)
		}

		// Case 2: L2 arrives -> W2 returns unknown -> L3 arrives WHILE W2 is pending/unknown ->
		// W2 reconciles accepted (marks L1+L2, NOT L3) -> L3 must trigger W3!
		deliver("L2", "body-2")
		now = now.Add(2 * time.Second)
		receiptOutcome = "unknown"
		d.Submit = func(_ context.Context, w Wake) (string, error) {
			wakes = append(wakes, w)
			if len(wakes) == 2 {
				return "unknown", nil
			}
			return "accepted", nil
		}
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 2 || wakes[1].UnreadCount != 2 {
			t.Fatalf("expected W2 with unread=2, got %+v", wakes)
		}

		// New letter L3 arrives while W2 is still unknown.
		now = now.Add(time.Second)
		deliver("L3", "body-3")

		// Reconcile W2 as accepted; L3 must remain unnotified and trigger W3 once rate limit passes.
		receiptOutcome = "accepted"
		now = now.Add(time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 2 {
			t.Fatalf("W3 fired before rate limit elapsed: %+v", wakes)
		}
		now = now.Add(10 * time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 3 || wakes[2].UnreadCount != 3 {
			t.Fatalf("expected W3 covering new letter L3 (unread=3), got %+v", wakes)
		}
		// No further duplicate wakes after W3 accepted.
		now = now.Add(30 * time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 3 {
			t.Fatalf("unexpected extra wake after W3: %+v", wakes)
		}
	})

	t.Run("restart-reconciles-original-set-without-marking-new-letter", func(t *testing.T) {
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		dbPath := filepath.Join(t.TempDir(), "event-callbacks.sqlite")
		s1, err := Open(dbPath, Options{Now: clock, CoalesceWindow: 2 * time.Second, MinWakeInterval: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		reg1, err := s1.Register("caelis", RegisterRequest{ID: "r1", Label: "r1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s1.Deliver(reg1.Ticket.TicketID, reg1.DeliveryToken, "text/plain", []byte("one")); err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Second)
		var firstWake Wake
		if err := s1.Tick(t.Context(), "caelis", now, WakeDelivery{
			Ready:  func() bool { return true },
			Submit: func(_ context.Context, w Wake) (string, error) { firstWake = w; return "unknown", nil },
		}); err != nil {
			t.Fatal(err)
		}
		if firstWake.ID == "" {
			t.Fatal("expected first wake ID")
		}
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		// Restart with the persisted unknown wake; reconcile accepted -> r1 must NOT re-wake.
		s2, err := Open(dbPath, Options{Now: clock, CoalesceWindow: 2 * time.Second, MinWakeInterval: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		defer s2.Close()

		// Deliver r2 after restart while firstWake is still unreconciled.
		reg2, err := s2.Register("caelis", RegisterRequest{ID: "r2", Label: "r2"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s2.Deliver(reg2.Ticket.TicketID, reg2.DeliveryToken, "text/plain", []byte("two")); err != nil {
			t.Fatal(err)
		}

		var postRestartWakes []Wake
		var settled []string
		d2 := WakeDelivery{
			Ready: func() bool { return true },
			Receipt: func(id string) string {
				if id == firstWake.ID {
					return "accepted"
				}
				return "unknown"
			},
			Submit: func(_ context.Context, w Wake) (string, error) {
				postRestartWakes = append(postRestartWakes, w)
				return "accepted", nil
			},
			Settled: func(ids []string) { settled = append(settled, ids...) },
		}
		now = now.Add(time.Second)
		if err := s2.Tick(t.Context(), "caelis", now, d2); err != nil {
			t.Fatal(err)
		}
		if len(settled) != 1 || settled[0] != firstWake.ID {
			t.Fatalf("expected original wake settled after restart, got %+v", settled)
		}
		// Advance past MinWakeInterval: r2 arrived after firstWake was created, so it must wake!
		now = now.Add(10 * time.Second)
		if err := s2.Tick(t.Context(), "caelis", now, d2); err != nil {
			t.Fatal(err)
		}
		if len(postRestartWakes) != 1 || postRestartWakes[0].UnreadCount != 2 {
			t.Fatalf("expected single wake for post-pending arrival r2 (unread=2), got %+v", postRestartWakes)
		}
	})

	t.Run("write-failure-during-reconcile-and-post-submit-recovers-cleanly", func(t *testing.T) {
		now := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		store, err := Open(filepath.Join(t.TempDir(), "event-callbacks.sqlite"), Options{
			Now: clock, CoalesceWindow: time.Second, MinWakeInterval: 5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		reg, err := store.Register("codex", RegisterRequest{ID: "wf-1", Label: "wf-1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte("wf")); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)

		// Inject a SQLite write failure right before Step 6 settles an accepted Submit.
		var wakes []Wake
		var settled []string
		d := WakeDelivery{
			Ready: func() bool { return true },
			Submit: func(_ context.Context, w Wake) (string, error) {
				wakes = append(wakes, w)
				if _, err := store.db.Exec(`CREATE TRIGGER block_wake_update BEFORE UPDATE ON callback_wakes BEGIN SELECT RAISE(ABORT, 'injected_write_failure'); END`); err != nil {
					t.Fatal(err)
				}
				return "accepted", nil
			},
			Receipt: func(id string) string {
				if len(wakes) > 0 && id == wakes[0].ID {
					return "accepted"
				}
				return "unknown"
			},
			Settled: func(ids []string) { settled = append(settled, ids...) },
		}
		if err := store.Tick(t.Context(), "codex", now, d); err == nil {
			t.Fatal("expected write failure error from Step 6")
		}
		if len(settled) != 0 {
			t.Fatalf("Settled must not fire when reconciliation write fails: %+v", settled)
		}

		// While write failure persists, reconciling again fails cleanly without duplicating wakes or calling Settled.
		now = now.Add(time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err == nil {
			t.Fatal("expected write failure error during Step 1 reconcile")
		}
		if len(wakes) != 1 || len(settled) != 0 {
			t.Fatalf("unexpected side effect during failed reconcile: wakes=%d settled=%v", len(wakes), settled)
		}

		// Remove the write fault: next Tick reconciles the leftover dispatching row via Receipt,
		// marks wf-1 notified, calls Settled once, and never re-wakes wf-1!
		if _, err := store.db.Exec(`DROP TRIGGER block_wake_update`); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatalf("recovery reconcile failed: %v", err)
		}
		if len(settled) != 1 || settled[0] != wakes[0].ID {
			t.Fatalf("expected single Settled callback after recovery, got %+v", settled)
		}
		now = now.Add(30 * time.Second)
		if err := store.Tick(t.Context(), "codex", now, d); err != nil {
			t.Fatal(err)
		}
		if len(wakes) != 1 {
			t.Fatalf("duplicate wake after recovered reconciliation: %+v", wakes)
		}
	})

	t.Run("concurrent-ticks-serialized-and-legacy-sqlite-upgraded", func(t *testing.T) {
		// Create a pre-upgrade SQLite database lacking pending_wake_receipts_json.
		dbPath := filepath.Join(t.TempDir(), "legacy-callbacks.sqlite")
		rawDB, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rawDB.Exec(`
			CREATE TABLE callback_tickets (
				provider TEXT NOT NULL, callback_id TEXT NOT NULL, ticket_id TEXT NOT NULL UNIQUE,
				token_hash TEXT NOT NULL, fingerprint TEXT NOT NULL, label TEXT NOT NULL, context TEXT NOT NULL,
				origin_requests_json TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL,
				created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, settled_at INTEGER NOT NULL DEFAULT 0,
				receipt_id TEXT NOT NULL DEFAULT '', received_at INTEGER NOT NULL DEFAULT 0,
				content_type TEXT NOT NULL DEFAULT '', body_bytes INTEGER NOT NULL DEFAULT 0, body_sha256 TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (provider, callback_id)
			);
			CREATE TABLE callback_letters (
				provider TEXT NOT NULL, callback_id TEXT NOT NULL, receipt_id TEXT NOT NULL UNIQUE,
				received_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, content_type TEXT NOT NULL,
				body TEXT NOT NULL, body_bytes INTEGER NOT NULL, body_sha256 TEXT NOT NULL,
				read_ranges_json TEXT NOT NULL DEFAULT '[]',
				PRIMARY KEY (provider, callback_id)
			);
			CREATE TABLE callback_wakes (
				provider TEXT PRIMARY KEY,
				coalesce_until INTEGER NOT NULL DEFAULT 0,
				last_wake_at INTEGER NOT NULL DEFAULT 0,
				pending_wake_id TEXT NOT NULL DEFAULT '',
				pending_wake_count INTEGER NOT NULL DEFAULT 0,
				pending_wake_status TEXT NOT NULL DEFAULT '',
				pending_wake_origins_json TEXT NOT NULL DEFAULT '[]'
			);
			INSERT INTO callback_wakes (provider, pending_wake_id, pending_wake_count, pending_wake_status)
			VALUES ('codex', 'callback-wake:LEGACY1', 1, 'unknown');
		`)
		if err != nil {
			t.Fatal(err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatal(err)
		}

		now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
		store, err := Open(dbPath, Options{Now: clock, CoalesceWindow: time.Second, MinWakeInterval: time.Second})
		if err != nil {
			t.Fatalf("failed to open legacy SQLite schema: %v", err)
		}
		defer store.Close()

		// Reconcile legacy pending wake.
		var legacySettled []string
		if err := store.Tick(t.Context(), "codex", now, WakeDelivery{
			Ready:   func() bool { return true },
			Receipt: func(id string) string { return "accepted" },
			Settled: func(ids []string) { legacySettled = append(legacySettled, ids...) },
		}); err != nil {
			t.Fatal(err)
		}
		if len(legacySettled) != 1 || legacySettled[0] != "callback-wake:LEGACY1" {
			t.Fatalf("legacy wake did not settle: %+v", legacySettled)
		}

		// Deliver a letter and race 8 concurrent Ticks while Submit blocks briefly.
		reg, err := store.Register("codex", RegisterRequest{ID: "race-1", Label: "race-1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Deliver(reg.Ticket.TicketID, reg.DeliveryToken, "text/plain", []byte("race")); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		now = now.Add(2 * time.Second)
		tickNow := now
		mu.Unlock()

		var submitCount atomic.Int32
		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		d := WakeDelivery{
			Ready: func() bool { return true },
			Submit: func(_ context.Context, w Wake) (string, error) {
				submitCount.Add(1)
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
				return "accepted", nil
			},
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := store.Tick(t.Context(), "codex", tickNow, d); err != nil {
					t.Errorf("concurrent Tick failed: %v", err)
				}
			}()
		}
		<-entered
		time.Sleep(20 * time.Millisecond)
		close(release)
		wg.Wait()
		if submitCount.Load() != 1 {
			t.Fatalf("expected exactly 1 Submit across 8 concurrent Ticks, got %d", submitCount.Load())
		}
	})
}

type countingBody struct {
	data   []byte
	offset int
	reads  atomic.Int32
	onRead func()
	onOnce sync.Once
	closed atomic.Bool
}

func (c *countingBody) Read(p []byte) (int, error) {
	c.reads.Add(1)
	if c.onRead != nil {
		c.onOnce.Do(c.onRead)
	}
	if c.offset >= len(c.data) {
		return 0, io.EOF
	}
	n := copy(p, c.data[c.offset:])
	c.offset += n
	return n, nil
}

func (c *countingBody) Close() error {
	c.closed.Store(true)
	return nil
}

func TestHTTPPreAuthRejectsBeforeReadingBodyAndPreservesSemantics(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }

	store, err := Open(filepath.Join(t.TempDir(), "event-callbacks.sqlite"), Options{
		Now:          clock,
		MaxBodyBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := &Server{store: store, addr: "127.0.0.1:45678", port: "45678"}
	handler := srv.handler()

	invoke := func(ticketID, token, contentType string, body *countingBody, contentLength int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45678/v1/callbacks/"+ticketID, body)
		req.RemoteAddr = "127.0.0.1:55555"
		req.Host = "127.0.0.1:45678"
		req.ContentLength = contentLength
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	reg, err := store.Register("codex", RegisterRequest{ID: "preauth-ok", Label: "PreAuth", TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unknown ticket + huge body -> 401 without reading body.
	big := bytes.Repeat([]byte("A"), 4096)
	b1 := &countingBody{data: big}
	if rec := invoke("cbtk_UNKNOWN", reg.DeliveryToken, "application/json", b1, int64(len(big))); rec.Code != http.StatusUnauthorized || b1.reads.Load() != 0 {
		t.Fatalf("unknown ticket: status=%d reads=%d body=%s", rec.Code, b1.reads.Load(), rec.Body.String())
	}

	// 2. Wrong token + oversized body -> 401 (not 413) without reading body.
	b2 := &countingBody{data: big}
	if rec := invoke(reg.Ticket.TicketID, "cbsec_WRONGTOKEN", "application/json", b2, int64(len(big))); rec.Code != http.StatusUnauthorized || b2.reads.Load() != 0 {
		t.Fatalf("wrong token + oversized: status=%d reads=%d body=%s", rec.Code, b2.reads.Load(), rec.Body.String())
	}

	// 3. Wrong token + bad Content-Type -> 401 (not 415) without reading body.
	b3 := &countingBody{data: []byte("hello")}
	if rec := invoke(reg.Ticket.TicketID, "cbsec_WRONGTOKEN", "application/octet-stream", b3, 5); rec.Code != http.StatusUnauthorized || b3.reads.Load() != 0 {
		t.Fatalf("wrong token + bad CT: status=%d reads=%d", rec.Code, b3.reads.Load())
	}

	// 4. Revoked unused ticket + valid token -> 410 without reading body.
	revokedReg, err := store.Register("codex", RegisterRequest{ID: "preauth-revoked", Label: "Revoked", TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Remove("codex", "preauth-revoked"); err != nil {
		t.Fatal(err)
	}
	b4 := &countingBody{data: big}
	if rec := invoke(revokedReg.Ticket.TicketID, revokedReg.DeliveryToken, "application/json", b4, int64(len(big))); rec.Code != http.StatusGone || b4.reads.Load() != 0 {
		t.Fatalf("revoked unused ticket: status=%d reads=%d", rec.Code, b4.reads.Load())
	}

	// 5. Expired unused ticket + valid token -> 410 without reading body.
	expReg, err := store.Register("codex", RegisterRequest{ID: "preauth-expired", Label: "Expired", TTLSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	now = now.Add(35 * time.Second)
	mu.Unlock()
	b5 := &countingBody{data: big}
	if rec := invoke(expReg.Ticket.TicketID, expReg.DeliveryToken, "application/json", b5, int64(len(big))); rec.Code != http.StatusGone || b5.reads.Load() != 0 {
		t.Fatalf("expired unused ticket: status=%d reads=%d", rec.Code, b5.reads.Load())
	}

	// 6. Valid token + oversized Content-Length -> 413 without reading body.
	b6 := &countingBody{data: big}
	if rec := invoke(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", b6, int64(len(big))); rec.Code != http.StatusRequestEntityTooLarge || b6.reads.Load() != 0 {
		t.Fatalf("valid token + oversized ContentLength: status=%d reads=%d", rec.Code, b6.reads.Load())
	}

	// 7. Valid token + chunked (ContentLength = -1) oversized stream -> 413 via MaxBytesReader.
	b7 := &countingBody{data: big}
	if rec := invoke(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", b7, -1); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("valid token + chunked oversized: status=%d", rec.Code)
	}

	// 8. Valid delivery -> 200; identical retry -> 200 same receipt; different body -> 409 (even after expiry!).
	payload := []byte(`{"ok":true}`)
	rFirst := invoke(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", &countingBody{data: payload}, int64(len(payload)))
	if rFirst.Code != http.StatusOK {
		t.Fatalf("valid delivery failed: %d %s", rFirst.Code, rFirst.Body.String())
	}
	var firstResp map[string]any
	_ = json.Unmarshal(rFirst.Body.Bytes(), &firstResp)

	mu.Lock()
	now = now.Add(2 * time.Minute) // past ticket expiry, but already delivered once
	mu.Unlock()
	rRetry := invoke(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", &countingBody{data: payload}, int64(len(payload)))
	var retryResp map[string]any
	_ = json.Unmarshal(rRetry.Body.Bytes(), &retryResp)
	if rRetry.Code != http.StatusOK || retryResp["receiptId"] != firstResp["receiptId"] {
		t.Fatalf("idempotent retry after delivery failed: %d %s vs %v", rRetry.Code, rRetry.Body.String(), firstResp["receiptId"])
	}
	diff := []byte(`{"ok":false}`)
	rConflict := invoke(reg.Ticket.TicketID, reg.DeliveryToken, "application/json", &countingBody{data: diff}, int64(len(diff)))
	if rConflict.Code != http.StatusConflict {
		t.Fatalf("conflicting retry expected 409, got %d %s", rConflict.Code, rConflict.Body.String())
	}

	// 9. TOCTOU: ticket revoked concurrently AFTER pre-auth while body is being read -> final Deliver must reject with 410.
	raceReg, err := store.Register("codex", RegisterRequest{ID: "preauth-toctou", Label: "TOCTOU", TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	bRace := &countingBody{
		data: []byte(`{"late":true}`),
		onRead: func() {
			_ = store.Remove("codex", "preauth-toctou")
		},
	}
	if rec := invoke(raceReg.Ticket.TicketID, raceReg.DeliveryToken, "application/json", bRace, int64(len(bRace.data))); rec.Code != http.StatusGone {
		t.Fatalf("expected final Deliver 410 when revoked mid-body-read, got %d %s", rec.Code, rec.Body.String())
	}
}
