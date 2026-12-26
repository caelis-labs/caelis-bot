package weixin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const (
	inlineCheckpointVersion  = 1
	payloadCheckpointVersion = 2
	receiptCheckpointVersion = 3
	weixinCheckpointLimit    = 4 << 20
	deliveryPayloadLimit     = 16 << 20
	inlineDeliveryBytes      = 4 << 10
)

type deliveryPayload struct {
	Body       string              `json:"body,omitempty"`
	Projection *deliveryProjection `json:"projection,omitempty"`
	Parts      []string            `json:"parts,omitempty"`
	BodyIsPart bool                `json:"bodyIsPart,omitempty"`
}

type checkpoint struct {
	data     json.RawMessage
	payloads map[string]json.RawMessage
	receipts *receiptIndex
}

func encodeCheckpoint(doc document, previous *receiptSnapshot) (checkpoint, error) {
	paged := doc.Version == receiptCheckpointVersion || previous != nil && (len(doc.Inputs) != 0 || len(doc.Outputs) != 0)
	doc.Version = inlineCheckpointVersion
	doc.Delivery.Queue = slices.Clone(doc.Delivery.Queue)
	payloads := make(map[string]json.RawMessage)
	externalize := func(q *queuedDelivery) error {
		payload := deliveryPayload{Body: q.Body, Projection: q.Projection, Parts: q.Parts}
		if len(q.Parts) == 1 && q.Parts[0] == q.Body {
			payload.Parts, payload.BodyIsPart = nil, true
		}
		data, err := json.Marshal(payload)
		if err != nil || len(data)+1 > deliveryPayloadLimit {
			return errors.New("weixin_delivery_payload_unavailable")
		}
		id := textDigest(string(data))
		payloads[id] = data
		q.Body, q.Projection, q.Parts, q.Payload = "", nil, nil, id
		doc.Version = payloadCheckpointVersion
		return nil
	}
	for i := range doc.Delivery.Queue {
		q := &doc.Delivery.Queue[i]
		if q.Projection != nil {
			if err := externalize(q); err != nil {
				return checkpoint{}, err
			}
		}
	}
	// Keep profiles readable by older versions until the original checkpoint
	// would overflow. Once migrated, avoid serializing the whole ledger twice.
	if !paged {
		data, err := json.Marshal(doc)
		if err != nil || len(data)+1 <= weixinCheckpointLimit {
			return checkpoint{data: data, payloads: payloads}, err
		}
	}
	// Keep ordinary replies and frozen parts inline for older readers. A
	// projected backlog can still use sidecars when its inline form exceeds
	// the checkpoint cap. Readers from before v2 cannot load sidecars.
	changed := false
	for i := range doc.Delivery.Queue {
		q := &doc.Delivery.Queue[i]
		if q.Projected && q.Payload == "" && (len(q.Body) > inlineDeliveryBytes || len(q.Parts) > 1) {
			if err := externalize(q); err != nil {
				return checkpoint{}, err
			}
			changed = true
		}
	}
	if changed && !paged {
		data, err := json.Marshal(doc)
		if err != nil || len(data)+1 <= weixinCheckpointLimit {
			return checkpoint{data: data, payloads: payloads}, err
		}
	}
	index, err := previous.encode(doc, payloads)
	if err != nil {
		return checkpoint{}, err
	}
	doc.Inputs, doc.Outputs = nil, nil
	doc.Version, doc.Receipts = receiptCheckpointVersion, index
	data, err := json.Marshal(doc)
	if err != nil || len(data)+1 > weixinCheckpointLimit {
		return checkpoint{}, errors.New("weixin_state_unavailable")
	}
	return checkpoint{data: data, payloads: payloads, receipts: index}, nil
}

func validDeliveryPayloadID(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}

func (b *Bridge) deliveryPayloadDir() string {
	return b.path + ".delivery"
}

func (b *Bridge) loadDeliveryPayloads() error {
	for i := range b.state.Delivery.Queue {
		q := &b.state.Delivery.Queue[i]
		if q.Payload == "" {
			continue // Read inline fields from legacy checkpoints.
		}
		if q.Body != "" || q.Projection != nil || len(q.Parts) != 0 {
			return errors.New("weixin_delivery_payload_unavailable")
		}
		var payload deliveryPayload
		if err := b.readPayload(q.Payload, deliveryPayloadLimit, &payload); err != nil {
			return err
		}
		if payload.Body == "" && payload.Projection == nil && len(payload.Parts) == 0 {
			return errors.New("weixin_delivery_payload_unavailable")
		}
		q.Body, q.Projection, q.Parts, q.Payload = payload.Body, payload.Projection, payload.Parts, ""
		if payload.BodyIsPart {
			q.Parts = []string{q.Body}
		}
	}
	return nil
}

func (b *Bridge) readPayload(id string, limit int64, target any) error {
	if !validDeliveryPayloadID(id) {
		return errors.New("weixin_delivery_payload_unavailable")
	}
	_, err := readCheckpointFile(filepath.Join(b.deliveryPayloadDir(), id+".json"), id, limit, target)
	return err
}

// The root's first read establishes its digest. Referenced files and later
// handoffs must match their recorded digest. A nil target verifies bytes only.
func readCheckpointFile(path, expected string, limit int64, target any) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return "", errors.New("weixin_delivery_payload_unavailable")
	}
	sum := sha256.Sum256(bytes.TrimSuffix(data, []byte("\n")))
	digest := hex.EncodeToString(sum[:])
	if expected != "" && digest != expected || target != nil && json.Unmarshal(data, target) != nil {
		return "", errors.New("weixin_delivery_payload_unavailable")
	}
	return digest, nil
}

// Publish immutable bodies before the checkpoint references them. An earlier
// checkpoint can still reopen if a payload write or the replacement fails.
func (b *Bridge) writeCheckpoint(data json.RawMessage, payloads map[string]json.RawMessage) error {
	dir := b.deliveryPayloadDir()
	if err := b.confirmDeliveryPayloads(dir, payloads); err != nil {
		// Neither sidecar durability failure implies checkpoint replacement.
		return &localstate.WriteError{Stage: "delivery_payload", Err: err}
	}
	if err := localstate.WriteConfirmed(b.path, data); err != nil {
		return err
	}
	// The new checkpoint is authoritative. Reclaim settled bodies and any
	// unreferenced payloads left between a payload write and checkpoint commit.
	files, _ := os.ReadDir(dir)
	for _, file := range files {
		id, suffix := strings.CutSuffix(file.Name(), ".json")
		if _, keep := payloads[id]; keep || !suffix || !validDeliveryPayloadID(id) || file.IsDir() {
			continue
		}
		if os.Remove(filepath.Join(dir, file.Name())) == nil {
			delete(b.deliveryPayloads, id)
		}
	}
	return nil
}

// Confirm files and their directory entry before the checkpoint can depend on
// them. A readable file with the right digest can still be the result of a
// rename whose parent sync failed.
func (b *Bridge) confirmDeliveryPayloads(dir string, payloads map[string]json.RawMessage) error {
	if b.deliveryPayloadPath != dir {
		b.deliveryPayloadPath = dir
		b.deliveryPayloads = make(map[string]bool)
		b.deliveryPayloadDirConfirmed = false
	}
	for id, body := range payloads {
		if b.deliveryPayloads[id] {
			continue
		}
		if body == nil {
			return errors.New("weixin_unconfirmed_payload")
		}
		if err := localstate.WriteConfirmed(filepath.Join(dir, id+".json"), body); err != nil {
			return err
		}
		b.deliveryPayloads[id] = true
	}
	// The sidecar directory is itself a sibling of the main checkpoint.
	// Confirm its entry in the profile before replacing the checkpoint.
	if len(payloads) > 0 && !b.deliveryPayloadDirConfirmed {
		if err := localstate.SyncParent(dir); err != nil {
			return err
		}
		b.deliveryPayloadDirConfirmed = true
	}
	return nil
}
