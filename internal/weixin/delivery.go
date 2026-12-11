package weixin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// These are local conservative estimates, not a Tencent service contract.
// Every attempted sendmessage consumes a slot, including a rejected or unknown
// outcome. Presence and typing do not create a new message window.
const (
	windowSendLimit   = 10
	windowSoftLimit   = windowSendLimit - 1 // keep one attempt for a terminal reply
	progressSendLimit = 5                   // all P3 attempts, including nonurgent files
	windowMaxAge      = 12 * time.Hour
)

func (b *Bridge) remainingLocked(critical bool) int {
	w := b.state.Window
	if w.OwnerID == "" || w.OwnerID != b.state.OwnerID || w.InputID == "" || w.ContextToken == "" || w.InputAt == 0 || w.Exhausted || b.now().Sub(time.UnixMilli(w.InputAt)) > windowMaxAge {
		return 0
	}
	limit := windowSoftLimit
	if critical {
		limit = windowSendLimit
	}
	if w.Used >= limit {
		return 0
	}
	return limit - w.Used
}

func (b *Bridge) remainingProgressLocked() int {
	remaining := b.remainingLocked(false)
	if quota := progressSendLimit - b.state.Window.ProgressUsed; quota < remaining {
		return quota
	}
	return remaining
}

func sendErrorClass(message string) string {
	s := strings.ToLower(strings.TrimSpace(message))
	switch {
	case s == "":
		return ""
	case strings.Contains(s, "rate limit") || strings.Contains(s, "too many") || strings.Contains(s, "quota"):
		return "rate_limited"
	case strings.Contains(s, "context") && (strings.Contains(s, "expir") || strings.Contains(s, "invalid")):
		return "context_expired"
	case strings.Contains(s, "prepare fail"):
		return "prepare_failed"
	case strings.Contains(s, "auth") || strings.Contains(s, "token") && strings.Contains(s, "invalid"):
		return "authentication"
	default:
		return "other"
	}
}

// sendOne saves the exact intent and consumes its estimated slot before HTTP.
// A transport/response failure is permanently unknown: client_id is not a
// documented deduplication guarantee, so it cannot authorize another send.
func (b *Bridge) sendOne(ctx context.Context, p *protocol, key, body string, critical bool) (string, string) {
	return b.sendOnePolicy(ctx, p, key, body, critical, false, deliveryNote{})
}

func (b *Bridge) sendOnePolicy(ctx context.Context, p *protocol, key, body string, critical, progress bool, note deliveryNote) (string, string) {
	if !fitsText(body) || body == "" {
		return "", "unavailable"
	}
	if ctx.Err() != nil || !b.scopeCurrent(ctx) {
		return "", "superseded"
	}
	b.mu.Lock()
	if !b.scopeWindowLocked(ctx) {
		b.mu.Unlock()
		return "", "superseded"
	}
	if old, exists := b.state.Outputs[key]; exists {
		b.mu.Unlock()
		if old.State == "accepted" && old.Digest == textDigest(body) {
			return old.MessageID, old.State
		}
		return "", old.State
	}
	remaining := b.remainingLocked(critical)
	if progress {
		remaining = b.remainingProgressLocked()
	}
	if remaining == 0 {
		b.mu.Unlock()
		return "", "deferred"
	}
	var seed [16]byte
	if _, err := rand.Read(seed[:]); err != nil {
		b.mu.Unlock()
		return "", "unavailable"
	}
	body, undoNote := b.appendDeliveryNoteLocked(body, note)
	oldWindow := b.state.Window
	oldLastSent := b.state.Delivery.LastSent
	b.state.Window.Used++
	if scheduled(ctx) {
		b.state.Window.Replied = true
		b.state.Delivery.LastSent = b.now().UnixMilli()
	}
	if progress {
		b.state.Window.ProgressUsed++
	}
	w := b.state.Window
	scope, _ := ctx.Value(replyScopeKey{}).(replyScope)
	intent := outbound{
		State: "unknown", ClientID: "caelis-weixin-" + hex.EncodeToString(seed[:]),
		ContextToken: w.ContextToken, Digest: textDigest(body), Attempts: 1,
		Bytes: len(body), Units: textUnits(body), InputAgeSec: int64(b.now().Sub(time.UnixMilli(w.InputAt)).Seconds()), WindowUsed: w.Used,
		QuestionBinding: scope.questionBinding,
	}
	b.state.Outputs[key] = intent
	undoQuestionClaims := b.recordQuestionAttemptLocked(scope.deliveryKey, scope.questionBinding, scope.questionFields)
	if b.saveLocked() != nil {
		b.state.Window = oldWindow
		b.state.Delivery.LastSent = oldLastSent
		delete(b.state.Outputs, key)
		if undoQuestionClaims != nil {
			undoQuestionClaims()
		}
		if undoNote != nil {
			undoNote()
		}
		b.mu.Unlock()
		return "", "unavailable"
	}
	if !b.scopeWindowLocked(ctx) {
		b.state.Window = oldWindow
		b.state.Delivery.LastSent = oldLastSent
		delete(b.state.Outputs, key)
		if undoQuestionClaims != nil {
			undoQuestionClaims()
		}
		if undoNote != nil {
			undoNote()
		}
		_ = b.saveLocked()
		b.mu.Unlock()
		return "", "superseded"
	}
	owner := b.state.OwnerID
	b.mu.Unlock()
	work, cancel := context.WithTimeout(ctx, 15*time.Second)
	result, err := p.send(work, owner, intent.ContextToken, intent.ClientID, body)
	cancel()
	b.mu.Lock()
	state, reason := "accepted", "ret_zero"
	if err != nil {
		state, reason = "unknown", "transport_or_response"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "timeout"
		} else if strings.HasPrefix(err.Error(), "http_") {
			reason = "http_error"
		}
		b.issue = "delivery_uncertain"
	} else {
		intent.Ret, intent.ErrCode = result.Ret, &result.ErrCode
		intent.ErrorClass = sendErrorClass(result.ErrMsg)
		if result.Ret == nil && result.ErrCode == 0 && intent.ErrorClass == "other" {
			state, reason = "unknown", "unclassified_response"
			b.issue = "delivery_uncertain"
		} else if (result.Ret != nil && *result.Ret != 0) || result.ErrCode != 0 || intent.ErrorClass != "" && intent.ErrorClass != "other" {
			state, reason = "rejected", "business_rejected"
			b.issue = "send_rejected"
			if result.Ret != nil && *result.Ret == -14 || result.ErrCode == -14 || intent.ErrorClass == "authentication" {
				b.issue = "auth_expired"
			}
			// Only an explicit rate-limit/context signal closes the local window.
			if b.state.Window.InputID == w.InputID && (intent.ErrorClass == "rate_limited" || intent.ErrorClass == "context_expired") {
				b.state.Window.Exhausted = true
			}
		} else {
			intent.MessageID = string(result.MessageID)
			if result.Ret == nil {
				reason = "http_success_no_ret"
			}
		}
	}
	intent.State, intent.Reason = state, reason
	b.state.Outputs[key] = intent
	if state == "accepted" && scope.deliveryKey != "" {
		for _, q := range b.state.Delivery.Queue {
			if q.Key == scope.deliveryKey {
				b.recordDeliveredPromptLocked(q.Route, q.PromptAt)
				break
			}
		}
	}
	_ = b.saveLocked()
	b.mu.Unlock()
	if state == "accepted" {
		return intent.MessageID, state
	}
	return "", state
}
