package caelis

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const receiptBatch = 256

// Cache only receipts without mutable fields. A changed or deleted entry invalidates
// the group. Pending, mutable and richer records are encoded on every save.
type receiptKey struct {
	path, outcome, digest, turn, selection string
	source                                 wire.SessionSource
	rules                                  bool
}

func (j journal) receiptKey() (receiptKey, bool) {
	if (j.Outcome != "committed" && j.Outcome != "accepted") ||
		j.ManualMCP != nil || j.SystemSource != "" || j.SystemFingerprint != "" || j.StopTarget != nil || j.Work != nil ||
		j.OriginRequests != nil || j.OriginOwner != "" || j.ReceiptID != "" || j.Dream ||
		j.HostNotice || j.PendingInput != nil || j.Scheduled || j.Body != nil ||
		j.Resource != "" || j.Source.AuthorizedSource != nil || j.Source.GrantId != nil || j.RenewalDeferred {
		return receiptKey{}, false
	}
	return receiptKey{j.Path, j.Outcome, j.Digest, j.TurnID, j.SelectionHash, j.Source, j.WorkspaceRules}, true
}

// The receipt blocks are ordinary JSON objects in V2 and arrays of
// independently packed batches in V3. Both belong to the same bounded
// document as the live operations. A writer may still hold any earlier
// combination of these immutable blocks.
type encodedReceipts struct {
	version  receiptVersion
	settled  map[string]receiptKey
	blocks   []historyBlock
	expanded int
}

// Validate a batch against the authoritative operation journal. Deleting an
// operation and adding another one cannot preserve the old group by accident.
func (c encodedReceipts) changes(live map[string]journal, packed bool) (map[string]journal, bool) {
	if len(c.blocks) == 0 || (c.expanded != 0) != packed || len(live) < len(c.settled) {
		return nil, false
	}
	var extra map[string]journal
	for id, j := range live {
		if prior, found := c.settled[id]; found {
			if key, ok := j.receiptKey(); !ok || prior != key {
				return nil, false
			}
			continue
		}
		if extra == nil {
			extra = make(map[string]journal, len(live)-len(c.settled))
		}
		extra[id] = j
	}
	return extra, len(live)-len(extra) == len(c.settled)
}

// Seal only newly settled operations. The first load can supply many
// batches at once. Later saves never need to rewrite or recompress an older
// group merely because the journal has crossed another batch boundary.
func (c *encodedReceipts) seal(live map[string]journal, encoder *historyEncoder) (map[string]journal, error) {
	if len(live) < receiptBatch {
		return live, nil
	}
	eligible := 0
	for _, j := range live {
		if _, ok := j.receiptKey(); ok {
			eligible++
		}
	}
	if eligible < receiptBatch || (len(c.blocks) == 0 && eligible < len(live)/2) {
		return live, nil
	}
	stable := live
	var extra map[string]journal
	if eligible < len(live) {
		stable = make(map[string]journal, eligible)
		extra = make(map[string]journal, len(live)-eligible)
		for id, j := range live {
			if _, ok := j.receiptKey(); ok {
				stable[id] = j
			} else {
				extra[id] = j
			}
		}
	}
	var block historyBlock
	var err error
	if encoder == nil {
		block.data, err = json.Marshal(stable)
	} else {
		block, err = encoder.packPage(stable)
	}
	if err != nil {
		return nil, err
	}
	if c.expanded+block.size > bindingMemoryLimit {
		return nil, errBindingSize
	}
	if c.settled == nil {
		c.settled = make(map[string]receiptKey, len(stable))
	}
	for id, j := range stable {
		c.settled[id], _ = j.receiptKey()
	}
	if len(c.blocks) != 0 {
		block.data[0] = ','
	}
	c.blocks = append(c.blocks, block)
	c.expanded += block.size
	return extra, nil
}

func (c *encodedReceipts) appendTo(parts [][]byte, live map[string]journal, encoder *historyEncoder) ([][]byte, error) {
	extra, ok := c.changes(live, encoder != nil)
	if !ok {
		*c = encodedReceipts{}
		extra = live
	}
	extra, err := c.seal(extra, encoder)
	if err != nil {
		return nil, err
	}
	if encoder == nil && len(c.blocks) != 0 {
		parts = appendBlocks(parts, c.blocks)
		if len(extra) == 0 {
			return parts, nil
		}
		// The mutable suffix closes the last V2 object.
		last := len(parts) - 1
		parts[last] = parts[last][:len(parts[last])-1]
	}
	if len(c.blocks) != 0 && extra == nil {
		extra = map[string]journal{}
	}
	raw, err := json.Marshal(extra)
	if err != nil {
		return nil, err
	}
	if len(c.blocks) == 0 {
		return append(parts, raw), nil
	}
	if encoder == nil {
		raw[0] = ','
		return append(parts, raw), nil
	}
	last := c.blocks[len(c.blocks)-1]
	c.version = receiptVersion{batch: &last.data[0], live: sha256.Sum256(raw)}
	parts = append(parts, raw, []byte(`,"settled":`))
	return appendBlocks(parts, c.blocks), nil
}

// The live journal and all packed groups must be disjoint and complete.
func restoreReceipts(b *binding, count *int, pages [][]byte, budget *int) error {
	if count == nil || *count < len(b.Operations) {
		return errBindingHistory
	}
	for _, page := range pages {
		raw, err := expandPage(page, budget)
		if err != nil {
			return err
		}
		var settled map[string]journal
		if json.Unmarshal(raw, &settled) != nil || len(settled) == 0 {
			return errBindingHistory
		}
		if b.Operations == nil {
			b.Operations = make(map[string]journal, len(settled))
		}
		for id, j := range settled {
			if _, ok := j.receiptKey(); !ok {
				return errBindingHistory
			}
			if _, dup := b.Operations[id]; dup {
				return errBindingHistory
			}
			b.Operations[id] = j
		}
	}
	if *count != len(b.Operations) {
		return errBindingHistory
	}
	return nil
}
