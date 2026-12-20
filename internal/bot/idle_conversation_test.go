package bot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type conversationStateEngine struct {
	fakeEngine
	state api.ConversationState
}

func (e *conversationStateEngine) ConversationState() api.ConversationState { return e.state }

type idleConversationFixture struct {
	conversationStateEngine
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
	return api.CommitRenewal(ctx, "fresh", func() error { e.state.Session, e.state.ChatOwner = "fresh", "fresh"; return nil })
}

func agedConversation(last time.Time) activityReader {
	return func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
		return chatlog.Activity{First: last.Add(-30 * 24 * time.Hour), LastUser: last}, nil
	}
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
			engine := &idleConversationFixture{conversationStateEngine: conversationStateEngine{
				fakeEngine: fakeEngine{view: api.Snapshot{CanSend: !scenario.busy}, outcome: "accepted"},
				state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, ChatOwner: "original"},
			}}
			if scenario.fail {
				engine.failure = errors.New("fixture native create failed")
			}
			r.engine = engine
			*now = time.Date(2026, 9, 19, 0, 30, 0, 0, time.UTC)
			previous := *now
			r.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
				return chatlog.Activity{First: previous.Add(-30 * 24 * time.Hour), LastUser: previous, Duplicate: scenario.duplicate}, nil
			})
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

func TestReplayAcrossDayDoesNotRestartHumanClock(t *testing.T) {
	for _, outcome := range []string{"accepted", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			r, e, now := dailyFixture(t)
			first := time.Date(2026, 9, 19, 3, 0, 0, 0, time.UTC)
			*now = first
			e.view.ChatOwner, e.fakeEngine.outcome = "old", outcome
			root := filepath.Dir(r.path)
			routes, err := replyroute.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			r.ConfigureReplyRoutes(routes)
			ctx := replyroute.WithSource(t.Context(), replyroute.Endpoint{Channel: "telegram", Binding: "paired"})
			in := api.Submission{ID: "three-am", Text: "hello"}
			r.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
				return chatlog.Activity{}, nil
			})
			if got, err := r.SubmitUser(ctx, in, nil); err != nil || got.Outcome != outcome || got.Replayed {
				t.Fatal(got, err)
			}
			*now = first.Add(61 * time.Minute)
			reopened, err := New(r.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			routes, err = replyroute.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			reopened.now = r.now
			reopened.BindEngine(e)
			reopened.ConfigureReplyRoutes(routes)
			reads := 0
			reopened.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
				reads++
				return chatlog.Activity{First: first.Add(-31 * 24 * time.Hour), LastUser: first}, nil
			})
			if got, err := reopened.SubmitUser(ctx, in, nil); err != nil || got.Outcome != outcome || !got.Replayed || got.ChatOwner != "old" {
				t.Fatal("lost original receipt", got, err)
			}
			day := reopened.daily.record
			if !day.Human.Equal(first) || !day.Conversation.Equal(first) || reads != 0 || len(e.submissions) != 1 {
				t.Fatal("replay moved the original clock, scanned history or dispatched", day, reads, len(e.submissions))
			}
			*now = first.Add(4 * time.Hour)
			want := 0
			if outcome == "accepted" {
				want = 1
			}
			if err := reopened.Tick(ctx); err != nil || e.calls != want {
				t.Fatal("wrong renewal at the original quiet deadline", e.calls, err)
			}
		})
	}
}

func TestContinuousUserConversationsNeverAgeOut(t *testing.T) {
	r, _, now := fixture(t)
	engine := &idleConversationFixture{conversationStateEngine: conversationStateEngine{
		fakeEngine: fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"},
		state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, ChatOwner: "original"},
	}}
	r.engine = engine
	previous := *now
	r.ConfigureIdleConversation(agedConversation(previous))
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
			engine := &idleConversationFixture{conversationStateEngine: conversationStateEngine{
				fakeEngine: fakeEngine{view: api.Snapshot{CanSend: true}, outcome: "accepted"},
				state:      api.ConversationState{Session: "original", Turn: "original-turn", Observed: true, Idle: true, ChatOwner: "original"},
			}}
			r.engine = engine
			previous := *now
			*now = now.Add(14 * 24 * time.Hour)
			log := chatlog.Open(filepath.Join(t.TempDir(), "chat.sqlite"))
			defer log.Close()
			for i := range 7 {
				id := fmt.Sprintf("prior-%d", i)
				log.Observe([]api.Item{{ID: "outgoing:" + id, TurnKey: id, RequestID: id, Kind: "user", Text: "previous", ChatOwner: "original", Status: "accepted", SeenAt: previous.Add(time.Duration(i) * time.Minute).UnixMicro()}})
			}
			ingress := api.Item{ID: "channel-input:" + request, RequestID: request, Kind: "user", Text: "hi", Status: "received", SeenAt: now.UnixMicro()}
			log.Observe([]api.Item{ingress})
			read := func(ctx context.Context, id, owner string, cutoff time.Time) (chatlog.Activity, error) {
				return log.ConversationActivity(ctx, id, owner, cutoff, nil)
			}
			// Finish initial schema setup and historical ingestion before timing
			// the policy read. A received transport row must remain unadmitted.
			if activity, err := read(t.Context(), request, "original", time.Time{}); err != nil || activity.Duplicate || !activity.First.Equal(previous) {
				t.Fatal("history not ready", activity, err)
			}
			r.ConfigureIdleConversation(read)
			input := api.Submission{ID: request, Text: "hi"}
			if out, err := r.SubmitUser(t.Context(), input, nil); err != nil || out.Outcome != "accepted" ||
				engine.calls != 1 || engine.state.Session != "fresh" {
				t.Fatal("channel ingress did not rotate before submission", out, err, engine.calls)
			}
			accepted := ingress
			accepted.ID, accepted.Status, accepted.ChatOwner = "outgoing:"+request, "accepted", "fresh"
			log.Observe([]api.Item{accepted})
			*now = now.Add(4 * 24 * time.Hour)
			log.Observe([]api.Item{ingress}) // A redelivered transport receipt cannot erase native admission.
			if activity, err := read(t.Context(), request, "fresh", time.Time{}); err != nil || !activity.Duplicate {
				t.Fatal("original admission missing", err)
			}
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
	e.state = api.ConversationState{Session: "old", Turn: "last", Status: "completed", Observed: true, Idle: true, ChatOwner: "old"}
	r.BindEngine(e)
	last := now.Add(-24 * time.Hour)
	r.ConfigureIdleConversation(agedConversation(last))
	return r, e, now
}

// Each number is a day's worth of user/reply pairs, starting at the first
// message. Seed a real IM and reopen it so the visible page cannot set the age.
func TestResidentRenewalTimelines(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name  string
		age   time.Duration
		turns []int
		want  bool
	}{
		{"hi after fourteen days and seven turns", 14*day + 6*time.Hour, []int{7}, true},
		{"one microsecond before quiet threshold", 72*time.Hour - time.Microsecond, []int{1}, false},
		{"exact quiet threshold", 72 * time.Hour, []int{1}, true},
		{"weekend Friday evening to Monday morning", 64 * time.Hour, []int{5}, false},
		{"steady high over two hundred turns", 7 * day, []int{35, 35, 35, 35, 35, 35, 35}, false},
		{"steady low", 7 * day, []int{1, 1, 1, 1, 1, 1, 1}, false},
		{"work winding down", 8 * day, []int{25, 20, 15, 10, 5, 3, 2, 1}, true},
		{"recent surge", 7 * day, []int{1, 1, 1, 1, 1, 2, 24}, false},
		{"before six days", 6*day - time.Microsecond, []int{10, 10, 10, 1, 1, 1}, false},
		{"six days exact quarter", 6 * day, []int{4, 4, 4, 1, 1, 1}, true},
		{"above quarter", 6 * day, []int{4, 4, 4, 2, 1, 1}, false},
		{"fractional prior day", 6*day + 12*time.Hour, []int{4, 4, 4, 0, 1, 2}, false},
		{"all earlier days contribute", 12 * day, []int{24, 24, 24, 1, 1, 1, 1, 1, 1, 1, 1, 1}, true},
		{"before thirty days with recent burst", 30*day - time.Microsecond, []int{1, 29: 8}, false},
		{"exact thirty days with recent burst", 30 * day, []int{1, 29: 8}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("+08", 8*3600))
			path := filepath.Join(t.TempDir(), "chat.sqlite")
			log := chatlog.Open(path)
			var total int
			for d, turns := range tc.turns {
				total += turns
				for i := range turns {
					at := now.Add(-tc.age + time.Duration(d)*day + time.Duration(i)*time.Minute)
					id := fmt.Sprintf("%d-%d", d, i)
					log.Observe([]api.Item{
						{ChatOwner: "old", TurnKey: id, ID: "user-" + id, RequestID: id, Kind: "user", Text: "work", Status: "completed", SeenAt: at.UnixMicro()},
						{ChatOwner: "old", TurnKey: id, ID: "answer-" + id, Kind: "assistant", Text: "done", Status: "completed", SeenAt: at.Add(time.Second).UnixMicro()},
					})
				}
			}
			// Verify the full timeline is committed before stopping the writer.
			seed, err := log.ConversationActivity(t.Context(), "", "old", now, nil)
			log.Close()
			if err != nil || seed.Prior != 2*total {
				t.Fatal("incomplete timeline", seed, err)
			}
			log = chatlog.Open(path)
			defer log.Close()
			log.Observe([]api.Item{{ID: "outgoing:hi", RequestID: "hi", Kind: "user", ChatOwner: "old", Text: "hi", Status: "sending", SeenAt: now.UnixMicro()}})
			idle := idleConversation{activity: func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
				return log.ConversationActivity(ctx, request, owner, cutoff, nil)
			}}
			a, due, err := idle.renewalActivity(t.Context(), "hi", "old", now, dailyRecord{})
			if err != nil || a.Duplicate || !a.First.Equal(now.Add(-tc.age)) || !a.LastUser.Equal(seed.LastUser) || due != tc.want {
				t.Fatal("unexpected timeline decision", a, due, err)
			}
			wantCount := 0
			if tc.age >= 6*day && tc.age < 30*day && now.Sub(seed.LastUser) < 72*time.Hour {
				wantCount = 2 * total
			}
			if a.Prior+a.Recent != wantCount {
				t.Fatal("unexpected density read or missed history", a, wantCount)
			}
		})
	}
}

func TestRenewalRequiresCurrentOwnerAcrossRestart(t *testing.T) {
	r, e, now := dailyFixture(t)
	log := chatlog.Open(filepath.Join(t.TempDir(), "chat.sqlite"))
	defer log.Close()
	log.Observe([]api.Item{{ID: "prior", ChatOwner: "old", Kind: "user", Text: "previous", Status: "completed", SeenAt: now.Add(-14 * 24 * time.Hour).UnixMicro()}})
	read := func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
		return log.ConversationActivity(ctx, request, owner, cutoff, nil)
	}
	if a, err := read(t.Context(), "", "old", time.Time{}); err != nil || a.First.IsZero() {
		t.Fatal("missing prior input", a, err)
	}
	r.ConfigureIdleConversation(read)
	if err := r.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal(err, e.calls)
	}
	*now = now.Add(31 * 24 * time.Hour)
	reopened, err := New(r.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened.now = r.now
	reopened.BindEngine(e)
	reopened.ConfigureIdleConversation(read)
	if err := reopened.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal("empty successor rotated", err, e.calls)
	}
	if out, err := reopened.SubmitUser(t.Context(), api.Submission{ID: "first", Text: "hello"}, nil); err != nil || out.Outcome != "accepted" || e.calls != 1 {
		t.Fatal("owner changed before first input", out, err, e.calls)
	}
}

func TestRenewalHumanControlResetsAbsenceAndAlarm(t *testing.T) {
	r, e, now := dailyFixture(t)
	*now = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	last := now.Add(-24 * time.Hour)
	reads := 0
	r.ConfigureIdleConversation(func(context.Context, string, string, time.Time) (chatlog.Activity, error) {
		reads++
		return chatlog.Activity{First: last, LastUser: last}, nil
	})
	r.RecordInteraction()
	deadline := now.Add(72 * time.Hour)
	*now = deadline.Add(-time.Hour)
	for range 3 {
		if err := r.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 || e.calls != 0 || !r.nextRenewalCheck().Equal(deadline) {
		t.Fatal("repeated history read or ignored human activity", reads, e.calls, r.nextRenewalCheck())
	}
	*now = deadline
	if err := r.Tick(t.Context()); err != nil || e.calls != 1 || reads != 2 {
		t.Fatal("missed the quiet deadline", err, e.calls, reads)
	}
}

func TestRenewalDensityRequiresPriorEvidence(t *testing.T) {
	for _, scenario := range []string{"missing prior", "ambiguous recent reply", "density unavailable", "changed during read", "new human control", "unknown owner", "different owner"} {
		t.Run(scenario, func(t *testing.T) {
			r, e, now := dailyFixture(t)
			a := chatlog.Activity{First: now.Add(-8 * 24 * time.Hour), LastUser: now.Add(-24 * time.Hour), Recent: 1, Prior: 12}
			if scenario == "unknown owner" {
				e.state.ChatOwner = ""
			}
			if scenario == "different owner" {
				e.view.ChatOwner = "someone else"
			}
			r.ConfigureIdleConversation(func(_ context.Context, _, _ string, cutoff time.Time) (chatlog.Activity, error) {
				if !cutoff.IsZero() {
					switch scenario {
					case "missing prior":
						a.Prior = 0
					case "ambiguous recent reply":
						a.AmbiguousRecent = 1
					case "density unavailable":
						return chatlog.Activity{}, errors.New("history unavailable")
					case "changed during read":
						a.First = a.First.Add(-time.Hour)
					case "new human control":
						r.RecordInteraction()
					}
				}
				return a, nil
			})
			if err := r.Tick(t.Context()); err != nil || e.calls != 0 || r.daily.record.Day != "" {
				t.Fatal("unsafe renewal", err, e.calls)
			}
		})
	}
}

func TestRenewalBoundaryAndRestart(t *testing.T) {
	r, e, now := dailyFixture(t)
	*now = time.Date(2026, 9, 19, 3, 59, 59, 0, time.UTC)
	last := now.Add(-6 * time.Hour)
	r.idle.activity = agedConversation(last)
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	if next := r.nextTick(*now); !next.Equal(now.Add(time.Second)) {
		t.Fatal(next)
	}
	*now = now.Add(time.Second)
	e.state.Idle = false
	if err := r.Tick(t.Context()); err != nil || e.calls != 0 {
		t.Fatal(err, e.calls)
	}
	e.state.Idle = true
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
	e.failure = api.ErrConversationRenewalRejected // The same resident can try again tomorrow.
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
	if err := other.Tick(t.Context()); err != nil || e.calls != 1 {
		t.Fatal(err, e.calls)
	}
	*now = now.AddDate(0, 0, 1)
	e.failure = nil
	if err := other.Tick(t.Context()); err != nil || e.calls != 2 || e.state.Session != "fresh" {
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
		r.idle.activity = func(ctx context.Context, _, _ string, _ time.Time) (chatlog.Activity, error) {
			reads++
			<-ctx.Done()
			return chatlog.Activity{}, ctx.Err()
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
				r.idle.activity = agedConversation(prior)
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

// The startup tick has sampled an unsynced feed. Sync arrives while the
// foreground prompt is waiting on that tick, before either can submit.
type syncingResident struct {
	*idleConversationFixture
	sampled, resume chan struct{}
}

func (e *syncingResident) ConversationState() api.ConversationState {
	head := e.state
	if !head.Observed {
		close(e.sampled)
		<-e.resume
	}
	return head
}

func TestFirstTelegramPromptJoinsUnsyncedTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, engine, _ := dailyFixture(t)
		engine.state.Observed = false
		engine.view.ChatOwner = "old"
		engine.onRenew = func(context.Context) { engine.view.ChatOwner = "fresh" }
		e := &syncingResident{engine, make(chan struct{}), make(chan struct{})}
		r.BindEngine(e)
		routes, err := replyroute.Open(filepath.Dir(r.path))
		if err != nil {
			t.Fatal(err)
		}
		r.ConfigureReplyRoutes(routes)
		done := make(chan error, 1)
		go func() { done <- r.Tick(t.Context()) }()
		<-e.sampled
		e.state.Observed = true
		endpoint := replyroute.Endpoint{Channel: "telegram", Binding: "paired"}
		ctx := replyroute.WithSource(t.Context(), endpoint)
		input := api.Submission{ID: "telegram:1", Text: "/usr/local/bin contains what?"}
		receipts := make(chan api.Receipt, 2)
		for range 2 {
			go func() {
				got, err := r.SubmitUser(ctx, input, nil)
				if err != nil {
					t.Error(err)
				}
				receipts <- got
			}()
		}
		synctest.Wait()
		close(e.resume)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		a, b := <-receipts, <-receipts
		if a.Outcome != "accepted" || b.Outcome != a.Outcome || a.ChatOwner != "fresh" || b.ChatOwner != a.ChatOwner ||
			a.Replayed == b.Replayed || e.calls != 1 || len(e.submissions) != 1 {
			t.Fatalf("owners=%q/%q replay=%t/%t renewals=%d native submissions=%d", a.ChatOwner, b.ChatOwner, a.Replayed, b.Replayed, e.calls, len(e.submissions))
		}
		token, ok := routes.Current("fresh", endpoint)
		if !ok || !routes.IsInput(token, input.ID) {
			t.Fatal("missing bound destination")
		}
		other := replyroute.Endpoint{Channel: "telegram", Binding: "different"}
		got, err := r.SubmitUser(replyroute.WithSource(ctx, other), input, nil)
		if err != nil || got.Outcome != "rejected" || !routes.Matches(token) || len(e.submissions) != 1 {
			t.Fatal("different pairing acquired the original input or changed its destination")
		}
	})
}
