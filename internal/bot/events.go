package bot

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
)

func (r *Runtime) initEvents() {
	r.events, r.eventsErr = eventplan.Open(filepath.Join(filepath.Dir(r.path), "events-"+r.provider+".json"), r.now())
	if r.eventsErr == nil {
		r.migrateNativeEvents()
	}
}

func (r *Runtime) migrateNativeEvents() error {
	err := r.events.MigrateLegacy(filepath.Join(filepath.Dir(r.path), "care-"+r.provider+".json"), r.now())
	r.mu.Lock()
	r.nativeErr = err
	r.mu.Unlock()
	return err
}

func (r *Runtime) eventError() error {
	if r.eventsErr != nil || r.events == nil {
		return errors.New("event store unavailable; existing data preserved")
	}
	return nil
}

func (r *Runtime) eventSchedule(ctx context.Context, name string, q map[string]any) (api.ToolResult, bool) {
	kind, handle := str(q, "type"), str(q, "automation")
	managed := name == "bot_schedule" && kind == "read" && (strings.HasPrefix(str(q, "handle"), "schedule:") || strings.HasPrefix(str(q, "handle"), "occurrence:") || strings.HasPrefix(str(q, "handle"), "event:")) ||
		name == "bot_schedule_update" && (kind == "after" || kind == "at" || kind == "interval" ||
			kind == "remove" && strings.HasPrefix(handle, "schedule:"))
	if !managed {
		return api.ToolResult{}, false
	}
	fail := func(err error) (api.ToolResult, bool) { return compactError("event_arrangement", err), true }
	if err := r.eventError(); err != nil {
		return fail(err)
	}
	if name == "bot_schedule" {
		s := r.events.Snapshot()
		h := str(q, "handle")
		for _, v := range s.Events {
			if h == "event:"+v.ID {
				return boundedData(map[string]any{"ok": true, "data": v}, q), true
			}
		}
		for _, p := range s.Plans {
			if h == "schedule:"+p.ID {
				p.OriginRequests, p.GrantID, p.Fingerprint = nil, "", ""
				return boundedData(map[string]any{"ok": true, "data": p, "latestOccurrence": latestOccurrence(s, p.ID)}, q), true
			}
		}
		for _, o := range s.Occurrences {
			if h == o.ID {
				o.OriginRequests = nil
				return boundedData(map[string]any{"ok": true, "data": o}, q), true
			}
		}
		return fail(errors.New("handle unavailable or history retention elapsed"))
	}

	if kind == "remove" {
		_, id, _ := strings.Cut(handle, ":")
		if err := r.events.Remove(id, r.now()); err != nil {
			return fail(err)
		}
		return compactValue(map[string]any{"ok": true}, false), true
	}

	raw, _ := json.Marshal(q)
	var p eventplan.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail(errors.New("invalid arrangement arguments"))
	}
	p.Kind, p.OriginRequests = kind, r.scheduleOrigin(ctx)
	label := str(q, "label")
	if label == "" {
		label = p.ID
	}
	definition := eventplan.Event{ID: p.ID, Label: label, Context: str(q, "context"), Kind: "wake"}
	saved, err := r.events.Save(p, &definition, r.now())
	if err != nil {
		return fail(err)
	}
	receipt := map[string]any{"ok": true, "automation": "schedule:" + saved.ID, "status": saved.Status}
	if saved.Finished.IsZero() {
		receipt["next"] = saved.Next
	}
	return compactValue(receipt, false), true
}

func (r *Runtime) tickEvents(ctx context.Context) error {
	if r.events == nil {
		return nil
	}
	r.mu.Lock()
	nativeErr := r.nativeErr
	r.mu.Unlock()
	if errors.Is(nativeErr, eventplan.ErrWritePending) {
		if err := r.migrateNativeEvents(); errors.Is(err, eventplan.ErrWritePending) {
			return err
		}
	}
	return r.events.Tick(ctx, r.now(), eventplan.Delivery{
		Now:   r.now,
		Ready: func() bool { return r.engine.Snapshot().CanSend },
		Revoke: func(id string) error {
			if b, ok := r.engine.(api.BackgroundGrantRevoker); ok {
				return b.RevokeBackground(ctx, id)
			}
			return nil
		},
		Submit: func(ctx context.Context, wake eventplan.Wake) (string, error) {
			receipt, err := r.submitSystemBeforeLocked(ctx, api.SystemMessage{ID: wake.ID, Text: wake.Text, Source: api.SystemCallback, OriginRequests: wake.OriginRequests, Grants: []string{wake.Grant}}, wake.Deadline, nil)
			if receipt.ID != wake.ID {
				return "unknown", errors.New("wake receipt identity mismatch")
			}
			if receipt.Outcome == "rejected" && receipt.Deferred {
				if errors.Is(err, api.ErrSystemDispatchExpired) {
					return "expired", nil
				}
				return "deferred", err
			}
			return receipt.Outcome, err
		},
		Receipt: func(id string) string {
			receipt := r.SystemReceipt(id)
			if receipt.ID != id {
				return "unknown"
			}
			return receipt.Outcome
		},
		Settled: r.forgetCallbackDeliveries,
	})
}

func latestOccurrence(s eventplan.State, plan string) string {
	for i := len(s.Occurrences) - 1; i >= 0; i-- {
		if s.Occurrences[i].Plan == plan {
			return s.Occurrences[i].ID
		}
	}
	return ""
}
