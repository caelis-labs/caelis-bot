package acp

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestParseAntigravityUsage(t *testing.T) {
	now := time.Date(2026, 12, 18, 1, 12, 8, 0, time.UTC)

	t.Run("official structured payload separates shared groups and sorts 5h before weekly", func(t *testing.T) {
		raw := []byte(`{
			"conversation_id": "",
			"status": "SUCCESS",
			"response": "SHOULD NOT BE PARSED\t1%\t2099-01-01T00:00:00Z\n",
			"command": {
				"name": "usage",
				"data": {
					"description": "Prose text that must never be parsed.",
					"groups": [
						{
							"name": "Gemini Models",
							"description": "Models within this group: Gemini 4 Neon",
							"buckets": [
								{
									"id": "gemini-weekly",
									"name": "Weekly Limit Remaining",
									"window": "weekly",
									"remaining_fraction": 0.6564228534698486,
									"reset_time": "2026-12-20T02:23:53Z"
								},
								{
									"id": "gemini-5h",
									"name": "Five Hour Limit Remaining",
									"window": "5h",
									"remaining_fraction": 0.9903654456138611,
									"reset_time": "2026-12-18T06:11:01Z"
								}
							]
						},
						{
							"name": "Claude and GPT models",
							"buckets": [
								{
									"id": "3p-weekly",
									"window": "weekly",
									"remaining_fraction": 1
								},
								{
									"id": "3p-5h",
									"window": "5h",
									"remaining_fraction": 0
								}
							]
						}
					]
				}
			}
		}`)

		got, err := parseAntigravityUsage(raw, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := &api.ModelSourceQuota{
			Source:     Antigravity,
			ObservedAt: "2026-12-18T01:12:08Z",
			Groups: []api.QuotaGroup{
				{
					Name: "Gemini Models",
					Windows: []api.QuotaWindow{
						{ID: "gemini-5h", Window: "5h", WindowMinutes: 300, RemainingPercent: 99, ResetAt: "2026-12-18T06:11:01Z"},
						{ID: "gemini-weekly", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 66, ResetAt: "2026-12-20T02:23:53Z"},
					},
				},
				{
					Name: "Claude and GPT models",
					Windows: []api.QuotaWindow{
						{ID: "3p-5h", Window: "5h", WindowMinutes: 300, RemainingPercent: 0},
						{ID: "3p-weekly", Window: "weekly", WindowMinutes: 10080, RemainingPercent: 100},
					},
				},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got=%+v\nwant=%+v", got, want)
		}
	})

	t.Run("rejects text-only response, non-SUCCESS, old CLI, malformed or expired buckets", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"plain text from old CLI", "Gemini Models\tWeekly Limit Remaining\t66%\t2026-12-20T02:23:53Z\n"},
			{"trailing garbage", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":0.5}]}]}}} extra`},
			{"status error", `{"status":"ERROR","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":0.5}]}]}}}`},
			{"wrong command", `{"status":"SUCCESS","command":{"name":"other","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":0.5}]}]}}}`},
			{"response text only without command.data", `{"status":"SUCCESS","response":"Gemini Models\t5h\t99%\t2026-12-18T06:11:01Z"}`},
			{"out of range remaining_fraction", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":1.2},{"window":"weekly","remaining_fraction":-0.1}]}]}}}`},
			{"missing remaining_fraction", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h"}]}]}}}`},
			{"expired reset_time", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":0.5,"reset_time":"2026-12-18T01:12:08Z"}]}]}}}`},
			{"malformed reset_time", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":0.5,"reset_time":"in 2 hours"}]}]}}}`},
			{"empty groups", `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := parseAntigravityUsage([]byte(tc.raw), now)
				if err == nil || got != nil {
					t.Fatalf("expected rejection for %s, got %+v err=%v", tc.name, got, err)
				}
			})
		}
	})

	t.Run("keeps valid unknown window token without inventing duration and drops invalid sibling bucket", func(t *testing.T) {
		raw := []byte(`{
			"status": "SUCCESS",
			"command": {
				"name": "usage",
				"data": {
					"groups": [{
						"name": "Gemini Models",
						"buckets": [
							{"id": "custom", "window": "monthly", "remaining_fraction": 0.42, "reset_time": "2027-01-01T00:00:00+08:00"},
							{"id": "expired", "window": "5h", "remaining_fraction": 0.5, "reset_time": "2026-12-18T00:00:00Z"},
							{"id": "valid-5h", "window": "5h", "remaining_fraction": 0.8}
						]
					}]
				}
			}
		}`)
		got, err := parseAntigravityUsage(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		want := []api.QuotaWindow{
			{ID: "valid-5h", Window: "5h", WindowMinutes: 300, RemainingPercent: 80},
			{ID: "custom", Window: "monthly", WindowMinutes: 0, RemainingPercent: 42, ResetAt: "2026-12-31T16:00:00Z"},
		}
		if len(got.Groups) != 1 || !reflect.DeepEqual(got.Groups[0].Windows, want) {
			t.Fatalf("got=%+v want=%+v", got, want)
		}
	})
}

func TestReadAntigravityQuotaSubprocess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture uses POSIX sh")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-agy")
	body := `#!/bin/sh
echo "stderr log noise that must be ignored" >&2
if [ "$1" = "usage" ] && [ "$2" = "--json" ]; then
  if [ "$FAKE_AGY_MODE" = "slow" ]; then
    sleep 5
  elif [ "$FAKE_AGY_MODE" = "old" ]; then
    echo "Unknown command: usage"
    exit 2
  fi
  printf '%s\n' '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0.75}]}]}}}'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}

	// Non-Antigravity agent is refused without running the command.
	if q, err := ReadAntigravityQuota(t.Context(), Agent{ID: "custom", Command: script}); err == nil || q != nil {
		t.Fatalf("expected unsupported error for non-Antigravity agent, got %+v %v", q, err)
	}

	agent := AntigravityAgent(script)
	q, err := ReadAntigravityQuota(t.Context(), agent)
	if err != nil || q == nil || len(q.Groups) != 1 || q.Groups[0].Windows[0].RemainingPercent != 75 {
		t.Fatalf("got=%+v err=%v", q, err)
	}

	t.Setenv("FAKE_AGY_MODE", "old")
	if q, err := ReadAntigravityQuota(t.Context(), agent); err == nil || q != nil {
		t.Fatalf("expected error for old CLI, got %+v %v", q, err)
	}

	t.Setenv("FAKE_AGY_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if q, err := ReadAntigravityQuota(ctx, agent); err == nil || q != nil {
		t.Fatalf("expected timeout error, got %+v %v", q, err)
	}
}

func TestLiveAntigravityQuota(t *testing.T) {
	binary := os.Getenv("CAELIS_BOT_TEST_AGY")
	if binary == "" {
		t.Skip("set CAELIS_BOT_TEST_AGY to the local Antigravity CLI to run live quota check")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	q, err := ReadAntigravityQuota(ctx, AntigravityAgent(binary))
	if err != nil {
		t.Fatalf("live ReadAntigravityQuota failed: %v", err)
	}
	if q == nil || q.Source != Antigravity || q.ObservedAt == "" || len(q.Groups) == 0 {
		t.Fatalf("unexpected live Antigravity quota: %+v", q)
	}
	for _, g := range q.Groups {
		if g.Name == "" || len(g.Windows) == 0 {
			t.Fatalf("invalid live group: %+v", g)
		}
		for _, w := range g.Windows {
			if w.Window == "" || w.RemainingPercent < 0 || w.RemainingPercent > 100 {
				t.Fatalf("invalid live window: %+v", w)
			}
			t.Logf("group=%q id=%q window=%q mins=%d remaining=%d%% resetAt=%q", g.Name, w.ID, w.Window, w.WindowMinutes, w.RemainingPercent, w.ResetAt)
		}
	}
}
