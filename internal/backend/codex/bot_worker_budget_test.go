package codex

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestTaskMCPBudgetCoversFileBridgeWithoutChangingOtherServices(t *testing.T) {
	catalog, _ := json.Marshal([]api.ToolDefinition{{Name: "bot_delegate"}, {Name: "bot_clock"}, {Name: "bot_dream"}})
	c := &api.ToolConnection{Env: map[string]string{"CAELIS_BOT_TOOL_CATALOG": string(catalog)}}
	for _, tc := range []struct {
		name, tool string
		seconds    int
	}{{"caelis_tasks", "bot_delegate", int(api.WorkerMCPTimeout.Seconds())}, {"caelis_context", "bot_dream", 45}, {"caelis_schedule", "bot_clock", 15}} {
		config := serviceToolConfig(c, api.ToolService{Name: tc.name, Tools: []string{tc.tool}})
		if config["tool_timeout_sec"] != tc.seconds {
			t.Fatal(tc.name, config)
		}
	}
}

func TestScheduleDryRunBudgetCoversObservationInScopedAndAggregateConnections(t *testing.T) {
	catalog, _ := json.Marshal([]api.ToolDefinition{{Name: "bot_schedule"}, {Name: "bot_schedule_update"}})
	c := &api.ToolConnection{Env: map[string]string{"CAELIS_BOT_TOOL_CATALOG": string(catalog)}, ApprovedTools: []string{"bot_schedule"}}
	scoped := serviceToolConfig(c, api.ToolService{Name: "caelis_schedule", Tools: []string{"bot_schedule", "bot_schedule_update"}})
	for _, config := range []map[string]any{toolConfig(c), scoped} {
		if time.Duration(config["tool_timeout_sec"].(int))*time.Second <= api.ShellObservationTimeout+5*time.Second ||
			config["tools"].(map[string]any)["bot_schedule_update"] != nil {
			t.Fatal("dry run lost its observation budget or review boundary", config)
		}
	}
}
