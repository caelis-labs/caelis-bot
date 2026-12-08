package eventplan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T) (*Engine, *time.Time) {
	t.Helper()
	now := time.Date(2026, 10, 19, 8, 0, 0, 0, time.UTC)
	e, err := Open(filepath.Join(t.TempDir(), "events.json"), now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e, &now
}

func noDelivery() Delivery { return Delivery{} }

func tick(t *testing.T, e *Engine, now time.Time, d Delivery) {
	t.Helper()
	if err := e.Tick(t.Context(), now, d); err != nil {
		t.Fatal(err)
	}
}

func saveTestPlan(e *Engine, p Plan, now time.Time) (Plan, error) {
	v := Event{ID: p.ID, Label: p.ID, Kind: "wake"}
	return e.Save(p, &v, now)
}

func TestClockPlansConsumeOneShotAndRepeatInterval(t *testing.T) {
	e, now := setup(t)
	oneShot, err := saveTestPlan(e, Plan{ID: "one", Kind: "after", Seconds: 30}, *now)
	if err != nil {
		t.Fatal(err)
	}
	periodic, err := saveTestPlan(e, Plan{ID: "periodic", Kind: "interval", Seconds: 60}, *now)
	if err != nil {
		t.Fatal(err)
	}
	var wakes []Wake
	d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
		wakes = append(wakes, w)
		return "accepted", nil
	}}
	tick(t, e, oneShot.Next, d)
	if len(wakes) != 1 || wakes[0].Plan != "one" {
		t.Fatalf("expected one-shot wake: %+v", wakes)
	}
	again, err := saveTestPlan(e, Plan{ID: "one", Kind: "after", Seconds: 30}, oneShot.Next)
	if err != nil || again.Finished.IsZero() {
		t.Fatalf("duplicate registration did not return original settlement: %+v, err=%v", again, err)
	}
	tick(t, e, periodic.Next, d)
	tick(t, e, periodic.Next.Add(time.Minute), d)
	if len(wakes) != 3 || wakes[1].ID == wakes[2].ID {
		t.Fatalf("periodic clock failed to produce distinct occurrences: %+v", wakes)
	}
	if err := e.Remove(periodic.ID, periodic.Next.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	tick(t, e, periodic.Next.Add(8*24*time.Hour), d)
	s := e.Snapshot()
	if len(s.Events)+len(s.Plans)+len(s.Occurrences) != 0 {
		t.Fatalf("storage did not return to idle: %+v", s)
	}
}

func TestFormerSharedBudgetDoesNotBlockIndependentReminders(t *testing.T) {
	e, now := setup(t)
	for i := range 2 {
		id := fmt.Sprintf("clock-%d", i)
		if _, err := saveTestPlan(e, Plan{ID: id, Kind: "after", Seconds: 10 + i}, *now); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	_ = json.Unmarshal(raw, &legacy)
	legacy["version"] = 1
	legacy["policy"] = map[string]int{"maximumInterruptionsPer24Hours": 1, "minimumGapSeconds": 300}
	legacy["wakeAttempts"] = []time.Time{*now}
	legacy["wakeReservations"] = []time.Time{*now}
	raw, _ = json.Marshal(legacy)
	if err = os.WriteFile(e.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(e.path, *now)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var ids []string
	d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
		ids = append(ids, w.ID)
		return "accepted", nil
	}}
	tick(t, restored, now.Add(9*time.Second), d)
	if len(ids) != 0 {
		t.Fatal("early reminder")
	}
	for _, seconds := range []int{10, 11, 12} {
		tick(t, restored, now.Add(time.Duration(seconds)*time.Second), d)
	}
	if len(ids) != 2 || ids[0] == ids[1] || len(restored.Snapshot().Events) != 0 {
		t.Fatal("legacy quota or gap still affected due clocks", ids)
	}
	upgraded, _ := os.ReadFile(e.path)
	if strings.Contains(string(upgraded), "wakeAttempts") || strings.Contains(string(upgraded), "minimumGapSeconds") {
		t.Fatal("retired policy was persisted")
	}
}

func TestUnconfirmedWakeRestartsWithOriginalIdentity(t *testing.T) {
	e, now := setup(t)
	plan, err := saveTestPlan(e, Plan{ID: "original", Kind: "after", Seconds: 1}, *now)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var original Wake
	d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
		calls++
		original = w
		return "unknown", nil
	}}
	tick(t, e, plan.Next, d)
	restored, err := Open(e.path, plan.Next)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	ready := false
	d.Receipt = func(id string) string {
		if id != original.ID {
			t.Fatal("queried a replacement ID", id)
		}
		if ready {
			return "accepted"
		}
		return "unknown"
	}
	tick(t, restored, plan.Next.Add(time.Hour), d)
	ready = true
	tick(t, restored, plan.Next.Add(time.Hour), d)
	tick(t, restored, plan.Next.Add(time.Hour), d)
	s := restored.Snapshot()
	if calls != 1 || len(s.Events) != 0 || s.Occurrences[0].ID != original.ID || s.Occurrences[0].Status != "completed" {
		t.Fatal("unconfirmed wake was replayed or lost", s)
	}
}

func TestBusyDeferralAndRejectedAttemptRetainLifecycle(t *testing.T) {
	e, now := setup(t)
	plan, err := saveTestPlan(e, Plan{ID: "busy", Kind: "after", Seconds: 1}, *now)
	if err != nil {
		t.Fatal(err)
	}
	var attempts []string
	d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
		attempts = append(attempts, w.ID)
		return []string{"deferred", "rejected", "accepted"}[len(attempts)-1], nil
	}}
	tick(t, e, plan.Next, noDelivery())
	late := plan.Next.Add(2 * time.Hour)
	tick(t, e, late, d)
	tick(t, e, late, d)
	for range 3 {
		tick(t, e, late, d)
	}
	// A definitive rejection after expiry cannot become an unbounded retry.
	if len(attempts) != 2 || attempts[0] != attempts[1] {
		t.Fatal("busy attempt replaced the original occurrence or churned", attempts)
	}
}

func TestOneShotStorageFallsBackToBoundedDedup(t *testing.T) {
	for _, persist := range []bool{false, true} {
		t.Run(fmt.Sprintf("persist=%t", persist), func(t *testing.T) {
			e, now := setup(t)
			total := MaxHistory * 5
			if persist {
				total = 12
			} else {
				e.write = func(string, any) error { return nil }
			}
			wakes := 0
			d := Delivery{Ready: func() bool { return true }, Submit: func(context.Context, Wake) (string, error) { wakes++; return "accepted", nil }}
			for i := range total {
				id := fmt.Sprintf("clock-%d", i)
				p, err := saveTestPlan(e, Plan{ID: id, Kind: "after", Seconds: 1}, *now)
				if err != nil {
					t.Fatal(err)
				}
				tick(t, e, p.Next, d)
				*now = p.Next
			}
			s := e.Snapshot()
			if wakes != total || len(s.Events) != 0 || len(s.Occurrences) > MaxHistory || len(s.Plans) > MaxHistory*2 {
				t.Fatal("settled arrangements accumulated", wakes, len(s.Events), len(s.Occurrences), len(s.Plans))
			}
			after := now.Add(Retention + time.Second)
			tick(t, e, after, d)
			if s = e.Snapshot(); len(s.Events)+len(s.Plans)+len(s.Occurrences) != 0 {
				t.Fatal("dedup retention did not expire", s)
			}
			if persist {
				raw, err := os.ReadFile(e.path)
				if err != nil || len(raw) > 100 {
					t.Fatal("settled state remained on disk", len(raw), err)
				}
			}
			if !e.NextCheck(after).IsZero() {
				t.Fatal("idle scheduler kept a timer")
			}
		})
	}
}
