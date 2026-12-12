package eventcallback

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Service keeps history and receipt reconciliation independent of ingress.
// Only a finite set of pre-upgrade pending tickets can require a listener.
type Service struct {
	store      *Store
	mu         sync.Mutex
	server     *Server
	stop, done chan struct{}
	closeOnce  sync.Once
	closeErr   error
}

// Start returns (nil, nil) for a fresh installation.
func Start(root string, opts Options) (*Service, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("callback service requires an absolute root directory")
	}
	path := filepath.Join(root, "event-callbacks.sqlite")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("callback history unavailable")
	}
	readOnly := !canRestore(path, info)
	store, err := openExisting(path, opts, readOnly)
	if err != nil && !readOnly {
		// A failed migration or recovery must not discard readable history or
		// turn an uncertain wake into a new submission.
		store, err = openExisting(path, opts, true)
	}
	if err != nil {
		return nil, errors.New("callback history unavailable")
	}
	s := &Service{store: store}
	if store.readOnly {
		opts.warn("callback history is read-only")
		return s, nil
	}
	remaining, err := store.remaining()
	if err != nil {
		opts.warn("callback delivery state unavailable")
		return s, nil
	}
	if remaining <= 0 {
		return s, nil
	}
	addr := readSavedLoopback(filepath.Join(root, "event-callback-listener.json"))
	if addr == "" {
		opts.warn("original callback address unavailable")
		return s, nil
	}
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	store.pendingChanged = make(chan struct{}, 1)
	s.server, err = listen(store, addr)
	go s.drain(addr, remaining, err)
	return s, nil
}

// Keep the original privacy boundary for writable upgrades. Never chmod
// a read-only archive back to writable.
func canRestore(path string, info os.FileInfo) bool {
	if info.Mode().Perm()&0200 == 0 {
		return false
	}
	if localstate.RestrictedAccess(path, info) {
		return true
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	current, err := f.Stat()
	protected := err == nil && os.SameFile(info, current) && localstate.ProtectOpenFile(f) == nil
	return f.Close() == nil && protected
}

func (o Options) warn(reason string) {
	if o.Warn != nil {
		o.Warn(errors.New(reason))
	}
}

// Check all original owners, even if their resident is currently inactive.
func (s *Store) remaining() (time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	var next sql.NullInt64
	var expired bool
	err := s.db.QueryRow(`SELECT MIN(CASE WHEN expires_at > ? THEN expires_at END),
			COALESCE(MAX(expires_at <= ?), 0)
		FROM callback_tickets
		WHERE status = ? AND receipt_id = '' AND created_at <= ?
			AND provider != '' AND callback_id != '' AND ticket_id != '' AND length(token_hash) = 64
			AND expires_at - created_at BETWEEN ? AND ?`,
		now.UnixNano(), now.UnixNano(), StatusPending, now.UnixNano(), int64(minLegacyTTL), int64(maxLegacyTTL)).Scan(&next, &expired)
	if err != nil {
		return 0, err
	}
	// Persist expiry even for inactive owners. A later wall-clock adjustment
	// must not reopen a drained ticket. Leave unrelated history untouched.
	if expired {
		if _, err := s.db.Exec(expirePendingSQL, StatusExpired, now.UnixNano(), StatusPending, now.UnixNano()); err != nil {
			return 0, err
		}
	}
	if !next.Valid {
		return 0, nil
	}
	return time.Unix(0, next.Int64).Sub(now), nil
}

func (s *Store) signalPendingChange() {
	select {
	case s.pendingChanged <- struct{}{}:
	default:
	}
}

// Own shutdown outside the HTTP handler so its final receipt can flush.
// The timer works without a resident tick. Recheck wall time after sleep.
func (s *Service) drain(addr string, remaining time.Duration, bindErr error) {
	defer close(s.done)
	defer func() {
		s.mu.Lock()
		server := s.server
		s.server = nil
		s.mu.Unlock()
		if server != nil {
			s.closeErr = server.Close()
		}
	}()
	for retries := 0; remaining > 0; {
		wait := min(remaining, time.Minute)
		if bindErr != nil {
			if retries >= 3 {
				s.store.opts.warn("original callback port unavailable")
				return
			}
			wait = min(wait, time.Second<<retries)
		}
		timer := time.NewTimer(wait)
		select {
		case <-s.stop:
			timer.Stop()
			return
		case <-s.store.pendingChanged:
			timer.Stop()
		case <-timer.C:
		}
		var err error
		remaining, err = s.store.remaining()
		if err != nil {
			s.store.opts.warn("callback delivery state unavailable")
			return
		}
		if bindErr != nil && remaining > 0 {
			retries++
			server, err := listen(s.store, addr)
			s.mu.Lock()
			s.server = server
			s.mu.Unlock()
			bindErr = err
		}
	}
}

func (s *Service) Store() *Store  { return s.store }
func (s *Service) ReadOnly() bool { return s.store.readOnly }
func (s *Service) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server == nil {
		return ""
	}
	return s.server.addr
}

func (s *Service) RegisterWakeNotifier(provider string, notify func()) func() {
	return s.store.RegisterWakeNotifier(provider, notify)
}

// Lookup reconciles an old request without renewing its lease or returning
// a delivery credential. Only the original provider and fingerprint match.
func (s *Service) Lookup(provider string, req LegacyRequest) (Ticket, error) {
	if req.Label == "" {
		req.Label = req.ID
	}
	ticket, fp, ok, err := s.store.readTicket(provider, req.ID)
	if err != nil {
		return Ticket{}, err
	}
	if !ok {
		return Ticket{}, ErrNotFound
	}
	if fp != registrationFingerprint(req) {
		return Ticket{}, ErrIDConflict
	}
	return ticket, nil
}

func (s *Service) Remove(provider, callbackID string) error {
	return s.store.Remove(provider, callbackID)
}

func (s *Service) ListTickets(provider string) ([]Ticket, error) {
	return s.store.ListTickets(provider)
}

func (s *Service) GetTicket(provider, callbackID string) (Ticket, bool, error) {
	return s.store.GetTicket(provider, callbackID)
}

func (s *Service) UnreadCount(provider string) (int, error) {
	return s.store.UnreadCount(provider)
}

func (s *Service) ListInbox(provider string) ([]LetterSummary, error) {
	return s.store.ListInbox(provider)
}

func (s *Service) ReadLetterPage(provider, callbackID, cursor string, maxBytes int) (LetterPage, error) {
	return s.store.ReadLetterPage(provider, callbackID, cursor, maxBytes)
}

func (s *Service) ConfirmLetterRange(provider, callbackID, receiptID string, start, end, totalBytes int, reset bool) (bool, error) {
	return s.store.ConfirmLetterRange(provider, callbackID, receiptID, start, end, totalBytes, reset)
}

func (s *Service) NextCheck(provider string, now time.Time) time.Time {
	return s.store.NextCheck(provider, now)
}

func (s *Service) Tick(ctx context.Context, provider string, now time.Time, d WakeDelivery) error {
	return s.store.Tick(ctx, provider, now, d)
}

func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		if s.stop != nil {
			close(s.stop)
			<-s.done
		}
		s.closeErr = errors.Join(s.closeErr, s.store.Close())
	})
	return s.closeErr
}
