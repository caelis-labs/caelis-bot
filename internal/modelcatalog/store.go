package modelcatalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	_ "modernc.org/sqlite"
)

const Lifetime = 2 * time.Minute
const retryDelay = 5 * time.Second

// Store owns background observations. Read only consults SQLite and the status
// of an existing refresh. It never calls a loader.
type Store[T any] struct {
	db      *sql.DB
	mu      sync.Mutex
	loads   map[string]*refresh[T]
	invalid map[string]bool
	wg      sync.WaitGroup
	closed  bool
}

type refresh[T any] struct {
	attempt  T
	identity string
	done     chan struct{}
	cancel   context.CancelFunc
	finished time.Time
	failed   bool
}

type Snapshot[T any] struct {
	Value      T
	Attempt    T
	Observed   time.Time
	Refreshing bool
	Failed     bool
}

func Open[T any](path string) (*Store[T], error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(localstate.ProtectOpenFile(f), f.Close()); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS model_catalog (
		source TEXT PRIMARY KEY,
		identity TEXT NOT NULL,
		observed_ms INTEGER NOT NULL,
		snapshot BLOB NOT NULL
	)`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store[T]{db: db, loads: make(map[string]*refresh[T]), invalid: make(map[string]bool)}, nil
}

func (s *Store[T]) lookup(ctx context.Context, source, identity string) (Snapshot[T], error) {
	var out Snapshot[T]
	var data []byte
	var ms int64
	if s.invalid[source] {
		return out, nil
	}
	// An offline Caelis Host removes discovery. Only the same local Store and
	// credential file can use its last observation until discovery is restored.
	offline := strings.HasSuffix(identity, ":")
	err := s.db.QueryRowContext(ctx, `SELECT observed_ms, snapshot FROM model_catalog
		WHERE source = ? AND (identity = ? OR (? AND substr(identity, 1, length(?)) = ?))`,
		source, identity, offline, identity, identity).Scan(&ms, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Observed = time.UnixMilli(ms)
	return out, json.Unmarshal(data, &out.Value)
}

func (s *Store[T]) Read(ctx context.Context, source, identity string) (Snapshot[T], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out, err := s.lookup(ctx, source, identity)
	if p := s.loads[source]; p != nil && p.identity == identity {
		out.Attempt, out.Refreshing, out.Failed = p.attempt, p.finished.IsZero(), p.failed
	}
	return out, err
}

// Invalidate cancels an observation while allowing last-known data for the
// same identity to remain readable. The next background tick refreshes it.
func (s *Store[T]) Invalidate(source string, accountChanged bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if p := s.loads[source]; p != nil {
		p.cancel()
	}
	delete(s.loads, source)
	if accountChanged {
		s.invalid[source] = true
		_, _ = s.db.Exec(`DELETE FROM model_catalog WHERE source = ?`, source)
	}
}

func (s *Store[T]) Refresh(source, identity string, force bool, timeout time.Duration, load func(context.Context) (T, error)) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	var attempt T
	if p := s.loads[source]; p != nil {
		if p.identity == identity {
			if p.finished.IsZero() || !force && time.Since(p.finished) < s.interval(p) {
				return p.done
			}
			attempt = p.attempt
		} else {
			p.cancel()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p := &refresh[T]{attempt: attempt, identity: identity, done: make(chan struct{}), cancel: cancel}
	s.loads[source] = p
	s.wg.Go(func() {
		defer close(p.done)
		defer cancel()
		value, err := load(ctx)
		if err == nil {
			err = ctx.Err()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.loads[source] != p || s.closed {
			return
		}
		if err == nil {
			var data []byte
			data, err = json.Marshal(value)
			if err == nil {
				_, err = s.db.ExecContext(ctx, `INSERT INTO model_catalog(source, identity, observed_ms, snapshot) VALUES(?, ?, ?, ?)
					ON CONFLICT(source) DO UPDATE SET identity=excluded.identity, observed_ms=excluded.observed_ms, snapshot=excluded.snapshot`,
					source, identity, time.Now().UnixMilli(), data)
			}
		}
		if err == nil {
			delete(s.invalid, source)
		}
		p.attempt, p.finished, p.failed = value, time.Now(), err != nil
	})
	return p.done
}

func (s *Store[T]) interval(p *refresh[T]) time.Duration {
	if p.failed {
		return retryDelay
	}
	return Lifetime
}

func (s *Store[T]) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, p := range s.loads {
		p.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return s.db.Close()
}
