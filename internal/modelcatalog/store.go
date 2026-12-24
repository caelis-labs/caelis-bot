package modelcatalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	_ "modernc.org/sqlite"
)

// Store owns background observations. Read only consults local snapshots and the status
// of an existing refresh. It never calls a loader.
type Store[T any] struct {
	db     *sql.DB
	now    func() time.Time
	mu     sync.Mutex
	loads  map[string]*refresh[T]
	wg     sync.WaitGroup
	closed bool
}

type refresh[T any] struct {
	value    T
	observed time.Time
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
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS acp_model_catalog (
		source TEXT NOT NULL,
		identity TEXT NOT NULL,
		observed_ms INTEGER NOT NULL,
		snapshot BLOB NOT NULL,
		PRIMARY KEY (source, identity)
	)`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store[T]{db: db, now: time.Now, loads: make(map[string]*refresh[T])}, nil
}

// Memory keeps native snapshots process-local. Account epochs are meaningful
// only for the lifetime of the management connection.
func Memory[T any]() *Store[T] {
	return &Store[T]{now: time.Now, loads: make(map[string]*refresh[T])}
}

func (s *Store[T]) Invalidate(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.loads[source]; p != nil {
		p.cancel()
		delete(s.loads, source)
	}
}

func (s *Store[T]) lookup(ctx context.Context, source, identity string) (Snapshot[T], error) {
	var out Snapshot[T]
	if s.db == nil {
		if p := s.loads[source]; p != nil && p.identity == identity {
			out.Value, out.Observed = p.value, p.observed
		}
		return out, nil
	}
	var data []byte
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT observed_ms, snapshot FROM acp_model_catalog
		WHERE source = ? AND identity = ?`, source, identity).Scan(&ms, &data)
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

// ErrUnavailable marks an authoritative loss of access, unlike a transient
// observation failure. A later retry must not revive an older catalog.
var ErrUnavailable = errors.New("catalog unavailable")

const (
	FreshFor   = 10 * time.Minute
	RetryAfter = 30 * time.Second
)

func (s *Store[T]) Refresh(source, identity string, force bool, timeout time.Duration, load func(context.Context) (T, error)) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		done := make(chan struct{})
		close(done)
		return done
	}
	now := s.now()
	var attempt T
	retry := false
	if p := s.loads[source]; p != nil {
		if p.identity == identity {
			if p.finished.IsZero() || !force && p.failed && now.Sub(p.finished) < RetryAfter {
				return p.done
			}
			attempt = p.attempt
			retry = p.failed
		} else {
			p.cancel()
		}
	}
	// Recheck under the flight lock. Another caller may have completed
	// between the initial read and this request.
	snapshot, _ := s.lookup(context.Background(), source, identity)
	if age := now.Sub(snapshot.Observed); !force && !retry && age >= 0 && age < FreshFor {
		done := make(chan struct{})
		close(done)
		return done
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p := &refresh[T]{value: snapshot.Value, observed: snapshot.Observed, attempt: attempt, identity: identity, done: make(chan struct{}), cancel: cancel}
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
		if errors.Is(err, ErrUnavailable) {
			var empty T
			p.value, p.observed = empty, time.Time{}
			if s.db != nil {
				_, _ = s.db.ExecContext(ctx, "DELETE FROM acp_model_catalog WHERE source = ? AND identity = ?", source, identity)
			}
		}
		if err == nil && s.db != nil {
			var data []byte
			data, err = json.Marshal(value)
			if err == nil {
				_, err = s.db.ExecContext(ctx, `INSERT INTO acp_model_catalog(source, identity, observed_ms, snapshot) VALUES(?, ?, ?, ?)
					ON CONFLICT(source, identity) DO UPDATE SET observed_ms=excluded.observed_ms, snapshot=excluded.snapshot`,
					source, identity, s.now().UnixMilli(), data)
			}
		}
		p.attempt, p.finished, p.failed = value, s.now(), err != nil
		if err == nil {
			p.value, p.observed = value, p.finished
		}
	})
	return p.done
}

func (s *Store[T]) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, p := range s.loads {
		p.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}
