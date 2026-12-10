package codex

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestModelSpeedsRequireTargetCatalogAndEnabledFeatures(t *testing.T) {
	for _, tc := range []struct {
		name, account, provider, endpoint string
		fast, ultra, noFeatureReply       bool
		want                              []string
	}{
		{name: "both", account: "chatgpt", fast: true, ultra: true, want: []string{"default", "priority", "ultrafast"}},
		{name: "Fast only", account: "apiKey", fast: true, want: []string{"default", "priority"}},
		{name: "Ultra Fast independent", account: "chatgpt", ultra: true, want: []string{"default", "ultrafast"}},
		{name: "both disabled", account: "chatgpt", want: []string{"default"}},
		{name: "unknown switches", account: "chatgpt", noFeatureReply: true, want: []string{"default"}},
		{name: "unknown account", fast: true, ultra: true},
		{name: "custom provider", account: "apiKey", provider: "gateway", fast: true, ultra: true},
		{name: "custom OpenAI endpoint", account: "apiKey", endpoint: "http://127.0.0.1:1/v1", fast: true, ultra: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := sessionPair(t, "")
			advertised := catalogEntry()
			advertised["defaultServiceTier"] = "default"
			advertised["serviceTiers"] = []map[string]string{{"id": "default", "name": "Standard", "description": "Normal serving"}, {"id": "priority", "name": "Fast"}, {"id": "ultrafast", "name": "Ultra Fast"}, {"id": "unknown-tier", "name": "Unverified tier"}}
			legacy := catalogEntry()
			legacy["model"], legacy["displayName"] = "second-model", "Ultra Fast model"
			delete(legacy, "serviceTiers")
			legacy["additionalSpeedTiers"] = []string{"fast", "ultrafast"}
			f.mu.Lock()
			f.modelPages = map[string]any{"": map[string]any{"data": []any{advertised, legacy}}}
			f.handle = func(m wireMessage) (any, bool) {
				switch m.Method {
				case "config/read":
					return map[string]any{"config": map[string]string{"model_provider": tc.provider, "openai_base_url": tc.endpoint}}, true
				case "account/read":
					response := map[string]any{"requiresOpenaiAuth": true}
					if tc.account != "" {
						response["account"] = map[string]string{"type": tc.account}
					}
					return response, true
				case "experimentalFeature/list":
					if tc.noFeatureReply {
						return &NativeError{Code: -32601, Message: "unsupported"}, true
					}
					return map[string]any{"data": []any{map[string]any{"name": "fast_mode", "enabled": tc.fast}, map[string]any{"name": "ultrafast_mode", "enabled": tc.ultra}}}, true
				}
				return nil, false
			}
			f.mu.Unlock()
			models, err := s.Models(testContext(t))
			if err != nil || len(models) != 2 {
				t.Fatalf("catalog = %+v, %v", models, err)
			}
			var ids []string
			for _, tier := range models[0].ServiceTiers {
				ids = append(ids, tier.ID)
			}
			if len(tc.want) > 0 && (models[0].DefaultServiceTier != "default" || models[0].ServiceTiers[0].Description != "Normal serving") {
				t.Fatal("default tier metadata was lost", models[0])
			}
			if !slices.Equal(ids, tc.want) || len(models[1].ServiceTiers) != 0 || models[1].DefaultEffort != "high" {
				t.Fatalf("unexpected model capabilities %+v", models)
			}
		})
	}
}

func TestModelSpeedsReachNativeTurnsAndWorkerThreads(t *testing.T) {
	for _, tc := range []struct{ model, tier, wire string }{
		{"test-model", "priority", `"priority"`}, {"test-model", "ultrafast", `"ultrafast"`}, {"test-model", "", `null`}, {"standard-only", "", `null`},
	} {
		t.Run(tc.model+" "+tc.wire, func(t *testing.T) {
			s, f, d, manager := taskPair(t)
			first := catalogEntry()
			first["serviceTiers"] = []map[string]string{{"id": "priority", "name": "Fast"}, {"id": "ultrafast", "name": "Ultra Fast"}}
			second := catalogEntry()
			second["model"], second["serviceTiers"] = "standard-only", nil
			f.mu.Lock()
			f.modelPages = map[string]any{"": map[string]any{"data": []any{first, second}}}
			f.mu.Unlock()

			execution := api.ExecutionSettings{Model: tc.model, Effort: "high", ServiceTier: tc.tier, ApprovalMode: "ask"}
			var saved api.ExecutionSettings
			if err := s.ChangeExecution(t.Context(), execution, func() error { saved = execution; return nil }); err != nil {
				t.Fatal(err)
			}
			selection := api.WorkModel(execution)
			if err := s.ChangeWorkExecution(t.Context(), selection, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			sendSynthetic(t, s, "speed-parent-"+tc.model+tc.tier)
			f.mu.Lock()
			rootTier := string(f.lastParams["serviceTier"])
			f.mu.Unlock()
			started := newTask(t, manager, "speed-worker-"+tc.model+tc.tier)
			observation, err := s.ObserveWork(t.Context(), started.ID)
			if err != nil || observation.State.Task.Execution == nil || observation.State.Task.Execution.ServiceTier != tc.tier {
				t.Fatalf("Worker receipt lost its tier: %+v, %v", observation.State.Task, err)
			}
			f.mu.Lock()
			start, _ := json.Marshal(d.threadParams["serviceTier"])
			turn, _ := json.Marshal(d.turnParams["serviceTier"])
			_, startHasTier := d.threadParams["serviceTier"]
			_, turnHasTier := d.turnParams["serviceTier"]
			f.mu.Unlock()
			if saved != execution || rootTier != tc.wire || string(start) != tc.wire || string(turn) != tc.wire || !startHasTier || !turnHasTier {
				t.Fatalf("%+v mapped to %q, %q, %q", execution, rootTier, start, turn)
			}
		})
	}
	if !sameWorkSelection(api.WorkExecutionSettings{Model: "test-model", ServiceTier: "fast"}, api.WorkExecutionSettings{Model: "test-model", ServiceTier: "priority"}) {
		t.Fatal("legacy Fast failed to match the native priority receipt")
	}
}
