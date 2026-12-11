package weixin

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestDeliveryCheckpointVersionTracksPayloadDependencies(t *testing.T) {
	state := emptyDocument()
	body := strings.Repeat("Original plain result. ", 280)
	parts := chunks(body)
	state.Delivery.Queue = []queuedDelivery{{Key: "item:original", Body: body, Parts: parts}}
	state.Outputs["item:original:0"] = outbound{ClientID: "original-client", State: "accepted", Attempts: 1}
	check := func(wantVersion, wantPayloads int) {
		t.Helper()
		data, payloads, err := encodeCheckpoint(state)
		if err != nil {
			t.Fatal(err)
		}
		var saved document
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		if saved.Version != wantVersion || len(payloads) != wantPayloads {
			t.Fatalf("checkpoint version=%d, sidecars=%d", saved.Version, len(payloads))
		}
		q := saved.Delivery.Queue[0]
		if q.Body != body || !slices.Equal(q.Parts, parts) || q.Payload != "" || saved.Outputs["item:original:0"] != state.Outputs["item:original:0"] {
			t.Fatal("ordinary body, frozen parts, or original receipt moved")
		}
		if wantPayloads > 0 && !validDeliveryPayloadID(saved.Delivery.Queue[1].Payload) {
			t.Fatal("v2 checkpoint lost its required payload reference")
		}
	}
	check(inlineCheckpointVersion, 0)
	state.Delivery.Queue = append(state.Delivery.Queue, queuedDelivery{
		Key: "item:card", Projection: &deliveryProjection{Item: api.Item{Kind: "assistant", Text: "<a2ui>\nretained\n</a2ui>"}},
	})
	check(payloadCheckpointVersion, 1)
	state.Delivery.Queue = state.Delivery.Queue[:1]
	state.Version = payloadCheckpointVersion
	check(inlineCheckpointVersion, 0)
}
