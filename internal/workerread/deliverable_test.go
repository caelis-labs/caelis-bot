package workerread

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestDeliverableRequiresCompleteEvidence(t *testing.T) {
	state := api.WorkState{ExecutionKey: "run", TurnKey: "turn", Task: api.Task{Status: "completed"}}
	file := api.Artifact{ID: "file", Name: "report"}
	messages := []api.TaskConversationMessage{{Role: "assistant", ID: "publication", Artifacts: []api.Artifact{file}}, {Role: "assistant", ID: "body", Text: "original"}}
	h := &api.WorkerHistory{Items: []api.Item{
		{HistoryID: "publication", Kind: "assistant", Artifacts: []api.Artifact{file}, TurnKey: "turn", Status: "completed"},
		{HistoryID: "body", Kind: "assistant", TurnKey: "turn", Status: "completed", WorkerPhase: "final_answer", Text: "original"},
	}}
	if got := Deliverable(state, h, messages); len(got) != 2 || got[0].Artifacts[0].ID != file.ID || got[1].Text != "original" {
		t.Fatal(got)
	}
	for _, invalid := range [][]api.TaskConversationMessage{messages[:1], messages[1:], append(messages, messages[1]), {{ID: "body", Role: "assistant", Text: "changed"}}} {
		if got := Deliverable(state, h, invalid); got != nil {
			t.Fatal("incomplete proof", got)
		}
	}
	h.Paged = true
	if Deliverable(state, h, messages) != nil || Deliverable(state, nil, messages) != nil {
		t.Fatal("partial or missing provenance certified a result")
	}
}
