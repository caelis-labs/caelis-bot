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
	var routes []string
	template := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			routes = append(routes, r.URL.Path)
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
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, body any) {
			data, _ := json.Marshal(body)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		send("caelis.control.bootstrap", wire.SessionState{SessionId: "main", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: pointer("history")})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: pointer("history"), Events: []wire.Envelope{{
			EventId: pointer("old-reply"), SessionId: pointer("main"), TurnId: pointer(originalTurn), Update: &update, Final: pointer(true),
		}}})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: pointer("history"), Page: pointer(1)})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
	})
	dir := filepath.Dir(template.path)
	template.state.StoreID = "same-store"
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
		snapshot := session.Snapshot()
		if snapshot.ChatOwner == "" || len(snapshot.Items) != 1 || snapshot.Items[0].ChatOwner != snapshot.ChatOwner {
			t.Fatalf("missing scoped history: %+v", snapshot)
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
				return len(service.ChatSnapshot(0, "", "").Snapshot.Items) == 1
			})
			source := api.ChatID(snapshot.ChatOwner, snapshot.Items[0].ID)
			receipt, err := service.SubmitChatAnswers(t.Context(), "test-card-action", "synthetic follow-up", source)
			if err != nil || receipt.Outcome != "accepted" || len(routes) != 1 || !strings.HasSuffix(routes[0], "/sessions/main/prompt") {
				t.Fatal("original Session dispatch failed", receipt, err, routes)
			}
			session.state.Session.SessionId = "new-resident"
			session.state.Views["new-resident"] = &view{State: wire.SessionState{SessionId: "new-resident"}}
			receipt, err = service.SubmitChatAnswers(t.Context(), "test-new-resident", "synthetic follow-up", source)
			if err != nil || receipt.Outcome != "rejected" || len(routes) != 1 {
				t.Fatal("old item routed to new Session", receipt, err, routes)
			}
		}
		if err := service.Shutdown(); err != nil {
			t.Fatal(err)
		}
	}
}
