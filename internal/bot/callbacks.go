package bot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
)

func (r *Runtime) ConfigureEventCallbacks(svc *eventcallback.Service) {
	r.mu.Lock()
	oldUnreg := r.callbackUnreg
	if r.stopped {
		r.callbacks = nil
		r.callbackUnreg = nil
		r.mu.Unlock()
		if oldUnreg != nil {
			oldUnreg()
		}
		return
	}
	if r.callbacks == svc && (svc == nil || r.callbackUnreg != nil) {
		r.mu.Unlock()
		if svc != nil {
			r.RequestTick()
		}
		return
	}
	r.callbacks = svc
	r.callbackUnreg = nil
	provider := r.provider
	r.mu.Unlock()

	if oldUnreg != nil {
		oldUnreg()
	}
	if svc == nil {
		return
	}
	unreg := svc.RegisterWakeNotifier(provider, r.RequestTick)
	r.mu.Lock()
	if r.stopped || r.callbacks != svc {
		r.mu.Unlock()
		unreg()
		return
	}
	r.callbackUnreg = unreg
	r.mu.Unlock()
	r.RequestTick()
}

func (r *Runtime) eventCallbackService() *eventcallback.Service {
	r.mu.Lock()
	svc := r.callbacks
	r.mu.Unlock()
	return svc
}

func (r *Runtime) eventCallbackAvailable() bool {
	r.mu.Lock()
	svc, engine := r.callbacks, r.engine
	r.mu.Unlock()
	if p, ok := engine.(api.ApplicationCapabilityProvider); ok && !p.ApplicationCapabilities().ScheduledActivation {
		return false
	}
	return svc != nil
}

func (r *Runtime) unreadCallbackCount() int {
	svc := r.eventCallbackService()
	if svc == nil {
		return 0
	}
	n, err := svc.UnreadCount(r.provider)
	if err != nil {
		return 0
	}
	return n
}

func (r *Runtime) callbackSchedule(ctx context.Context, name string, q map[string]any) (api.ToolResult, bool) {
	kind := str(q, "type")
	handle := str(q, "handle")
	automation := str(q, "automation")

	managed := name == "bot_schedule" && (kind == "inbox" || kind == "read_callback" || (kind == "read" && strings.HasPrefix(handle, "callback:"))) ||
		name == "bot_schedule_update" && (kind == "callback" || (kind == "remove" && strings.HasPrefix(automation, "callback:")))
	if !managed {
		return api.ToolResult{}, false
	}

	svc := r.eventCallbackService()
	if svc == nil {
		return compactError("callback_unavailable", errors.New("local event callback service is unavailable")), true
	}

	if name == "bot_schedule" {
		switch kind {
		case "inbox":
			items, err := svc.ListInbox(r.provider)
			if err != nil {
				return compactError("callback_error", err), true
			}
			return callbackInboxPage(items, q), true
		case "read":
			id := strings.TrimPrefix(handle, "callback:")
			ticket, ok, err := svc.GetTicket(r.provider, id)
			if err != nil {
				return compactError("callback_error", err), true
			}
			if !ok {
				return compactError("unavailable", errors.New("callback handle unavailable or retention elapsed")), true
			}
			return boundedData(map[string]any{"ok": true, "data": ticket}, q), true
		case "read_callback":
			id := str(q, "id")
			cursor := str(q, "cursor")
			maxBytes := 0
			if n, ok := q["maxBytes"].(float64); ok {
				maxBytes = int(n)
			}
			page, err := svc.ReadLetterPage(r.provider, id, cursor, maxBytes)
			if err != nil {
				return callbackReadError(err), true
			}
			out := compactValue(map[string]any{"ok": true, "data": page}, false)
			if !out.IsError {
				provider := r.provider
				out.OnDelivery = onceDelivery(func() {
					_, _ = svc.ConfirmLetterRange(provider, page.ID, page.ReceiptID, page.Offset, page.End, page.TotalBytes, page.ResetRanges)
				})
			}
			return out, true
		}
	}

	switch kind {
	case "remove":
		id := strings.TrimPrefix(automation, "callback:")
		if err := svc.Remove(r.provider, id); err != nil {
			if errors.Is(err, eventcallback.ErrNotFound) {
				return compactError("callback_not_found", err), true
			}
			return compactError("callback_error", err), true
		}
		return compactValue(map[string]any{"ok": true}, false), true
	case "callback":
		if !r.eventCallbackAvailable() {
			return compactError("callback_unavailable", errors.New("local event callback service is unavailable")), true
		}
		ttlSeconds := 0
		if n, ok := q["ttlSeconds"].(float64); ok {
			ttlSeconds = int(n)
		}
		reg, deliveryURL, err := svc.Register(r.provider, eventcallback.RegisterRequest{
			ID:             str(q, "id"),
			Label:          str(q, "label"),
			Context:        str(q, "context"),
			TTLSeconds:     ttlSeconds,
			Until:          str(q, "until"),
			OriginRequests: r.scheduleOrigin(ctx),
		})
		if err != nil {
			return callbackRegisterError(err), true
		}
		if reg.Duplicate {
			return compactValue(map[string]any{
				"ok":         true,
				"automation": "callback:" + reg.Ticket.ID,
				"id":         reg.Ticket.ID,
				"status":     reg.Ticket.Status,
				"expiresAt":  reg.Ticket.ExpiresAt.Format(time.RFC3339),
				"duplicate":  true,
				"note":       "Original callback already registered; delivery tokens are disclosed only once. Remove this callback and register a new ID if the original token was lost.",
			}, false), true
		}
		return compactValue(map[string]any{
			"ok":         true,
			"automation": "callback:" + reg.Ticket.ID,
			"id":         reg.Ticket.ID,
			"status":     reg.Ticket.Status,
			"expiresAt":  reg.Ticket.ExpiresAt.Format(time.RFC3339),
			"delivery": map[string]any{
				"method": "POST",
				"url":    deliveryURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + reg.DeliveryToken,
					"Content-Type":  "application/json",
				},
				"maxBytes":     svc.MaxBodyBytes(),
				"contentTypes": []string{"application/json", "text/plain"},
				"idempotency":  "One ticket accepts one letter. Retry with the original ticket and exact original body to receive the same receipt; a different body returns 409 Conflict. This ticket cannot read letters or mint/renew tickets.",
			},
		}, false), true
	}
	return api.ToolResult{}, false
}

func callbackRegisterError(err error) api.ToolResult {
	switch {
	case errors.Is(err, eventcallback.ErrInvalidArguments):
		return compactError("invalid_arguments", err)
	case errors.Is(err, eventcallback.ErrIDConflict):
		return compactError("callback_id_conflict", err)
	case errors.Is(err, eventcallback.ErrTicketLimit):
		return compactError("callback_limit_reached", err)
	default:
		return compactError("callback_error", err)
	}
}

func callbackReadError(err error) api.ToolResult {
	switch {
	case errors.Is(err, eventcallback.ErrNotUnread):
		return compactError("callback_not_unread", err)
	case errors.Is(err, eventcallback.ErrCursorInvalid):
		return compactError("cursor_invalid", err)
	case errors.Is(err, eventcallback.ErrInvalidArguments):
		return compactError("invalid_arguments", err)
	default:
		return compactError("callback_error", err)
	}
}

func callbackInboxPage(items []eventcallback.LetterSummary, q map[string]any) api.ToolResult {
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(encoded(items)))
	offset := 0
	limit := 20
	if n, ok := q["limit"].(float64); ok {
		limit = int(n)
	}
	if token := str(q, "cursor"); token != "" {
		var c struct {
			Fingerprint string
			Offset      int
		}
		b, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(b, &c) != nil || c.Fingerprint != fingerprint || c.Offset < 0 || c.Offset > len(items) {
			return compactError("cursor_invalid", errors.New("inbox changed; refresh from first page"))
		}
		offset = c.Offset
	}
	end := offset
	for end < len(items) && end < offset+limit {
		if end > offset && len(encoded(items[offset:end+1])) > 16<<10 {
			break
		}
		end++
	}
	data := map[string]any{
		"items": items[offset:end],
		"total": len(items),
	}
	if end < len(items) {
		data["nextCursor"] = base64.RawURLEncoding.EncodeToString(encoded(struct {
			Fingerprint string
			Offset      int
		}{fingerprint, end}))
	}
	return compactValue(map[string]any{"ok": true, "data": data}, false)
}

func (r *Runtime) tickCallbacks(ctx context.Context) error {
	svc := r.eventCallbackService()
	if svc == nil {
		return nil
	}
	return svc.Tick(ctx, r.provider, r.now(), eventcallback.WakeDelivery{
		Ready: func() bool { return r.engine.Snapshot().CanSend },
		Submit: func(ctx context.Context, wake eventcallback.Wake) (string, error) {
			receipt, err := r.submitSystemLocked(ctx, api.SystemMessage{
				ID:             wake.ID,
				Text:           wake.Text,
				Source:         api.SystemCallback,
				OriginRequests: wake.OriginRequests,
				Grants:         []string{"callback-inbox"},
			})
			if receipt.ID != wake.ID {
				return "unknown", errors.New("callback wake receipt identity mismatch")
			}
			if receipt.Outcome == "rejected" && receipt.Deferred {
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
