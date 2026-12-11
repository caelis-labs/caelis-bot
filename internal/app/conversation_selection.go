package app

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Resident model changes share one ordering for publication, while native
// operations are serialized only with other selections on the same provider.
type conversationSelections struct {
	mu        sync.Mutex
	lifetime  context.Context
	cancel    context.CancelFunc
	closed    bool
	attempts  sync.WaitGroup
	next      uint64
	providers map[string]*sync.Mutex

	publication sync.Mutex
	committed   atomic.Uint64
}

func (s *conversationSelections) begin(ctx context.Context) (context.Context, uint64, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	if s.closed {
		cancel()
		return ctx, 0, cancel
	}
	if s.lifetime == nil {
		s.lifetime, s.cancel = context.WithCancel(context.Background())
	}
	stop := context.AfterFunc(s.lifetime, cancel)
	s.next++
	s.attempts.Add(1)
	return ctx, s.next, func() {
		stop()
		cancel()
		s.attempts.Done()
	}
}

func (s *conversationSelections) provider(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providers == nil {
		s.providers = make(map[string]*sync.Mutex)
	}
	if s.providers[id] == nil {
		s.providers[id] = new(sync.Mutex)
	}
	return s.providers[id]
}

func (s *conversationSelections) stop() {
	s.mu.Lock()
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.attempts.Wait()
}

func (s *conversationSelections) check(ctx context.Context, order uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if order < s.committed.Load() {
		return &api.SetupBlockedError{Code: "conversation_selection_superseded", Message: "A newer conversation choice was already saved."}
	}
	return nil
}

func (s *conversationSelections) publish(ctx context.Context, order uint64, commit func() error) error {
	s.publication.Lock()
	defer s.publication.Unlock()
	if err := s.check(ctx, order); err != nil {
		return err
	}
	if err := commit(); err != nil {
		return err
	}
	s.committed.Store(order)
	return nil
}
