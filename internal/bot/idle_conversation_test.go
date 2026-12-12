package bot

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

type idleConversationFixture struct {
	legacyDreamEngine
	calls   int
	failure error
	onRenew func(context.Context)
}

func (e *idleConversationFixture) RenewIdleConversation(ctx context.Context, _ string, head api.ConversationState) error {
	e.calls++
	if e.onRenew != nil {
		e.onRenew(ctx)
	}
	if head != e.state {
		return errors.New("native head changed")
	}
	if e.failure != nil {
		return e.failure
	}
	return api.CommitRenewal(ctx, "fresh", func() error { e.state.Session = "fresh"; e.state.CompletedTurns = 0; return nil })
}

func TestDailyRenewalBeforePrompt(t *testing.T) {
	for _, scenario := range []struct {
		name                           string
		age                            time.Duration
		busy, fail, duplicate, control bool
		want                           int
	}{
		{name: "before threshold", age: 4*time.Hour - time.Nanosecond},
		{name: "exact threshold", age: 4 * time.Hour, want: 1},
		{name: "long absence", age: 72 * time.Hour, want: 1},
		{name: "active turn or pending decision", age: 49 * time.Hour, busy: true},
		{name: "failed creation", age: 49 * time.Hour, fail: true, want: 1},
		{name: "duplicate original request", age: 49 * time.Hour, duplicate: true},
		{name: "hidden control reply", age: 49 * time.Hour, control: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := t.Context()
			r, _, now := fixture(t)
			engine := &idleConversationFixture{legacyDreamEngine: legacyDreamEngine{
				fakeEngine: fakeEngine{view: api.Snapshot{CanSend: !scenario.busy}, outcome: "accepted"},
				state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, CompletedTurns: 200},
			}}
			if scenario.fail {
				engine.failure = errors.New("fixture native create failed")
			}
			r.engine = engine
			*now = time.Date(2026, 9, 19, 0, 30, 0, 0, time.UTC)
			previous := *now
			r.ConfigureIdleConversation(func(context.Context, string) (time.Time, bool, error) { return previous, scenario.duplicate, nil })
			*now = now.Add(scenario.age)
			if !scenario.busy {
				notice := api.SystemMessage{ID: "worker-completion", Text: "latest worker result", Source: api.SystemWorkerResult}
				if receipt, err := r.SubmitSystem(ctx, notice); err != nil || receipt.Outcome != "accepted" {
					t.Fatal(receipt, err)
				}
				if !r.daily.record.Human.IsZero() {
					t.Fatal("Worker result refreshed human activity")
				}
			}
			input := api.Submission{ID: "next-user", Text: "return to work"}
			if scenario.control {
				input.SystemOwner = "original"
				input.ModelInputOverride = "hidden native control envelope"
			}
			if receipt, err := r.SubmitUser(ctx, input, nil); err != nil || receipt.Outcome != "accepted" {
				t.Fatal(receipt, err)
			}
			if engine.calls != scenario.want || (engine.state.Session == "fresh") != (scenario.want > 0 && !scenario.fail) {
				t.Fatal("unexpected renewal or binding", engine.calls, engine.state.Session)
			}
		})
	}
}

func TestContinuousUserConversationsNeverAgeOut(t *testing.T) {
	r, _, now := fixture(t)
	engine := &idleConversationFixture{legacyDreamEngine: legacyDreamEngine{
		fakeEngine: fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"},
		state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, CompletedTurns: 200},
	}}
	r.engine = engine
	previous := *now
	r.ConfigureIdleConversation(func(context.Context, string) (time.Time, bool, error) { return previous, false, nil })
	for _, id := range []string{"day-1", "day-2", "day-3", "day-4"} {
		*now = now.Add(2 * time.Hour)
		if out, err := r.SubmitUser(t.Context(), api.Submission{ID: id, Text: "daily work"}, nil); err != nil || out.Outcome != "accepted" {
			t.Fatal(out, err)
		}
	}
	if engine.calls != 0 {
		t.Fatal("regular user activity was ignored")
	}
}

func TestChannelTransportReceiptDoesNotSuppressIdleRenewal(t *testing.T) {
	for _, request := range []string{"telegram:123:1", "weixin:test"} {
		t.Run(request, func(t *testing.T) {
			r, _, now := fixture(t)
			engine := &idleConversationFixture{legacyDreamEngine: legacyDreamEngine{
				fakeEngine: fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"},
				state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, CompletedTurns: 200},
			}}
			r.engine = engine
			previous := *now
			*now = now.Add(25 * time.Hour)
			log := chatlog.Open(filepath.Join(t.TempDir(), "chat.sqlite"))
			defer log.Close()
			ingress := api.Item{ID: "channel-input:" + request, RequestID: request, Kind: "user", Status: "received", SeenAt: now.UnixMicro()}
			log.Observe([]api.Item{
				{ID: "outgoing:previous", RequestID: "previous", Kind: "user", Status: "accepted", SeenAt: previous.UnixMicro()},
				ingress,
			})
			read := func(ctx context.Context, id string) (time.Time, bool, error) {
				return log.ConversationActivity(ctx, id, nil)
			}
			// Finish initial schema setup and historical ingestion before timing
			// the policy read. A received transport row must remain unadmitted.
			if last, known, err := read(t.Context(), request); err != nil || known || !last.Equal(previous) {
				t.Fatal("history not ready", last, known, err)
			}
			r.ConfigureIdleConversation(read)
			input := api.Submission{ID: request, Text: "first channel message after idle"}
			if out, err := r.SubmitUser(t.Context(), input, nil); err != nil || out.Outcome != "accepted" ||
				engine.calls != 1 || engine.state.Session != "fresh" {
				t.Fatal("channel ingress did not rotate before submission", out, err, engine.calls)
			}
			accepted := ingress
			accepted.ID, accepted.Status = "outgoing:"+request, "accepted"
			log.Observe([]api.Item{accepted})
			*now = now.Add(25 * time.Hour)
			log.Observe([]api.Item{ingress}) // A redelivered transport receipt cannot erase native admission.
			if _, known, err := read(t.Context(), request); err != nil || !known {
				t.Fatal("original admission missing", err)
			}
			engine.state.CompletedTurns = api.RenewalTurnThreshold
			r.ConfigureIdleConversation(read)
			if out, err := r.SubmitUser(t.Context(), input, nil); err != nil || out.Outcome != "accepted" || engine.calls != 1 {
				t.Fatal("retry renewed the conversation again", out, err, engine.calls)
			}
		})
	}
}

func dailyFixture(t *testing.T) (*Runtime, *idleConversationFixture, *time.Time) {
	t.Helper()
	r, _, now := fixture(t)
	e := &idleConversationFixture{}
	e.view.CanSend = true
	e.fakeEngine.outcome = "accepted"
	e.state = api.ConversationState{Session: "old", Turn: "last", Status: "completed", Observed: true, Idle: true, CompletedTurns: 200}
	r.BindEngine(e)
	last := now.Add(-24 * time.Hour)
	r.ConfigureIdleConversation(func(context.Context, string) (time.Time, bool, error) { return last, false, nil })
	return r, e, now
}

func TestRenewalBoundaryAndRestart(t *testing.T) {
	r, e, now := dailyFixture(t)
	*now = time.Date(2026, 9, 19, 3, 59, 59, 0, time.UTC)
	last := now.Add(-6 * time.Hour)
	r.idle.activity = func(context.Context, string) (time.Time, bool, error) { return last, false, nil }
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	if next := r.nextTick(*now); !next.Equal(now.Add(time.Second)) {
		t.Fatal(next)
	}
	*now = now.Add(time.Second)
	e.state.CompletedTurns = 199
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	e.state.CompletedTurns++
	e.view.Approvals = []api.Approval{{Status: "pending"}}
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	e.view.Approvals = nil
	blocked := true
	active := false
	r.ConfigureRenewalGuards(func() bool { return active }, func() bool {
		if !active {
			t.Fatal("inactive resident claimed the shared flight")
		}
		return blocked
	})
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	active = true
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	blocked = false
	if err := r.Tick(t.Context()); err != nil || e.calls != 1 || len(e.submissions) != 0 {
		t.Fatal(err, e.calls)
	}
	other, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	other.now = r.now
	other.BindEngine(e)
	other.ConfigureIdleConversation(r.idle.activity)
	e.state.CompletedTurns = 200
	if err := other.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal(err, e.calls)
	}
	*now = now.AddDate(0, 0, 1)
	if err := other.Tick(t.Context()); err != nil || e.calls != 2 {
		t.Fatal(err, e.calls)
	}
}

func TestHumanContinuityThroughRestart(t *testing.T) {
	r, e, now := dailyFixture(t)
	*now = time.Date(2026, 9, 19, 3, 0, 0, 0, time.UTC)
	r.RecordInteraction()
	*now = now.Add(2 * time.Hour)
	other, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	other.now = r.now
	other.BindEngine(e)
	other.ConfigureIdleConversation(r.idle.activity)
	if err := other.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	if _, err := other.SubmitUser(t.Context(), api.Submission{ID: "early", Text: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(10 * time.Hour)
	if err := other.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal("switched after conversation started", err, e.calls)
	}
	*now = now.AddDate(0, 0, 1)
	if err := other.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal(err, e.calls)
	}
}

func TestRenewalSharesForegroundDeadline(t *testing.T) {
	for _, delay := range []time.Duration{time.Second, 12 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, e, _ := dailyFixture(t)
				started := make(chan struct{})
				e.onRenew = func(ctx context.Context) {
					close(started)
					select {
					case <-ctx.Done():
					case <-time.After(delay):
					}
				}
				done := make(chan error, 1)
				go func() { done <- r.Tick(t.Context()) }()
				<-started
				start := time.Now()
				out, err := r.SubmitUser(t.Context(), api.Submission{ID: "prompt", Text: "hello"}, nil)
				if err != nil || out.Outcome != "accepted" || time.Since(start) != min(delay, foregroundBudget) {
					t.Fatal(err, out, time.Since(start))
				}
				if err := <-done; err != nil || len(e.submissions) != 1 || e.calls != 1 || (e.state.Session == "fresh") != (delay < foregroundBudget) {
					t.Fatal(err, e.calls, e.state.Session)
				}
			})
		})
	}
}

func TestRenewalReadTimeoutDoesNotStackOrScanEachMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, e, _ := dailyFixture(t)
		reads := 0
		r.idle.activity = func(ctx context.Context, _ string) (time.Time, bool, error) {
			reads++
			<-ctx.Done()
			return time.Time{}, false, ctx.Err()
		}
		start := time.Now()
		for _, id := range []string{"a", "b", "c"} {
			if _, err := r.SubmitUser(t.Context(), api.Submission{ID: id, Text: "work"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		if reads != 1 || time.Since(start) != activityBudget || e.calls != 0 || len(e.submissions) != 3 {
			t.Fatal(reads, time.Since(start), e.calls)
		}
	})
}

func TestLocalBoundaryAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{time.Date(2026, 3, 8, 4, 0, 0, 0, loc), time.Date(2026, 11, 1, 4, 0, 0, 0, loc)} {
		if localBoundary(day) != day || localBoundary(day.Add(-time.Nanosecond)) != day.AddDate(0, 0, -1) {
			t.Fatal(day)
		}
	}
}

// Exercise the resident alarm and the same readiness edge used by startup,
// reconnection and wake. No polling, real-time sleeps or model calls.
func TestRenewalAlarmAndReadyCatchup(t *testing.T) {
	for _, mode := range []string{"alarm", "startup", "wake", "reconnect"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, e, _ := dailyFixture(t)
				origin := time.Now()
				wall := time.Date(2026, 9, 20, 4, 0, 0, 0, time.UTC)
				if mode == "alarm" || mode == "wake" {
					wall = wall.Add(-time.Second)
				}
				r.now = func() time.Time { return wall.Add(time.Since(origin)) }
				prior := time.Date(2026, 9, 19, 22, 0, 0, 0, time.UTC)
				r.idle.activity = func(context.Context, string) (time.Time, bool, error) { return prior, false, nil }
				e.state.Observed = mode != "reconnect"
				var switchedAt time.Time
				e.onRenew = func(context.Context) { switchedAt = r.now() }
				r.Start(e)
				synctest.Wait()
				switch mode {
				case "alarm":
					time.Sleep(time.Second)
				case "wake":
					wall = wall.Add(3 * time.Hour)
					r.RequestTick()
				case "reconnect":
					e.state.Observed = true
					r.RequestTick()
				}
				synctest.Wait()
				r.Close()
				if switchedAt.Before(time.Date(2026, 9, 20, 4, 0, 0, 0, time.UTC)) {
					t.Fatal("premature or missing switch", switchedAt)
				}
				if e.calls != 1 || e.state.Session != "fresh" || len(e.submissions) != 0 {
					t.Fatal("missing quiet switch", e.calls)
				}
			})
		})
	}
}

func TestBoundInteractionStopsPendingAdoption(t *testing.T) {
	r, e, _ := dailyFixture(t)
	began := make(chan struct{})
	e.onRenew = func(ctx context.Context) { close(began); <-ctx.Done() }
	done := make(chan error, 1)
	go func() { done <- r.Tick(t.Context()) }()
	<-began
	r.RecordInteraction()
	if err := <-done; err != nil || e.state.Session != "old" {
		t.Fatal("adopted despite intervention", err)
	}
	if out, err := r.SubmitUser(t.Context(), api.Submission{ID: "bound-reply", Text: "answer", SystemOwner: "old"}, nil); err != nil || out.Outcome != "accepted" || len(e.submissions) != 1 || e.calls != 1 {
		t.Fatal("bound reply lost", out, err)
	}
}

func TestUncertainDailyCreateRemainsSingleAcrossRestart(t *testing.T) {
	r, e, _ := dailyFixture(t)
	e.failure = api.ErrConversationRenewalUnknown
	if err := r.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal(err, e.calls)
	}
	reopened, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened.now = r.now
	reopened.BindEngine(e)
	reopened.ConfigureIdleConversation(r.idle.activity)
	if out, err := reopened.SubmitUser(t.Context(), api.Submission{ID: "after-unknown", Text: "hello"}, nil); err != nil || out.Outcome != "accepted" || len(e.submissions) != 1 || e.calls != 1 || e.state.Session != "old" {
		t.Fatal("unknown create replayed or input lost", err, e.calls)
	}
}

func TestRenewalDefersWorkerNoticeUntilOriginalRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, e, _ := dailyFixture(t)
		started := make(chan struct{})
		e.onRenew = func(ctx context.Context) { close(started); <-ctx.Done() }
		done := make(chan error, 1)
		go func() { done <- r.Tick(t.Context()) }()
		<-started
		msg := api.SystemMessage{Source: api.SystemWorkerApproval, ID: "worker-request", Text: "pending"}
		pending := true
		notify := func() api.Receipt {
			out, err := r.SubmitSystemWhen(t.Context(), msg, func() bool { return pending })
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		if out := notify(); !out.Deferred || len(e.submissions) != 0 {
			t.Fatal("notice entered native dispatch during renewal", out)
		}
		start := time.Now()
		out, err := r.SubmitUser(t.Context(), api.Submission{ID: "foreground", Text: "hello"}, nil)
		if err != nil || out.Outcome != "accepted" || time.Since(start) != foregroundBudget {
			t.Fatal(out, err, time.Since(start))
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		pending = false
		if out := notify(); !out.Deferred || len(e.submissions) != 1 {
			t.Fatal("lost pending check", out)
		}
		pending = true
		for range 2 {
			if out := notify(); out.Outcome != "accepted" || out.ID != msg.ID {
				t.Fatal(out)
			}
		}
		if len(e.submissions) != 2 || e.submissions[0].ID != "foreground" || e.submissions[1].ID != msg.ID {
			t.Fatal("lost or duplicated a submission")
		}
	})
}
