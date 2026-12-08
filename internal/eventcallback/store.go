package eventcallback

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	_ "modernc.org/sqlite"
)

var callbackIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

const maxMergedReadRanges = 64

type Store struct {
	mu           sync.Mutex
	db           *sql.DB
	path         string
	opts         Options
	closed       bool
	notified     map[string]map[string]bool // provider -> set of receiptIDs covered by an accepted wake in this process
	nextWakerID  uint64
	wakers       map[string]map[uint64]func() // provider -> id -> non-blocking wake signal
	ticking      map[string]bool              // provider -> serialized Tick in flight
	deferredWake map[string]string            // provider -> wakeID confirmed deferred whose DB clear failed
}

func Open(path string, opts Options) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("callback store requires an absolute path")
	}
	opts = opts.withDefaults()
	if err := localstate.EnsurePrivateDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return nil, errors.New("callback store path must be a regular file")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	protectErr := localstate.ProtectOpenFile(f)
	closeErr := f.Close()
	if err := errors.Join(protectErr, closeErr); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize callback store: %w", err)
	}

	s := &Store{
		db:           db,
		path:         path,
		opts:         opts,
		notified:     map[string]map[string]bool{},
		wakers:       map[string]map[uint64]func(){},
		ticking:      map[string]bool{},
		deferredWake: map[string]string{},
	}
	if err := s.recoverStartup(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func initSchema(db *sql.DB) error {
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
	return ensureCallbackWakeColumns(db)
}

func ensureCallbackWakeColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(callback_wakes)`)
	if err != nil {
		return err
	}
	hasReceipts := false
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, colType    string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if name == "pending_wake_receipts_json" {
			hasReceipts = true
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if !hasReceipts {
		if _, err := db.Exec(`ALTER TABLE callback_wakes ADD COLUMN pending_wake_receipts_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) recoverStartup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// An interrupted wake dispatch must reconcile its original native receipt
	// before any fresh wake can be admitted.
	if _, err := tx.Exec(`UPDATE callback_wakes SET pending_wake_status = 'unknown' WHERE pending_wake_status = 'dispatching'`); err != nil {
		return err
	}
	// Clear stale coalesce_until so surviving unread letters can wake once idle
	// (still bounded by persisted last_wake_at + MinWakeInterval).
	if _, err := tx.Exec(`UPDATE callback_wakes SET coalesce_until = 0`); err != nil {
		return err
	}
	if err := s.cleanupTx(tx, s.opts.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.db.Close()
}

func (s *Store) Options() Options {
	return s.opts
}

// RegisterWakeNotifier subscribes a non-blocking wake signal for provider and
// returns an idempotent unregister function that removes only this registration.
func (s *Store) RegisterWakeNotifier(provider string, notify func()) func() {
	if provider == "" || notify == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextWakerID++
	id := s.nextWakerID
	if s.wakers[provider] == nil {
		s.wakers[provider] = map[uint64]func(){}
	}
	s.wakers[provider][id] = notify
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if group := s.wakers[provider]; group != nil {
				delete(group, id)
				if len(group) == 0 {
					delete(s.wakers, provider)
				}
			}
			s.mu.Unlock()
		})
	}
}

func (s *Store) notifyProvider(provider string) {
	s.mu.Lock()
	var fns []func()
	if group := s.wakers[provider]; len(group) > 0 {
		fns = make([]func(), 0, len(group))
		for _, fn := range group {
			fns = append(fns, fn)
		}
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func registrationFingerprint(req RegisterRequest) string {
	b, _ := json.Marshal(struct {
		ID         string `json:"id"`
		Label      string `json:"label"`
		Context    string `json:"context"`
		TTLSeconds int    `json:"ttlSeconds"`
		Until      string `json:"until"`
	}{req.ID, req.Label, req.Context, req.TTLSeconds, req.Until})
	return sha256Hex(b)
}

func (s *Store) Register(provider string, req RegisterRequest) (Registration, error) {
	if provider == "" || !callbackIDPattern.MatchString(req.ID) {
		return Registration{}, fmt.Errorf("%w: id must match ^[A-Za-z0-9_-]{1,64}$", ErrInvalidArguments)
	}
	if req.Label == "" {
		req.Label = req.ID
	}
	if strings.TrimSpace(req.Label) == "" || len(req.Label) > 160 || len(req.Context) > 4096 {
		return Registration{}, fmt.Errorf("%w: label and context must be bounded", ErrInvalidArguments)
	}
	if req.TTLSeconds != 0 && req.Until != "" {
		return Registration{}, fmt.Errorf("%w: specify either ttlSeconds or until, not both", ErrInvalidArguments)
	}

	var parsedUntil time.Time
	if req.Until != "" {
		parsed, err := time.Parse(time.RFC3339, req.Until)
		if err != nil {
			return Registration{}, fmt.Errorf("%w: until must be RFC3339 with offset", ErrInvalidArguments)
		}
		parsedUntil = parsed.UTC()
	}
	if req.TTLSeconds != 0 {
		ttl := time.Duration(req.TTLSeconds) * time.Second
		if ttl < MinTicketTTL || ttl > MaxTicketTTL {
			return Registration{}, fmt.Errorf("%w: ttlSeconds must be between 30 and 604800", ErrInvalidArguments)
		}
	}

	fp := registrationFingerprint(req)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Registration{}, ErrStoreClosed
	}
	now := s.opts.Now().UTC()

	tx, err := s.db.Begin()
	if err != nil {
		return Registration{}, err
	}
	defer tx.Rollback()

	if err := s.cleanupTx(tx, now); err != nil {
		return Registration{}, err
	}

	if existing, existingFP, ok, err := queryTicketTx(tx, provider, req.ID); err != nil {
		return Registration{}, err
	} else if ok {
		if existingFP != fp {
			return Registration{}, ErrIDConflict
		}
		if err := tx.Commit(); err != nil {
			return Registration{}, err
		}
		return Registration{Ticket: existing, Duplicate: true}, nil
	}

	// Dynamic relative TTL bounds apply only when minting a new ticket so
	// idempotent retries of an existing until-based registration still resolve
	// against its original identity without re-disclosing the token.
	var expiresAt time.Time
	switch {
	case req.Until != "":
		ttl := parsedUntil.Sub(now)
		if ttl < MinTicketTTL || ttl > MaxTicketTTL {
			return Registration{}, fmt.Errorf("%w: until must be between 30s and 7d in the future", ErrInvalidArguments)
		}
		expiresAt = parsedUntil
	case req.TTLSeconds != 0:
		expiresAt = now.Add(time.Duration(req.TTLSeconds) * time.Second)
	default:
		expiresAt = now.Add(s.opts.DefaultTicketTTL)
	}

	var activeCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM callback_tickets WHERE provider = ? AND status = ?`, provider, StatusPending).Scan(&activeCount); err != nil {
		return Registration{}, err
	}
	if activeCount >= s.opts.MaxActiveTickets {
		return Registration{}, ErrTicketLimit
	}

	ticketID := "cbtk_" + rand.Text()
	token := "cbsec_" + rand.Text() + rand.Text()
	tokenHash := sha256Hex([]byte(token))
	originsJSON, _ := json.Marshal(slices.Clone(req.OriginRequests))
	if req.OriginRequests == nil {
		originsJSON = []byte("[]")
	}

	_, err = tx.Exec(`
		INSERT INTO callback_tickets (
			provider, callback_id, ticket_id, token_hash, fingerprint,
			label, context, origin_requests_json, status, created_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		provider, req.ID, ticketID, tokenHash, fp,
		req.Label, req.Context, string(originsJSON), StatusPending,
		now.UnixNano(), expiresAt.UnixNano(),
	)
	if err != nil {
		return Registration{}, err
	}
	if err := tx.Commit(); err != nil {
		return Registration{}, err
	}

	return Registration{
		Ticket: Ticket{
			Provider:  provider,
			ID:        req.ID,
			TicketID:  ticketID,
			Label:     req.Label,
			Context:   req.Context,
			Status:    StatusPending,
			CreatedAt: now,
			ExpiresAt: expiresAt,
		},
		DeliveryToken: token,
	}, nil
}

func (s *Store) Remove(provider, callbackID string) error {
	now := s.opts.Now().UTC()
	removedLetter, err := func() (bool, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return false, ErrStoreClosed
		}
		tx, err := s.db.Begin()
		if err != nil {
			return false, err
		}
		defer tx.Rollback()

		if err := s.cleanupTx(tx, now); err != nil {
			return false, err
		}
		t, _, ok, err := queryTicketTx(tx, provider, callbackID)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, ErrNotFound
		}
		removed := false
		if t.Status == StatusPending || t.Status == StatusDelivered {
			res, err := tx.Exec(`DELETE FROM callback_letters WHERE provider = ? AND callback_id = ?`, provider, callbackID)
			if err != nil {
				return false, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				removed = true
			}
			if _, err := tx.Exec(`UPDATE callback_tickets SET status = ?, settled_at = ? WHERE provider = ? AND callback_id = ?`,
				StatusRevoked, now.UnixNano(), provider, callbackID); err != nil {
				return false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return removed, nil
	}()
	if err != nil {
		return err
	}
	if removedLetter {
		s.notifyProvider(provider)
	}
	return nil
}

// AuthorizeDelivery performs a read-only pre-flight credential and lifecycle
// check before the HTTP layer allocates and reads a request body. Deliver still
// re-verifies credentials and ticket state inside the durable write transaction.
func (s *Store) AuthorizeDelivery(ticketID, token string) error {
	if ticketID == "" || token == "" {
		return ErrInvalidTicket
	}
	tokenHash := sha256Hex([]byte(token))

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	now := s.opts.Now().UTC()

	var (
		storedHash, status, receiptID string
		expiresNano                   int64
	)
	err := s.db.QueryRow(`
		SELECT token_hash, status, expires_at, receipt_id
		FROM callback_tickets
		WHERE ticket_id = ?`, ticketID).Scan(&storedHash, &status, &expiresNano, &receiptID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidTicket
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(tokenHash), []byte(storedHash)) != 1 {
		return ErrInvalidTicket
	}
	// Tickets that already accepted a letter must proceed to body reading so
	// Deliver can distinguish an identical-body idempotent retry (200) from a
	// conflicting body (409).
	if receiptID != "" {
		return nil
	}
	switch status {
	case StatusRevoked:
		return ErrTicketRevoked
	case StatusExpired:
		return ErrTicketExpired
	}
	if !now.Before(time.Unix(0, expiresNano).UTC()) {
		return ErrTicketExpired
	}
	return nil
}

// Deliver validates the single-use ticket and durably records one letter.
// Retrying with the original ticket and exact original body returns the same receipt.
func (s *Store) Deliver(ticketID, token, contentType string, body []byte) (DeliveryReceipt, bool, error) {
	if ticketID == "" || token == "" {
		return DeliveryReceipt{}, false, ErrInvalidTicket
	}
	if len(body) > s.opts.MaxBodyBytes {
		return DeliveryReceipt{}, false, ErrPayloadTooLarge
	}
	if contentType == "" {
		contentType = "text/plain"
	}

	now := s.opts.Now().UTC()
	tokenHash := sha256Hex([]byte(token))
	bodySHA := sha256Hex(body)
	bodyLen := len(body)

	receipt, duplicate, notifyProv, err := func() (DeliveryReceipt, bool, string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return DeliveryReceipt{}, false, "", ErrStoreClosed
		}

		tx, err := s.db.Begin()
		if err != nil {
			return DeliveryReceipt{}, false, "", err
		}
		defer tx.Rollback()

		var (
			provider, callbackID, storedHash, status, receiptID, storedCT, storedSHA string
			expiresNano, receivedNano                                                int64
			storedBytes                                                              int
		)
		err = tx.QueryRow(`
			SELECT provider, callback_id, token_hash, status, expires_at,
			       receipt_id, received_at, content_type, body_bytes, body_sha256
			FROM callback_tickets
			WHERE ticket_id = ?`, ticketID).Scan(
			&provider, &callbackID, &storedHash, &status, &expiresNano,
			&receiptID, &receivedNano, &storedCT, &storedBytes, &storedSHA,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return DeliveryReceipt{}, false, "", ErrInvalidTicket
		}
		if err != nil {
			return DeliveryReceipt{}, false, "", err
		}
		if subtle.ConstantTimeCompare([]byte(tokenHash), []byte(storedHash)) != 1 {
			return DeliveryReceipt{}, false, "", ErrInvalidTicket
		}
		if !utf8.Valid(body) {
			return DeliveryReceipt{}, false, "", ErrInvalidPayload
		}

		// Already delivered once (whether still unread, already read, expired after
		// delivery, or revoked after delivery): original payload returns the exact
		// original receipt; any different payload is rejected with 409 Conflict.
		if receiptID != "" {
			if storedSHA == bodySHA && storedBytes == bodyLen {
				return DeliveryReceipt{
					ReceiptID:   receiptID,
					CallbackID:  callbackID,
					ReceivedAt:  time.Unix(0, receivedNano).UTC(),
					Bytes:       storedBytes,
					SHA256:      storedSHA,
					ContentType: storedCT,
				}, true, "", nil
			}
			return DeliveryReceipt{}, false, "", ErrTicketUsed
		}

		switch status {
		case StatusRevoked:
			return DeliveryReceipt{}, false, "", ErrTicketRevoked
		case StatusExpired:
			return DeliveryReceipt{}, false, "", ErrTicketExpired
		}

		if !now.Before(time.Unix(0, expiresNano).UTC()) {
			_, _ = tx.Exec(`UPDATE callback_tickets SET status = ?, settled_at = ? WHERE provider = ? AND callback_id = ?`,
				StatusExpired, now.UnixNano(), provider, callbackID)
			_ = tx.Commit()
			return DeliveryReceipt{}, false, "", ErrTicketExpired
		}

		// Clean expired rows before checking unread inbox quotas.
		if err := s.cleanupTx(tx, now); err != nil {
			return DeliveryReceipt{}, false, "", err
		}

		var unreadCount, unreadBytes int
		if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(body_bytes), 0) FROM callback_letters WHERE provider = ?`, provider).Scan(&unreadCount, &unreadBytes); err != nil {
			return DeliveryReceipt{}, false, "", err
		}
		if unreadCount >= s.opts.MaxUnreadLetters {
			return DeliveryReceipt{}, false, "", ErrInboxFull
		}
		if unreadBytes+bodyLen > s.opts.MaxUnreadBytes {
			return DeliveryReceipt{}, false, "", ErrInboxStorageFull
		}

		newReceiptID := "cbrcpt_" + rand.Text()
		letterExpires := now.Add(s.opts.UnreadLetterRetention)

		if _, err := tx.Exec(`
			UPDATE callback_tickets
			SET status = ?, receipt_id = ?, received_at = ?, content_type = ?, body_bytes = ?, body_sha256 = ?
			WHERE provider = ? AND callback_id = ?`,
			StatusDelivered, newReceiptID, now.UnixNano(), contentType, bodyLen, bodySHA, provider, callbackID,
		); err != nil {
			return DeliveryReceipt{}, false, "", err
		}
		if _, err := tx.Exec(`
			INSERT INTO callback_letters (
				provider, callback_id, receipt_id, received_at, expires_at,
				content_type, body, body_bytes, body_sha256, read_ranges_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '[]')`,
			provider, callbackID, newReceiptID, now.UnixNano(), letterExpires.UnixNano(),
			contentType, string(body), bodyLen, bodySHA,
		); err != nil {
			return DeliveryReceipt{}, false, "", err
		}

		// Open a fixed burst-coalescing window on the first uncoalesced arrival;
		// never slide or extend an already-open window.
		coalesceUntil := now.Add(s.opts.CoalesceWindow).UnixNano()
		if _, err := tx.Exec(`
			INSERT INTO callback_wakes (provider, coalesce_until) VALUES (?, ?)
			ON CONFLICT(provider) DO UPDATE SET
				coalesce_until = CASE WHEN callback_wakes.coalesce_until = 0 THEN excluded.coalesce_until ELSE callback_wakes.coalesce_until END`,
			provider, coalesceUntil,
		); err != nil {
			return DeliveryReceipt{}, false, "", err
		}

		if err := tx.Commit(); err != nil {
			return DeliveryReceipt{}, false, "", err
		}
		return DeliveryReceipt{
			ReceiptID:   newReceiptID,
			CallbackID:  callbackID,
			ReceivedAt:  now,
			Bytes:       bodyLen,
			SHA256:      bodySHA,
			ContentType: contentType,
		}, false, provider, nil
	}()
	if err != nil {
		return DeliveryReceipt{}, false, err
	}
	if notifyProv != "" {
		s.notifyProvider(notifyProv)
	}
	return receipt, duplicate, nil
}

func (s *Store) ListTickets(provider string) ([]Ticket, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`
		SELECT callback_id, ticket_id, label, context, status, created_at, expires_at, settled_at,
		       receipt_id, received_at, content_type, body_bytes, body_sha256
		FROM callback_tickets
		WHERE provider = ? AND status IN (?, ?)
		ORDER BY created_at ASC, callback_id ASC`, provider, StatusPending, StatusDelivered)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(provider, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) GetTicket(provider, callbackID string) (Ticket, bool, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Ticket{}, false, ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Ticket{}, false, err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now); err != nil {
		return Ticket{}, false, err
	}
	t, _, ok, err := queryTicketTx(tx, provider, callbackID)
	if err != nil {
		return Ticket{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Ticket{}, false, err
	}
	return t, ok, nil
}

func (s *Store) UnreadCount(provider string) (int, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now); err != nil {
		return 0, err
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM callback_letters WHERE provider = ?`, provider).Scan(&count); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Store) ListInbox(provider string) ([]LetterSummary, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`
		SELECT l.callback_id, l.receipt_id, COALESCE(t.label, l.callback_id), l.received_at,
		       l.expires_at, l.content_type, l.body_bytes, l.body_sha256
		FROM callback_letters l
		LEFT JOIN callback_tickets t
		  ON t.provider = l.provider AND t.callback_id = l.callback_id
		WHERE l.provider = ?
		ORDER BY l.received_at ASC, l.callback_id ASC`, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LetterSummary{}
	for rows.Next() {
		var (
			item         LetterSummary
			receivedNano int64
			expiresNano  int64
		)
		if err := rows.Scan(&item.ID, &item.ReceiptID, &item.Label, &receivedNano, &expiresNano, &item.ContentType, &item.Bytes, &item.SHA256); err != nil {
			return nil, err
		}
		item.Callback = "callback:" + item.ID
		item.ReceivedAt = time.Unix(0, receivedNano).UTC()
		item.ExpiresAt = time.Unix(0, expiresNano).UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

type readCursor struct {
	ID        string `json:"id"`
	ReceiptID string `json:"r"`
	SHA256    string `json:"h"`
	Offset    int    `json:"o"`
}

func encodeReadCursor(c readCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeReadCursor(token string) (readCursor, error) {
	var c readCursor
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, ErrCursorInvalid
	}
	return c, nil
}

func (s *Store) ReadLetterPage(provider, callbackID, cursor string, maxBytes int) (LetterPage, error) {
	callbackID = strings.TrimPrefix(callbackID, "callback:")
	if callbackID == "" {
		return LetterPage{}, ErrInvalidArguments
	}
	if maxBytes <= 0 {
		maxBytes = DefaultReadChunkBytes
	}
	if maxBytes < MinReadChunkBytes {
		maxBytes = MinReadChunkBytes
	}
	if maxBytes > MaxReadChunkBytes {
		maxBytes = MaxReadChunkBytes
	}

	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return LetterPage{}, ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return LetterPage{}, err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now); err != nil {
		return LetterPage{}, err
	}

	var (
		receiptID, contentType, body, bodySHA, label, contextText string
		receivedNano, expiresNano                                 int64
		bodyBytes                                                 int
	)
	err = tx.QueryRow(`
		SELECT l.receipt_id, l.received_at, l.expires_at, l.content_type, l.body, l.body_bytes, l.body_sha256,
		       COALESCE(t.label, l.callback_id), COALESCE(t.context, '')
		FROM callback_letters l
		LEFT JOIN callback_tickets t
		  ON t.provider = l.provider AND t.callback_id = l.callback_id
		WHERE l.provider = ? AND l.callback_id = ?`, provider, callbackID).Scan(
		&receiptID, &receivedNano, &expiresNano, &contentType, &body, &bodyBytes, &bodySHA, &label, &contextText,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return LetterPage{}, ErrNotUnread
	}
	if err != nil {
		return LetterPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return LetterPage{}, err
	}

	offset := 0
	resetRanges := true
	if cursor != "" {
		c, err := decodeReadCursor(cursor)
		if err != nil || c.ID != callbackID || c.ReceiptID != receiptID || c.SHA256 != bodySHA || c.Offset < 0 || c.Offset > len(body) || (len(body) > 0 && c.Offset == len(body)) {
			return LetterPage{}, ErrCursorInvalid
		}
		if c.Offset < len(body) && (body[c.Offset]&0xc0) == 0x80 {
			return LetterPage{}, ErrCursorInvalid
		}
		offset = c.Offset
		resetRanges = false
	}

	end := sliceUTF8Bound(body, offset, maxBytes)
	page := LetterPage{
		ID:            callbackID,
		Callback:      "callback:" + callbackID,
		ReceiptID:     receiptID,
		Label:         label,
		Context:       contextText,
		ReceivedAt:    time.Unix(0, receivedNano).UTC(),
		ExpiresAt:     time.Unix(0, expiresNano).UTC(),
		ContentType:   contentType,
		SHA256:        bodySHA,
		Offset:        offset,
		End:           end,
		TotalBytes:    len(body),
		Body:          body[offset:end],
		Complete:      end == len(body),
		UntrustedData: true,
		ResetRanges:   resetRanges,
	}
	// Shrink the slice if JSON escaping (e.g. HTML/control characters) would push
	// the serialized response near the MCP tool output budget.
	for end > offset {
		page.End = end
		page.Body = body[offset:end]
		page.Complete = end == len(body)
		if page.Complete {
			page.NextCursor = ""
		} else {
			page.NextCursor = encodeReadCursor(readCursor{ID: callbackID, ReceiptID: receiptID, SHA256: bodySHA, Offset: end})
		}
		encoded, _ := json.Marshal(page)
		if len(encoded) <= MaxReadJSONBudgetBytes {
			break
		}
		step := max((end-offset)/2, 1)
		nextEnd := offset + step
		for nextEnd > offset && (body[nextEnd]&0xc0) == 0x80 {
			nextEnd--
		}
		if nextEnd == offset {
			// Advance by a single UTF-8 rune so progress is always guaranteed.
			_, runeLen := utf8.DecodeRuneInString(body[offset:])
			end = offset + max(runeLen, 1)
			page.End = end
			page.Body = body[offset:end]
			page.Complete = end == len(body)
			if page.Complete {
				page.NextCursor = ""
			} else {
				page.NextCursor = encodeReadCursor(readCursor{ID: callbackID, ReceiptID: receiptID, SHA256: bodySHA, Offset: end})
			}
			break
		}
		end = nextEnd
	}
	return page, nil
}

func sliceUTF8Bound(s string, offset, limit int) int {
	end := min(offset+limit, len(s))
	for end < len(s) && end > offset && (s[end]&0xc0) == 0x80 {
		end--
	}
	if end == offset && offset < len(s) {
		_, runeLen := utf8.DecodeRuneInString(s[offset:])
		end = min(offset+max(runeLen, 1), len(s))
	}
	return end
}

// ConfirmLetterRange records a transport-confirmed delivered byte span and
// deletes the stored letter body once the complete [0, totalBytes) range is covered.
func (s *Store) ConfirmLetterRange(provider, callbackID, receiptID string, start, end, totalBytes int, reset bool) (bool, error) {
	if start < 0 || end < start || end > totalBytes {
		return false, ErrInvalidArguments
	}
	now := s.opts.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, ErrStoreClosed
	}

	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var (
		storedBytes int
		rangesJSON  string
	)
	err = tx.QueryRow(`
		SELECT body_bytes, read_ranges_json
		FROM callback_letters
		WHERE provider = ? AND callback_id = ? AND receipt_id = ?`,
		provider, callbackID, receiptID,
	).Scan(&storedBytes, &rangesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if storedBytes != totalBytes {
		return false, nil
	}

	var spans []ByteRange
	if !reset {
		_ = json.Unmarshal([]byte(rangesJSON), &spans)
	}
	spans = mergeRanges(append(spans, ByteRange{Start: start, End: end}))

	complete := (totalBytes == 0 && start == 0 && end == 0) ||
		(len(spans) == 1 && spans[0].Start == 0 && spans[0].End == totalBytes)
	if complete {
		if _, err := tx.Exec(`DELETE FROM callback_letters WHERE provider = ? AND callback_id = ? AND receipt_id = ?`,
			provider, callbackID, receiptID); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE callback_tickets SET status = ?, settled_at = ? WHERE provider = ? AND callback_id = ? AND receipt_id = ?`,
			StatusRead, now.UnixNano(), provider, callbackID, receiptID); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return true, nil
	}

	if len(spans) > maxMergedReadRanges {
		spans = spans[:maxMergedReadRanges]
	}
	encodedRanges, _ := json.Marshal(spans)
	if _, err := tx.Exec(`UPDATE callback_letters SET read_ranges_json = ? WHERE provider = ? AND callback_id = ? AND receipt_id = ?`,
		string(encodedRanges), provider, callbackID, receiptID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
}

func mergeRanges(spans []ByteRange) []ByteRange {
	if len(spans) <= 1 {
		return spans
	}
	slices.SortFunc(spans, func(a, b ByteRange) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	merged := spans[:0]
	for _, span := range spans {
		if n := len(merged); n > 0 && span.Start <= merged[n-1].End {
			if span.End > merged[n-1].End {
				merged[n-1].End = span.End
			}
		} else {
			merged = append(merged, span)
		}
	}
	return merged
}

func (s *Store) Cleanup(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.cleanupTx(tx, now.UTC()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) cleanupTx(tx *sql.Tx, now time.Time) error {
	nowNano := now.UnixNano()

	// 1. Expire unused pending tickets past their deadline.
	if _, err := tx.Exec(`
		UPDATE callback_tickets
		SET status = ?, settled_at = ?
		WHERE status = ? AND expires_at <= ?`,
		StatusExpired, nowNano, StatusPending, nowNano,
	); err != nil {
		return err
	}

	// 2. Expire unread letters past their retention deadline and mark their
	//    ticket metadata expired (keeping receipt digest for bounded idempotency).
	rows, err := tx.Query(`SELECT provider, callback_id FROM callback_letters WHERE expires_at <= ?`, nowNano)
	if err != nil {
		return err
	}
	type pair struct{ provider, id string }
	var expiredLetters []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.provider, &p.id); err != nil {
			_ = rows.Close()
			return err
		}
		expiredLetters = append(expiredLetters, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, item := range expiredLetters {
		if _, err := tx.Exec(`DELETE FROM callback_letters WHERE provider = ? AND callback_id = ?`, item.provider, item.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE callback_tickets SET status = ?, settled_at = ? WHERE provider = ? AND callback_id = ? AND status = ?`,
			StatusExpired, nowNano, item.provider, item.id, StatusDelivered); err != nil {
			return err
		}
	}

	// 3. Prune settled ticket tombstones past retention.
	cutoff := now.Add(-s.opts.SettledRetention).UnixNano()
	if _, err := tx.Exec(`
		DELETE FROM callback_tickets
		WHERE status IN (?, ?, ?) AND settled_at > 0 AND settled_at <= ?`,
		StatusRead, StatusRevoked, StatusExpired, cutoff,
	); err != nil {
		return err
	}

	// 4. Cap retained settled tombstones per provider.
	provRows, err := tx.Query(`SELECT DISTINCT provider FROM callback_tickets WHERE status IN (?, ?, ?)`, StatusRead, StatusRevoked, StatusExpired)
	if err != nil {
		return err
	}
	var providers []string
	for provRows.Next() {
		var p string
		if err := provRows.Scan(&p); err != nil {
			_ = provRows.Close()
			return err
		}
		providers = append(providers, p)
	}
	if err := errors.Join(provRows.Err(), provRows.Close()); err != nil {
		return err
	}
	for _, p := range providers {
		if _, err := tx.Exec(`
			DELETE FROM callback_tickets
			WHERE rowid IN (
				SELECT rowid FROM callback_tickets
				WHERE provider = ? AND status IN (?, ?, ?)
				ORDER BY settled_at DESC, created_at DESC
				LIMIT -1 OFFSET ?
			)`, p, StatusRead, StatusRevoked, StatusExpired, s.opts.MaxSettledTickets); err != nil {
			return err
		}
	}

	return nil
}

func queryTicketTx(tx *sql.Tx, provider, callbackID string) (Ticket, string, bool, error) {
	var (
		t                                               Ticket
		fp                                              string
		createdNano, expiresNano, settledNano, recvNano int64
	)
	err := tx.QueryRow(`
		SELECT callback_id, ticket_id, fingerprint, label, context, status,
		       created_at, expires_at, settled_at,
		       receipt_id, received_at, content_type, body_bytes, body_sha256
		FROM callback_tickets
		WHERE provider = ? AND callback_id = ?`, provider, callbackID).Scan(
		&t.ID, &t.TicketID, &fp, &t.Label, &t.Context, &t.Status,
		&createdNano, &expiresNano, &settledNano,
		&t.ReceiptID, &recvNano, &t.ContentType, &t.Bytes, &t.SHA256,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, "", false, nil
	}
	if err != nil {
		return Ticket{}, "", false, err
	}
	t.Provider = provider
	t.CreatedAt = time.Unix(0, createdNano).UTC()
	t.ExpiresAt = time.Unix(0, expiresNano).UTC()
	if settledNano > 0 {
		t.SettledAt = time.Unix(0, settledNano).UTC()
	}
	if recvNano > 0 {
		t.ReceivedAt = time.Unix(0, recvNano).UTC()
	}
	t.Unread = t.Status == StatusDelivered
	return t, fp, true, nil
}

func scanTicket(provider string, rows *sql.Rows) (Ticket, error) {
	var (
		t                                               Ticket
		createdNano, expiresNano, settledNano, recvNano int64
	)
	err := rows.Scan(
		&t.ID, &t.TicketID, &t.Label, &t.Context, &t.Status,
		&createdNano, &expiresNano, &settledNano,
		&t.ReceiptID, &recvNano, &t.ContentType, &t.Bytes, &t.SHA256,
	)
	if err != nil {
		return Ticket{}, err
	}
	t.Provider = provider
	t.CreatedAt = time.Unix(0, createdNano).UTC()
	t.ExpiresAt = time.Unix(0, expiresNano).UTC()
	if settledNano > 0 {
		t.SettledAt = time.Unix(0, settledNano).UTC()
	}
	if recvNano > 0 {
		t.ReceivedAt = time.Unix(0, recvNano).UTC()
	}
	t.Unread = t.Status == StatusDelivered
	return t, nil
}
