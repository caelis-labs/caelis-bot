// Package workerread carries an explicit result retrieval through Bot's host
// adapters. The execution owner retains its own native state and update.
package workerread

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type Scope struct {
	// ResultOnly selects the current execution's proven deliverable. An empty
	// fingerprint means the caller must not acknowledge or present a result.
	ResultOnly bool
	// Observed supplies the fresh owner sample for a summary-only check.
	// This check never requests or confirms delivery of another result.
	Observed *api.WorkState
	// Preview and single-message requests cannot verify a full result.
	Partial bool
	// ResultFingerprint covers the complete ordered history and its execution.
	ResultFingerprint string
	// Snapshot is adapter-owned and never serialized.
	Snapshot any
	// Collection binds delivery across pages to the observation made by the owner.
	Collection *Collection
	// Confirm takes proof of the complete assistant messages returned by Bot.
	Confirm func(Proof)
	// ConfirmReport belongs to the task ledger. Only the delivery of all
	// full pages of this fingerprint can retire an unsent completion notice.
	ConfirmReport func()
}

// ResultFingerprint binds the owner's execution and questions to the exact
// ordered messages exposed by read. Task.Result alone can be truncated. Encode
// one message at a time to avoid buffering an entire second transcript.
func ResultFingerprint(token string, messages []api.TaskConversationMessage) string {
	if token == "" || len(messages) == 0 {
		return ""
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.SetEscapeHTML(false)
	if err := enc.Encode("worker-result:" + token); err != nil {
		return ""
	}
	for i := range messages {
		if messages[i].ID == "" || messages[i].Role == "" || enc.Encode(&messages[i]) != nil {
			return ""
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

type scopeKey struct{}

func WithScope(ctx context.Context, read *Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, read)
}

func FromContext(ctx context.Context) *Scope {
	read, _ := ctx.Value(scopeKey{}).(*Scope)
	return read
}

// Proof identifies full delivered message text without sending it back.
type Proof map[string]string

// MessageLimit is the largest result page returned by bot_tasks read.
const MessageLimit = 20

// ResultLimit bounds proof retained across pages and sent to Worker peers.
const ResultLimit = 128

type Collection struct {
	Key      string `json:"key"`
	Required Proof  `json:"required"`
}

// BoundTo also fences the exact required set. A different result projected
// during history paging cannot borrow coverage from the earlier collection.
func (c Collection) BoundTo(scope ...string) *Collection {
	encoded, _ := json.Marshal(struct {
		Scope []string
		Collection
	}{scope, c})
	digest := sha256.Sum256(encoded)
	return &Collection{Key: hex.EncodeToString(digest[:]), Required: c.Required}
}

func Delivered(messages []api.TaskConversationMessage) Proof {
	out := Proof{}
	for _, msg := range messages {
		if msg.Role == "assistant" {
			digest := sha256.Sum256([]byte(msg.Text))
			out[msg.ID] = hex.EncodeToString(digest[:])
		}
	}
	return out
}

func (required Proof) CoveredBy(delivered Proof) bool {
	if len(required) == 0 || len(required) > len(delivered) {
		return false
	}
	for id, digest := range required {
		if delivered[id] != digest {
			return false
		}
	}
	return true
}
