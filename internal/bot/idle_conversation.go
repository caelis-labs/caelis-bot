package bot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const (
	humanQuietPeriod    = 4 * time.Hour
	longAbsence         = 72 * time.Hour
	maxConversationAge  = 30 * 24 * time.Hour
	densityWindow       = 72 * time.Hour
	minDensityAge       = 6 * 24 * time.Hour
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
	done     chan struct{}
	cancel   context.CancelFunc
	unsynced bool // published by closing done, before any renewal was attempted
}

type activityReader func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error)

type idleConversation struct {
	activity        activityReader
	active, blocked func() bool
	retry           time.Time // protected by dailyCycle.mu
}

func (r *Runtime) ConfigureIdleConversation(activity activityReader) {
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
	c := &r.daily
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.record.nextCheck(now, r.idle.retry)
}

func (d dailyRecord) nextCheck(now time.Time, deadlines ...time.Time) time.Time {
	next := localBoundary(now).AddDate(0, 0, 1)
	for _, at := range append(deadlines, d.Human.Add(humanQuietPeriod), d.Human.Add(longAbsence)) {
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

func (d *dailyRecord) observeUser(last time.Time) {
	if last.After(d.Conversation) {
		d.Conversation = last
	}
	if d.Conversation.After(d.Human) {
		d.Human = d.Conversation
	}
}

// Read only the two timestamps for the common cases. The density read shares
// the original deadline and must describe the same conversation boundaries.
func (idle *idleConversation) renewalActivity(ctx context.Context, request, owner string, now time.Time, record dailyRecord) (chatlog.Activity, bool, error) {
	a, err := idle.activity(ctx, request, owner, time.Time{})
	if err != nil || a.Duplicate || a.First.IsZero() || a.LastUser.Before(a.First) {
		return a, false, err
	}
	record.observeUser(a.LastUser)
	if !record.Conversation.Before(localBoundary(now)) || now.Sub(record.Human) < humanQuietPeriod {
		return a, false, nil
	}
	age := now.Sub(a.First)
	if now.Sub(record.Human) >= longAbsence || age >= maxConversationAge {
		return a, true, nil
	}
	if age < minDensityAge {
		return a, false, nil
	}
	counts, err := idle.activity(ctx, request, owner, now.Add(-densityWindow))
	if err != nil || counts.Duplicate || !counts.First.Equal(a.First) || !counts.LastUser.Equal(a.LastUser) || counts.Prior == 0 {
		return counts, false, err
	}
	// Compare rates over elapsed time, including inactive days and partial days.
	// The cutoff belongs to the recent window. Equality at 25% qualifies.
	// Old Caelis rows without finality evidence can only weaken the case
	// for renewal. Require a decline even if every possible recent reply counted.
	recent := counts.Recent + counts.AmbiguousRecent
	return counts, 4*float64(recent)*float64(age-densityWindow) <= float64(counts.Prior)*float64(densityWindow), nil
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
	for {
		r.step.Lock()
		if r.paused || ctx.Err() != nil || !foreground && r.userWaiting.Load() != 0 {
			r.step.Unlock()
			return
		}
		c.mu.Lock()
		r.step.Unlock()
		f := c.flight
		if f == nil {
			break
		}
		c.mu.Unlock()
		if !foreground {
			return
		}
		select {
		case <-f.done:
			// Startup may have sampled the feed before the readiness edge.
			// Take a fresh observation under the same admission deadline.
			// Never retry an attempted creation or repeat a timed-out read.
			if !f.unsynced {
				return
			}
		case <-ctx.Done():
			f.cancel()
			return
		}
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
	f.unsynced = !foreground && !head.Observed
	if !head.Observed || !head.Idle || head.Session == "" || head.ChatOwner == "" {
		return
	}
	view := r.engine.Snapshot()
	if view.ChatOwner != "" && view.ChatOwner != head.ChatOwner || !view.CanSend || view.CanInterrupt || view.Phase == "unknown" || view.LastReceipt.Outcome == "unknown" {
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
	activity, due, err := idle.renewalActivity(read, request, head.ChatOwner, now, record)
	expired := read.Err() != nil
	cancel()
	duplicate = activity.Duplicate
	if err != nil || expired || duplicate || activity.First.IsZero() {
		c.mu.Lock()
		idle.retry = now.Add(5 * time.Minute)
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	c.record.observeUser(activity.LastUser)
	if !due {
		// No change in the rate comparison can favor renewal until a recent
		// message leaves the window. Foreground admission always rechecks.
		idle.retry = c.record.nextCheck(now, activity.First.Add(minDensityAge), activity.First.Add(maxConversationAge),
			activity.OldestRecent.Add(densityWindow+time.Microsecond))
	}
	if !due || ctx.Err() != nil || !c.record.Conversation.Before(start) || now.Before(c.record.Human.Add(humanQuietPeriod)) {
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
