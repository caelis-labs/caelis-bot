package codex

import (
	"context"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type quotaWindow struct {
	UsedPercent *int   `json:"usedPercent"`
	Minutes     int    `json:"windowDurationMins"`
	ResetsAt    *int64 `json:"resetsAt"`
}

type quotaBucket struct {
	LimitID   string       `json:"limitId"`
	Primary   *quotaWindow `json:"primary"`
	Secondary *quotaWindow `json:"secondary"`
}

// SubscriptionWindows reads only the active ChatGPT account. The legacy single
// bucket is a fallback, never a second allowance. Context tokens and credits
// have different units and cannot be used to infer subscription headroom.
func (s *Session) SubscriptionWindows(ctx context.Context) []api.SubscriptionWindow {
	s.mu.Lock()
	c := s.client
	ready := s.state.Connection == "ready" && !s.closed && !s.closing
	s.mu.Unlock()
	if !ready || c == nil {
		return nil
	}
	account, err := c.rpc.observe(ctx, "account/read", map[string]bool{"refreshToken": false})
	if err != nil {
		return nil
	}
	auth, err := projectAuth(account)
	if err != nil || auth.AccountType != "chatgpt" || !auth.RequiresOpenAIAuth {
		return nil
	}
	var response struct {
		Single  *quotaBucket            `json:"rateLimits"`
		Buckets map[string]*quotaBucket `json:"rateLimitsByLimitId"`
	}
	if callDecode(ctx, c, "account/rateLimits/read", nil, &response) != nil {
		return nil
	}
	bucket := response.Single
	if len(response.Buckets) > 0 {
		bucket = response.Buckets["codex"]
	}
	if bucket == nil || bucket.LimitID != "" && bucket.LimitID != "codex" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != c || s.closed || s.closing {
		return nil
	}
	var out []api.SubscriptionWindow
	for _, w := range []*quotaWindow{bucket.Primary, bucket.Secondary} {
		if w == nil || w.Minutes <= 0 || w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 || w.ResetsAt != nil && *w.ResetsAt <= time.Now().Unix() {
			continue
		}
		out = append(out, api.SubscriptionWindow{Minutes: w.Minutes, Remaining: 100 - *w.UsedPercent})
	}
	return out
}
