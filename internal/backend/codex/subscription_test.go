package codex

import (
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"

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
