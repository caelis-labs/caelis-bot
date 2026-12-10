// Package modelcatalog coalesces bounded catalog observations. Callers own
// the source identity and decide whether a previous observation is usable.
package modelcatalog

import (
	"context"
	"errors"
	"sync"
	"time"
)

const Lifetime = 2 * time.Minute
const retryDelay = 5 * time.Second

var errChanged = errors.New("model catalog source changed during discovery")

type Cache[T any] struct {
	// Clock, when supplied, must be set before the first read.
	Clock   func() time.Time
	mu      sync.Mutex
	sources map[string]*source[T]
}

type source[T any] struct {
	identity                 string
	value                    T
	observed, failed, missed time.Time
	pending                  *request[T]
}

type request[T any] struct {
	done  chan struct{}
	value T
	err   error
}

func (c *Cache[T]) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Cache[T]) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sources, key)
}

// Read returns the last successful snapshot alongside an error when a refresh
// fails. A missing explicit choice can force one additional observation of its
// own source. The same source can have only one discovery request in flight.
func (c *Cache[T]) Read(ctx context.Context, key, identity string, force bool, contains func(T) bool, timeout time.Duration, load func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	if c.sources == nil {
		c.sources = make(map[string]*source[T])
	}
	s := c.sources[key]
	if s == nil || s.identity != identity {
		s = &source[T]{identity: identity}
		c.sources[key] = s
	}
	now := c.now()
	found := contains == nil || (!s.observed.IsZero() && contains(s.value))
	miss := !found && !s.observed.IsZero() && now.Sub(s.missed) >= retryDelay
	if s.pending == nil && !force && !miss && now.Sub(s.observed) < Lifetime && s.failed.IsZero() {
		value := s.value
		c.mu.Unlock()
		return value, nil
	}
	if s.pending == nil && !force && now.Sub(s.failed) < retryDelay {
		value := s.value
		c.mu.Unlock()
		return value, errors.New("model catalog refresh failed")
	}
	p := s.pending
	if p == nil {
		p = &request[T]{done: make(chan struct{})}
		s.pending = p
		if miss {
			s.missed = now
		}
		go func() {
			probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
			defer cancel()
			value, err := load(probe)
			if err == nil {
				err = probe.Err()
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.sources[key] != s {
				p.err = errChanged
			} else if err != nil {
				s.failed = c.now()
				p.value, p.err = s.value, err
			} else {
				s.value, s.observed, s.failed = value, c.now(), time.Time{}
				p.value = value
			}
			s.pending = nil
			close(p.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-p.done:
		return p.value, p.err
	case <-ctx.Done():
		var empty T
		return empty, ctx.Err()
	}
}
