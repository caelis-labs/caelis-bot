package backend

import (
	"context"
	"errors"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type chatSubmitter = func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)

func (s *Service) SetResidentSubmitter(find func(api.Engine) chatSubmitter) {
	s.residentSubmitter = find
}

func (s *Service) SetReplyRoutes(routes *replyroute.Store) { s.replyRoutes = routes }

func chatSnapshotOwner(v api.Snapshot) string {
	if v.ChatOwner != "" {
		return v.ChatOwner
	}
	return v.RuntimeOwner
}

func (s *Service) observeChatItem(owner string, item api.Item) api.Item {
	// Preserve the display key for legacy rows, but only the adapter may
	// authorize a native output or a reply to its original conversation.
	if item.ChatOwner != "" {
		owner = item.ChatOwner
	}
	// Worker question IDs already include their original Worker binding and
	// are shared with the controller and channel ledgers.
	if !strings.HasPrefix(item.ID, "worker-question:") {
		item.ID = api.ChatID(owner, item.ID)
	}
	item.BeforeItem = api.ChatID(owner, item.BeforeItem)
	return s.retainChatImages(item)
}

// The displayed ID is a reference to a host record. Renderer-supplied quote
// text, a card key, and the currently selected Runtime carry no authority.
func (s *Service) chatActionOwner(ctx context.Context, source string, card bool) (api.Item, error) {
	if s.chat == nil || source == "" {
		return api.Item{}, errors.New("original chat message unavailable")
	}
	item, err := s.chat.Find(ctx, source)
	if err != nil || item.ChatOwner == "" || strings.HasPrefix(item.ID, "worker-question:") || (card && (item.Kind != "assistant" || item.Status != "completed")) {
		return api.Item{}, errors.New("original chat message unavailable")
	}
	if !card && item.Kind != "user" && item.Kind != "assistant" && !(item.HasToolResult() && item.Media != nil) {
		return api.Item{}, errors.New("original chat message unavailable")
	}
	return item, nil
}

// A native adapter rechecks the owner under its ingress lock. Lookup and
// target preparation never migrate a reply to a successor Session.
func (s *Service) originalResident(in *api.Submission) (api.Engine, error) {
	var target api.Engine
	for _, engine := range s.chatEngines() {
		snapshot := engine.Snapshot()
		if snapshot.RuntimeOwner != in.SystemOwner && snapshot.ChatOwner != in.SystemOwner {
			continue
		}
		if target != nil || snapshot.Connection != "ready" || !(snapshot.CanSend || snapshot.CanSteer) {
			return nil, api.ErrRecoveryPending
		}
		if source, ok := engine.(api.RecoverySource); ok {
			recovery := source.RecoveryState()
			if recovery.Automatic || recovery.InProgress {
				return nil, api.ErrRecoveryPending
			}
			in.NativeIngressFence = recovery.Fence
		}
		target = engine
	}
	if target == nil {
		return nil, api.ErrRecoveryPending
	}
	return target, nil
}

func (s *Service) chatEngines() []api.Engine {
	if s.residentEngines != nil {
		if engines := s.residentEngines(); len(engines) > 0 {
			return engines
		}
	}
	return []api.Engine{s.currentEngine()}
}

// ReadChatSubmissionReceipt reads only the original resident's native record.
// Retained engines can answer even while a different conversation is selected.
func ReadChatSubmissionReceipt(s *Service, owner, id string) api.Receipt {
	if owner == "" || id == "" {
		return api.Receipt{}
	}
	var result api.Receipt
	for _, engine := range s.chatEngines() {
		var receipt api.Receipt
		if reader, ok := engine.(api.SubmissionReceiptReader); ok {
			receipt = reader.ReadSubmissionReceipt(id)
		} else {
			v := engine.Snapshot()
			receipt = v.LastReceipt
			if receipt.ChatOwner == "" && (v.RuntimeOwner == owner || v.ChatOwner == owner) {
				receipt.ChatOwner = owner
			}
		}
		if receipt.ID != id || receipt.ChatOwner != owner || receipt.Outcome == "" {
			continue
		}
		if result.ID != "" {
			return api.Receipt{}
		}
		result = receipt
	}
	return result
}

func (s *Service) submitOriginal(ctx context.Context, target api.Engine, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	if s.residentSubmitter != nil {
		if submit := s.residentSubmitter(target); submit != nil {
			return s.submitAndObserve(ctx, submit, in, files)
		}
	}
	return s.submitAndObserve(ctx, func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
		return s.replyRoutes.Submit(ctx, target, in, files)
	}, in, files)
}

func originalChatRefusal(id string) api.Receipt {
	return api.Receipt{ID: id, Outcome: "rejected", Deferred: true}
}

func (s *Service) chatReceipt(ctx context.Context, id string) api.Receipt {
	s.mu.Lock()
	for _, pending := range s.outbox {
		if pending.item.RequestID == id {
			s.mu.Unlock()
			return recordedChatReceipt(id, pending.item.Status)
		}
	}
	s.mu.Unlock()
	if s.chat != nil {
		if prior, err := s.chat.Find(ctx, "outgoing:"+id); err == nil && prior.RequestID == id {
			return recordedChatReceipt(id, prior.Status)
		}
	}
	return api.Receipt{}
}

func recordedChatReceipt(id, status string) api.Receipt {
	switch status {
	case "received", "completed", "accepted":
		return api.Receipt{ID: id, Outcome: "accepted"}
	case "rejected":
		return api.Receipt{ID: id, Outcome: "rejected"}
	default:
		return api.Receipt{ID: id, Outcome: "unknown"}
	}
}
