package caelis

import (
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

const (
	receiptBatch      = 256
	receiptCacheLimit = 8 << 20
	maxCachedReceipts = 32 << 10
)

// Cache only receipts without mutable fields. A changed or deleted entry invalidates
// the group. Pending, mutable and richer records are encoded on every save.
type receiptKey struct {
	path, outcome, digest, turn, selection string
	source                                 wire.SessionSource
	rules                                  bool
}

func (j journal) receiptKey() (receiptKey, bool) {
	if (j.Outcome != "committed" && j.Outcome != "accepted") ||
		j.ManualMCP != nil || j.SystemSource != "" || j.StopTarget != nil || j.Work != nil ||
		j.OriginRequests != nil || j.OriginOwner != "" || j.ReceiptID != "" || j.Dream ||
		j.HostNotice || j.PendingInput != nil || j.Scheduled || j.Body != nil ||
		j.Resource != "" || j.Source.AuthorizedSource != nil || j.Source.GrantId != nil || j.RenewalDeferred {
		return receiptKey{}, false
	}
	return receiptKey{j.Path, j.Outcome, j.Digest, j.TurnID, j.SelectionHash, j.Source, j.WorkspaceRules}, true
}

type encodedReceipts struct {
	settled map[string]receiptKey
	body    []byte
}

// Rebuild after another batch settles. A key missing from live must never
// reappear just because a new key was added in the same checkpoint.
func (c encodedReceipts) changes(live map[string]journal) (map[string]journal, bool) {
	if c.body == nil || len(live) < len(c.settled) {
		return nil, false
	}
	extra := make(map[string]journal, len(live)-len(c.settled))
	added := 0
	for id, j := range live {
		key, ok := j.receiptKey()
		if prior, found := c.settled[id]; found {
			if !ok || prior != key {
				return nil, false
			}
			continue
		}
		if ok {
			added++
			if added >= receiptBatch {
				return nil, false
			}
		}
		extra[id] = j
	}
	return extra, len(live)-len(extra) == len(c.settled)
}

func (c *encodedReceipts) rebuild(live map[string]journal) (map[string]journal, error) {
	*c = encodedReceipts{}
	// Avoid copying live intent maps when almost everything is mutable.
	eligible := 0
	for _, j := range live {
		if _, ok := j.receiptKey(); ok {
			eligible++
		}
	}
	if eligible < receiptBatch || eligible < len(live)/2 {
		return live, nil
	}
	settled := make(map[string]receiptKey, eligible)
	stable := live
	var extra map[string]journal
	if eligible < len(live) {
		stable = make(map[string]journal, eligible)
		extra = make(map[string]journal, len(live)-eligible)
	}
	for id, j := range live {
		if key, ok := j.receiptKey(); ok {
			settled[id] = key
			if extra != nil {
				stable[id] = j
			}
		} else {
			extra[id] = j
		}
	}
	data, err := json.Marshal(stable)
	if err != nil {
		return nil, err
	}
	if len(data) > receiptCacheLimit {
		return live, nil
	}
	c.settled, c.body = settled, data
	return extra, nil
}

func (c *encodedReceipts) appendTo(parts [][]byte, live map[string]journal) ([][]byte, error) {
	// Bound both the comparison map and its wire bytes. The normal encoder
	// remains valid at every size, including nil vs empty maps.
	extra := live
	if len(live) < receiptBatch || len(live) > maxCachedReceipts {
		*c = encodedReceipts{}
	} else if changes, ok := c.changes(live); ok {
		extra = changes
	} else {
		var err error
		if extra, err = c.rebuild(live); err != nil {
			return nil, err
		}
	}
	if c.body != nil && len(extra) == 0 {
		return append(parts, c.body), nil
	}
	raw, err := json.Marshal(extra)
	if err != nil {
		return nil, err
	}
	if c.body != nil {
		// Join two nonempty, disjoint JSON objects. Only the new bytes are
		// writable. The old publication may still be finishing on disk.
		parts = append(parts, c.body[:len(c.body)-1])
		raw[0] = ','
	}
	return append(parts, raw), nil
}
