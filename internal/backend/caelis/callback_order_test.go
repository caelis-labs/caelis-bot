package caelis

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestCaelisCallbackTurnTransientProgressBeforeCanonicalFinal(t *testing.T) {
	for _, transientHasTime := range []bool{false, true} {
		name := "transientWithoutOccurredAt"
		if transientHasTime {
			name = "transientWithOccurredAt"
		}
		t.Run(name, func(t *testing.T) {
			s := fixtureSession(t, func(http.ResponseWriter, *http.Request) {})
			s.state.StoreID = "synthetic-store"
			const turnID = "turn-10000000-0000-4000-8000-000000001747"
			s.state.Operations["callback-wake-1747"] = journal{
				Path:      "/sessions/main/prompt",
				Scheduled: true,
				Outcome:   "accepted",
			}
			v := s.state.Views["main"]
			scope := inputScope{InstanceID: s.state.InstanceID, SessionID: "main"}

			chatPath := filepath.Join(t.TempDir(), "chat.sqlite")
			service := backend.NewService(s, nil, nil, nil, nil)
			service.ConfigureChat(chatPath)

			now := time.Now().Truncate(time.Microsecond)
			tWake := now.Add(-10 * time.Second)
			tP1 := now.Add(-8 * time.Second)
			tP2 := now.Add(-4 * time.Second)
			tFinal := now.Add(-500 * time.Millisecond)

			uUpdate := json.RawMessage(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"1 unread callback"}}`)
			p1Update := json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m-p1","content":{"type":"text","text":"我会核对原发布流水线、GitHub Latest 和三平台制品的状态。"}}`)
			toolUpdate := json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"tc-1","name":"RunCommand","status":"in_progress"}`)
			p2Update := json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m-p2","content":{"type":"text","text":"流水线与签名均已核对完成。"}}`)
			finalUpdate := json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m-final","content":{"type":"text","text":"Caelis Bot v0.29.0 已正式发布"}}`)

			var p1At, p2At *time.Time
			if transientHasTime {
				p1At, p2At = &tP1, &tP2
			}
			events := []wire.Envelope{
				{EventId: pointer("ev-u"), SessionId: pointer("main"), TurnId: pointer(turnID), InputOperationId: pointer("callback-wake-1747"), OccurredAt: &tWake, Delivery: wire.Delivery{Mode: wire.DeliveryModeCanonical}, Update: &uUpdate},
				{EventId: pointer("ev-p1"), SessionId: pointer("main"), TurnId: pointer(turnID), OccurredAt: p1At, Delivery: wire.Delivery{Mode: wire.DeliveryModeTransient}, Update: &p1Update},
				{EventId: pointer("ev-tool"), SessionId: pointer("main"), TurnId: pointer(turnID), Delivery: wire.Delivery{Mode: wire.DeliveryModeCanonical}, Update: &toolUpdate},
				{EventId: pointer("ev-p2"), SessionId: pointer("main"), TurnId: pointer(turnID), OccurredAt: p2At, Delivery: wire.Delivery{Mode: wire.DeliveryModeTransient}, Update: &p2Update},
				{EventId: pointer("ev-final"), SessionId: pointer("main"), TurnId: pointer(turnID), OccurredAt: &tFinal, Final: pointer(true), Delivery: wire.Delivery{Mode: wire.DeliveryModeCanonical}, Update: &finalUpdate},
				{EventId: pointer("ev-done"), Kind: "caelis/lifecycle", SessionId: pointer("main"), TurnId: pointer(turnID), OccurredAt: &tFinal, Delivery: wire.Delivery{Mode: wire.DeliveryModeCanonical}, Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			}
			for _, e := range events {
				s.applyScheduledEnvelope(v, e, scope)
			}

			// Live release after callback completion.
			service.ObserveChat(s.Snapshot())
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			wantTexts := []string{
				"我会核对原发布流水线、GitHub Latest 和三平台制品的状态。",
				"流水线与签名均已核对完成。",
				"Caelis Bot v0.29.0 已正式发布",
			}
			var live []api.Item
			waitAcceptance(t, ctx, func() bool {
				live = service.ChatSnapshot(0, "", "").Snapshot.Items
				return len(live) == 3
			})
			for i, want := range wantTexts {
				if live[i].Text != want {
					t.Fatalf("live Caelis callback order inverted at [%d]: got %q (seenAt=%d), want %q; all=%+v",
						i, live[i].Text, live[i].SeenAt, want, live)
				}
			}
			if err := service.Shutdown(); err != nil {
				t.Fatal(err)
			}

			// Reopen and replay canonical final only; original progress + final order must hold.
			reopened := backend.NewService(s, nil, nil, nil, nil)
			reopened.ConfigureChat(chatPath)
			defer reopened.Shutdown()
			var after []api.Item
			waitAcceptance(t, ctx, func() bool {
				after = reopened.ChatSnapshot(0, "", "").Snapshot.Items
				return len(after) == 3
			})
			reopened.ObserveChat(api.Snapshot{
				ChatOwner: s.chatOwner("main"),
				Items: []api.Item{{
					ID:        turnID + "/assistant/m-final",
					ChatOwner: s.chatOwner("main"),
					TurnKey:   turnID,
					Kind:      "assistant",
					Status:    "completed",
					Text:      "Caelis Bot v0.29.0 已正式发布",
					SeenAt:    tFinal.Add(-2 * time.Second).UnixMicro(),
				}},
			})
			after = reopened.ChatSnapshot(0, "", "").Snapshot.Items
			for i, want := range wantTexts {
				if after[i].Text != want {
					t.Fatalf("reopened Caelis callback order inverted at [%d]: got %q, want %q; all=%+v",
						i, after[i].Text, want, after)
				}
			}
		})
	}
}
