package codex

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type quotaWindow struct {
	UsedPercent *int   `json:"usedPercent"`
	Minutes     int    `json:"windowDurationMins"`
	ResetsAt    *int64 `json:"resetsAt"`
}

type quotaBucket struct {
	LimitID   string       `json:"limitId"`
	LimitName string       `json:"limitName"`
	Primary   *quotaWindow `json:"primary"`
	Secondary *quotaWindow `json:"secondary"`
}

type rateLimitsResponse struct {
	Single  *quotaBucket            `json:"rateLimits"`
	Buckets map[string]*quotaBucket `json:"rateLimitsByLimitId"`
}

func readAccountRateLimits(ctx context.Context, c *Client) (*rateLimitsResponse, string, bool) {
	account, err := c.rpc.observe(ctx, "account/read", map[string]bool{"refreshToken": false})
	if err != nil {
		return nil, "", false
	}
	auth, err := projectAuth(account)
	if err != nil {
		return nil, "", false
	}
	if auth.AccountType != "chatgpt" || !auth.RequiresOpenAIAuth {
		return nil, auth.AccountType, false
	}
	var response rateLimitsResponse
	if callDecode(ctx, c, "account/rateLimits/read", nil, &response) != nil {
		return nil, auth.AccountType, false
	}
	return &response, auth.AccountType, true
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
	response, _, ok := readAccountRateLimits(ctx, c)
	if !ok {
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
	now := time.Now().Unix()
	var out []api.SubscriptionWindow
	for _, w := range []*quotaWindow{bucket.Primary, bucket.Secondary} {
		if w == nil || w.Minutes <= 0 || w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 || w.ResetsAt != nil && *w.ResetsAt <= now {
			continue
		}
		out = append(out, api.SubscriptionWindow{Minutes: w.Minutes, Remaining: 100 - *w.UsedPercent})
	}
	return out
}

// Quota reads the active resident ChatGPT account's structured rate-limit buckets.
// The second return value reports whether the resident connection was available
// to answer; callers may fall back to the shared Setup client only when false.
func (s *Session) Quota(ctx context.Context) (*api.ModelSourceQuota, bool) {
	s.mu.Lock()
	c := s.client
	ready := s.state.Connection == "ready" && !s.closed && !s.closing
	s.mu.Unlock()
	if !ready || c == nil {
		return nil, false
	}
	response, _, ok := readAccountRateLimits(ctx, c)
	s.mu.Lock()
	same := s.client == c && !s.closed && !s.closing
	s.mu.Unlock()
	if !same {
		return nil, false
	}
	if !ok {
		return nil, true
	}
	return projectRateLimitsQuota(response, time.Now()), true
}

// QuotaIdentity returns a nonsecret scope key for the active resident connection.
func (s *Session) QuotaIdentity() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Connection != "ready" || s.closed || s.closing || s.client == nil {
		return "", false
	}
	return fmt.Sprintf("session:%s:%d:%d:%s", s.instance, s.epoch, s.accountEpoch, s.client.home), true
}

func (s *Setup) recordAuthMode(accountType string) {
	s.mu.Lock()
	if s.authKnown && s.lastAuthMode != accountType {
		s.accountEpoch++
	}
	s.authKnown = true
	s.lastAuthMode = accountType
	s.mu.Unlock()
}

// ReadQuota reads ChatGPT rate-limit buckets through the shared management client.
// Non-ChatGPT accounts or unavailable rate limits return (nil, nil).
func (s *Setup) ReadQuota(ctx context.Context, path string) (*api.ModelSourceQuota, error) {
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return nil, err
	}
	defer s.op.Unlock()
	c, err := s.clientFor(ctx, path)
	if err != nil {
		return nil, err
	}
	response, accountType, ok := readAccountRateLimits(ctx, c)
	s.recordAuthMode(accountType)
	if !ok {
		return nil, nil
	}
	return projectRateLimitsQuota(response, time.Now()), nil
}

// QuotaIdentity returns a nonsecret cache key scoped by CLI path, Codex home and account epoch.
func (s *Setup) QuotaIdentity(path string) string {
	socket := controlSocket("")
	s.mu.Lock()
	accountEpoch := s.accountEpoch
	s.mu.Unlock()
	return fmt.Sprintf("setup:%s:%s:%d", path, socket, accountEpoch)
}

func projectRateLimitsQuota(response *rateLimitsResponse, now time.Time) *api.ModelSourceQuota {
	if response == nil {
		return nil
	}
	var groups []api.QuotaGroup
	if len(response.Buckets) > 0 {
		keys := make([]string, 0, len(response.Buckets))
		for k := range response.Buckets {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, func(a, b string) int {
			if a == "codex" && b != "codex" {
				return -1
			}
			if b == "codex" && a != "codex" {
				return 1
			}
			return cmp.Compare(a, b)
		})
		for _, key := range keys {
			bucket := response.Buckets[key]
			if bucket == nil {
				continue
			}
			cleanKey := cleanQuotaLabel(key, 64)
			cleanLimitID := cleanQuotaLabel(bucket.LimitID, 64)
			if bucket.LimitID != "" && cleanLimitID == "" {
				continue
			}
			if cleanLimitID != "" && cleanKey != "" && cleanLimitID != cleanKey {
				continue
			}
			id := cleanLimitID
			if id == "" {
				id = cleanKey
			}
			if id == "" {
				continue
			}
			if group, ok := projectQuotaGroup(id, bucket, now); ok {
				groups = append(groups, group)
			}
		}
	} else if response.Single != nil {
		bucket := response.Single
		if bucket.LimitID == "" || bucket.LimitID == "codex" {
			if group, ok := projectQuotaGroup("codex", bucket, now); ok {
				groups = append(groups, group)
			}
		}
	}
	if len(groups) == 0 {
		return nil
	}
	return &api.ModelSourceQuota{
		Source:     "codex",
		ObservedAt: now.UTC().Format(time.RFC3339),
		Groups:     groups,
	}
}

func projectQuotaGroup(id string, bucket *quotaBucket, now time.Time) (api.QuotaGroup, bool) {
	nowUnix := now.Unix()
	type indexedWindow struct {
		index  int
		window api.QuotaWindow
	}
	var collected []indexedWindow
	slots := []struct {
		slot string
		w    *quotaWindow
	}{
		{"primary", bucket.Primary},
		{"secondary", bucket.Secondary},
	}
	for i, entry := range slots {
		w := entry.w
		if w == nil || w.Minutes <= 0 || w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 || (w.ResetsAt != nil && *w.ResetsAt <= nowUnix) {
			continue
		}
		var resetAt string
		if w.ResetsAt != nil {
			resetAt = time.Unix(*w.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		collected = append(collected, indexedWindow{
			index: i,
			window: api.QuotaWindow{
				ID:               id + ":" + entry.slot,
				Window:           formatCodexWindow(w.Minutes),
				WindowMinutes:    w.Minutes,
				RemainingPercent: 100 - *w.UsedPercent,
				ResetAt:          resetAt,
			},
		})
	}
	if len(collected) == 0 {
		return api.QuotaGroup{}, false
	}
	slices.SortStableFunc(collected, func(a, b indexedWindow) int {
		if c := cmp.Compare(a.window.WindowMinutes, b.window.WindowMinutes); c != 0 {
			return c
		}
		return cmp.Compare(a.index, b.index)
	})
	windows := make([]api.QuotaWindow, len(collected))
	for i, item := range collected {
		windows[i] = item.window
	}
	name := cleanQuotaLabel(bucket.LimitName, 128)
	if name == "" {
		if id == "codex" {
			name = "Codex"
		} else {
			name = id
		}
	}
	return api.QuotaGroup{ID: id, Name: name, Windows: windows}, true
}

func formatCodexWindow(minutes int) string {
	switch {
	case minutes == 300:
		return "5h"
	case minutes == 10080:
		return "weekly"
	case minutes%1440 == 0:
		return fmt.Sprintf("%dd", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func cleanQuotaLabel(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxRunes {
		return ""
	}
	if strings.IndexFunc(trimmed, unicode.IsControl) >= 0 {
		return ""
	}
	return trimmed
}
