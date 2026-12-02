package eventplan

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestCollectionNoticeContinuesSamplingWhileDeliveryIsUnconfirmed(t *testing.T) {
	processFailure := api.ShellObservationError{Failure: api.ShellProcessFailed, ExitCode: 127}
	runErr := error(processFailure)
	e, now := setup(t, func(context.Context, Event) (json.RawMessage, error) {
		return json.RawMessage(`{"ready":false}`), runErr
	})
	p, err := e.Save(Plan{ID: "sample", Kind: "interval", Seconds: 60, When: "event.ready == true"},
		&Event{ID: "sample", Kind: "shell", Label: "Sample", Command: "fixture"}, *now, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A pre-existing issue carries no evidence of a consecutive streak.
	e.state.Plans[0].Issue = "collection_failed"
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		t.Helper()
		e.Close()
		reopened, err := Open(e.path, e.runner, *now)
		if err != nil {
			t.Fatal(err)
		}
		e = reopened
		t.Cleanup(e.Close)
	}
	restore()
	next := p.Next
	step := func(d Delivery) {
		t.Helper()
		collect(t, e, next, d)
		next = next.Add(time.Minute)
	}
	for range 2 {
		step(noDelivery())
	}
	if got := e.Snapshot().Occurrences; len(got) != 0 {
		t.Fatal("legacy issue seeded the failure count", got)
	}
	step(noDelivery())
	original := e.Snapshot().Occurrences[0]
	var attempts []string
	outcome := "deferred"
	d := Delivery{Ready: func() bool { return true }, Submit: func(_ context.Context, w Wake) (string, error) {
		attempts = append(attempts, w.ID)
		return outcome, nil
	}}
	step(d)
	if got := e.Snapshot().Plans[0].Observation.ConsecutiveFailures; got != 4 {
		t.Fatal("deferred notice stalled scheduled sampling", got)
	}
	outcome = "unknown"
	tick(t, e, next.Add(-time.Second), d)
	restore()
	d.Receipt = func(id string) string {
		if id != original.ID {
			t.Fatalf("reconciled %q instead of %q", id, original.ID)
		}
		return outcome
	}
	before := len(attempts)
	step(d)
	if len(attempts) != before || e.Snapshot().Plans[0].Observation.ConsecutiveFailures != 5 {
		t.Fatal("unconfirmed notice replayed or blocked a sample", attempts)
	}
	for _, id := range attempts {
		if id != original.ID {
			t.Fatal("delivery changed identity", attempts)
		}
	}
	outcome, runErr = "accepted", nil
	step(d)
	if s := e.Snapshot(); s.Plans[0].Status != "active" || s.Occurrences[0].Status != "completed" ||
		s.Plans[0].Observation.ConsecutiveFailures != 0 || s.Plans[0].Observation.Latest.Status != "unmatched" {
		t.Fatal("notice settlement consumed the arrangement or recovery failed", s)
	}
	runErr = processFailure
	d.Receipt = nil
	for range 3 {
		step(d)
	}
	if len(attempts) != before+1 || attempts[before] == original.ID || e.Snapshot().Plans[0].Status != "active" {
		t.Fatal("a fresh failure streak did not get one distinct notice", attempts)
	}
}

func TestCancelCollectionNotice(t *testing.T) {
	for _, phase := range []string{"collecting", "pending"} {
		t.Run(phase, func(t *testing.T) {
			e, now := setup(t, func(context.Context, Event) (json.RawMessage, error) {
				return nil, api.ShellObservationError{Failure: api.ShellProcessFailed, ExitCode: 7}
			})
			p, err := saveTestPlan(e, Plan{ID: "sample", Event: "mail", Kind: "interval", Seconds: 60}, *now)
			if err != nil {
				t.Fatal(err)
			}
			collect(t, e, p.Next, noDelivery())
			collect(t, e, p.Next.Add(time.Minute), noDelivery())
			third := p.Next.Add(2 * time.Minute)
			if phase == "pending" {
				collect(t, e, third, noDelivery())
			} else {
				tick(t, e, third, noDelivery())
				e.workers.Wait()
			}
			if err := e.Remove(p.ID, third); err != nil {
				t.Fatal(err)
			}
			d := Delivery{Ready: func() bool { return true }, Submit: func(context.Context, Wake) (string, error) {
				t.Fatal("cancelled arrangement woke the Bot")
				return "", nil
			}}
			tick(t, e, third, d)
			tick(t, e, third.Add(time.Hour), d)
			if s := e.Snapshot(); s.Plans[0].Status != "cancelled" || len(s.Occurrences) != 1 ||
				s.Occurrences[0].Status != "cancelled" {
				t.Fatal("cancellation did not settle the original occurrence", s)
			}
		})
	}
}

func TestDryRunUnconfirmedKeepsTheLedgerUntouched(t *testing.T) {
	calls := 0
	run := func(context.Context, Event) (json.RawMessage, error) {
		calls++
		return nil, context.DeadlineExceeded
	}
	now := time.Now
	e, err := Open(filepath.Join(t.TempDir(), "events.json"), run, now())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	res, err := e.DryRun(t.Context(), "fixture", "true", "", now)
	if err != nil || res.Status != "unknown" || res.Issue != "collection_unconfirmed" ||
		res.Collected || res.ExitCode != nil || calls != 1 {
		t.Fatal("dry run replayed or settled an unconfirmed result", res, err, calls)
	}
	if _, err := e.DryRun(t.Context(), "fixture", "event.ready", "", now); err == nil || calls != 1 {
		t.Fatal("statically invalid condition executed a sample", err, calls)
	}
	if s := e.Snapshot(); len(s.Plans)+len(s.Events)+len(s.Occurrences) != 0 {
		t.Fatal("dry run wrote to the ledger", s)
	}
}
