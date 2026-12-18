package codex

import (
	"context"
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
			name: "multi-bucket chooses only codex and orders 5h before weekly",
			response: &rateLimitsResponse{
				// Single-bucket mirror must not be duplicated when rateLimitsByLimitId is present.
				Single: &quotaBucket{
					LimitID: "codex",
					Primary: &quotaWindow{UsedPercent: intPtr(99), Minutes: 5},
				},
				Buckets: map[string]*quotaBucket{
					"codex_spark": {
						LimitID:   "codex_spark",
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
			},
		},
		{
			name: "legacy single bucket preserves 0 percent remaining and omits absent resetAt",
			response: &rateLimitsResponse{
				Single: &quotaBucket{
					Primary:   &quotaWindow{UsedPercent: intPtr(100), Minutes: 10080},
					Secondary: &quotaWindow{UsedPercent: intPtr(0), Minutes: 1440},
				},
			},
			want: []api.QuotaGroup{
				{
					ID:   "codex",
					Name: "Codex",
					Windows: []api.QuotaWindow{
						{ID: "codex:primary", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 0},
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

func TestQuotaCredits(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      *api.QuotaCredits
	}{
		{"decimal", `{"balance":"12.340","hasCredits":true,"unlimited":false}`, &api.QuotaCredits{Balance: "12.340"}},
		{"zero", `{"balance":"0","hasCredits":false,"unlimited":false}`, &api.QuotaCredits{Balance: "0"}},
		{"unlimited", `{"balance":"0","hasCredits":true,"unlimited":true}`, &api.QuotaCredits{Unlimited: true}},
		{"unknown", `{"hasCredits":true,"balance":null,"unlimited":false}`, nil},
		{"missing", `null`, nil},
		{"invalid", `{"balance":"private-token"}`, nil},
		{"percent", `{"balance":"80%"}`, nil},
		{"malformed", `{"balance":44}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bucket := &quotaBucket{Credits: json.RawMessage(tc.raw)}
			response := &rateLimitsResponse{Single: bucket}
			q := projectRateLimitsQuota(response, time.Now())
			if tc.want == nil && q != nil || tc.want != nil && (q == nil || !reflect.DeepEqual(q.Credits, tc.want) || len(q.Groups) != 0) {
				t.Fatalf("credits only: %+v", q)
			}
			response.Buckets = map[string]*quotaBucket{"codex": {Secondary: &quotaWindow{Minutes: 10080, UsedPercent: new(100)}}}
			q = projectRateLimitsQuota(response, time.Now())
			if q == nil || !reflect.DeepEqual(q.Credits, tc.want) || len(q.Groups) != 1 || len(q.Groups[0].Windows) != 1 || q.Groups[0].Windows[0].RemainingPercent != 0 {
				t.Fatalf("credits with weekly only: %+v", q)
			}
		})
	}
}

func TestSetupQuotaIsolationAndPrivacy(t *testing.T) {
	var user atomic.Int32
	conn := make(chan net.Conn, 1)
	setup := setupFixture(t, func(_ *Setup, m wireMessage, c net.Conn) {
		var res any
		switch m.Method {
		case "account/read":
			res = map[string]any{"account": map[string]any{"type": "chatgpt", "email": []string{"private-user@example.com", "second-user@example.com"}[user.Load()], "planType": "pro"}, "requiresOpenaiAuth": true}
		case "account/rateLimits/read":
			select {
			case conn <- c:
			default:
			}
			res = json.RawMessage(`{"accountId":"acct_secret_123","rateLimitsByLimitId":{"codex":{"limitId":"codex","limitName":"secret","credits":{"balance":"0","unlimited":false,"hasCredits":false},"primary":{"usedPercent":20,"windowDurationMins":300}},"secret":{"primary":{"usedPercent":2,"windowDurationMins":300}}}}`)
		}
		raw, _ := json.Marshal(res)
		writeWire(t, c, wireMessage{ID: m.ID, Result: raw})
	})
	before := setup.QuotaIdentity("")
	q, err := setup.ReadQuota(t.Context(), "")
	if err != nil || q == nil || len(q.Groups) != 1 || q.Groups[0].Windows[0].RemainingPercent != 80 || q.Credits == nil || q.Credits.Balance != "0" || setup.QuotaIdentity("") != before {
		t.Fatalf("cold quota=%+v err=%v", q, err)
	}
	encoded, _ := json.Marshal(q)
	for _, secret := range []string{"private-user", "acct_secret", "pro", "secret", "@", "account"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatal("private field leaked")
		}
	}
	writeWire(t, <-conn, wireMessage{Method: "account/updated", Params: json.RawMessage(`{"authMode":"chatgpt"}`)})
	deadline := time.Now().Add(2 * time.Second)
	for setup.QuotaIdentity("") == before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	after := setup.QuotaIdentity("")
	if after == before {
		t.Fatal("first same-mode change did not invalidate quota")
	}
	user.Add(1)
	if q, err := setup.ReadQuota(t.Context(), ""); err != nil || q != nil || setup.QuotaIdentity("") == after {
		t.Fatal("account change during read was not fenced")
	}
	after = setup.QuotaIdentity("")
	t.Setenv("CODEX_HOME", t.TempDir())
	if setup.QuotaIdentity("") == after {
		t.Fatal("different home shared quota")
	}
}

func TestSlowQuotaDoesNotHoldSetupOperationLock(t *testing.T) {
	started := make(chan struct{})
	setup := setupFixture(t, func(_ *Setup, m wireMessage, c net.Conn) {
		if m.Method == "account/rateLimits/read" {
			close(started)
			return
		}
		reply := `{"account":{"type":"chatgpt"},"requiresOpenaiAuth":true}`
		if m.Method == "model/list" {
			reply = `{"data":[{"model":"fixture"}]}`
		}
		writeWire(t, c, wireMessage{ID: m.ID, Result: json.RawMessage(reply)})
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := setup.ReadQuota(ctx, ""); done <- err }()
	<-started
	probe, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if models, err := setup.WorkerModels(probe, ""); err != nil || len(models) != 1 {
		t.Fatalf("catalog blocked behind quota: %v", err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled quota reported success")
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
	if q.Source != "codex" || q.ObservedAt == "" || (len(q.Groups) == 0 && q.Credits == nil) {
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

func TestQuotaColdConnectionDoesNotHoldSetupLock(t *testing.T) {
	started := make(chan struct{})
	s := &Setup{start: func(ctx context.Context, _ Options) (*Client, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	t.Setenv("CODEX_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.ReadQuota(ctx, ""); done <- err }()
	<-started
	if !s.op.TryLock() {
		t.Fatal("cold quota blocks setup")
	}
	s.op.Unlock()
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled cold quota reported success")
	}
	s.Close()
}
