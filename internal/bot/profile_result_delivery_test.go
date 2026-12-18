package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type profileResultFixture struct {
	compactTasks
	profiles []api.ModelProfile
}

func (f profileResultFixture) WorkerModelProfiles(context.Context, string) ([]api.ModelProfile, error) {
	return f.profiles, nil
}

func TestPrivateBridgeExposesWorkerProfilesToTextClients(t *testing.T) {
	profiles := make([]api.ModelProfile, 14)
	for i := range profiles {
		model := fmt.Sprintf("model-%02d", i)
		id := api.WorkerProfileID("codex", model)
		profiles[i] = api.ModelProfile{
			ID: id, Harness: "codex", DisplayName: model,
			Model: api.ModelOption{
				Profile: id, Model: model, Name: model, Description: strings.Repeat("Example capability. ", 23),
				DefaultEffort: "low", Efforts: []string{"low", "medium", "high"},
			},
		}
	}
	typedBytes, err := json.Marshal(map[string]any{"ok": true, "data": profiles})
	if err != nil {
		t.Fatal(err)
	}
	if len(typedBytes) <= 8<<10 || len(typedBytes) > 12<<10 {
		t.Fatalf("test must exercise a single large response, got %d bytes", len(typedBytes))
	}
	var want map[string]any
	if err := json.Unmarshal(typedBytes, &want); err != nil {
		t.Fatal(err)
	}
	typedBytes = encoded(want)
	r, _, _ := fixture(t)
	if err := r.ConfigureTasks(&profileResultFixture{profiles: profiles}, nil); err != nil {
		t.Fatal(err)
	}
	b, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	const request = `{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"models","arguments":{"request":{"type":"list","environment":"local"}}}}
`
	env := b.Config("fixture").Env
	var out bytes.Buffer
	if err := runStdio(strings.NewReader(request), &out, func(key string) string { return env[key] }); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(&out)
	for {
		var reply struct {
			ID     int            `json:"id"`
			Result api.ToolResult `json:"result"`
		}
		if err := d.Decode(&reply); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if reply.ID != 2 {
			continue
		}
		result := reply.Result
		if result.IsError || !bytes.Equal(encoded(result.StructuredContent), typedBytes) {
			t.Fatal("structured catalog differs from the returned profiles")
		}
		if len(result.Content) != 1 || result.Content[0]["type"] != "text" {
			t.Fatal("missing MCP text block")
		}
		var textResult map[string]any
		if err := json.Unmarshal([]byte(result.Content[0]["text"]), &textResult); err != nil {
			t.Fatal("text-only client couldn't decode the model profiles", err)
		}
		if !bytes.Equal(encoded(textResult), typedBytes) {
			t.Fatal("text-only client did not receive the exact model profiles")
		}
		return
	}
	t.Fatal("MCP tools/call response not found")
}

type scopedProfileFixture struct{ profileResultFixture }

func (f scopedProfileFixture) QueryWorkerModelProfiles(_ context.Context, machine string, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
	if q.Source != "codex" {
		return api.ModelProfileListing{}, fmt.Errorf("unexpected source %q", q.Source)
	}
	source := api.ModelProfileSource{
		Source: q.Source,
		Count:  len(f.profiles),
		Status: "ready",
		Quota: &api.ModelSourceQuota{
			Source:     "codex",
			ObservedAt: "2026-12-18T01:00:00Z",
			Credits:    &api.QuotaCredits{Balance: "0"},
			Groups: []api.QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Windows: []api.QuotaWindow{{
					ID: "codex:primary", Window: "5h", WindowMinutes: 300, RemainingPercent: 72, ResetAt: "2099-12-18T06:00:00Z",
				}},
			}},
		},
	}
	if machine == "" {
		source.DelegateDefault = &api.DelegateDefault{Status: "resolved", Profile: f.profiles[0].ID, Model: f.profiles[0].Model.Model, Effort: "xhigh"}
	} else {
		source.Quota.Groups[0].Windows[0].RemainingPercent = 41
		source.Quota.Credits = &api.QuotaCredits{Unlimited: true}
	}
	return api.ModelProfileListing{Profiles: f.profiles, Sources: []api.ModelProfileSource{source}}, nil
}

func TestModelsListDelegateDefaultAcrossPagesAndEnvironments(t *testing.T) {
	r, _, _ := fixture(t)
	const model = "gpt-6.3-astra"
	id := api.WorkerProfileID("codex", model)
	profile := api.ModelProfile{ID: id, Harness: "codex", Model: api.ModelOption{Model: model, DefaultEffort: "medium", Description: strings.Repeat("x", 13000)}}
	profiles := []api.ModelProfile{profile}
	if err := r.ConfigureTasks(&scopedProfileFixture{profileResultFixture{profiles: profiles}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"local", "remote"} {
		q := map[string]any{"type": "list", "source": "codex", "environment": env}
		var joined strings.Builder
		for page := 0; page < 5; page++ {
			out := r.callModels(t.Context(), q)
			if out.IsError {
				t.Fatal(out.Content)
			}
			var result struct {
				Sources []api.ModelProfileSource
				Data    struct {
					JSON, NextCursor string
					Complete         bool
				}
			}
			if err := json.Unmarshal([]byte(out.Content[0]["text"]), &result); err != nil {
				t.Fatal(err)
			}
			d := result.Sources[0].DelegateDefault
			if env == "local" && (d == nil || d.Profile != id || d.Effort != "xhigh") || env == "remote" && d != nil {
				t.Fatal(env, d)
			}
			qout := result.Sources[0].Quota
			wantPct := 72
			if env == "remote" {
				wantPct = 41
			}
			if qout == nil || qout.Credits == nil || qout.Credits.Unlimited != (env == "remote") || len(qout.Groups) != 1 || qout.Groups[0].Windows[0].RemainingPercent != wantPct {
				t.Fatalf("env=%s quota=%+v", env, qout)
			}
			joined.WriteString(result.Data.JSON)
			if result.Data.Complete {
				break
			}
			q["cursor"] = result.Data.NextCursor
		}
		if joined.String() != string(encoded(profiles)) {
			t.Fatal("profile pages changed")
		}
	}
}

type legacyQuotaPeer struct{ profileResultFixture }

func (legacyQuotaPeer) QueryWorkerModelProfiles(context.Context, string, api.ModelProfileQuery) (api.ModelProfileListing, error) {
	q := &api.ModelSourceQuota{Source: "antigravity", Credits: &api.QuotaCredits{Balance: "999"}, Groups: []api.QuotaGroup{
		{Name: "Claude and GPT models", Windows: []api.QuotaWindow{{Window: "5h", RemainingPercent: 100}}},
		{Name: "Gemini Models", Windows: []api.QuotaWindow{{ID: "private-label", Window: "weekly", RemainingPercent: 0}, {Window: "5h", RemainingPercent: 1, ResetAt: "2001-01-01T00:00:00Z"}}},
	}}
	return api.ModelProfileListing{Sources: []api.ModelProfileSource{{Source: "antigravity", Quota: q}, {Source: "codex", Quota: q}}}, nil
}

func TestModelsListFiltersLegacyPeerQuota(t *testing.T) {
	r, _, _ := fixture(t)
	if err := r.ConfigureTasks(&legacyQuotaPeer{}, nil); err != nil {
		t.Fatal(err)
	}
	result := r.callModels(t.Context(), map[string]any{"type": "list", "environment": "remote"})
	if result.IsError {
		t.Fatal(result.Content)
	}
	for _, raw := range []string{result.Content[0]["text"], string(encoded(result.StructuredContent))} {
		if strings.Contains(raw, "Claude") || strings.Contains(raw, "GPT") || strings.Contains(raw, "private-label") || strings.Contains(raw, "credits") || strings.Contains(raw, "5h") || strings.Count(raw, "Gemini Models") != 1 || !strings.Contains(raw, `"remainingPercent":0`) {
			t.Fatalf("unsafe or missing peer quota: %s", raw)
		}
	}
}
