// Package callbackfixture snapshots the last issuing version's on-disk format.
// Tests seed synthetic upgrade data without a runtime, tool or issuing service.
package callbackfixture

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type Request struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Context    string `json:"context"`
	TTLSeconds int    `json:"ttlSeconds"`
	Until      string `json:"until"`
}

type Ticket struct {
	TicketID, DeliveryToken, URL string
	ExpiresAt                    time.Time
}

func Insert(db *sql.DB, provider string, now time.Time, req Request) (Ticket, error) {
	if req.Label == "" {
		req.Label = req.ID
	}
	expiry := now.Add(24 * time.Hour)
	if req.TTLSeconds != 0 {
		expiry = now.Add(time.Duration(req.TTLSeconds) * time.Second)
	}
	if req.Until != "" {
		var err error
		expiry, err = time.Parse(time.RFC3339, req.Until)
		if err != nil {
			return Ticket{}, err
		}
	}
	raw, _ := json.Marshal(req)
	id := "cbtk_fixture_" + provider + "_" + req.ID
	token := "cbsec_test_only_" + id
	_, err := db.Exec(`INSERT INTO callback_tickets (provider,callback_id,ticket_id,token_hash,fingerprint,label,context,status,created_at,expires_at)
 VALUES(?,?,?,?,?,?,?,'pending',?,?)`, provider, req.ID, id, fmt.Sprintf("%x", sha256.Sum256([]byte(token))), fmt.Sprintf("%x", sha256.Sum256(raw)), req.Label, req.Context, now.UnixNano(), expiry.UnixNano())
	return Ticket{TicketID: id, DeliveryToken: token, ExpiresAt: expiry}, err
}

func Seed(t *testing.T, root, provider string, now time.Time, requests ...Request) map[string]Ticket {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "event-callbacks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := InitSchema(db); err != nil {
		t.Fatal(err)
	}
	result := map[string]Ticket{}
	if len(requests) == 0 {
		return result
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()
	if err := os.WriteFile(filepath.Join(root, "event-callback-listener.json"), []byte(fmt.Sprintf(`{"listen":%q}`, addr)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, request := range requests {
		ticket, err := Insert(db, provider, now, request)
		if err != nil {
			t.Fatal(err)
		}
		ticket.URL = "http://" + addr + "/v1/callbacks/" + ticket.TicketID
		result[request.ID] = ticket
	}
	return result
}

func InitSchema(db *sql.DB) error {
	_, err := db.Exec(`
		PRAGMA synchronous=FULL;
		PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS callback_tickets (
			provider TEXT NOT NULL,
			callback_id TEXT NOT NULL,
			ticket_id TEXT NOT NULL UNIQUE,
			token_hash TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			label TEXT NOT NULL,
			context TEXT NOT NULL,
			origin_requests_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			settled_at INTEGER NOT NULL DEFAULT 0,
			receipt_id TEXT NOT NULL DEFAULT '',
			received_at INTEGER NOT NULL DEFAULT 0,
			content_type TEXT NOT NULL DEFAULT '',
			body_bytes INTEGER NOT NULL DEFAULT 0,
			body_sha256 TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (provider, callback_id)
		);
		CREATE INDEX IF NOT EXISTS idx_callback_tickets_ticket ON callback_tickets(ticket_id);
		CREATE INDEX IF NOT EXISTS idx_callback_tickets_status ON callback_tickets(provider, status, expires_at);
		CREATE TABLE IF NOT EXISTS callback_letters (
			provider TEXT NOT NULL,
			callback_id TEXT NOT NULL,
			receipt_id TEXT NOT NULL UNIQUE,
			received_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			content_type TEXT NOT NULL,
			body TEXT NOT NULL,
			body_bytes INTEGER NOT NULL,
			body_sha256 TEXT NOT NULL,
			read_ranges_json TEXT NOT NULL DEFAULT '[]',
			PRIMARY KEY (provider, callback_id)
		);
		CREATE INDEX IF NOT EXISTS idx_callback_letters_order ON callback_letters(provider, received_at, callback_id);
		CREATE TABLE IF NOT EXISTS callback_wakes (
			provider TEXT PRIMARY KEY,
			coalesce_until INTEGER NOT NULL DEFAULT 0,
			last_wake_at INTEGER NOT NULL DEFAULT 0,
			pending_wake_id TEXT NOT NULL DEFAULT '',
			pending_wake_count INTEGER NOT NULL DEFAULT 0,
			pending_wake_status TEXT NOT NULL DEFAULT '',
			pending_wake_origins_json TEXT NOT NULL DEFAULT '[]',
			pending_wake_receipts_json TEXT NOT NULL DEFAULT '[]'
		);
	`)
	if err != nil {
		return err
	}
	return nil
}

// DeliverRetries exercises clients that still have the original URL. A second
// pending ticket keeps ingress open for retries until the test closes it.
func DeliverRetries(t *testing.T, ticket Ticket, body []byte) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	send := func(method, url string, body []byte, status int) string {
		req, err := http.NewRequestWithContext(t.Context(), method, url, bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return ""
		}
		req.Header.Set("Authorization", "Bearer "+ticket.DeliveryToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return ""
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("delivery status %d, want %d", resp.StatusCode, status)
			return ""
		}
		if status != http.StatusOK {
			return ""
		}
		var receipt struct {
			ReceiptID string `json:"receiptId"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&receipt); err != nil {
			t.Error(err)
		}
		return receipt.ReceiptID
	}
	var receipts [6]string
	var wg sync.WaitGroup
	for i := range receipts {
		wg.Go(func() { receipts[i] = send(http.MethodPost, ticket.URL, body, http.StatusOK) })
	}
	wg.Wait()
	for _, id := range receipts {
		if id == "" || id != receipts[0] {
			t.Fatal("legacy retries did not share one receipt")
		}
	}
	send(http.MethodPost, ticket.URL, []byte("{}"), http.StatusConflict)
	send(http.MethodGet, ticket.URL, nil, http.StatusMethodNotAllowed)
	send(http.MethodPost, ticket.URL+"/read", nil, http.StatusNotFound)
}
