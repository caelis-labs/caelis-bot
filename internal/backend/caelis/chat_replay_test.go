package caelis

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestCaelisReplacementReplayKeepsChatOwnerAndOriginalRoute(t *testing.T) {
	const originalTurn = "turn-10000000-0000-4000-8000-000000000001"
	update := json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"answer","content":{"type":"text","text":"sanitized history"}}`)
	userUpdate := json.RawMessage(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"synthetic input"}}`)
	occurredAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	routes, reconnectCursors := make(chan string, 3), make(chan string, 3)
	template := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			routes <- r.URL.Path
			var req wire.PromptRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			writeFixture(w, wire.CommandResult{OperationId: value(req.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("new-turn")}})
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/sessions/main/reconnect") {
			t.Errorf("unexpected replay route %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		reconnectCursors <- r.URL.Query().Get("after")
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, body any) {
			data, _ := json.Marshal(body)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		send("caelis.control.bootstrap", wire.SessionState{SessionId: "main", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: pointer("history")})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: pointer("history"), Events: []wire.Envelope{{
			EventId: pointer("old-input"), SessionId: pointer("main"), TurnId: pointer(originalTurn), Update: &userUpdate, OccurredAt: &occurredAt,
		}, {
			EventId: pointer("old-reply"), SessionId: pointer("main"), TurnId: pointer(originalTurn), Update: &update, Final: pointer(true),
		}}})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: pointer("history"), Page: pointer(1)})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "sync", Source: "exact", NextCursor: pointer("replayed")})
	})
	dir := filepath.Dir(template.path)
	template.state.StoreID = "same-store"
	template.state.ProjectionVersion = 9
	previous := template.state.Views["main"]
	previous.Cursor = "before-timestamp-upgrade"
	previous.Items = []api.Item{{ID: originalTurn + "/user", Kind: "user", TurnKey: originalTurn}}
	template.state.Operations["original-request"] = journal{Path: "/sessions/main/prompt", TurnID: originalTurn, Outcome: "committed"}
	if err := template.saveLocked(); err != nil {
		t.Fatal(err)
	}
	var prior api.Snapshot
	for i := range 3 {
		session := New(Options{Directory: dir})
		session.connected, session.client = true, template.client
		session.state.InstanceID = fmt.Sprintf("host-runtime-%d", i)
		if err := session.watch(t.Context(), session.client, "main", session.state.InstanceID); err != io.EOF {
			t.Fatalf("history fixture: %v", err)
		}
		wantCursor := ""
		if i > 0 {
			wantCursor = "replayed"
		}
		if len(reconnectCursors) != 1 || <-reconnectCursors != wantCursor || len(routes) != 0 {
			t.Fatalf("restart %d: unexpected reconnect cursor or prompt dispatch", i)
		}
		if scope, ok := session.state.Views["main"].InputScopes[originalTurn+"/user"]; !ok || scope.owner() != "" {
			t.Fatal("replay relabelled legacy input provenance")
		}
		snapshot := session.Snapshot()
		if snapshot.ChatOwner == "" || len(snapshot.Items) != 2 || snapshot.Items[0].ChatOwner != snapshot.ChatOwner {
			t.Fatalf("missing scoped history: %+v", snapshot)
		}
		if input := snapshot.Items[0]; input.RequestID != "original-request" || input.SeenAt != occurredAt.UnixMicro() {
			t.Fatalf("historical user time or receipt was lost on restart %d: %+v", i, input)
		}
		if i > 0 && (snapshot.RuntimeOwner == prior.RuntimeOwner || snapshot.ChatOwner != prior.ChatOwner) {
			t.Fatal("process fence and durable Session owner were conflated")
		}
		prior = snapshot
		// Exercise the service's actual chat intake and original-card routing.
		service := backend.NewService(session, nil, nil, nil, nil)
		service.ConfigureChat(filepath.Join(dir, "isolated-chat.sqlite"))
		service.ObserveChat(snapshot)
		if i == 2 {
			// Wait for the asynchronous transcript writer, then use the stored ID.
			if err := os.MkdirAll(filepath.Join(dir, notebook.DirectoryName), 0700); err != nil {
				t.Fatal(err)
			}
			service.StartBotHistoryArchive(dir)
			ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
			defer stop()
			waitAcceptance(t, ctx, func() bool {
				items := service.ChatSnapshot(0, "", "").Snapshot.Items
				return len(items) == 2 && items[0].Kind == "user" && items[0].SeenAt == occurredAt.UnixMicro()
			})
			source := api.ChatID(snapshot.ChatOwner, snapshot.Items[1].ID)
			receipt, err := service.SubmitChatAnswers(t.Context(), "test-card-action", "synthetic follow-up", source)
			if err != nil || receipt.Outcome != "accepted" || len(routes) != 1 || !strings.HasSuffix(<-routes, "/sessions/main/prompt") {
				t.Fatal("original Session dispatch failed", receipt, err)
			}
			session.state.Session.SessionId = "new-resident"
			session.state.Views["new-resident"] = &view{State: wire.SessionState{SessionId: "new-resident"}}
			receipt, err = service.SubmitChatAnswers(t.Context(), "test-new-resident", "synthetic follow-up", source)
			if err != nil || receipt.Outcome != "rejected" || len(routes) != 0 {
				t.Fatal("old item routed to new Session", receipt, err)
			}
		}
		if err := service.Shutdown(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCaelisExactReplayRepairsSeenUserTime(t *testing.T) {
	const turn = "turn-10000000-0000-4000-8000-000000000011"
	const id = turn + "/user"
	const eventID = "synthetic-canonical-event"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	update := json.RawMessage(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"same synthetic input"}}`)
	requests := make(chan string, 3)
	template := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/sessions/main/reconnect") {
			t.Errorf("unexpected history request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		after := r.URL.Query().Get("after")
		requests <- after
		var deliveries []wire.SessionFeedDelivery
		if after == "" {
			deliveries = append(deliveries, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", NextCursor: pointer("event-cursor"), Events: []wire.Envelope{{
				Kind: "session/update", EventId: pointer(eventID), TurnId: pointer(turn), SessionId: pointer("main"), OccurredAt: &at, Update: &update,
			}}})
		}
		historyFrames(w, append(deliveries, wire.SessionFeedDelivery{Kind: "sync", Source: "exact", NextCursor: pointer("exact-cursor")})...)
	})
	template.state.ProjectionVersion = 9
	template.state.StoreID = "synthetic-store"
	template.state.Operations["original-request"] = journal{Path: "/sessions/main/prompt", TurnID: turn, Outcome: "committed"}
	v := template.state.Views["main"]
	v.Cursor = "v9-cursor"
	v.Seen[eventID] = true
	v.Items = []api.Item{{ID: id, TurnKey: turn, Kind: "user", Status: "completed", Text: "same synthetic input"}}
	if err := template.saveLocked(); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		s := New(Options{Directory: filepath.Dir(template.path)})
		s.connected, s.client = true, template.client
		if err := s.watch(t.Context(), s.client, "main", s.state.InstanceID); err != io.EOF {
			t.Fatal(err)
		}
		wantCursor := ""
		if i > 0 {
			wantCursor = "exact-cursor"
		}
		if got := <-requests; got != wantCursor {
			t.Fatalf("restart %d reconnect cursor %q, want %q", i, got, wantCursor)
		}
		items := s.Snapshot().Items
		if len(items) != 1 || items[0].ID != id || items[0].Text != "same synthetic input" ||
			items[0].SeenAt != at.UnixMicro() || items[0].RequestID != "original-request" || s.state.Views["main"].Cursor != "exact-cursor" {
			t.Fatalf("restart %d lost original time, body or identity: %+v", i, items)
		}
	}
}

func TestCaelisOlderChatTimeRepairSurvivesReopen(t *testing.T) {
	const oldTurn = "turn-10000000-0000-4000-8000-000000000021"
	const latestTurn = "turn-10000000-0000-4000-8000-000000000022"
	const text = "same synthetic input"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	latestAt := at.Add(time.Hour)
	for _, olderSource := range []string{"exact", "replacement"} {
		t.Run(olderSource, func(t *testing.T) {
			update := json.RawMessage(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"same synthetic input"}}`)
			event := func(turn string, when time.Time) wire.Envelope {
				return wire.Envelope{Kind: "session/update", SessionId: pointer("main"), TurnId: pointer(turn),
					EventId: pointer("event-" + turn), Update: &update, OccurredAt: &when}
			}
			reads := make(chan string, 8)
			var failOlder atomic.Bool
			failOlder.Store(olderSource == "exact")
			template := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/sessions/main/reconnect") ||
					r.URL.Query().Has("after") || r.URL.Query().Get("history_turns") != "8" {
					t.Errorf("repair touched a mutation or live resume route: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				before := r.URL.Query().Get("history_before")
				reads <- before
				switch before {
				case "":
					historyFrames(w,
						wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: []wire.Envelope{event(latestTurn, latestAt)}},
						wire.SessionFeedDelivery{Kind: "sync", Source: "exact", HistoryBefore: pointer("older"), NextCursor: pointer("repair-cursor")})
				case "older":
					events := []wire.Envelope{event(oldTurn, at)}
					if failOlder.Swap(false) {
						historyFrames(w, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: events})
						return // EOF before sync cannot complete the repair.
					}
					if olderSource == "exact" {
						historyFrames(w, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: events}, wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
					} else {
						snapshot := pointer("older-snapshot")
						historyFrames(w,
							wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: snapshot},
							wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: snapshot, Events: events},
							wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: snapshot, Page: pointer(1)},
							wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
					}
				default:
					t.Errorf("unexpected history boundary %q", before)
					http.NotFound(w, r)
				}
			})
			template.state.StoreID = "synthetic-store"
			template.state.Views["main"].Cursor = "original-live-cursor"
			template.state.Operations["old-request"] = journal{Path: "/sessions/main/prompt", TurnID: oldTurn, Outcome: "committed"}
			if err := template.saveLocked(); err != nil {
				t.Fatal(err)
			}
			owner, otherOwner := template.chatOwner("main"), template.chatOwner("other-session")
			old := api.Item{ID: api.ChatID(owner, oldTurn+"/user"), TurnKey: oldTurn, ChatOwner: owner, RequestID: "old-request",
				Kind: "user", Status: "completed", Text: text, SeenAt: at.Add(24 * time.Hour).UnixMicro(),
				Quoted: &api.QuotedMessage{LocalID: "saved-quote-id", Role: "assistant", Text: "saved synthetic quote"}}
			quote := api.Item{ID: old.Quoted.LocalID, Kind: "assistant", Status: "completed", Text: old.Quoted.Text, SeenAt: at.Add(-time.Minute).UnixMicro()}
			latest := api.Item{ID: api.ChatID(owner, latestTurn+"/user"), TurnKey: latestTurn, ChatOwner: owner, RequestID: "latest-request",
				Kind: "user", Status: "completed", Text: text, SeenAt: latestAt.UnixMicro()}
			other := old
			other.ID, other.ChatOwner, other.RequestID, other.SeenAt = api.ChatID(otherOwner, oldTurn+"/user"), otherOwner, "other-request", at.Add(time.Minute).UnixMicro()
			dir := filepath.Dir(template.path)
			chatPath := filepath.Join(dir, "chat.sqlite")
			seed := chatlog.Open(chatPath)
			seed.Observe([]api.Item{quote, old, other, latest})
			seed.Close()
			wantOrder := []string{quote.ID, old.ID, other.ID, latest.ID}
			for restart := range 3 {
				session := New(Options{Directory: dir})
				session.connected, session.client = true, template.client
				service := backend.NewService(session, nil, nil, nil, nil)
				service.ConfigureChat(chatPath)
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if restart == 0 {
					waitAcceptance(t, ctx, func() bool {
						items := service.ChatSnapshot(0, "", "").Snapshot.Items
						return len(items) == 4 && items[3].ID == old.ID
					})
				}
				if restart == 0 && olderSource == "exact" {
					service.RepairCaelisChatHistory(t.Context(), session)
					items := service.ChatSnapshot(0, "", "").Snapshot.Items
					if len(reads) != 2 || <-reads != "" || <-reads != "older" ||
						len(items) != 4 || items[3].ID != old.ID || items[3].SeenAt != old.SeenAt {
						t.Fatal("incomplete history page was committed")
					}
				}
				service.RepairCaelisChatHistory(t.Context(), session)
				if restart == 0 {
					if len(reads) != 2 || <-reads != "" || <-reads != "older" {
						t.Fatal("repair did not traverse the older native page")
					}
				} else if len(reads) != 0 {
					t.Fatal("completed repair was repeated after restart")
				}
				waitAcceptance(t, ctx, func() bool {
					items := service.ChatSnapshot(0, "", "").Snapshot.Items
					if len(items) != len(wantOrder) {
						return false
					}
					for i, id := range wantOrder {
						if items[i].ID != id {
							return false
						}
					}
					got := items[1]
					return got.SeenAt == at.UnixMicro() && got.RequestID == old.RequestID && got.Quoted != nil && *got.Quoted == *old.Quoted &&
						items[2].SeenAt == other.SeenAt && items[3].SeenAt == latest.SeenAt
				})
				cancel()
				if session.state.Views["main"].Cursor != "original-live-cursor" || session.state.Operations["old-request"].TurnID != oldTurn {
					t.Fatal("display-only repair changed live cursor or the original receipt")
				}
				if err := service.Shutdown(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
