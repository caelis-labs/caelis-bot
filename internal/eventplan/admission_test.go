package eventplan

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestPendingClockExpiresAtExplicitDeadline(t *testing.T) {
	for _, version := range []string{"current", "upgrade-v1", "upgrade-v2"} {
		t.Run(version, func(t *testing.T) {
			e, start := setup(t)
			deadline := start.Add(2 * time.Minute)
			p, err := saveTestPlan(e, Plan{ID: "clock", Kind: "after", Seconds: 60, Until: deadline.Format(time.RFC3339)}, *start)
			if err != nil {
				t.Fatal(err)
			}
			tick(t, e, p.Next, noDelivery())
			original := e.Snapshot().Occurrences[0]
			if original.Status != "pending" {
				t.Fatal(original)
			}
			if version != "current" {
				legacy := e.Snapshot()
				legacy.Version = 1
				if version == "upgrade-v2" {
					legacy.Version = 2
				}
				raw, _ := json.Marshal(legacy)
				e.Close()
				if err := os.WriteFile(e.path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				e, err = Open(e.path, p.Next)
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
			}
			d := Delivery{Ready: func() bool { return true }, Submit: func(context.Context, Wake) (string, error) {
				t.Error("expired wake was submitted")
				return "accepted", nil
			}}
			tick(t, e, deadline, d)
			tick(t, e, deadline.Add(time.Second), d)
			s := e.Snapshot()
			if s.Version != 3 || len(s.Occurrences) != 1 || s.Occurrences[0].ID != original.ID ||
				s.Occurrences[0].Status != "expired" || s.Plans[0].Status != "expired" || len(s.Events) != 0 {
				t.Fatalf("deadline did not settle pending work: %+v", s)
			}
		})
	}
}

func TestClockDeadlineRecheckedAfterPersistingDispatchIntent(t *testing.T) {
	e, start := setup(t)
	deadline := start.Add(2 * time.Minute)
	p, err := saveTestPlan(e, Plan{ID: "clock", Kind: "after", Seconds: 60, Until: deadline.Format(time.RFC3339)}, *start)
	if err != nil {
		t.Fatal(err)
	}
	now := p.Next
	write := e.write
	e.write = func(path string, value any) error {
		if err := write(path, value); err != nil {
			return err
		}
		s := value.(State)
		if len(s.Occurrences) == 1 && s.Occurrences[0].Status == "dispatching" {
			now = deadline
		}
		return nil
	}
	d := Delivery{Now: func() time.Time { return now }, Ready: func() bool { return true }, Submit: func(context.Context, Wake) (string, error) {
		t.Error("submitted after the persisted intent crossed the deadline")
		return "accepted", nil
	}}
	tick(t, e, p.Next, d)
	e.Close()
	reopened, err := Open(e.path, deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	s := reopened.Snapshot()
	if s.Occurrences[0].Status != "expired" || s.Plans[0].Status != "expired" {
		t.Fatal("undispatched intent was not settled durably", s)
	}
}

func TestLateWakeReceiptDeterminesEligibleCleanupAfterCancellation(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "expired"
		if cancel {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			e, start := setup(t)
			deadline := start.Add(2 * time.Minute)
			p, err := saveTestPlan(e, Plan{ID: "clock", Kind: "after", Seconds: 60, Until: deadline.Format(time.RFC3339)}, *start)
			if err != nil {
				t.Fatal(err)
			}
			var submissions, lookups []string
			d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
				submissions = append(submissions, w.ID)
				return "unknown", nil
			}}
			tick(t, e, p.Next, d)
			if cancel {
				if err := e.Remove(p.ID, p.Next.Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			e.Close()
			resolvedAt := deadline.Add(Retention + time.Hour)
			reopened, err := Open(e.path, resolvedAt)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if next := reopened.NextCheck(resolvedAt); !next.IsZero() {
				t.Fatal("unresolved receipt should wait for a native edge", next)
			}
			d.Receipt = func(id string) string {
				lookups = append(lookups, id)
				return "accepted"
			}
			tick(t, reopened, resolvedAt, d)
			s := reopened.Snapshot()
			wantStatus := "completed"
			if cancel {
				wantStatus = "cancelled"
			}
			if len(submissions) != 1 || !reflect.DeepEqual(submissions, lookups) ||
				s.Plans[0].Status != wantStatus || s.Occurrences[0].Status != "completed" {
				t.Fatal("lost original receipt or replayed", submissions, lookups, s)
			}
			checkAt := resolvedAt.Add(Retention)
			if next := reopened.NextCheck(resolvedAt); !next.Equal(checkAt) {
				t.Fatalf("next check = %v, want %v", next, checkAt)
			}
			tick(t, reopened, checkAt, d)
			if s = reopened.Snapshot(); len(s.Plans)+len(s.Occurrences) != 0 || !reopened.NextCheck(checkAt).IsZero() {
				t.Fatal("eligible retention did not clear the ledger and timer", s)
			}
		})
	}
}
