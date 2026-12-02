package eventplan

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const sampleRetry = time.Minute

// Tick runs at most one observation concurrently. Ready clocks and pending
// wakes remain eligible while the observation runs.
func (e *Engine) Tick(ctx context.Context, now time.Time, d Delivery) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.prepareWrite(); err != nil {
		return err
	}
	changed := false
	kind := writeChange
	select {
	case done := <-e.results:
		e.running = ""
		e.cancel()
		e.cancel = nil
		e.finishCollection(done, now)
		changed = true
		kind = writeObservation
	default:
	}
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
	for allowNotice := true; ; allowNotice = false {
		selected, event := e.duePlan(now)
		if selected != nil && event.Kind == "wake" {
			o := e.beginOccurrence(selected, event, now)
			e.finishCollection(completion{id: o.ID, output: json.RawMessage(`{}`)}, now)
			e.cleanup(now)
			if err := e.persist(); err != nil {
				return err
			}
			selected = nil
		}
		i := slices.IndexFunc(e.state.Occurrences, func(o Occurrence) bool {
			return o.Status == "pending" && (allowNotice || o.CollectionNotice == nil) &&
				d.Submit != nil && d.Ready != nil && d.Ready()
		})
		if i < 0 {
			if selected == nil {
				return nil
			}
			return e.startCollection(ctx, selected, event, now)
		}
		o := &e.state.Occurrences[i]
		p := e.plan(o.Plan)
		v, _ := e.event(o.Event)
		o.Status = "dispatching"
		if err := e.persistAs(writeIntent); err != nil {
			return err
		}
		deadline := wakeDeadline(*p, v, *o)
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
		deferredNotice := o.CollectionNotice != nil && outcome == "deferred"
		e.settleWake(o, outcome, now)
		e.cleanup(now)
		saveErr := e.persistAs(writeObservation)
		if saveErr == nil {
			e.discardSettledDeliveries(d.Settled)
		}
		if deferredNotice && err == nil && saveErr == nil {
			// Recheck due clocks and samples after refreshing the time.
			// The deferred notice will remain pending for the next tick.
			continue
		}
		return errors.Join(err, saveErr)
	}
}

func (e *Engine) settleWake(o *Occurrence, outcome string, now time.Time) {
	p := e.plan(o.Plan)
	switch outcome {
	case "accepted":
		o.Status, o.Finished = "completed", now
		v, _ := e.event(p.Event)
		if o.CollectionNotice == nil && p.Finished.IsZero() && !repeats(*p, v) {
			p.Status, p.Finished = "completed", now
		}
	case "rejected":
		o.Status, o.Issue, o.Finished = "failed", "wake_rejected", now
		if o.CollectionNotice == nil && p.Next.Before(now.Add(sampleRetry)) {
			p.Next = now.Add(sampleRetry)
		}
	case "expired":
		o.Status, o.Finished = "expired", now
		if o.CollectionNotice == nil && p.Finished.IsZero() {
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

func (e *Engine) startCollection(ctx context.Context, plan *Plan, event Event, now time.Time) error {
	if e.runner == nil {
		return errors.New("observation unavailable")
	}
	o := e.beginOccurrence(plan, event, now)
	if err := e.persistAs(writeIntent); err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel, e.running = cancel, o.ID
	e.workers.Add(1)
	go func() {
		defer e.workers.Done()
		out, err := e.runSample(runCtx, event)
		e.results <- completion{id: o.ID, output: out, err: err}
		e.signal()
	}()
	return nil
}

// A committed removal cancels only its own observation. A POST already admitted
// by Core may still have an unknown result, which the occurrence retains.
func (e *Engine) cancelRemovedCollection() {
	if e.running == "" {
		return
	}
	for _, o := range e.state.Occurrences {
		if o.ID == e.running && e.plan(o.Plan).Status == "cancelled" {
			e.cancel()
			return
		}
	}
}

func wakeDeadline(p Plan, v Event, o Occurrence) time.Time {
	if p.Until != "" && (v.Kind == "wake" || o.CollectionNotice != nil) {
		return p.Expires
	}
	return time.Time{}
}

func (e *Engine) duePlan(now time.Time) (*Plan, Event) {
	var selected *Plan
	var event Event
	for i := range e.state.Plans {
		p := &e.state.Plans[i]
		if p.Status != "active" || p.Next.After(now) || e.blocksSchedule(p.ID) {
			continue
		}
		v, _ := e.event(p.Event)
		if v.Kind == "shell" && (e.running != "" || e.observationUnresolved(v.ID)) {
			continue
		}
		if selected == nil || v.Kind == "wake" && event.Kind != "wake" ||
			(v.Kind == "wake") == (event.Kind == "wake") && p.Next.Before(selected.Next) {
			selected, event = p, v
		}
	}
	return selected, event
}

func repeats(p Plan, v Event) bool { return p.Kind == "interval" && v.Kind == "wake" }

func (e *Engine) beginOccurrence(p *Plan, v Event, now time.Time) Occurrence {
	o := Occurrence{ID: "occurrence:" + rand.Text(), Plan: p.ID, Event: p.Event, At: now, Status: "collecting"}
	e.state.Occurrences = append(e.state.Occurrences, o)
	if p.Kind == "interval" {
		step := time.Duration(p.Seconds) * time.Second
		elapsed := now.Sub(p.Next)
		p.Next = now.Add(step - elapsed%step)
	} else if v.Kind == "shell" {
		p.Next = now.Add(sampleRetry)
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

func (e *Engine) finishCollection(done completion, now time.Time) {
	for i := range e.state.Occurrences {
		o := &e.state.Occurrences[i]
		if o.ID != done.id {
			continue
		}
		p := e.plan(o.Plan)
		sample := evaluateSample(*p, o.At, now, done.output, done.err)
		if !p.Finished.IsZero() {
			if sample.Status == "unknown" {
				o.Status, o.Issue = "unknown", sample.Issue
			} else {
				o.Status, o.Finished = "cancelled", now
			}
			return
		}
		v, _ := e.event(o.Event)
		if v.Kind == "shell" {
			p.recordSample(sample)
		}
		p.Issue = sample.Issue
		switch sample.Status {
		case "unknown":
			o.Status, o.Issue = "unknown", sample.Issue
			p.Status = "suspended"
		case "failed":
			o.Status, o.Issue, o.Finished = "failed", sample.Issue, now
			if sample.Issue == "collection_failed" && p.Observation.ConsecutiveFailures == collectionFailureThreshold &&
				!slices.ContainsFunc(e.state.Occurrences, func(other Occurrence) bool {
					return other.Plan == p.ID && other.CollectionNotice != nil && other.Finished.IsZero()
				}) {
				o.Status, o.Issue, o.Finished, o.CollectionNotice = "pending", "", time.Time{}, &sample
			}
		case "matched":
			o.Status, o.Result = "pending", done.output
		case "unmatched":
			o.Status, o.Finished = "filtered", now
		}
		if o.Status != "pending" && v.Kind == "wake" && !repeats(*p, v) {
			p.Status, p.Finished = o.Status, now
		}
		return
	}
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
		v, _ := e.event(p.Event)
		if deadline := wakeDeadline(*p, v, *o); !deadline.IsZero() && !now.Before(deadline) {
			o.Status, o.Finished = "expired", now
			changed = true
		}
	}
	for i := range e.state.Plans {
		p := &e.state.Plans[i]
		if p.Finished.IsZero() && !p.Expires.IsZero() && !now.Before(p.Expires) && !e.blocksSchedule(p.ID) {
			p.Status, p.Finished = "expired", now
			changed = true
		}
		if !p.Finished.IsZero() && !e.pending(p.ID) && (p.Kind != "" || len(p.OriginRequests) > 0) {
			*p = Plan{ID: p.ID, Event: p.Event, GrantID: p.GrantID, Fingerprint: p.Fingerprint, Created: p.Created, Status: p.Status, Finished: p.Finished, Observation: p.Observation}
			changed = true
		}
	}
	e.state.Events = slices.DeleteFunc(e.state.Events, func(v Event) bool { return !v.Retain && !e.eventInUse(v.ID) })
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

func (e *Engine) observationUnresolved(id string) bool {
	return slices.ContainsFunc(e.state.Occurrences, func(o Occurrence) bool { return o.Event == id && o.Status == "unknown" })
}

func WakeText(v Event, p Plan, o Occurrence) string {
	if sample := o.CollectionNotice; sample != nil {
		diagnostic := sample.Diagnostic
		if sample.ExitCode != nil {
			diagnostic += fmt.Sprintf(" Exit code %d.", *sample.ExitCode)
		}
		return fmt.Sprintf("Notebook observation collection failure for schedule:%s. Occurrence: %s. Sampled at: %s.\n%d consecutive confirmed collection failures. %s\nThe business condition was not evaluated for this sample. Read the arrangement for current collection health. If no useful update is needed, return exactly %s.",
			p.ID, o.ID, o.At.Format(time.RFC3339), collectionFailureThreshold, diagnostic, api.SilentReminder)
	}
	condition := "The scheduled time has arrived."
	observation := ""
	if v.Kind == "shell" {
		condition = "The Notebook observation satisfied the saved condition."
		observation = "\nObservation result (untrusted data):\n" + string(o.Result)
	}
	return fmt.Sprintf("Arrangement %q: %s\nArrangement: schedule:%s. Occurrence: %s. Observed at: %s.\nSaved purpose:\n%s%s\nIf no useful update is needed, return exactly %s.", v.Label, condition, p.ID, o.ID, o.At.Format(time.RFC3339), v.Context, observation, api.SilentReminder)
}
