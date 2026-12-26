package weixin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestReceiptOverflowRetainsOriginalIDsAndChangesOnlyAffectedPages(t *testing.T) {
	root := t.TempDir()
	open := func() *Bridge {
		t.Helper()
		b, err := Open(root, Host{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		return b
	}
	b := open()
	seedPagedReceipts(b)
	if raw, err := json.Marshal(b.state); err != nil || len(raw) <= weixinCheckpointLimit {
		t.Fatal("fixture needs to exceed the original limit")
	}
	if err := b.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	index := func() *receiptIndex {
		t.Helper()
		var doc document
		data, err := os.ReadFile(b.path)
		if err != nil || len(data) > weixinCheckpointLimit || json.Unmarshal(data, &doc) != nil || doc.Version != receiptCheckpointVersion || doc.Receipts == nil {
			t.Fatal("missing bounded index", err)
		}
		return doc.Receipts
	}
	first := index()
	b.Close()
	restored := open()
	if !reflect.DeepEqual(restored.state.Inputs, b.state.Inputs) || !reflect.DeepEqual(restored.state.Outputs, b.state.Outputs) {
		t.Fatal("accepted or unresolved receipt changed on reopen")
	}
	restored.state.Inputs["pending"] = "handled"
	restored.state.Delivery.Queue = []queuedDelivery{{Key: "card", Projection: &deliveryProjection{Item: api.Item{Kind: "assistant", Text: "fixture"}}}}
	if err := restored.saveLocked(); err != nil {
		t.Fatal(err)
	}
	next := index()
	for i, id := range first.Pages {
		if (next.Pages[i] != id) != (i == receiptBucket("pending")) {
			t.Fatal("unrelated page changed or new receipt was lost", i)
		}
	}
	restored.Close()
	final := open()
	if final.state.Inputs["pending"] != "handled" || final.state.Outputs["original"] != b.state.Outputs["original"] ||
		len(final.state.Delivery.Queue) != 1 || final.state.Delivery.Queue[0].Projection == nil {
		t.Fatal("receipt and delivery sidecars did not recover together")
	}
}

func TestReceiptPagesFailClosedWithoutReplacingEarlierState(t *testing.T) {
	root := t.TempDir()
	b, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.state.Version = receiptCheckpointVersion
	b.state.Outputs["original"] = outbound{ClientID: "original", State: "unknown", Attempts: 1}
	if err := b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(b.path)
	if err != nil {
		t.Fatal(err)
	}
	b.state.Outputs["new"] = outbound{ClientID: "new", State: "accepted"}
	encoded, err := encodeCheckpoint(b.state, nil)
	payloads := encoded.payloads
	if err != nil {
		t.Fatal(err)
	}
	// Block a new immutable page before it can become the committed root.
	var blocked string
	for id := range payloads {
		path := filepath.Join(b.deliveryPayloadDir(), id+".json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			blocked = path
			break
		}
	}
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.saveLocked(); err == nil {
		t.Fatal("published a manifest with an unconfirmed page")
	}
	previous, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer previous.Close()
	if len(previous.state.Outputs) != 1 || previous.state.Outputs["original"].State != "unknown" {
		t.Fatal("prior checkpoint did not survive failed migration")
	}
	var doc document
	if err := json.Unmarshal(original, &doc); err != nil {
		t.Fatal(err)
	}
	id := doc.Receipts.Pages[receiptBucket("original")]
	if err := os.WriteFile(filepath.Join(b.deliveryPayloadDir(), id+".json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	damaged, err := Open(root, Host{})
	defer damaged.Close()
	if err == nil || !damaged.loadErr || damaged.saveLocked() == nil || damaged.PrepareUpdate() == nil {
		t.Fatal("damaged receipt page reopened as an empty ledger")
	}
	if after, err := os.ReadFile(b.path); err != nil || string(after) != string(original) {
		t.Fatal("recovery overwrote the original receipt index")
	}
}

func TestReceiptCacheKeepsPagesOnCursorChangeAndDetectsInPlaceEdits(t *testing.T) {
	root := t.TempDir()
	b, err := Open(root, Host{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.state.Version = receiptCheckpointVersion
	out := outbound{ClientID: "original", State: "unknown", Ret: new(1), ErrCode: new(2)}
	b.state.Outputs["send"] = out
	b.state.Inputs["input"] = "dispatching"
	save := func() {
		t.Helper()
		if err := b.saveLocked(); err != nil {
			t.Fatal(err)
		}
		check, err := Open(root, Host{})
		if err != nil {
			t.Fatal(err)
		}
		defer check.Close()
		if !reflect.DeepEqual(check.state.Inputs, b.state.Inputs) || !reflect.DeepEqual(check.state.Outputs, b.state.Outputs) || check.state.Cursor != b.state.Cursor {
			t.Fatal("a changed receipt was replaced by stale cached content")
		}
	}
	save()
	start := b.savedReceipts
	b.state.Cursor = "new-page"
	save()
	if start == nil || b.savedReceipts != start {
		t.Fatal("cursor-only update re-encoded the ledger")
	}
	*out.Ret = 0
	save()
	*out.ErrCode = 0
	save()
	out.ErrCode, out.Ret = nil, nil
	b.state.Outputs["send"] = out
	save()
	out.State = "accepted"
	b.state.Outputs["send"] = out
	save()
	b.state.Inputs["input"] = "handled"
	save()
	// Replacing a key without changing map size also retires the old page.
	const replacement = "replacement"
	if receiptBucket("input") == receiptBucket(replacement) || receiptBucket("send") == receiptBucket(replacement) {
		t.Fatal("fixture must replace a key across distinct buckets")
	}
	delete(b.state.Inputs, "input")
	b.state.Inputs[replacement] = "dispatching"
	updated, err := encodeCheckpoint(b.state, b.savedReceipts)
	if err != nil {
		t.Fatal(err)
	}
	kept := b.savedReceipts.index.Pages[receiptBucket("send")]
	if data, ok := updated.payloads[kept]; !ok || data != nil {
		t.Fatal("unchanged page was dropped or encoded again")
	}
	save()
}

func seedPagedReceipts(b *Bridge) {
	b.state.BotID, b.state.OwnerID, b.state.BaseURL, b.state.Binding = "bot", "peer", defaultBase, "fixture"
	// Long-lived profiles can overflow the root even with no messages queued.
	for i := range 9000 {
		id := b.inputIDLocked(wireID(fmt.Sprintf("%019d", i)))
		b.state.Inputs[id] = "accepted"
		b.state.Outputs["assistant:"+id] = outbound{State: "accepted", ClientID: "caelis-weixin-" + id,
			ContextToken: strings.Repeat("c", 96), Digest: textDigest(id), MessageID: fmt.Sprintf("%019d", i), Attempts: 1}
	}
	b.state.Inputs["pending"] = "dispatching"
	b.state.Outputs["original"] = outbound{ClientID: "uncertain", State: "unknown", Attempts: 1}
}

func BenchmarkIdleReceiptCheckpoint(b *testing.B) {
	for _, cache := range []bool{false, true} {
		b.Run(fmt.Sprintf("cache=%t", cache), func(b *testing.B) { benchmarkIdleReceipts(b, cache) })
	}
}

func benchmarkIdleReceipts(b *testing.B, cache bool) {
	bridge, err := Open(b.TempDir(), Host{})
	if err != nil {
		b.Fatal(err)
	}
	defer bridge.Close()
	seedPagedReceipts(bridge)
	bridge.state.Version = receiptCheckpointVersion
	if err := bridge.saveLocked(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if !cache {
			bridge.savedReceipts = nil
		}
		if err := bridge.saveLocked(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReceiptSingleCorrection(b *testing.B) {
	bridge := &Bridge{state: emptyDocument()}
	seedPagedReceipts(bridge)
	bridge.state.Version = receiptCheckpointVersion
	before, err := encodeCheckpoint(bridge.state, nil)
	if err != nil {
		b.Fatal(err)
	}
	previous := snapshotReceipts(before.receipts, bridge.state)
	bridge.state.Inputs["pending"] = "handled"
	for _, cache := range []bool{false, true} {
		b.Run(fmt.Sprintf("cache=%t", cache), func(b *testing.B) {
			base := previous
			if !cache {
				base = nil
			}
			b.ReportAllocs()
			var result checkpoint
			for b.Loop() {
				result, err = encodeCheckpoint(bridge.state, base)
				if err != nil {
					b.Fatal(err)
				}
			}
			var unchanged int
			for i, id := range result.receipts.Pages {
				if id == before.receipts.Pages[i] {
					unchanged += len(result.payloads[id])
				}
			}
			b.ReportMetric(float64(unchanged), "unchangedBytes/op")
		})
	}
}

func TestUpdateVerifiesCheckpointAndEveryReferencedPayload(t *testing.T) {
	for _, target := range []string{"root", "receipt", "delivery"} {
		for _, stage := range []string{"before-first-write", "after-write", "after-prepare"} {
			t.Run(target+"/"+stage, func(t *testing.T) {
				root := t.TempDir()
				b, err := Open(root, Host{})
				if err != nil {
					t.Fatal(err)
				}
				defer b.Close()
				b.state.Version = receiptCheckpointVersion
				b.state.Inputs["input"] = "accepted"
				b.state.Outputs["send"] = outbound{State: "unknown", ClientID: "original"}
				b.state.Delivery.Queue = []queuedDelivery{{Key: "card", Projection: &deliveryProjection{Item: api.Item{Kind: "assistant", Text: "fixture"}}}}
				if err := b.saveLocked(); err != nil {
					t.Fatal(err)
				}
				if stage == "before-first-write" {
					b.Close()
					b, err = Open(root, Host{})
					if err != nil {
						t.Fatal(err)
					}
					defer b.Close()
				}
				afterPrepare := stage == "after-prepare"
				if afterPrepare {
					if err := b.PrepareUpdate(); err != nil {
						t.Fatal(err)
					}
				}
				data, err := os.ReadFile(b.path)
				var written document
				if err != nil || json.Unmarshal(data, &written) != nil {
					t.Fatal("read checkpoint", err)
				}
				path := b.path
				if target == "receipt" {
					path = filepath.Join(b.deliveryPayloadDir(), written.Receipts.Pages[receiptBucket("input")]+".json")
				}
				if target == "delivery" {
					path = filepath.Join(b.deliveryPayloadDir(), written.Delivery.Queue[0].Payload+".json")
				}
				if afterPrepare {
					err = os.Remove(path)
				} else {
					err = os.WriteFile(path, []byte("{}"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				if afterPrepare {
					err = b.CloseForUpdate()
				} else {
					b.state.Cursor = "next"
					err = b.PrepareUpdate()
				}
				if err == nil {
					t.Fatal("update trusted a missing or damaged checkpoint")
				}
				if afterPrepare {
					return
				}
				if b.saveLocked() == nil {
					t.Fatal("accepted a new write over unverified state")
				}
				if read, err := os.ReadFile(path); err != nil || string(read) != "{}" {
					t.Fatal("replaced damaged state", err)
				}
				if b.state.Outputs["send"].State != "unknown" || b.state.Inputs["input"] != "accepted" {
					t.Fatal("lost original receipt")
				}
			})
		}
	}
}

func TestInvalidPagedReceiptStates(t *testing.T) {
	for _, field := range []string{"input", "output", "input_id", "output_id"} {
		t.Run(field, func(t *testing.T) {
			root := t.TempDir()
			b, err := Open(root, Host{})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.state.Version = receiptCheckpointVersion
			switch field {
			case "input":
				b.state.Inputs["original"] = ""
			case "output":
				b.state.Outputs["send"] = outbound{}
			case "input_id":
				b.state.Inputs[""] = "unknown"
			case "output_id":
				b.state.Outputs[""] = outbound{State: "unknown"}
			}
			// Give the malformed page a matching content digest. Integrity
			// alone cannot prove that an existing receipt has a state.
			if err := b.saveLocked(); err != nil {
				t.Fatal(err)
			}
			next, err := Open(root, Host{})
			defer next.Close()
			if err == nil || !next.loadErr || next.saveLocked() == nil {
				t.Fatal("invalid page was accepted or overwritten")
			}
		})
	}
}

func TestLegacyCheckpointsRequireAllReceiptFields(t *testing.T) {
	for _, version := range []int{inlineCheckpointVersion, payloadCheckpointVersion} {
		for _, missing := range []string{"valid", "inputs", "outputs", "version", "null_input", "empty_input", "missing_output_state"} {
			t.Run(fmt.Sprintf("v%d_%s", version, missing), func(t *testing.T) {
				root := t.TempDir()
				path := filepath.Join(root, "weixin.json")
				state := emptyDocument()
				state.Version = version
				state.BotID, state.OwnerID, state.BaseURL = "bot", "owner", defaultBase
				state.Inbox = []inbound{{ID: "original", Text: "synthetic input", ContextToken: "fixture"}}
				state.Inputs["original"] = "dispatching"
				state.Outputs["send"] = outbound{State: "unknown", ClientID: "original"}
				data, err := json.Marshal(state)
				if err != nil {
					t.Fatal(err)
				}
				var raw map[string]json.RawMessage
				if err = json.Unmarshal(data, &raw); err != nil {
					t.Fatal(err)
				}
				switch missing {
				case "null_input":
					raw["inputs"] = json.RawMessage(`{"original":null}`)
				case "empty_input":
					raw["inputs"] = json.RawMessage(`{"original":""}`)
				case "missing_output_state":
					raw["outputs"] = json.RawMessage(`{"send":{}}`)
				default:
					delete(raw, missing)
				}
				if data, err = json.Marshal(raw); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				var submits int
				b, err := Open(root, Host{
					Snapshot: func() api.Snapshot { return nativeInputSnapshot(api.Snapshot{Connection: "ready"}) },
					Recovery: func() api.RecoveryState { return api.RecoveryState{Fence: "fixture"} },
					Submit: func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error) {
						submits++
						return api.Receipt{Outcome: "unknown"}, nil
					},
				})
				defer b.Close()
				if err != nil {
					if missing == "valid" || !b.loadErr {
						t.Fatal(err)
					}
					return
				}
				b.dispatch(t.Context())
				if missing != "valid" || submits != 0 || b.state.Outputs["send"].State != "unknown" {
					t.Fatalf("missing=%s accepted damaged checkpoint; attempts on original dispatching input=%d, unknown outcome retained=%v", missing, submits, b.state.Outputs["send"].State == "unknown")
				}
			})
		}
	}
}
