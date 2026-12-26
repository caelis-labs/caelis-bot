package weixin

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// Never evict an old input ID or a sent/unknown delivery to make room for
// newer work. Stable buckets keep a new receipt from rewriting unrelated
// pages. The existing sidecar writer confirms every changed page before
// replacing the checkpoint, then retires only unreferenced files.
const (
	receiptBuckets   = 64
	receiptPageLimit = 2 << 20
)

type receiptIndex struct {
	Pages   []string `json:"pages"`
	Inputs  int      `json:"inputs"`
	Outputs int      `json:"outputs"`
}

type receiptPage struct {
	Inputs  map[string]string   `json:"inputs"`
	Outputs map[string]outbound `json:"outputs"`
}

func receiptBucket(key string) int {
	// Most keys are a digest plus a short prefix. Avoid a heap allocation
	// per key when rebuilding a page in a large history.
	var scratch [128]byte
	return int(sha256.Sum256(append(scratch[:0], key...))[0]) % receiptBuckets
}

// The scheduler checks the checkpoint even when no work was sent. Reuse
// only pages confirmed in this process and compare all values, including
// the two optional return codes, before skipping their serialization.
type receiptSnapshot struct {
	index   *receiptIndex
	inputs  map[string]string
	outputs map[string]savedOutput
}

type savedOutput struct {
	outbound
	ret, code       int
	hasRet, hasCode bool
}

func freezeOutput(out outbound) savedOutput {
	frozen := savedOutput{outbound: out}
	if out.Ret != nil {
		frozen.ret, frozen.hasRet, frozen.Ret = *out.Ret, true, nil
	}
	if out.ErrCode != nil {
		frozen.code, frozen.hasCode, frozen.ErrCode = *out.ErrCode, true, nil
	}
	return frozen
}

func snapshotReceipts(index *receiptIndex, doc document) *receiptSnapshot {
	if index == nil {
		return nil
	}
	s := &receiptSnapshot{index: index, inputs: maps.Clone(doc.Inputs), outputs: make(map[string]savedOutput, len(doc.Outputs))}
	for key, out := range doc.Outputs {
		s.outputs[key] = freezeOutput(out)
	}
	return s
}

// Count shared keys so a deletion paired with an insertion cannot look
// like an unchanged map. Only changed keys need hashing on an idle poll.
func markReceiptChanges[T any, V comparable](dirty *[receiptBuckets]bool, before map[string]V, after map[string]T, freeze func(T) V) {
	shared := 0
	for key, value := range after {
		if old, ok := before[key]; ok {
			shared++
			if old == freeze(value) {
				continue
			}
		}
		dirty[receiptBucket(key)] = true
	}
	if shared == len(before) {
		return
	}
	for key := range before {
		if _, ok := after[key]; !ok {
			dirty[receiptBucket(key)] = true
		}
	}
}

func (previous *receiptSnapshot) encode(doc document, payloads map[string]json.RawMessage) (*receiptIndex, error) {
	var dirty [receiptBuckets]bool
	if previous != nil {
		markReceiptChanges(&dirty, previous.inputs, doc.Inputs, func(v string) string { return v })
		markReceiptChanges(&dirty, previous.outputs, doc.Outputs, freezeOutput)
		for i, id := range previous.index.Pages {
			if !dirty[i] && id != "" {
				payloads[id] = nil // retain the confirmed file during cleanup
			}
		}
		if dirty == [receiptBuckets]bool{} {
			return previous.index, nil
		}
	}

	index := &receiptIndex{Pages: make([]string, receiptBuckets), Inputs: len(doc.Inputs), Outputs: len(doc.Outputs)}
	var buckets [receiptBuckets]*receiptPage
	for i := range buckets {
		if previous != nil && !dirty[i] {
			index.Pages[i] = previous.index.Pages[i]
			continue
		}
		buckets[i] = &receiptPage{Inputs: make(map[string]string), Outputs: make(map[string]outbound)}
	}
	for key, state := range doc.Inputs {
		if page := buckets[receiptBucket(key)]; page != nil {
			page.Inputs[key] = state
		}
	}
	for key, value := range doc.Outputs {
		if page := buckets[receiptBucket(key)]; page != nil {
			page.Outputs[key] = value
		}
	}
	for i, page := range buckets {
		if page == nil || len(page.Inputs)+len(page.Outputs) == 0 {
			continue
		}
		raw, err := json.Marshal(page)
		if err != nil || len(raw)+1 > receiptPageLimit {
			return nil, errors.New("weixin_receipt_page_unavailable")
		}
		id := textDigest(string(raw))
		payloads[id] = raw
		index.Pages[i] = id
	}
	return index, nil
}

func validReceipts(inputs map[string]string, outputs map[string]outbound) bool {
	if !textchannel.ValidInputReceipts(inputs) || outputs == nil {
		return false
	}
	for key, out := range outputs {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(out.State) == "" {
			return false
		}
	}
	return true
}

func (b *Bridge) loadReceipts() error {
	doc := &b.state
	index := doc.Receipts
	invalid := errors.New("weixin_receipts_unavailable")
	switch doc.Version {
	case inlineCheckpointVersion, payloadCheckpointVersion:
		if index != nil || !validReceipts(doc.Inputs, doc.Outputs) {
			return invalid
		}
		return nil
	case receiptCheckpointVersion:
		if index == nil || len(index.Pages) != receiptBuckets || doc.Inputs != nil || doc.Outputs != nil {
			return invalid
		}
	default:
		return invalid
	}
	inputs, outputs := make(map[string]string), make(map[string]outbound)
	for i, id := range index.Pages {
		if id == "" {
			continue
		}
		var page receiptPage
		if err := b.readPayload(id, receiptPageLimit, &page); err != nil {
			return err
		}
		if !validReceipts(page.Inputs, page.Outputs) || len(page.Inputs)+len(page.Outputs) == 0 {
			return invalid
		}
		for key := range page.Inputs {
			if receiptBucket(key) != i {
				return invalid
			}
		}
		for key := range page.Outputs {
			if receiptBucket(key) != i {
				return invalid
			}
		}
		maps.Copy(inputs, page.Inputs)
		maps.Copy(outputs, page.Outputs)
	}
	if len(inputs) != index.Inputs || len(outputs) != index.Outputs {
		return invalid
	}
	doc.Inputs, doc.Outputs, doc.Receipts = inputs, outputs, nil
	return nil
}
