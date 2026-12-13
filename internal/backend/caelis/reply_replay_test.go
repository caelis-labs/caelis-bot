package caelis

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

func replyHistory(turn string, at time.Time, events ...wire.Envelope) []wire.Envelope {
	user := replyUpdate(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}`)
	user.Final = pointer(true)
	page := append([]wire.Envelope{user}, events...)
	for i := range page {
		e := &page[i]
		e.SessionId, e.TurnId = pointer("main"), &turn
		e.EventId = pointer(fmt.Sprintf("history-%s-%d", turn, i))
		e.OccurredAt = pointer(at.Add(time.Duration(i) * time.Second))
		e.Delivery.Mode = wire.DeliveryModeCanonical
	}
	return page
}

func replyReplacement(events []wire.Envelope) []wire.SessionFeedDelivery {
	snapshot := pointer("history")
	return []wire.SessionFeedDelivery{
		{Kind: "replace_begin", Source: "replacement", SnapshotId: snapshot},
		{Kind: "replace_page", Source: "replacement", SnapshotId: snapshot, Events: events},
		{Kind: "replace_end", Source: "replacement", SnapshotId: snapshot, Page: pointer(1)},
		{Kind: "sync", Source: "exact"},
	}
}

func TestCaelisIdleReplyReplay(t *testing.T) {
	for _, tc := range []struct {
		name              string
		observed          bool
		phase             string
		recent, uncertain int
	}{
		{"observed completion", true, "final_answer", 2, 0},
		{"completed offline", false, "", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().Truncate(time.Microsecond)
			start, recent := now.Add(-145*time.Hour), now.Add(-36*time.Hour)
			answer := historyMessage("reply", "recent", "done")
			s, creates, _ := continuityFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/control/v1/sessions/main/reconnect":
					d := replyReplacement(replyHistory("recent", recent, answer))
					d[len(d)-1].NextCursor = pointer("synced")
					historyFrames(w, d...)
				case "/api/control/v1/sessions/main/state":
					writeFixture(w, wire.SessionState{SessionId: "main"})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			s.state.StoreID = "store"
			for i := range 3 {
				turn := fmt.Sprintf("prior-%d", i)
				projectReplyTurn(s, turn, start.Add(time.Duration(i)*12*time.Hour), historyMessage("reply", turn, "done"), replyLifecycle("completed"))
			}
			if tc.observed {
				projectReplyTurn(s, "recent", recent, answer, replyLifecycle("completed"))
			} else {
				projectReplyTurn(s, "recent", recent)
			}
			root := t.TempDir()
			service := backend.NewService(s, nil, nil, nil, nil)
			service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
			defer service.Shutdown()
			before := s.Snapshot()
			service.ObserveChat(before)
			cutoff := now.Add(-72 * time.Hour)
			initial, err := service.BotConversationActivity(t.Context(), "", before.ChatOwner, cutoff)
			if err != nil || initial.Prior != 6 || initial.Recent != tc.recent || initial.AmbiguousRecent != 0 {
				t.Fatal("unexpected activity before restart", initial, err)
			}

			s.state.InstanceID = "new-host"
			if err := s.watch(t.Context(), s.client, "main", s.state.InstanceID); err != io.EOF {
				t.Fatal(err)
			}
			after := s.Snapshot()
			if !s.ResidentRenewalReady() || s.state.Views["main"].Cursor != "synced" || len(after.Items) != 2 ||
				after.ChatOwner != before.ChatOwner || after.RuntimeOwner == before.RuntimeOwner {
				t.Fatal("replacement did not sync under the original conversation")
			}
			service.ObserveChat(after)
			r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
			if err != nil {
				t.Fatal(err)
			}
			var density chatlog.Activity
			r.ConfigureIdleConversation(func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
				a, err := service.BotConversationActivity(ctx, request, owner, cutoff)
				if !cutoff.IsZero() {
					density = a
				}
				return a, err
			})
			r.BindEngine(s)
			if err := r.Tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Logf("phase=%q prior=%d recent=%d ambiguous=%d creates=%d", after.Items[1].WorkerPhase, density.Prior, density.Recent, density.AmbiguousRecent, creates.Load())
			if density.Prior != 6 || density.Recent != tc.recent || density.AmbiguousRecent != tc.uncertain ||
				!density.First.Equal(start) || !density.LastUser.Equal(recent) || after.Items[1].WorkerPhase != tc.phase ||
				creates.Load() != 0 || s.ConversationState().Session != "main" {
				t.Fatal("replay changed reply evidence or triggered a premature renewal")
			}
		})
	}
}

func TestCaelisEarlierReplyEvidence(t *testing.T) {
	for _, source := range []string{"replacement", "exact"} {
		t.Run(source, func(t *testing.T) {
			at := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
			text := func(turn string) wire.Envelope { return historyMessage("message", turn, "same text") }
			tool := replyUpdate(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read"}`)
			page := replyHistory("confirmed", at, text("confirmed"))
			page = append(page, replyHistory("unproven", at.Add(time.Minute), text("unproven"))...)
			page = append(page, replyHistory("progress", at.Add(2*time.Minute), text("progress"), tool)...)
			page = append(page, replyHistory("stopped", at.Add(3*time.Minute), text("stopped"), replyLifecycle("interrupted"))...)
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("history_before") != "older" {
					t.Errorf("unexpected traversal %s", r.URL.Path)
				}
				d := replyReplacement(page)
				if source == "exact" {
					d = []wire.SessionFeedDelivery{{Kind: "append_page", Source: "exact", Events: page}, {Kind: "sync", Source: "exact"}}
				}
				historyFrames(w, d...)
			})
			s.state.StoreID = "store"
			service := backend.NewService(s, nil, nil, nil, nil)
			service.ConfigureChat(filepath.Join(t.TempDir(), "chat.sqlite"))
			defer service.Shutdown()
			projectReplyTurn(s, "confirmed", at, text("confirmed"), replyLifecycle("completed"))
			service.ObserveChat(s.Snapshot())
			a, err := service.BotConversationActivity(t.Context(), "", s.Snapshot().ChatOwner, at)
			if err != nil || a.Recent != 2 {
				t.Fatal("missing original reply", a, err)
			}
			// Only the IM still has the completion that was observed before
			// this turn left the adapter's bounded reconnect window.
			v := s.state.Views["main"]
			v.Items, v.Turns = nil, nil
			v.HistoryBefore, v.Cursor = "older", "live"
			if err := s.LoadEarlier(t.Context()); err != nil || v.HistoryBefore != "" || v.Cursor != "live" {
				t.Fatal("history did not complete independently", err)
			}
			snap := s.Snapshot()
			service.ObserveChat(snap)
			a, err = service.BotConversationActivity(t.Context(), "", snap.ChatOwner, at)
			if err != nil || a.Recent != 5 || a.AmbiguousRecent != 1 {
				t.Fatal("lost confirmed reply, counted progress or discarded uncertainty", a, err)
			}
			a, err = service.BotConversationActivity(t.Context(), "", snap.ChatOwner, at.Add(time.Hour))
			if err != nil || a.Prior != 5 || a.AmbiguousRecent != 0 {
				t.Fatal("unproven history inflated the earlier baseline", a, err)
			}
		})
	}
}

func TestCaelisExactReplaySettlesOnlyTheMatchingCandidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		next  wire.Envelope
		phase string
	}{
		{"completion", replyLifecycle("completed"), "final_answer"},
		{"interrupt", replyLifecycle("interrupted"), "commentary"},
		{"tool", replyUpdate(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read"}`), "commentary"},
		{"steer", replyUpdate(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"more"}}`), "commentary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := replyHistory("recent", time.Now(), historyMessage("first", "recent", "same"), historyMessage("last", "recent", "same"))
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				historyFrames(w, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: page}, wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
			})
			if err := s.watch(t.Context(), s.client, "main", s.state.InstanceID); err != io.EOF {
				t.Fatal(err)
			}
			v := s.state.Views["main"]
			if len(v.Items) != 3 || v.Items[1].WorkerPhase != "commentary" || v.Items[2].WorkerPhase != "" {
				t.Fatal("only the trailing bubble may be uncertain")
			}
			next := tc.next
			next.TurnId, next.SessionId = pointer("recent"), pointer("main")
			applyEnvelope(v, next)
			if v.Items[1].WorkerPhase != "commentary" || v.Items[2].WorkerPhase != tc.phase || len(v.ReplyCandidates) != 0 {
				t.Fatal("late event failed to resolve the matching candidate")
			}
		})
	}
}
