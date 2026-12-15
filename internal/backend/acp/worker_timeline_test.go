package acp

import (
	"path/filepath"
	"slices"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkTimelineStableChunksKeepToolBoundariesOnReopen(t *testing.T) {
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, true)
	s := &session{
		path: filepath.Join(options.Directory, "acp-workers", "timeline.json"),
		savedSession: savedSession{
			Version: 1, Session: "timeline-session", Workspace: options.Directory, Task: api.Task{ID: "timeline"},
			Operations:  map[string]operation{"input": {Outcome: "accepted"}},
			LastReceipt: api.Receipt{ID: "input", Outcome: "accepted"},
			Items:       []api.Item{{ID: "input", Kind: "user", Text: "input", TurnKey: "turn", Status: "completed"}},
		},
	}
	turn := &turn{id: "turn", request: "input", done: make(chan struct{})}
	c := &connection{id: wire.SessionId(s.Session), engine: e, session: s}
	s.connection, s.active = c, turn
	t.Cleanup(func() { s.connection = nil })
	e.workers[s.Task.ID] = s
	send := func(update wire.SessionUpdate) {
		t.Helper()
		if err := c.SessionUpdate(t.Context(), wire.SessionNotification{SessionId: c.id, Update: update}); err != nil {
			t.Fatal(err)
		}
	}
	tool := func(id string, output []wire.ToolCallContent) {
		send(wire.SessionUpdate{ToolCallUpdate: &wire.SessionToolCallUpdate{ToolCallId: wire.ToolCallId(id), Content: output}})
	}
	send(wire.UpdateAgentMessageText("first"))
	tool("one", nil)
	tool("parallel", nil)
	send(wire.UpdateAgentMessageText("second"))
	tool("one", []wire.ToolCallContent{{Content: &wire.ToolCallContentContent{Type: "content", Content: wire.TextBlock("late results")}}})
	send(wire.UpdateAgentMessageText(" continues"))
	tool("two", nil)
	send(wire.UpdateAgentMessageText("final"))
	check := func(engine *Engine, finalPhase string) {
		t.Helper()
		v, err := engine.ObserveWork(t.Context(), s.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		var kinds, messages []string
		for _, item := range v.Items {
			kinds = append(kinds, item.Kind)
			if item.Kind == "assistant" {
				messages = append(messages, item.Text)
			}
		}
		if !slices.Equal(kinds, []string{"user", "assistant", "tool", "tool", "assistant", "tool", "assistant"}) ||
			!slices.Equal(messages, []string{"first", "second continues", "final"}) ||
			v.Items[2].WorkerTool.Output != "late results" || v.Items[6].WorkerPhase != finalPhase {
			t.Fatal("ACP chunk or native call moved", v.Items)
		}
	}
	check(e, "")
	progressAt := s.LastActivityAt
	if progressAt == 0 {
		t.Fatal("confirmed tool progress did not date the Worker")
	}
	e.settle(s, turn, wire.StopReasonEndTurn, nil, false)
	endedAt := s.LastActivityAt
	tool("one", []wire.ToolCallContent{{Content: &wire.ToolCallContentContent{Type: "content", Content: wire.TextBlock("later results")}}})
	reopened := fixtureEngine(t, options, true)
	v, err := reopened.ObserveWork(t.Context(), s.Task.ID)
	if err != nil || v.Items[2].WorkerTool.Output != "later results" {
		t.Fatal("late original call was not persisted in place", v.Items, err)
	}
	if v.State.LastActivityAt != endedAt || endedAt < progressAt {
		t.Fatal("reopen or late output changed the recorded completion time")
	}
	// Restore the same output and verify the remainder of the original turn.
	tool("one", []wire.ToolCallContent{{Content: &wire.ToolCallContentContent{Type: "content", Content: wire.TextBlock("late results")}}})
	check(fixtureEngine(t, options, true), "final_answer")
}

func TestWorkerAnswerStopsAtToolBoundary(t *testing.T) {
	items := []api.Item{{Kind: "assistant", TurnKey: "t", Status: "completed", Text: "working"}, {Kind: "tool", TurnKey: "t", Status: "completed"}, {Kind: "assistant", TurnKey: "t", Status: "completed", Text: "one"}, {Kind: "assistant", TurnKey: "t", Status: "completed", Text: "two"}}
	markWorkerAnswer(items[:2], "t")
	markWorkerAnswer(items, "t")
	if items[0].WorkerPhase != "" || items[2].WorkerPhase != "final_answer" || items[3].WorkerPhase != "final_answer" {
		t.Fatal(items)
	}
}
