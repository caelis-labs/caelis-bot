package eventcallback

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/testsupport/callbackfixture"
)

func TestFreshInstallDoesNotStartCallbacks(t *testing.T) {
	root := t.TempDir()
	svc, err := Start(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if svc != nil {
		defer svc.Close()
		t.Error("started callback service without legacy state")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("fresh install created state: %v, %v", entries, err)
	}
}

func startLegacy(t *testing.T, root string, opts Options) *Service {
	t.Helper()
	svc, err := Start(root, opts)
	if err != nil || svc == nil {
		t.Fatalf("start legacy service: %v", err)
	}
	t.Cleanup(func() {
		if err := svc.Close(); err != nil {
			t.Error(err)
		}
	})
	return svc
}

func mustDrain(t *testing.T, svc *Service) {
	t.Helper()
	select {
	case <-svc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("listener did not drain")
	}
	if svc.Addr() != "" {
		t.Fatal("listener retained after drain")
	}
}

func TestLegacyIngressEndsWithoutResident(t *testing.T) {
	for _, end := range []string{"deliver", "revoke", "expire"} {
		t.Run(end, func(t *testing.T) {
			root := t.TempDir()
			created := time.Now().UTC()
			ticket := callbackfixture.Seed(t, root, "inactive", created, callbackfixture.Request{ID: "old", TTLSeconds: 30})["old"]
			var expired atomic.Bool
			clock := func() time.Time {
				if expired.Load() {
					return ticket.ExpiresAt
				}
				return ticket.ExpiresAt.Add(-10 * time.Millisecond)
			}
			svc := startLegacy(t, root, Options{Now: clock})
			addr := svc.Addr()
			if addr == "" || svc.ReadOnly() {
				t.Fatal("no original listener for pending ticket")
			}
			want := StatusExpired
			switch end {
			case "expire":
				expired.Store(true)
			case "deliver":
				want = StatusDelivered
				if _, _, err := svc.store.Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("ok")); err != nil {
					t.Fatal(err)
				}
			case "revoke":
				want = StatusRevoked
				if err := svc.Remove("inactive", "old"); err != nil {
					t.Fatal(err)
				}
			}
			mustDrain(t, svc)
			listener, err := net.Listen("tcp", addr)
			if err != nil {
				t.Fatalf("original port not released: %v", err)
			}
			defer listener.Close()
			if end == "expire" {
				// Even a clock rollback cannot reopen the already drained ticket.
				expired.Store(false)
				if _, _, err := svc.store.Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("late")); !errors.Is(err, ErrTicketExpired) {
					t.Fatal("accepted late delivery")
				}
			}
			if err := svc.Close(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				next := startLegacy(t, root, Options{Now: clock})
				item, ok, err := next.GetTicket("inactive", "old")
				if err != nil || !ok || item.Status != want || !item.ExpiresAt.Equal(ticket.ExpiresAt) || next.done != nil {
					t.Fatalf("wrong status or ingress after upgrade: %q %v", item.Status, err)
				}
				if want == StatusDelivered {
					page, err := next.ReadLetterPage("inactive", "old", "", 512)
					if err != nil || page.Body != "ok" {
						t.Fatal("lost unread history")
					}
					if _, err := next.ConfirmLetterRange("inactive", "old", page.ReceiptID, page.Offset, page.End, page.TotalBytes, true); err != nil {
						t.Fatal(err)
					}
					want = StatusRead
				}
				if err := next.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestLegacyListenerAddressFailuresRetainState(t *testing.T) {
	for _, kind := range []string{"missing", "malformed", "public", "zero", "occupied"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "event-callback-listener.json")
			db, err := openFixture(filepath.Join(root, "event-callbacks.sqlite"), Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"legacy", "received"} {
				ticket, err := db.seed("codex", callbackfixture.Request{ID: id})
				if err != nil {
					t.Fatal(err)
				}
				if id == "received" {
					if _, _, err := db.Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("retained")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			raw := map[string]string{"malformed": "{", "public": `{"listen":"0.0.0.0:12345"}`, "zero": `{"listen":"127.0.0.1:0"}`}[kind]
			if kind == "occupied" {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				raw = fmt.Sprintf(`{"listen":%q}`, ln.Addr().String())
			}
			if kind != "missing" {
				if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			svc := startLegacy(t, root, Options{})
			if svc.Addr() != "" || svc.ReadOnly() {
				t.Fatal("address failure moved listener or disabled history")
			}
			if n, err := svc.UnreadCount("codex"); err != nil || n != 1 {
				t.Fatal("lost history")
			}
			if item, ok, err := svc.GetTicket("codex", "legacy"); err != nil || !ok || item.Status != StatusPending {
				t.Fatal("lost pending identity")
			}
			if err := svc.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if kind == "missing" && !errors.Is(err, os.ErrNotExist) || string(data) != raw {
				t.Fatal("original address rewritten")
			}
		})
	}
}

func TestLegacyRecoveryWithoutTicketsOrLetters(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "event-callbacks.sqlite")
	callbackfixture.Seed(t, root, "codex", time.Now())
	empty := startLegacy(t, root, Options{})
	if empty.done != nil {
		t.Fatal("empty database started listener")
	}
	if _, err := empty.store.db.Exec(`INSERT INTO callback_wakes(provider,pending_wake_status,pending_wake_id,pending_wake_count) VALUES('codex','dispatching','original',1)`); err != nil {
		t.Fatal(err)
	}
	if err := empty.Close(); err != nil {
		t.Fatal(err)
	}
	checked, settled := 0, 0
	decision := "unknown"
	delivery := WakeDelivery{
		Ready:  func() bool { return true },
		Submit: func(context.Context, Wake) (string, error) { t.Fatal("replayed unknown effect"); return "", nil },
		Receipt: func(id string) string {
			if id != "original" {
				t.Fatal("replacement wake")
			}
			checked++
			return decision
		},
		Settled: func(ids []string) {
			if len(ids) != 1 || ids[0] != "original" {
				t.Fatal("wrong receipt released")
			}
			settled++
		},
	}
	for i := range 3 {
		svc := startLegacy(t, root, Options{})
		if svc.done != nil || svc.ReadOnly() {
			t.Fatal("receipt recovery requires no network")
		}
		w, err := loadWakeRow(svc.store.db, "codex")
		if err != nil || i < 2 && (w.PendingID != "original" || w.PendingStatus != "unknown") {
			t.Fatalf("lost dispatch identity, err %v", err)
		}
		if i == 1 {
			decision = "accepted"
		}
		for _, owner := range []string{"caelis", "codex"} {
			if err := svc.Tick(t.Context(), owner, time.Now(), delivery); err != nil {
				t.Fatal(err)
			}
		}
		if checked != min(i+1, 2) || settled != min(i, 1) {
			t.Fatalf("reconciliation checks %d settled %d", checked, settled)
		}
		if err := svc.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyReadOnlyAndFailedRecoveryPreserveHistory(t *testing.T) {
	for _, fault := range []string{"read-only", "interrupted"} {
		t.Run(fault, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "event-callbacks.sqlite")
			store, err := openFixture(path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := store.seed("codex", callbackfixture.Request{ID: "old"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.seed("codex", callbackfixture.Request{ID: "pending"}); err != nil {
				t.Fatal(err)
			}
			receipt, _, err := store.Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("retained"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(`UPDATE callback_wakes SET pending_wake_status='dispatching',pending_wake_id='original' WHERE provider='codex'`); err != nil {
				t.Fatal(err)
			}
			if fault == "interrupted" {
				if _, err := store.db.Exec(`CREATE TRIGGER fail_recovery BEFORE UPDATE OF coalesce_until ON callback_wakes BEGIN SELECT RAISE(ABORT,'synthetic write fault'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if fault == "read-only" {
				if err := os.Chmod(path, 0400); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(path, 0600)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			svc := startLegacy(t, root, Options{})
			if !svc.ReadOnly() || svc.done != nil || !svc.NextCheck("codex", time.Now()).IsZero() {
				t.Fatal("unsafe recovery side effects")
			}
			if n, err := svc.UnreadCount("codex"); err != nil || n != 1 {
				t.Fatal("cannot count retained letters")
			}
			if items, err := svc.ListInbox("codex"); err != nil || len(items) != 1 {
				t.Fatal("cannot list retained letters")
			}
			if items, err := svc.ListTickets("codex"); err != nil || len(items) != 2 {
				t.Fatal("cannot list history")
			}
			page, err := svc.ReadLetterPage("codex", "old", "", 512)
			if err != nil || page.Body != "retained" || page.ReceiptID != receipt.ReceiptID {
				t.Fatal("lost receipt or body")
			}
			if err := svc.Remove("codex", "old"); err == nil {
				t.Fatal("read-only removal reported success")
			}
			if err := svc.Tick(t.Context(), "codex", time.Now(), WakeDelivery{Receipt: func(string) string { t.Fatal("reconciled from a read-only copy"); return "" }}); err != nil {
				t.Fatal(err)
			}
			if err := svc.Close(); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("recovery rewrote read-only history")
			}
			if fault == "read-only" {
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("DROP TRIGGER fail_recovery"); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			next := startLegacy(t, root, Options{})
			w, err := loadWakeRow(next.store.db, "codex")
			if err != nil || next.ReadOnly() || w.PendingID != "original" || w.PendingStatus != "unknown" {
				t.Fatal("failed to resume original receipt after repair")
			}
		})
	}
}

func TestLegacyDamagedStoreNeverReinitialized(t *testing.T) {
	for _, data := range []string{"", "synthetic damaged history"} {
		root := t.TempDir()
		path := filepath.Join(root, "event-callbacks.sqlite")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if svc, err := Start(root, Options{}); err == nil || svc != nil {
			t.Fatal("silently opened a replacement store")
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != data {
			t.Fatal("damaged history changed")
		}
	}
}

func TestLegacyPortRecoveryRespectsAllOwners(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	tickets := callbackfixture.Seed(t, root, "codex", now, callbackfixture.Request{ID: "one"})
	store, err := openExisting(filepath.Join(root, "event-callbacks.sqlite"), Options{}, false)
	if err != nil {
		t.Fatal(err)
	}
	inactive, err := store.seed("caelis", callbackfixture.Request{ID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	addr := readSavedLoopback(filepath.Join(root, "event-callback-listener.json"))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	svc := startLegacy(t, root, Options{})
	if svc.Addr() != "" {
		t.Fatal("bound another port")
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := svc.Remove("codex", "one"); err != nil {
		t.Fatal(err)
	}
	// Observe the real bind rather than assuming the retry interval.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for svc.Addr() == "" {
		select {
		case <-deadline.C:
			t.Fatal("original port was not recovered")
		case <-tick.C:
		}
	}
	if svc.Addr() != addr {
		t.Fatal("changed port after retry")
	}
	if err := svc.store.AuthorizeDelivery(tickets["one"].TicketID, tickets["one"].DeliveryToken); !errors.Is(err, ErrTicketRevoked) {
		t.Fatal("revoked owner accepted")
	}
	if _, _, err := svc.store.Deliver(inactive.TicketID, inactive.DeliveryToken, "text/plain", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	mustDrain(t, svc)
	for _, owner := range []string{"codex", "caelis"} {
		count, err := svc.UnreadCount(owner)
		if err != nil || owner == "caelis" && count != 1 || owner == "codex" && count != 0 {
			t.Fatal("mixed owner state")
		}
	}
}

func TestLegacyUpgradeSkipsExpiredAndInvalidTickets(t *testing.T) {
	now := time.Now()
	for _, ttl := range []int{29, 30, 604801} {
		root := t.TempDir()
		ticket := callbackfixture.Seed(t, root, "codex", now, callbackfixture.Request{ID: "old", TTLSeconds: ttl})["old"]
		clock := now
		if ttl == 30 {
			clock = now.Add(30 * time.Second)
		}
		svc := startLegacy(t, root, Options{Now: func() time.Time { return clock }})
		if svc.done != nil {
			t.Fatal("invalid or expired ticket opened ingress")
		}
		if err := svc.store.AuthorizeDelivery(ticket.TicketID, ticket.DeliveryToken); err == nil {
			t.Fatal("invalid ticket authorized")
		}
		if _, _, err := svc.store.Deliver(ticket.TicketID, ticket.DeliveryToken, "text/plain", []byte("late")); err == nil {
			t.Fatal("invalid delivery committed")
		}
	}
}
