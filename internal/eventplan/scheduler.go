package eventplan

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const rejectedRetry = time.Minute

// Tick reconciles unresolved receipts, retires obsolete grants, and dispatches
// due timed wakes without replaying uncertain native submissions.
func (e *Engine) Tick(ctx context.Context, now time.Time, d Delivery) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.prepareWrite(); err != nil {
		return err
	}
	changed := false
	kind := writeChange
	for i := range e.state.Occurrences {
		o := &e.state.Occurrences[i]
		if o.Status != "unknown_wake" || d.Receipt == nil {
			continue
		}
		switch outcome := d.Receipt(o.ID); outcome {
		case "accepted", "rejected":
			e.settleWake(o, outcome, now)
			changed = true
			kind = writeObservation
		}
	}
	// Only compact delivery facts from the last durable checkpoint.
	e.discardSettledDeliveries(d.Settled)
	if e.cleanup(now) || changed {
		if err := e.persistAs(kind); err != nil {
			return err
		}
		e.discardSettledDeliveries(d.Settled)
	}
	if e.retireGrant(now, d.Revoke) {
		if err := e.persistAs(writeObservation); err != nil {
			return err
		}
	}
	return e.dispatchDue(ctx, now, d)
}

func (e *Engine) dispatchDue(ctx context.Context, now time.Time, d Delivery) error {
	if selected, event := e.duePlan(now); selected != nil {
		e.beginOccurrence(selected, event, now)
		e.cleanup(now)
		if err := e.persist(); err != nil {
			return err
		}
	}
	i := slices.IndexFunc(e.state.Occurrences, func(o Occurrence) bool {
		return o.Status == "pending" && d.Submit != nil && d.Ready != nil && d.Ready()
	})
	if i < 0 {
		return nil
	}
	o := &e.state.Occurrences[i]
	p := e.plan(o.Plan)
	v, _ := e.event(o.Event)
	o.Status = "dispatching"
	if err := e.persistAs(writeIntent); err != nil {
		return err
	}
	deadline := wakeDeadline(*p)
	if !deadline.IsZero() {
		if d.Now != nil {
			now = d.Now()
		}
		if !now.Before(deadline) {
			// This process still owns the intent and has not submitted it.
			o.Status, o.Finished = "expired", now
			e.cleanup(now)
			return e.persistAs(writeObservation)
		}
	}
	outcome, err := d.Submit(ctx, Wake{ID: o.ID, Text: WakeText(v, *p, *o), Plan: p.ID, Grant: p.Authorization(), Deadline: deadline, OriginRequests: slices.Clone(p.OriginRequests)})
	if !deadline.IsZero() && d.Now != nil {
		now = d.Now()
	}
	e.settleWake(o, outcome, now)
	e.cleanup(now)
	saveErr := e.persistAs(writeObservation)
	if saveErr == nil {
		e.discardSettledDeliveries(d.Settled)
	}
	return errors.Join(err, saveErr)
}

func (e *Engine) settleWake(o *Occurrence, outcome string, now time.Time) {
	p := e.plan(o.Plan)
	switch outcome {
	case "accepted":
		o.Status, o.Finished = "completed", now
		if p.Finished.IsZero() && !repeats(*p) {
			p.Status, p.Finished = "completed", now
		}
	case "rejected":
		o.Status, o.Issue, o.Finished = "failed", "wake_rejected", now
		if p.Next.Before(now.Add(rejectedRetry)) {
			p.Next = now.Add(rejectedRetry)
		}
	case "expired":
		o.Status, o.Finished = "expired", now
		if p.Finished.IsZero() {
			p.Status, p.Finished = "expired", now
		}
	case "deferred":
		// The same occurrence remains pending after a proved busy race.
		o.Status = "pending"
	default:
		o.Status = "unknown_wake"
	}
}

// The system delivery log also serves Worker and reminder producers. Only
// callback IDs proved terminal by the durable occurrence ledger are disposable.
func (e *Engine) discardSettledDeliveries(settled func([]string)) {
	if settled == nil {
		return
	}
	var ids []string
	for _, o := range e.saved.Occurrences {
		if o.Status == "completed" || o.Status == "failed" && o.Issue == "wake_rejected" {
			ids = append(ids, o.ID)
		}
	}
	if len(ids) > 0 {
		settled(ids)
	}
}

func (p Plan) Authorization() string {
	if p.GrantID != "" {
		return p.GrantID
	}
	return "schedule:" + p.ID
}

func wakeDeadline(p Plan) time.Time {
	if p.Until != "" {
		return p.Expires
	}
	return time.Time{}
}

func (e *Engine) duePlan(now time.Time) (*Plan, Event) {
	var selected *Plan
	var event Event
	for i := range e.state.Plans {
		p := &e.state.Plans[i]
		if p.Status != "active" || p.Next.After(now) || e.pending(p.ID) {
			continue
		}
		v, ok := e.event(p.Event)
		if !ok || v.Kind != "wake" {
			continue
		}
		if selected == nil || p.Next.Before(selected.Next) {
			selected, event = p, v
		}
	}
	return selected, event
}

func repeats(p Plan) bool { return p.Kind == "interval" }

func (e *Engine) beginOccurrence(p *Plan, v Event, now time.Time) Occurrence {
	o := Occurrence{ID: "occurrence:" + rand.Text(), Plan: p.ID, Event: v.ID, At: now, Status: "pending"}
	e.state.Occurrences = append(e.state.Occurrences, o)
	if p.Kind == "interval" {
		step := time.Duration(p.Seconds) * time.Second
		elapsed := now.Sub(p.Next)
		p.Next = now.Add(step - elapsed%step)
	}
	return o
}

func (e *Engine) plan(id string) *Plan {
	for i := range e.state.Plans {
		if e.state.Plans[i].ID == id {
			return &e.state.Plans[i]
		}
	}
	return nil
}

func (e *Engine) eventInUse(id string) bool {
	return slices.ContainsFunc(e.state.Plans, func(p Plan) bool { return p.Event == id && p.Finished.IsZero() })
}

func (e *Engine) cleanup(now time.Time) bool {
	events, plans, occurrences := len(e.state.Events), len(e.state.Plans), len(e.state.Occurrences)
	changed := false
	for i := range e.state.Occurrences {
		o := &e.state.Occurrences[i]
		if o.Status != "pending" {
			continue
		}
		p := e.plan(o.Plan)
		if p == nil {
			continue
		}
		if deadline := wakeDeadline(*p); !deadline.IsZero() && !now.Before(deadline) {
			o.Status, o.Finished = "expired", now
			changed = true
		}
	}
	for i := range e.state.Plans {
		p := &e.state.Plans[i]
		if p.Finished.IsZero() && !p.Expires.IsZero() && !now.Before(p.Expires) && !e.pending(p.ID) {
			p.Status, p.Finished = "expired", now
			changed = true
		}
		if !p.Finished.IsZero() && !e.pending(p.ID) && (p.Kind != "" || len(p.OriginRequests) > 0) {
			*p = Plan{ID: p.ID, Event: p.Event, GrantID: p.GrantID, Fingerprint: p.Fingerprint, Created: p.Created, Status: p.Status, Issue: p.Issue, Finished: p.Finished}
			changed = true
		}
	}
	e.state.Events = slices.DeleteFunc(e.state.Events, func(v Event) bool { return !e.eventInUse(v.ID) })
	e.state.Occurrences = slices.DeleteFunc(e.state.Occurrences, func(o Occurrence) bool {
		return o.Status == "filtered" || o.Status == "failed" && o.Issue != "wake_rejected"
	})
	trimHistory(&e.state.Occurrences, now, func(o Occurrence) time.Time { return o.Finished })
	trimHistory(&e.state.Plans, now, e.planRetentionStart)
	return changed || events != len(e.state.Events) || plans != len(e.state.Plans) || occurrences != len(e.state.Occurrences)
}

func (e *Engine) planRetentionStart(p Plan) time.Time {
	if p.GrantID != "" || slices.ContainsFunc(e.state.Occurrences, func(o Occurrence) bool { return o.Plan == p.ID }) {
		return time.Time{}
	}
	return p.Finished
}

func trimHistory[T any](items *[]T, now time.Time, finished func(T) time.Time) {
	n := 0
	for _, v := range *items {
		if !finished(v).IsZero() {
			n++
		}
	}
	*items = slices.DeleteFunc(*items, func(v T) bool {
		t := finished(v)
		if t.IsZero() {
			return false
		}
		if now.Sub(t) >= Retention || n > MaxHistory {
			n--
			return true
		}
		return false
	})
}

func (e *Engine) retireGrant(now time.Time, revoke func(string) error) bool {
	if now.Before(e.lastRevoke.Add(5 * time.Second)) {
		return false
	}
	for i := range e.state.Plans {
		p := &e.state.Plans[i]
		if !e.grantRetirable(*p) {
			continue
		}
		id := p.GrantID
		e.lastRevoke = now
		if revoke != nil && revoke(id) != nil {
			return false
		}
		for j := range e.state.Plans {
			if e.state.Plans[j].GrantID == id {
				e.state.Plans[j].GrantID = ""
			}
		}
		return true
	}
	return false
}

func (e *Engine) grantRetirable(p Plan) bool {
	if p.GrantID == "" || p.Finished.IsZero() || e.pending(p.ID) {
		return false
	}
	return !slices.ContainsFunc(e.state.Plans, func(other Plan) bool {
		return other.GrantID == p.GrantID && (other.Finished.IsZero() || e.pending(other.ID))
	})
}

func WakeText(v Event, p Plan, o Occurrence) string {
	return fmt.Sprintf("Arrangement %q: The scheduled time has arrived.\nArrangement: schedule:%s. Occurrence: %s. Observed at: %s.\nSaved purpose:\n%s\nIf no useful update is needed, return exactly %s.", v.Label, p.ID, o.ID, o.At.Format(time.RFC3339), v.Context, api.SilentReminder)
}
