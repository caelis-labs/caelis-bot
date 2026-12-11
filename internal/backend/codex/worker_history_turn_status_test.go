package codex

import (
	"encoding/json"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestWorkerHistoryPreservesNativeTurnOutcomesIndependentlyOfItemCompletion(t *testing.T) {
	s, fixture, _, manager := taskPair(t)
	sendSynthetic(t, s, "synthetic-review-parent")
	task := newTask(t, manager, "synthetic-worker-review")
	s.mu.Lock()
	thread := s.binding.Tasks[task.ID].Thread
	s.mu.Unlock()
	fixture.mu.Lock()
	worker := fixture.workers[thread]
	user := func(id, text string) nativeItem {
		return nativeItem{ID: id, Type: "userMessage", Content: []nativeInput{{Type: "text", Text: text}}}
	}
	worker.Turns = []nativeTurn{
		{ID: "completed-turn", Status: "completed", Items: []nativeItem{
			user("original", "First prompt"),
			{ID: "progress", Type: "agentMessage", Phase: "commentary", Text: "Progress with an explicit phase"},
			{ID: "answer", Type: "agentMessage", Text: "Completed result"},
		}},
		{ID: "interrupted-turn", Status: "interrupted", Items: []nativeItem{
			user("interrupted", "Original interrupted prompt"),
			{ID: "partial", Type: "agentMessage", Text: "Partial text from interrupted Codex turn"},
		}},
		{ID: "working-turn", Status: "inProgress", Items: []nativeItem{
			user("followup", "Ask again"),
			{ID: "live-progress", Type: "agentMessage", Phase: "commentary", Text: "Working anew"},
			user("steer", "Extra synthetic instruction"),
			{ID: "streaming", Type: "agentMessage", Phase: "final_answer", Text: "Streaming only"},
		}},
	}
	fixture.workers[thread] = worker
	fixture.mu.Unlock()
	out, err := manager.ReadTaskConversation(workerread.WithPage(testContext(t), ""), task.ID)
	if err != nil || out.History == nil {
		t.Fatalf("read paged native history: %v", err)
	}
	rows := out.History.Items
	if len(rows) != 9 {
		t.Fatalf("expected 9 rows, got %d", len(rows))
	}
	for _, i := range []int{1, 2, 4, 6, 7, 8} {
		row := rows[i]
		t.Logf("%q kind=%s phase=%q status=%s", row.Text, row.Kind, row.WorkerPhase, row.Status)
	}
	wire, err := json.Marshal(out.History)
	if err != nil {
		t.Fatal(err)
	}
	var history struct {
		TurnStatuses map[string]string `json:"turnStatuses"`
	}
	if err := json.Unmarshal(wire, &history); err != nil {
		t.Fatal(err)
	}
	if len(history.TurnStatuses) != 2 ||
		history.TurnStatuses[rows[2].TurnKey] != "completed" ||
		history.TurnStatuses[rows[4].TurnKey] != "interrupted" {
		t.Fatalf("missing native terminal statuses by turn key: %#v", history.TurnStatuses)
	}
	if rows[1].WorkerPhase != "commentary" || rows[2].WorkerPhase != "" || rows[2].Status != "completed" || rows[4].Status != "completed" || rows[7].Kind != "user" || rows[7].TurnKey != rows[5].TurnKey || rows[8].Status != "inProgress" {
		t.Fatal("synthetic native page did not produce renderer fixture shape")
	}
}
