package caelis

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func replyProjectionFixture(t *testing.T) (*Session, *backend.Service) {
	t.Helper()
	root := t.TempDir()
	s := New(Options{Directory: filepath.Join(root, "private")})
	s.state.StoreID, s.state.PrincipalID, s.state.InstanceID = "store", "owner", "instance"
	s.state.Session = wire.SessionBinding{PrincipalId: "owner", SessionId: "main"}
	s.state.Views["main"] = &view{State: wire.SessionState{SessionId: "main"}, Seen: map[string]bool{}}
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	t.Cleanup(func() { _ = service.Shutdown() })
	return s, service
}

func replyLifecycle(state string) wire.Envelope {
	return wire.Envelope{Kind: "caelis/lifecycle", Lifecycle: &wire.LifecycleEvent{State: state}}
}

func replyUpdate(body string) wire.Envelope {
	return wire.Envelope{Kind: "session/update", Update: pointer(json.RawMessage(body))}
}

func projectReplyTurn(s *Session, turn string, at time.Time, events ...wire.Envelope) {
	s.state.Operations["request-"+turn] = journal{Path: "/sessions/main/prompt", Outcome: "accepted", TurnID: turn}
	scope := inputScope{InstanceID: s.state.InstanceID, SessionID: "main"}
	user := replyUpdate(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}`)
	for i, event := range append([]wire.Envelope{replyLifecycle("running"), user}, events...) {
		event.EventId = pointer(fmt.Sprintf("%s-%d", turn, i))
		event.SessionId, event.TurnId = pointer("main"), &turn
		event.OccurredAt = pointer(at.Add(time.Duration(i-1) * time.Second))
		if event.Delivery.Mode == "" {
			event.Delivery.Mode = wire.DeliveryModeCanonical
		}
		s.applyScheduledEnvelope(s.state.Views["main"], event, scope)
	}
}

func TestCaelisReplyProjectionAcrossCheckpoint(t *testing.T) {
	s, service := replyProjectionFixture(t)
	at := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
	progress := historyMessage("progress", "turn", "checking")
	progress.Final, progress.Delivery.Mode = nil, wire.DeliveryModeTransient
	answer := historyMessage("reply", "turn", "done")
	answer.Final, answer.Delivery.Mode = nil, wire.DeliveryModeTransient
	projectReplyTurn(s, "turn", at, progress,
		replyUpdate(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read"}`),
		answer, historyMessage("reply", "turn", ""))
	before := s.Snapshot()
	service.ObserveChat(before)
	cutoff := at.Add(3 * time.Second)
	activity, err := service.BotConversationActivity(t.Context(), "", before.ChatOwner, cutoff)
	if err != nil || activity.Prior != 1 || activity.Recent != 0 || activity.AmbiguousRecent != 0 {
		t.Fatal("a closed text frame counted before turn completion", activity, err)
	}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	if restored.loadErr != nil {
		t.Fatal(restored.loadErr)
	}
	complete := replyLifecycle("completed")
	complete.EventId, complete.SessionId, complete.TurnId = pointer("completed"), pointer("main"), pointer("turn")
	complete.Delivery.Mode = wire.DeliveryModeCanonical
	restored.applyScheduledEnvelope(restored.state.Views["main"], complete, inputScope{InstanceID: restored.state.InstanceID, SessionID: "main"})
	after := restored.Snapshot()
	if len(after.Items) != 4 || after.Items[1].Status != "completed" || after.Items[1].WorkerPhase != "commentary" || after.Items[1].Text != "checking" ||
		after.Items[3].Status != "completed" || after.Items[3].WorkerPhase != "final_answer" || after.Items[3].Text != "done" {
		t.Fatal("progress and final reply lost their display boundaries", after.Items)
	}
	service.ObserveChat(after)
	activity, err = service.BotConversationActivity(t.Context(), "", after.ChatOwner, cutoff)
	if err != nil || activity.Prior != 1 || activity.Recent != 1 || activity.AmbiguousRecent != 0 || !activity.OldestRecent.Equal(cutoff) {
		t.Fatal("final reply did not update its original SQLite row", activity, err)
	}
}

func TestCaelisProgressDoesNotCountAsReply(t *testing.T) {
	tool := replyUpdate(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read"}`)
	thought := replyUpdate(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}`)
	for _, tc := range []struct {
		name   string
		events []wire.Envelope
	}{
		{"tool interrupted", []wire.Envelope{tool, replyLifecycle("interrupted")}},
		{"thought cancelled", []wire.Envelope{thought, replyLifecycle("cancelled")}},
		{"tool failed", []wire.Envelope{tool, replyLifecycle("failed")}},
		{"stopped", []wire.Envelope{replyLifecycle("stopped")}},
		{"failed after text", []wire.Envelope{replyLifecycle("failed")}},
		{"tool without reply", []wire.Envelope{tool, replyLifecycle("completed")}},
		{"thought without reply", []wire.Envelope{thought, replyLifecycle("completed")}},
		{"no terminal event", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, service := replyProjectionFixture(t)
			at := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
			progress := historyMessage("progress", "turn", "checking")
			projectReplyTurn(s, "turn", at, append([]wire.Envelope{progress}, tc.events...)...)
			snapshot := s.Snapshot()
			service.ObserveChat(snapshot)
			activity, err := service.BotConversationActivity(t.Context(), "", snapshot.ChatOwner, at)
			if err != nil || activity.Recent != 1 || activity.AmbiguousRecent != 0 || activity.Prior != 0 {
				t.Fatal("progress changed the human message count", activity, err)
			}
		})
	}
}

func TestCaelisReplyDensityAtSixDays(t *testing.T) {
	s, service := replyProjectionFixture(t)
	now := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
	start, cutoff := now.Add(-6*24*time.Hour), now.Add(-72*time.Hour)
	tool := replyUpdate(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read"}`)
	projectReplyTurn(s, "answered", start, historyMessage("reply", "answered", "done"), replyLifecycle("completed"))
	projectReplyTurn(s, "old", start.Add(time.Hour), historyMessage("progress", "old", "checking"), tool, replyLifecycle("interrupted"))
	recent := now.Add(-24 * time.Hour)
	projectReplyTurn(s, "recent", recent, historyMessage("progress", "recent", "checking"), tool, replyLifecycle("interrupted"))
	before := s.Snapshot()
	service.ObserveChat(before)
	a, err := service.BotConversationActivity(t.Context(), "", before.ChatOwner, cutoff)
	if err != nil || !a.First.Equal(start) || a.Prior != 3 || a.Recent != 1 || a.AmbiguousRecent != 0 {
		t.Fatal("interrupted progress turned one third into one quarter", a, err)
	}
	// One additional older human input reaches exactly one quarter.
	projectReplyTurn(s, "crossing", cutoff.Add(-time.Second), historyMessage("first", "crossing", "reading"),
		historyMessage("second", "crossing", "checking"), tool, replyLifecycle("completed"))

	// Simulate two turns persisted before Caelis recorded reply phases. Old
	// progress cannot increase the baseline. The two recent bubbles could
	// represent at most one reply, enough to move the rate above one quarter.
	legacy := s.Snapshot()
	for i := range legacy.Items {
		if legacy.Items[i].TurnKey == "old" || legacy.Items[i].TurnKey == "crossing" {
			legacy.Items[i].WorkerPhase = ""
		}
	}
	service.ObserveChat(legacy)
	a, err = service.BotConversationActivity(t.Context(), "", legacy.ChatOwner, cutoff)
	if err != nil || !a.First.Equal(start) || a.Prior != 4 || a.Recent != 1 || a.AmbiguousRecent != 1 || !a.OldestRecent.Equal(cutoff.Add(time.Second)) {
		t.Fatal("legacy reply uncertainty lost or counted twice", a, err)
	}
	service.ObserveChat(s.Snapshot())
	a, err = service.BotConversationActivity(t.Context(), "", legacy.ChatOwner, cutoff)
	if err != nil || a.Prior != 4 || a.Recent != 1 || a.AmbiguousRecent != 0 || !a.OldestRecent.Equal(recent) {
		t.Fatal("proven progress obscured the six-day quarter-rate boundary", a, err)
	}
}
