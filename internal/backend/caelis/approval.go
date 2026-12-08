package caelis

import (
	"encoding/json"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func (s *Session) requestRefreshLocked(keys ...string) {
	for _, key := range keys {
		delete(s.observationBudgets, key)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Unrelated output must not starve approval delivery. Conversely a newer
// approval event or a replaced view fences an in-flight state read.
func reconcileApproval(v, before *view, version uint64, state wire.SessionState) {
	if v == before && v.ApprovalVersion == version || before == nil && v.ApprovalVersion == 0 {
		old, next := v.State.Approval.Active, state.Approval.Active
		switch {
		case next == nil:
			v.ApprovalSeenAt = 0
		case old == nil || old.RequestId != next.RequestId:
			v.ApprovalSeenAt = time.Now().UnixMicro()
		}
		v.State.Approval = state.Approval
		v.ApprovalDirty = false
	}
}

// The pinned Host's SessionState.permission is the durable Control shape,
// not RequestPermission's ACP event shape. Keep the original object in the
// approval identity; these fields are only used for presentation and choices.
type nativePermission struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Context     *struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"context"`
	ToolCall struct {
		ID       string          `json:"id"`
		Kind     string          `json:"kind"`
		Title    string          `json:"title"`
		RawInput json.RawMessage `json:"raw_input"`
	} `json:"tool_call"`
	Options []nativeOption `json:"options"`
}
type nativeOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}
