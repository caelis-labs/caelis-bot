package codex

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestResidentMCPBudgetCoversFileBridgeWithoutGrantingUpdates(t *testing.T) {
	config := toolConfig(&api.ToolConnection{ApprovedTools: []string{"schedule", "bot_schedule_update", "delegate", "schedule_update", "foreign"}})
	approved := config["tools"].(map[string]any)
	if config["tool_timeout_sec"] != int(api.WorkerMCPTimeout.Seconds()) || len(approved) != 1 || approved["schedule"] == nil {
		t.Fatal("private MCP budget or approval scope changed")
	}
}
