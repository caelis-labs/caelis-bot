// Package eventfixture supplies synthetic resident inputs shared across adapters.
package eventfixture

import (
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func Notices() []api.SystemMessage {
	return []api.SystemMessage{
		{ID: "native-approval", Source: api.SystemWorkerApproval, Interaction: &api.InteractionEvent{Handle: "approval-1", NativeID: "approval-1", Task: "t1", Turn: "turn1"}},
		{ID: "native-question", Source: api.SystemWorkerQuestion, Interaction: &api.InteractionEvent{Handle: "Q1", NativeID: "item:fingerprint", Task: "t1", Turn: "turn1"}},
		{ID: "occurrence:fixture", Source: api.SystemCallback, Clock: &api.ClockEvent{Plan: "fixture", Label: "Check", Purpose: "NO_DEPLOY. Verify build 72 only.", Observed: time.Unix(1, 0).UTC()}, Grants: []string{"fixture-grant"}},
		{ID: "native-reminder", Source: api.SystemReminder, Reminders: []api.ReminderEvent{{Label: "Check", Purpose: "Read only"}}, Grants: []string{"fixture-grant"}},
		{ID: "native-command", Source: api.SystemCommandResult, Command: &api.CommandEvent{Handle: "command-1", State: "unknown_outcome"}},
		{ID: "native-review", Source: api.SystemContinuityReview, Review: &api.ReviewEvent{Session: "session", Turn: "turn"}},
	}
}
