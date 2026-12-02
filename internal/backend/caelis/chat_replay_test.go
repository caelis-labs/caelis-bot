package caelis

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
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
			service.StartBotHistoryArchive(filepath.Join(dir, "isolated-history"), nil)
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
