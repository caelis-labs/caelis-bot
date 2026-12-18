package app

import (
	"context"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const (
	quotaPositiveTTL        = 2 * time.Minute
	quotaNegativeTTL        = 30 * time.Second
	codexQuotaTimeout       = 8 * time.Second
	antigravityQuotaTimeout = 20 * time.Second
	listQuotaBudget         = 100 * time.Millisecond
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
	entry    *quotaEntry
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
	if ctx.Err() != nil || c == nil || identityFn == nil || fetch == nil || timeout <= 0 {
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
	if entry := c.entries[source]; entry != nil && (force || entry.identity != identity) {
		delete(c.entries, source)
	}
	if value, hit := c.freshEntryLocked(source, identity, now); hit {
		c.mu.Unlock()
		return value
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
			value = value.SummaryFor(source, finished)
			sameIdentity := identityFn() == identity
			c.mu.Lock()
			defer c.mu.Unlock()
			// A cancelled read may still deliver a successful reply. Only the
			// flight that owns this slot can publish to waiters or replace a cache.
			if c.closed || c.flights[source] != flight {
				return
			}
			delete(c.flights, source)
			if !sameIdentity {
				return
			}
			entry := &quotaEntry{identity: identity, expires: finished.Add(c.negTTL)}
			if err == nil && fetchCtx.Err() == nil && value != nil {
				entry.value = value
				entry.expires = finished.Add(c.ttl)
				if reset, ok := earliestQuotaReset(value); ok && reset.Before(entry.expires) {
					entry.expires = reset
				}
			}
			c.entries[source] = entry
			flight.entry = entry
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

	if ctx.Err() != nil || identityFn() != identity {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || flight.entry == nil || c.entries[source] != flight.entry {
		return nil
	}
	value, _ := c.freshEntryLocked(source, identity, c.now())
	return value
}

func (c *sourceQuotaCache) freshEntryLocked(source, identity string, now time.Time) (*api.ModelSourceQuota, bool) {
	entry := c.entries[source]
	if entry == nil || entry.identity != identity || !now.Before(entry.expires) {
		return nil, false
	}
	return entry.value.SummaryFor(source, now), true
}

// Recheck after the other sources have finished. The account or profile
// could have changed, or a slow quota request may now be ready.
func (c *sourceQuotaCache) cached(source, identity string) *api.ModelSourceQuota {
	if c == nil || identity == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	value, _ := c.freshEntryLocked(source, identity, c.now())
	return value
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
