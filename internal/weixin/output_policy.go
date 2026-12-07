package weixin

import (
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// A completed assistant item can be commentary inside an unfinished Turn.
// Only the last ordinary assistant item of a terminal Turn is its reply. Native
// async question cards and Worker-start chips are separately visible events.
func (b *Bridge) outputKinds(snapshot api.Snapshot) map[string]string {
	kinds := map[string]string{}
	last := map[string]string{}
	b.mu.Lock()
	terminal := make(map[string]string, len(b.state.TurnPhases))
	for key, phase := range b.state.TurnPhases {
		terminal[key] = phase
	}
	b.mu.Unlock()
	for _, item := range snapshot.Items {
		if item.ID == "" || item.Status != "completed" && item.Status != "accepted" {
			continue
		}
		if textchannel.IsCardTool(item) {
			kinds[item.ID] = "progress"
			continue
		}
		if item.Kind != "assistant" || item.Text == api.SilentReminder || item.Text == "" && len(item.Artifacts) == 0 {
			continue
		}
		if b.host.TextControl != nil && len(b.host.TextControl.AsyncButtonQuestions(item.ID)) > 0 {
			kinds[item.ID] = "question"
			continue
		}
		if item.Task != nil {
			kinds[item.ID] = "task"
			continue
		}
		kinds[item.ID] = "progress"
		if terminal[item.TurnKey] == "completed" {
			kinds[item.ID] = "progress"
			last[item.TurnKey] = item.ID
		} else if item.TurnKey == snapshot.CurrentTurn && (snapshot.Phase == "working" || snapshot.Phase == "sending") {
			kinds[item.ID] = "progress"
		}
	}
	for _, id := range last {
		kinds[id] = "final"
	}
	return kinds
}
