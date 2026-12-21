package workerpeer

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// v0.38.2 hashes this JSON field order and its Codex owner requires a
// nonblank Instructions value. Keep the placeholder free of prompt text.
// Only the embedded WorkStart crosses the receiving Runtime boundary.
type wireStart struct {
	api.WorkStart
	Instructions string `json:"Instructions,omitempty"`
}

func outgoingStart(in api.WorkStart) wireStart {
	in.Machine = ""
	in.ExecutionOverride = nil
	return wireStart{WorkStart: in, Instructions: "."}
}

// StartFingerprint is the original remote operation identity, recorded by the
// sender before dispatch. FileDigests must already describe the selected bytes.
func StartFingerprint(in api.WorkStart) string {
	return api.WorkFingerprint(outgoingStart(in))
}

type wireRequest struct {
	Request
	Start wireStart `json:"start"`
}

// Keep only the digests, never the peer's Instructions or prompt. The mapping
// is committed with the source/task binding before the native call.
type startReceipt struct {
	RequestID string `json:"requestId"`
	Wire      string `json:"wire"`
	Native    string `json:"native"`
}

func (s *Server) readOperation(ctx context.Context, peer string, owner api.WorkOperationReader, q api.WorkOperationQuery) (api.WorkOperation, error) {
	if q.Kind != "start" {
		return owner.ReadWorkOperation(ctx, q)
	}
	s.mu.Lock()
	binding, ok := s.state.Starts[peer][q.TaskID]
	s.mu.Unlock()
	if !ok || binding.RequestID != q.RequestID {
		// Pre-upgrade owners retain their original digest.
		return owner.ReadWorkOperation(ctx, q)
	}
	if q.Fingerprint != binding.Wire {
		return api.WorkOperation{}, errors.New("worker_start_intent_conflict")
	}
	native := q
	native.Fingerprint = binding.Native
	op, err := owner.ReadWorkOperation(ctx, native)
	if err != nil {
		return api.WorkOperation{}, err
	}
	if op.WorkOperationQuery != native {
		return api.WorkOperation{}, errors.New("worker_start_receipt_mismatch")
	}
	op.WorkOperationQuery = q
	return op, nil
}
