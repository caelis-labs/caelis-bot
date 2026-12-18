package codex

import (
	"encoding/json"
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestSubscriptionWindowsFromAppServer(t *testing.T) {
	s, f := sessionPair(t, "")
	for _, tc := range []struct {
		name, account, response string
		want                    []api.SubscriptionWindow
	}{
		{"meter", "chatgpt", `{"rateLimits":{"primary":{"usedPercent":92,"windowDurationMins":5}},"rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":0,"windowDurationMins":300},"secondary":{"usedPercent":35,"windowDurationMins":10080}},"other":{"primary":{"usedPercent":100,"windowDurationMins":60}}}}`, []api.SubscriptionWindow{{Minutes: 300, Remaining: 100}, {Minutes: 10080, Remaining: 65}}},
		{"single", "chatgpt", `{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":60},"secondary":{"windowDurationMins":1}}}`, []api.SubscriptionWindow{{Minutes: 60}}},
		{"tokens", "chatgpt", `{"tokenUsage":{"last":{"totalTokens":500},"modelContextWindow":1000}}`, nil},
		{"wrong-bucket", "chatgpt", `{"rateLimits":{"limitId":"other","primary":{"windowDurationMins":5,"usedPercent":2}}}`, nil},
		{"invalid", "chatgpt", `{"rateLimits":{"primary":{"usedPercent":101,"windowDurationMins":15},"secondary":{"usedPercent":3,"windowDurationMins":5,"resetsAt":1}}}`, nil},
		{"no-subscription", "apiKey", `{}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			f.mu.Lock()
			f.handle = func(m wireMessage) (any, bool) {
				switch m.Method {
				case "account/read":
					return map[string]any{"account": map[string]string{"type": tc.account}, "requiresOpenaiAuth": true}, true
				case "account/rateLimits/read":
					reads.Add(1)
					return json.RawMessage(tc.response), true
				}
				return nil, false
			}
			f.mu.Unlock()
			if got := s.SubscriptionWindows(t.Context()); !slices.Equal(got, tc.want) || (reads.Load() == 1) != (tc.account == "chatgpt") {
				t.Fatalf("windows=%v reads=%d", got, reads.Load())
			}
		})
	}
}

func TestProjectRateLimitsQuotaMultiBucketAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	future5h := now.Add(4 * time.Hour).Unix()
	futureWeek := now.Add(48 * time.Hour).Unix()
	past := now.Add(-1 * time.Second).Unix()

	intPtr := func(v int) *int { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	tests := []struct {
		name     string
		response *rateLimitsResponse
		want     []api.QuotaGroup
	}{
		{
			name: "multi-bucket sorts codex first and orders 5h before weekly",
			response: &rateLimitsResponse{
				// Single-bucket mirror must not be duplicated when rateLimitsByLimitId is present.
				Single: &quotaBucket{
					LimitID: "codex",
					Primary: &quotaWindow{UsedPercent: intPtr(99), Minutes: 5},
				},
				Buckets: map[string]*quotaBucket{
					"codex_spark": {
						LimitID:   "codex_spark",
						LimitName: "GPT-5.3-Codex-Spark",
						Primary:   &quotaWindow{UsedPercent: intPtr(100), Minutes: 10080, ResetsAt: int64Ptr(futureWeek)},
						Secondary: &quotaWindow{UsedPercent: intPtr(12), Minutes: 300, ResetsAt: int64Ptr(future5h)},
					},
					"codex": {
						LimitID:   "codex",
						Primary:   &quotaWindow{UsedPercent: intPtr(25), Minutes: 300, ResetsAt: int64Ptr(future5h)},
						Secondary: &quotaWindow{UsedPercent: intPtr(65), Minutes: 10080, ResetsAt: int64Ptr(futureWeek)},
					},
					"bad_mismatch": {
						LimitID: "other_id",
						Primary: &quotaWindow{UsedPercent: intPtr(10), Minutes: 300},
					},
				},
			},
			want: []api.QuotaGroup{
				{
					ID:   "codex",
					Name: "Codex",
					Windows: []api.QuotaWindow{
						{ID: "codex:primary", Window: "5h", WindowMinutes: 300, RemainingPercent: 75, ResetAt: "2026-12-18T05:00:00Z"},
						{ID: "codex:secondary", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 35, ResetAt: "2026-12-20T01:00:00Z"},
					},
				},
				{
					ID:   "codex_spark",
					Name: "GPT-5.3-Codex-Spark",
					Windows: []api.QuotaWindow{
						{ID: "codex_spark:secondary", Window: "5h", WindowMinutes: 300, RemainingPercent: 88, ResetAt: "2026-12-18T05:00:00Z"},
						{ID: "codex_spark:primary", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 0, ResetAt: "2026-12-20T01:00:00Z"},
					},
				},
			},
		},
		{
			name: "legacy single bucket preserves 0 percent remaining and omits absent resetAt",
			response: &rateLimitsResponse{
				Single: &quotaBucket{
					Primary:   &quotaWindow{UsedPercent: intPtr(100), Minutes: 60},
					Secondary: &quotaWindow{UsedPercent: intPtr(0), Minutes: 1440},
				},
			},
			want: []api.QuotaGroup{
				{
					ID:   "codex",
					Name: "Codex",
					Windows: []api.QuotaWindow{
						{ID: "codex:primary", Window: "1h", WindowMinutes: 60, RemainingPercent: 0},
						{ID: "codex:secondary", Window: "1d", WindowMinutes: 1440, RemainingPercent: 100},
					},
				},
			},
		},
		{
			name: "expired and out-of-range windows are omitted",
			response: &rateLimitsResponse{
				Single: &quotaBucket{
					Primary:   &quotaWindow{UsedPercent: intPtr(101), Minutes: 300},
					Secondary: &quotaWindow{UsedPercent: intPtr(10), Minutes: 300, ResetsAt: int64Ptr(past)},
				},
			},
			want: nil,
		},
		{
			name: "negative usedPercent and wrong single bucket limitId are rejected",
			response: &rateLimitsResponse{
				Single: &quotaBucket{
					LimitID: "other",
					Primary: &quotaWindow{UsedPercent: intPtr(-1), Minutes: 300},
				},
			},
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := projectRateLimitsQuota(tc.response, now)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("expected nil quota, got %+v", got)
				}
				return
			}
			if got == nil || got.Source != "codex" || got.ObservedAt != "2026-12-18T01:00:00Z" || !reflect.DeepEqual(got.Groups, tc.want) {
				t.Fatalf("got=%+v want=%+v", got, tc.want)
			}
		})
	}
}

func TestSessionAndSetupReadQuotaIsolationAndPrivacy(t *testing.T) {
	s, f := sessionPair(t, "")
	future := time.Now().Add(2 * time.Hour).Unix()
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		switch m.Method {
		case "account/read":
			return map[string]any{
				"account":            map[string]any{"type": "chatgpt", "email": "private-user@example.com", "planType": "pro"},
				"requiresOpenaiAuth": true,
			}, true
		case "account/rateLimits/read":
			return map[string]any{
				"accountId": "acct_secret_123",
				"rateLimitsByLimitId": map[string]any{
					"codex": map[string]any{
						"limitId": "codex",
						"primary": map[string]any{"usedPercent": 20, "windowDurationMins": 300, "resetsAt": future},
					},
					"codex_spark": map[string]any{
						"limitId":   "codex_spark",
						"limitName": "Spark",
						"primary":   map[string]any{"usedPercent": 45, "windowDurationMins": 10080, "resetsAt": future},
					},
				},
			}, true
		}
		return nil, false
	}
	f.mu.Unlock()

	quota, ok := s.Quota(t.Context())
	if !ok || quota == nil || len(quota.Groups) != 2 {
		t.Fatalf("session quota=%+v ok=%v", quota, ok)
	}
	if quota.Groups[0].ID != "codex" || quota.Groups[0].Windows[0].RemainingPercent != 80 {
		t.Fatalf("unexpected codex group: %+v", quota.Groups[0])
	}
	if quota.Groups[1].Name != "Spark" || quota.Groups[1].Windows[0].RemainingPercent != 55 {
		t.Fatalf("unexpected spark group: %+v", quota.Groups[1])
	}
	encoded, err := json.Marshal(quota)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-user@example.com", "acct_secret_123", "pro"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("quota leaked private field %q: %s", secret, encoded)
		}
	}

	// Setup.ReadQuota uses its own management connection and tracks CODEX_HOME and accountEpoch changes.
	var notifyConn net.Conn
	setup := setupFixture(t, func(_ *Setup, m wireMessage, c net.Conn) {
		notifyConn = c
		res, _ := f.handle(m)
		raw, _ := json.Marshal(res)
		writeWire(t, c, wireMessage{ID: m.ID, Result: raw})
	})
	id1 := setup.QuotaIdentity("")
	q2, err := setup.ReadQuota(t.Context(), "")
	if err != nil || q2 == nil || len(q2.Groups) != 2 {
		t.Fatalf("setup ReadQuota=%+v err=%v", q2, err)
	}
	// First cold connect must keep the same QuotaIdentity so singleflight caching does not discard it.
	if idAfterConnect := setup.QuotaIdentity(""); idAfterConnect != id1 {
		t.Fatalf("cold connect changed QuotaIdentity: before=%q after=%q", id1, idAfterConnect)
	}
	// First bootstrap notification for the same authMode must not invalidate cold ReadQuota.
	writeWire(t, notifyConn, wireMessage{Method: "account/updated", Params: json.RawMessage(`{"authMode":"chatgpt"}`)})
	time.Sleep(30 * time.Millisecond)
	if setup.QuotaIdentity("") != id1 {
		t.Fatalf("bootstrap account/updated with same authMode bumped QuotaIdentity unexpectedly")
	}
	// Any subsequent account/updated notification bumps QuotaIdentity (e.g. account switch).
	writeWire(t, notifyConn, wireMessage{Method: "account/updated", Params: json.RawMessage(`{"authMode":"chatgpt"}`)})
	deadline := time.Now().Add(2 * time.Second)
	for setup.QuotaIdentity("") == id1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	idAfterAccountUpdate := setup.QuotaIdentity("")
	if idAfterAccountUpdate == id1 {
		t.Fatal("account/updated did not bump setup QuotaIdentity")
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	if idHome := setup.QuotaIdentity(""); idHome == id1 || idHome == idAfterAccountUpdate {
		t.Fatalf("QuotaIdentity did not isolate CODEX_HOME: %q", idHome)
	}
}

func TestLiveCodexQuota(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_CODEX_QUOTA") == "" {
		t.Skip("set CAELIS_BOT_TEST_CODEX_QUOTA=1 to read live Codex app-server rate limits")
	}
	s := &Setup{}
	defer s.Close()
	q, err := s.ReadQuota(t.Context(), os.Getenv("CAELIS_BOT_TEST_CODEX_BINARY"))
	if err != nil {
		t.Fatalf("live Codex ReadQuota failed: %v", err)
	}
	if q == nil {
		t.Log("live Codex ReadQuota returned nil (not ChatGPT account or no active quota windows)")
		return
	}
	if q.Source != "codex" || q.ObservedAt == "" || len(q.Groups) == 0 {
		t.Fatalf("unexpected live Codex quota: %+v", q)
	}
	for _, g := range q.Groups {
		if g.Name == "" || len(g.Windows) == 0 {
			t.Fatalf("invalid live Codex group: %+v", g)
		}
		for _, w := range g.Windows {
			if w.Window == "" || w.RemainingPercent < 0 || w.RemainingPercent > 100 {
				t.Fatalf("invalid live Codex window: %+v", w)
			}
			t.Logf("group=%q groupId=%q id=%q window=%q mins=%d remaining=%d%% resetAt=%q", g.Name, g.ID, w.ID, w.Window, w.WindowMinutes, w.RemainingPercent, w.ResetAt)
		}
	}
}
