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
	tc "github.com/caelis-labs/caelis-bot/internal/toolcontract"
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

func callbackHistoryError() api.ToolResult {
	return compactError("callback_error", errors.New("Callback history unavailable"))
}

func (r *Runtime) callbackSchedule(name string, q map[string]any) (api.ToolResult, bool) {
	kind := str(q, "type")
	handle := str(q, "handle")
	automation := str(q, "automation")

	if kind == "read" && strings.HasPrefix(handle, "letter:") {
		kind = "read_callback"
		q = map[string]any{"id": strings.TrimPrefix(handle, "letter:"), "cursor": str(q, "cursor")}
	}
	managed := name == "bot_schedule" && (kind == "inbox" || kind == "read_callback" || (kind == "read" && strings.HasPrefix(handle, "callback:"))) ||
		name == "bot_schedule_update" && kind == "remove" && strings.HasPrefix(automation, "callback:")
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
				return callbackHistoryError(), true
			}
			return callbackInboxPage(items, q), true
		case "read":
			id := strings.TrimPrefix(handle, "callback:")
			ticket, ok, err := svc.GetTicket(r.provider, id)
			if err != nil {
				return callbackHistoryError(), true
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
			if svc.ReadOnly() {
				return compactValue(map[string]any{"ok": true, "data": page, "readOnly": true}, false), true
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

	if name == "bot_schedule_update" {
		if svc.ReadOnly() {
			return compactError("callback_read_only", errors.New("Callback history is read-only")), true
		}
		id := strings.TrimPrefix(automation, "callback:")
		if err := svc.Remove(r.provider, id); err != nil {
			if errors.Is(err, eventcallback.ErrNotFound) {
				return compactError("callback_not_found", err), true
			}
			return callbackHistoryError(), true
		}
		return compactValue(map[string]any{"ok": true}, false), true
	}
	return api.ToolResult{}, false
}

// Cached clients may still retry the old request. Decode it privately and
// reconcile only an exact match. It must never reach any scheduling writer.
var legacyLetterSchema = encoded(tc.Request(tc.Branch("read_callback", tc.Schema{"id": text(128), "cursor": tc.String("Next letter page"), "maxBytes": tc.Integer(256, 8192)}, "id")))

var legacyCallbackSchema = encoded(tc.Request(tc.Branch("callback", tc.Schema{
	"id":         tc.Schema{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,64}$"},
	"label":      text(160),
	"context":    text(4096),
	"ttlSeconds": tc.Integer(30, 604800),
	"until":      tc.String("Optional RFC3339 expiry with offset (mutually exclusive with ttlSeconds; 30s to 7d)"),
}, "id")))

func (r *Runtime) lookupLegacyCallback(q map[string]any) api.ToolResult {
	retired := compactError("retired", errors.New("New event callbacks are retired. No arrangement was created."))
	svc := r.eventCallbackService()
	if svc == nil {
		return retired
	}
	ttl, _ := q["ttlSeconds"].(float64)
	ticket, err := svc.Lookup(r.provider, eventcallback.LegacyRequest{
		ID: str(q, "id"), Label: str(q, "label"), Context: str(q, "context"),
		TTLSeconds: int(ttl), Until: str(q, "until"),
	})
	switch {
	case errors.Is(err, eventcallback.ErrNotFound):
		return retired
	case errors.Is(err, eventcallback.ErrIDConflict):
		return compactError("callback_id_conflict", err)
	case err != nil:
		return callbackHistoryError()
	}
	return compactValue(map[string]any{
		"ok": true, "automation": "callback:" + ticket.ID, "id": ticket.ID, "status": ticket.Status,
		"expiresAt": ticket.ExpiresAt.Format(time.RFC3339), "duplicate": true,
		"note": "Historical status only. Registration is retired.",
	}, false)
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
		return callbackHistoryError()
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
