// Package workerread carries an explicit result retrieval through Bot's host
// adapters. The execution owner retains its own native state and update.
package workerread

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type Scope struct {
	// Snapshot is adapter-owned and never serialized.
	Snapshot any
	// Confirm takes proof of the complete assistant messages returned by Bot.
	Confirm func(Proof)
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
