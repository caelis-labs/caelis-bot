package bot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const (
	humanQuietPeriod    = 4 * time.Hour
	activityBudget      = 200 * time.Millisecond
	backgroundBudget    = 15 * time.Second
	foregroundBudget    = 3 * time.Second
	acpForegroundBudget = 5 * time.Second
)

// One human clock and day gate follow the Bot across resident providers.
// Native adapters own the creation journal, target and receipt.
type dailyRecord struct {
	Human, Conversation time.Time
	Day                 string
}

type dailyCycle struct {
	mu         sync.Mutex
	path       string
	record     dailyRecord
	unreadable bool
	flight     *renewalFlight
}

type renewalFlight struct {
	done   chan struct{}
	cancel context.CancelFunc
}

type idleConversation struct {
	activity        func(context.Context, string) (time.Time, bool, error)
	active, blocked func() bool
	retry           time.Time // protected by dailyCycle.mu
}

func (r *Runtime) ConfigureIdleConversation(activity func(context.Context, string) (time.Time, bool, error)) {
	r.step.Lock()
	defer r.step.Unlock()
	r.idle = &idleConversation{activity: activity}
	c := &r.daily
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path != "" {
		return
	}
	c.path = filepath.Join(filepath.Dir(r.path), "resident-activity.json")
	data, err := localstate.ReadAfterWrites(c.path)
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(data, &c.record) != nil) {
		c.unreadable = true
	}
}

// ConfigureRenewalGuards binds the active route and the host's original
// question ledger before the resident starts.
func (r *Runtime) ConfigureRenewalGuards(active, blocked func() bool) {
	if r.idle != nil {
		r.idle.active = active
		r.idle.blocked = blocked
	}
}

func (r *Runtime) legacyHandoff() bool {
	return r.idle == nil || r.directACP()
}

func (r *Runtime) directACP() bool {
	_, ok := r.engine.(api.ResidentMCPInvocation)
	return ok
}

func localBoundary(now time.Time) time.Time {
	y, m, d := now.Date()
	at := time.Date(y, m, d, 4, 0, 0, 0, now.Location())
	if now.Before(at) {
		return at.AddDate(0, 0, -1)
	}
	return at
}

// time.Local is initialized once by Go. Re-resolve the device zone after
// travel, including when the process slept through a calendar boundary.
func (r *Runtime) localNow() time.Time {
	now := r.now()
	if now.Location() == time.Local {
		if name := clockZone(time.Local); name != "" {
			if zone, err := time.LoadLocation(name); err == nil {
				return now.In(zone)
			}
		}
	}
	return now
}

func (r *Runtime) nextRenewalCheck() time.Time {
	now := r.localNow()
	next := localBoundary(now).AddDate(0, 0, 1)
	c := &r.daily
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, at := range []time.Time{c.record.Human.Add(humanQuietPeriod), r.idle.retry} {
		if at.After(now) && at.Before(next) {
			next = at
		}
	}
	return next
}

// RecordInteraction protects approvals, answers and other human controls.
// Prompt ingress is observed separately so the first prompt sees prior activity.
func (r *Runtime) RecordInteraction() { r.recordHuman(false) }

func (r *Runtime) recordHuman(conversation bool) {
	c := &r.daily
	now := r.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == "" || c.unreadable {
		return
	}
	if c.flight != nil {
		c.flight.cancel()
	}
	c.record.Human = now
	if conversation {
		c.record.Conversation = now
	}
	if localstate.WriteConfirmed(c.path, c.record) != nil {
		c.unreadable = true
	}
}

func (r *Runtime) checkRenewal(ctx context.Context, request string) (duplicate bool) {
	idle := r.idle
	if idle == nil || idle.activity == nil || ctx.Err() != nil || idle.active != nil && !idle.active() {
		return
	}
	adapter, ok := r.engine.(interface {
		api.IdleConversationRenewal
		api.ConversationStateSource
	})
	if !ok {
		return
	}
	foreground := request != ""
	if !foreground && r.userWaiting.Load() != 0 {
		return
	}
	if r.handoff != nil && r.handoff.pending().CallID != "" {
		return
	}
	budget := backgroundBudget
	if foreground {
		budget = foregroundBudget
		if r.directACP() {
			budget = acpForegroundBudget
		}
	}
	ctx, stop := context.WithTimeout(ctx, budget)
	defer stop()
	now := r.localNow()
	start := localBoundary(now)
	day := start.Format(time.DateOnly)
	// Pair with system delivery under step. A notice already dispatched
	// finishes first. A later notice sees the flight before native admission.
	c := &r.daily
	r.step.Lock()
	if r.paused || !foreground && r.userWaiting.Load() != 0 {
		r.step.Unlock()
		return
	}
	c.mu.Lock()
	r.step.Unlock()
	if f := c.flight; f != nil {
		c.mu.Unlock()
		if foreground {
			select {
			case <-f.done:
			case <-ctx.Done():
				// A waiting human shortens the background attempt. Do not start
				// another renewal or wait a second independent admission budget.
				f.cancel()
			}
		}
		return
	}
	record := c.record
	if c.unreadable || record.Day >= day || !record.Conversation.Before(start) ||
		now.Before(record.Human.Add(humanQuietPeriod)) || !foreground && now.Before(idle.retry) {
		c.mu.Unlock()
		return
	}
	f := &renewalFlight{done: make(chan struct{}), cancel: stop}
	c.flight = f
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.flight = nil
		close(f.done)
		c.mu.Unlock()
	}()

	head := adapter.ConversationState()
	if !head.Observed || !head.Idle || head.Session == "" || head.CompletedTurns < api.RenewalTurnThreshold {
		return
	}
	view := r.engine.Snapshot()
	if !view.CanSend || view.CanInterrupt || view.Phase == "unknown" || view.LastReceipt.Outcome == "unknown" {
		return
	}
	for _, a := range view.Approvals {
		if a.Owner != "task" && a.Status != "resolved" {
			return
		}
	}
	if idle.active != nil && !idle.active() || idle.blocked != nil && idle.blocked() {
		return
	}
	read, cancel := context.WithTimeout(ctx, activityBudget)
	last, duplicate, err := idle.activity(read, request)
	expired := read.Err() != nil
	cancel()
	if err != nil || expired || duplicate || last.IsZero() && record.Conversation.IsZero() {
		c.mu.Lock()
		idle.retry = now.Add(5 * time.Minute)
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	if last.After(c.record.Conversation) {
		c.record.Conversation = last
		if last.After(c.record.Human) {
			c.record.Human = last
		}
	}
	if ctx.Err() != nil || !c.record.Conversation.Before(start) || now.Before(c.record.Human.Add(humanQuietPeriod)) {
		c.mu.Unlock()
		return
	}
	// Persist the day before dispatch. A lost acknowledgment or interrupted
	// adoption cannot grant another create on restart or on another provider.
	c.record.Day = day
	if localstate.WriteConfirmed(c.path, c.record) != nil {
		c.unreadable = true
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	guard := func() error {
		if ctx.Err() != nil || !localBoundary(r.localNow()).Equal(start) {
			return api.ErrConversationRenewalDeferred
		}
		return nil
	}
	attempt := api.WithRenewalGuard(ctx, func() error {
		// Recheck host interactions outside the adapter's commit lock.
		if idle.active != nil && !idle.active() || idle.blocked != nil && idle.blocked() {
			return api.ErrConversationRenewalDeferred
		}
		return guard()
	})
	attempt = api.WithRenewalCommit(attempt, func(_ string, adopt func() error) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := guard(); err != nil {
			return err
		}
		return adopt()
	})
	id := "idle-" + api.WorkFingerprint([]string{r.provider, head.Session, day})
	// The primary binding is authoritative on every outcome. Never retry the
	// message or infer a destination from a speculative creation response.
	_ = adapter.RenewIdleConversation(attempt, id, head)
	return
}
