package weixin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
		savedCheckpoint, err := encodeCheckpoint(state, nil)
		data, payloads := savedCheckpoint.data, savedCheckpoint.payloads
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

func TestDeliveryCheckpointConfirmsExistingSidecarOnce(t *testing.T) {
	b, err := Open(t.TempDir(), Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.state.Delivery.Queue = []queuedDelivery{{
		Key: "item:card", Projection: &deliveryProjection{Item: api.Item{Kind: "assistant", Text: "<a2ui>fixture</a2ui>"}},
	}}
	encoded, err := encodeCheckpoint(b.state, nil)
	payloads := encoded.payloads
	if err != nil || len(payloads) != 1 {
		t.Fatalf("expected one sidecar, got %d: %v", len(payloads), err)
	}
	dir := b.deliveryPayloadDir()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var path string
	for id, body := range payloads {
		path = filepath.Join(dir, id+".json")
		if err := os.WriteFile(path, append(slices.Clone(body), '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A matching file may be visible after an earlier publication failed.
	stamp := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	modTime := func() time.Time {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}
	unconfirmed := modTime()
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if modTime().Equal(unconfirmed) {
		t.Fatal("first checkpoint reused an unconfirmed sidecar")
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	confirmed := modTime()

	b.state.Cursor = "fixture-next-page"
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if !modTime().Equal(confirmed) {
		t.Fatal("changed checkpoint rewrote a confirmed sidecar")
	}
}
