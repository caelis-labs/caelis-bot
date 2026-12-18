package backend

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestInteractionHistoryKeepsOriginalPositionAndOmitsApprovalData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	before := api.Item{ID: "before", Kind: "assistant", Status: "completed", SeenAt: 1}
	later := api.Item{ID: "later", Kind: "assistant", Status: "completed", SeenAt: 3}
	approval := api.Approval{
		ID: "original-approval", Status: "pending", SeenAt: 2, Details: "original raw object",
		Command: &api.ApprovalCommand{Line: "isolated command", BypassSandbox: new(true)},
		Choices: []api.Choice{{ID: "original-option", Label: "Decline"}},
	}
	engine := &imReceiptEngine{value: api.Snapshot{Approvals: []api.Approval{approval}}}
	s := NewService(engine, nil, nil, nil, nil)
	s.ConfigureChat(path)
	s.ObserveChat(api.Snapshot{Items: []api.Item{before}})
	s.ChatSnapshot(0, "", "")
	s.ObserveChat(api.Snapshot{Items: []api.Item{before, later}})
	approval.Status = "resolved"
	approval.SeenAt = 4 // a newer observation must not move the recorded notice
	engine.value.Approvals = []api.Approval{approval}
	waitInteractionHistory(t, s, "resolved")
	s.chat.Close()
	s.workerInteractionLog.Close()

	engine.value.Approvals = nil
	s = NewService(engine, nil, nil, nil, nil)
	s.ConfigureChat(path)
	defer s.chat.Close()
	defer s.workerInteractionLog.Close()
	view := waitInteractionHistory(t, s, "resolved")
	if got := len(view.Items); got != 3 || view.Items[0].ID != before.ID || view.Items[2].ID != later.ID {
		t.Fatalf("interaction moved relative to the two messages: %+v", view.Items)
	}
	row := view.Items[1]
	if row.ID != "approval-notice:original-approval" || row.SeenAt != 2 || row.Text != "approval" || row.Status != "resolved" || row.Details != "" || len(view.Approvals) != 0 {
		t.Fatalf("restored row must be brief and inert: %+v, approvals %+v", row, view.Approvals)
	}
	if slices.ContainsFunc(s.Snapshot().Items, func(item api.Item) bool { return item.ID == row.ID }) {
		t.Fatal("chat-only history appeared in channel snapshot")
	}
}

func waitInteractionHistory(t *testing.T, s *Service, status string) api.Snapshot {
	t.Helper()
	var view api.Snapshot
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		view = s.ChatSnapshot(0, "", "").Snapshot
		if slices.ContainsFunc(view.Items, func(item api.Item) bool {
			return item.ID == "approval-notice:original-approval" && item.Status == status
		}) {
			return view
		}
		select {
		case <-poll.C:
		case <-timeout.C:
			t.Fatalf("interaction history never loaded: %+v", view.Items)
		}
	}
}

func TestWorkerHistoryUpdatesAnsweredQuestionInPlace(t *testing.T) {
	const id = "original-worker"
	q := api.QuestionCard{ShortID: "Q1", Binding: "original-generation"}
	native := api.Item{ID: "native-message", HistoryID: "original-message", Kind: "assistant", Text: "before the question"}
	observation := api.WorkObservation{Items: []api.Item{native}, State: api.WorkState{Task: api.Task{ID: id}}}
	s := NewService(nil, nil, nil, nil, nil)
	s.ConfigureChat(filepath.Join(t.TempDir(), "chat.sqlite"))
	defer s.chat.Close()
	defer s.workerInteractionLog.Close()
	s.ConfigureWorkerTaskView(workerViewFixture{observation: observation})
	s.ConfigureWorkerQuestions(func(string) []api.QuestionCard { return []api.QuestionCard{q} }, nil)
	waitForNotice := func(state string) api.Item {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			v, err := s.WorkerTaskObservation(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			for _, notice := range v.Items {
				if notice.Text == "question" && notice.Status == state {
					return notice
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("Worker did not project the original %s question: %+v", state, v.Items)
			}
			time.Sleep(time.Millisecond)
		}
	}
	first := waitForNotice("pending")
	observation.Items = append(observation.Items, api.Item{ID: "later", Kind: "assistant", Text: "after the question"})
	s.ConfigureWorkerTaskView(workerViewFixture{observation: observation})
	q.State = "answered"
	settled := waitForNotice("answered")
	if settled.ID != first.ID || settled.InteractionAfter != native.HistoryID || settled.SeenAt != first.SeenAt {
		t.Fatalf("answered status moved the original Worker row: before=%+v after=%+v", first, settled)
	}
	q.State = "" // A delayed presentation must not downgrade the recorded answer.
	if replay := waitForNotice("answered"); replay.ID != first.ID {
		t.Fatalf("stale presentation replaced the original Worker row: %+v", replay)
	}
}
