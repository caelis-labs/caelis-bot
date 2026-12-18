package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const (
	quotaPositiveTTL        = 2 * time.Minute
	quotaNegativeTTL        = 30 * time.Second
	codexQuotaTimeout       = 8 * time.Second
	antigravityQuotaTimeout = 20 * time.Second
	defaultListQuotaBudget  = 15 * time.Second
)

type quotaEntry struct {
	identity string
	value    *api.ModelSourceQuota
	expires  time.Time
}

type quotaFlight struct {
	identity string
	done     chan struct{}
	cancel   context.CancelFunc
	value    *api.ModelSourceQuota
	err      error
}

// sourceQuotaCache caches bounded, privacy-safe quota snapshots keyed by source
// and nonsecret account/environment identity, coalescing concurrent reads.
type sourceQuotaCache struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	now     func() time.Time
	ttl     time.Duration
	negTTL  time.Duration
	entries map[string]*quotaEntry
	flights map[string]*quotaFlight
	closed  bool
}

func newSourceQuotaCache() *sourceQuotaCache {
	ctx, cancel := context.WithCancel(context.Background())
	return &sourceQuotaCache{
		ctx:     ctx,
		cancel:  cancel,
		now:     time.Now,
		ttl:     quotaPositiveTTL,
		negTTL:  quotaNegativeTTL,
		entries: make(map[string]*quotaEntry),
		flights: make(map[string]*quotaFlight),
	}
}

func (c *sourceQuotaCache) Read(
	ctx context.Context,
	source string,
	identityFn func() string,
	timeout, waitBudget time.Duration,
	force bool,
	fetch func(context.Context) (*api.ModelSourceQuota, error),
) *api.ModelSourceQuota {
	if c == nil || identityFn == nil || fetch == nil || timeout <= 0 {
		return nil
	}
	identity := identityFn()
	if identity == "" {
		return nil
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	now := c.now()
	if !force {
		if value, hit := c.freshEntryLocked(source, identity, now); hit {
			c.mu.Unlock()
			return value
		}
	}
	flight := c.flights[source]
	if flight != nil && flight.identity != identity {
		flight.cancel()
		delete(c.flights, source)
		flight = nil
	}
	if flight == nil {
		fetchCtx, cancel := context.WithTimeout(c.ctx, timeout)
		flight = &quotaFlight{
			identity: identity,
			done:     make(chan struct{}),
			cancel:   cancel,
		}
		c.flights[source] = flight
		c.wg.Go(func() {
			defer close(flight.done)
			defer cancel()
			value, err := fetch(fetchCtx)
			finished := c.now()
			if err == nil && value != nil && quotaExpired(value, finished) {
				value = nil
				err = errors.New("quota snapshot expired")
			}
			// Re-verify identity after fetch so account or CLI switches mid-flight
			// cannot poison the cache or leak to the new scope.
			sameIdentity := identityFn() == identity

			c.mu.Lock()
			defer c.mu.Unlock()
			if sameIdentity && err == nil && value != nil {
				flight.value = cloneModelSourceQuota(value)
			}
			flight.err = err
			if c.flights[source] == flight {
				delete(c.flights, source)
			}
			if c.closed || !sameIdentity {
				return
			}
			if err == nil && value != nil {
				expires := finished.Add(c.ttl)
				if earliest, ok := earliestQuotaReset(value); ok && earliest.Before(expires) {
					expires = earliest
				}
				if expires.After(finished) {
					c.entries[source] = &quotaEntry{
						identity: identity,
						value:    cloneModelSourceQuota(value),
						expires:  expires,
					}
				}
				return
			}
			if err == nil {
				c.entries[source] = &quotaEntry{
					identity: identity,
					value:    nil,
					expires:  finished.Add(c.ttl),
				}
				return
			}
			if !errors.Is(err, context.Canceled) {
				c.entries[source] = &quotaEntry{
					identity: identity,
					value:    nil,
					expires:  finished.Add(c.negTTL),
				}
			}
		})
	}
	c.mu.Unlock()

	if waitBudget > 0 {
		timer := time.NewTimer(waitBudget)
		defer timer.Stop()
		select {
		case <-flight.done:
		case <-ctx.Done():
			return nil
		case <-timer.C:
			return nil
		}
	} else {
		select {
		case <-flight.done:
		case <-ctx.Done():
			return nil
		}
	}

	if identityFn() != identity {
		return nil
	}
	c.mu.Lock()
	val := cloneModelSourceQuota(flight.value)
	now = c.now()
	c.mu.Unlock()
	if val == nil || quotaExpired(val, now) {
		return nil
	}
	return val
}

func (c *sourceQuotaCache) freshEntryLocked(source, identity string, now time.Time) (*api.ModelSourceQuota, bool) {
	entry := c.entries[source]
	if entry == nil || entry.identity != identity || !now.Before(entry.expires) {
		return nil, false
	}
	if entry.value != nil && quotaExpired(entry.value, now) {
		delete(c.entries, source)
		return nil, false
	}
	return cloneModelSourceQuota(entry.value), true
}

func (c *sourceQuotaCache) Invalidate(source string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.entries, source)
	if flight := c.flights[source]; flight != nil {
		flight.cancel()
		delete(c.flights, source)
	}
	c.mu.Unlock()
}

func (c *sourceQuotaCache) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.cancel()
	for source, flight := range c.flights {
		flight.cancel()
		delete(c.flights, source)
	}
	c.mu.Unlock()
	c.wg.Wait()
}

func quotaExpired(q *api.ModelSourceQuota, now time.Time) bool {
	if q == nil || len(q.Groups) == 0 {
		return true
	}
	for _, group := range q.Groups {
		if len(group.Windows) == 0 {
			return true
		}
		for _, w := range group.Windows {
			if w.RemainingPercent < 0 || w.RemainingPercent > 100 || w.Window == "" {
				return true
			}
			if w.ResetAt != "" {
				t, err := time.Parse(time.RFC3339Nano, w.ResetAt)
				if err != nil || !t.After(now) {
					return true
				}
			}
		}
	}
	return false
}

func earliestQuotaReset(q *api.ModelSourceQuota) (time.Time, bool) {
	var earliest time.Time
	found := false
	for _, group := range q.Groups {
		for _, w := range group.Windows {
			if w.ResetAt == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, w.ResetAt)
			if err != nil {
				continue
			}
			if !found || t.Before(earliest) {
				earliest = t
				found = true
			}
		}
	}
	return earliest, found
}

func cloneModelSourceQuota(q *api.ModelSourceQuota) *api.ModelSourceQuota {
	if q == nil {
		return nil
	}
	out := *q
	out.Groups = make([]api.QuotaGroup, len(q.Groups))
	for i, group := range q.Groups {
		out.Groups[i] = group
		out.Groups[i].Windows = append([]api.QuotaWindow(nil), group.Windows...)
	}
	return &out
}
