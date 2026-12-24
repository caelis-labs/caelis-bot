package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type quotaWindow struct {
	UsedPercent *int   `json:"usedPercent"`
	Minutes     int    `json:"windowDurationMins"`
	ResetsAt    *int64 `json:"resetsAt"`
}

type quotaBucket struct {
	LimitID   string          `json:"limitId"`
	Credits   json.RawMessage `json:"credits"`
	Primary   *quotaWindow    `json:"primary"`
	Secondary *quotaWindow    `json:"secondary"`
}

type rateLimitsResponse struct {
	Single  *quotaBucket            `json:"rateLimits"`
	Buckets map[string]*quotaBucket `json:"rateLimitsByLimitId"`
}

func (r *rateLimitsResponse) codexBucket() *quotaBucket {
	bucket := r.Single
	if len(r.Buckets) > 0 {
		bucket = r.Buckets["codex"]
	}
	if bucket == nil || bucket.LimitID != "" && bucket.LimitID != "codex" {
		return nil
	}
	return bucket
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
	var response rateLimitsResponse
	if callDecode(ctx, c, "account/rateLimits/read", nil, &response) != nil {
		return nil
	}
	bucket := response.codexBucket()
	if bucket == nil {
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

// Keep only an in-memory fingerprint. A new ChatGPT account may have the
// same auth mode and may have changed while notifications were disconnected.
func (s *Setup) observeAccount(ctx context.Context, c *Client) (AuthStatus, error) {
	s.mu.Lock()
	epoch := s.epoch
	s.mu.Unlock()
	raw, err := c.rpc.observe(ctx, "account/read", map[string]bool{"refreshToken": false})
	if err != nil {
		return AuthStatus{}, err
	}
	auth, err := projectAuth(raw)
	if err != nil {
		return AuthStatus{}, err
	}
	digest := sha256.Sum256(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch == epoch {
		if s.accountKnown && s.accountDigest != digest {
			s.accountEpoch++
		}
		s.accountKnown, s.accountDigest = true, digest
	}
	return auth, nil
}

// Connect outside op so a cold probe cannot hold up foreground setup.
// If another operation attached first, keep its connection and discard ours.
func (s *Setup) quotaClient(ctx context.Context, path string) (*Client, error) {
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return nil, err
	}
	socket := controlSocket("")
	if s.closed || socket == "" || s.deviceActive() {
		s.op.Unlock()
		return nil, errExistingServer
	}
	if s.client != nil && s.socket == socket {
		select {
		case <-s.client.Done():
		default:
			c := s.client
			s.op.Unlock()
			return c, nil
		}
	}
	previous := s.client
	s.op.Unlock()

	c, err := openShared(ctx, path, socket, s.start)
	if err != nil {
		return nil, err
	}
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		c.Close()
		return nil, err
	}
	defer s.op.Unlock()
	if s.closed || socket != controlSocket("") || s.deviceActive() {
		c.Close()
		return nil, errExistingServer
	}
	if s.client != previous {
		c.Close()
		if s.client != nil && s.socket == socket {
			return s.client, nil
		}
		return nil, errExistingServer
	}
	if previous != nil {
		previous.Close()
	}
	s.attachClient(c, path, socket)
	return c, nil
}

// ReadQuota uses the catalog's management account, even when a retained
// conversation is bound to a different home. Never serialize model selection
// or sign-out behind a rate-limit request.
func (s *Setup) ReadQuota(ctx context.Context, path string) (*api.ModelSourceQuota, error) {
	c, err := s.quotaClient(ctx, path)
	if err != nil {
		return nil, err
	}
	identity := s.QuotaIdentity(path)
	auth, err := s.observeAccount(ctx, c)
	if err != nil || auth.AccountType != "chatgpt" || !auth.RequiresOpenAIAuth {
		return nil, err
	}
	var response rateLimitsResponse
	if err := callDecode(ctx, c, "account/rateLimits/read", nil, &response); err != nil {
		return nil, err
	}
	if identity != s.QuotaIdentity(path) {
		return nil, nil
	}
	return projectRateLimitsQuota(&response, time.Now()), nil
}

func (s *Setup) QuotaIdentity(path string) string {
	socket := controlSocket("")
	if socket == "" {
		return ""
	}
	s.mu.Lock()
	identity := fmt.Sprintf("setup:%s\x00%s\x00%d", path, socket, s.accountEpoch)
	s.mu.Unlock()
	home := sharedHome(socket)
	for _, name := range []string{"auth.json", "config.toml"} {
		if info, err := os.Stat(filepath.Join(home, name)); err == nil {
			identity += fmt.Sprintf(":%s:%d:%d", name, info.Size(), info.ModTime().UnixNano())
		}
	}
	return identity
}

func projectRateLimitsQuota(response *rateLimitsResponse, now time.Time) *api.ModelSourceQuota {
	if response == nil {
		return nil
	}
	bucket := response.codexBucket()
	if bucket == nil {
		return nil
	}
	pool := api.QuotaGroup{ID: "codex", Name: "Codex"}
	for i, w := range []*quotaWindow{bucket.Primary, bucket.Secondary} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		var window string
		switch w.Minutes {
		case 300:
			window = "5h"
		case 10080:
			window = "weekly"
		default:
			continue
		}
		var reset string
		if w.ResetsAt != nil {
			reset = time.Unix(*w.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		pool.Windows = append(pool.Windows, api.QuotaWindow{
			ID: []string{"codex:primary", "codex:secondary"}[i], Window: window, WindowMinutes: w.Minutes,
			RemainingPercent: 100 - *w.UsedPercent, ResetAt: reset,
		})
	}
	quota := api.ModelSourceQuota{Source: "codex", ObservedAt: now.UTC().Format(time.RFC3339), Groups: []api.QuotaGroup{pool}}
	// Some versions attach credits only to the legacy mirror. Do not
	// borrow a different meter's balance or count the mirror twice.
	credits := bucket.Credits
	if (len(credits) == 0 || string(credits) == "null") && response.Single != nil && (response.Single.LimitID == "" || response.Single.LimitID == "codex") {
		credits = response.Single.Credits
	}
	var c api.QuotaCredits
	if json.Unmarshal(credits, &c) == nil {
		c.Balance = strings.TrimSpace(c.Balance)
		quota.Credits = &c
	}
	return quota.SummaryFor("codex", now)
}
