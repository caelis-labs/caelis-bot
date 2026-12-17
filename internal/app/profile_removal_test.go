package app

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestProfileRemovalChecksEntireSelection(t *testing.T) {
	config := api.RuntimeConfiguration{Revision: "12", Connections: []api.RuntimeConnectionGroup{{Models: []api.RuntimeConnectionModel{
		{Profile: "provider:a", ID: "vendor/one"}, {Profile: "acp:b", ID: "acp:b"},
	}}}}
	req := api.RuntimeConfigurationChange{Action: "remove-profiles", ExpectedRevision: "12", Profiles: []string{"provider:a", "acp:b"}}
	for _, tc := range []struct {
		chat, work, profile string
		blocked             bool
	}{
		{"acp:b", "", "", true}, {"", "vendor/one", "", true}, {"", "", api.WorkerProfileID("caelis", "acp:b"), true},
		{"", "", api.WorkerProfileID("codex", "vendor/one"), false}, {"other/one", "", "", false},
	} {
		got, err := removalUsesPreferences(config, req, api.ExecutionSettings{Model: tc.chat}, api.WorkExecutionSettings{Model: tc.work, Profile: tc.profile})
		if err != nil || got != tc.blocked {
			t.Fatalf("wrong protection for %+v: %v %v", tc, got, err)
		}
	}
	for _, ids := range [][]string{nil, {""}, {"provider:a", "provider:a"}, {"provider:a", "missing"}} {
		req.Profiles = ids
		if _, err := removalUsesPreferences(config, req, api.ExecutionSettings{}, api.WorkExecutionSettings{}); err == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
	req.Profiles = []string{"provider:a"}
	req.ExpectedRevision = "11"
	if _, err := removalUsesPreferences(config, req, api.ExecutionSettings{}, api.WorkExecutionSettings{}); err == nil {
		t.Fatal("accepted stale removal")
	}
}
