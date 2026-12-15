package backend

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Outgoing messages are presentation only. Native receipts and correlated input
// events own acceptance; losing a renderer never resubmits an uncertain command.
type outgoingMessage struct {
	item  api.Item
	after string
}

type steerCheckpointKey struct{}

// WithSteerReceipt lets a host entrance journal the adapter's actual owner
// before waiting, including quotes targeting another resident.
func WithSteerReceipt(ctx context.Context, checkpoint func(owner, id string) error) context.Context {
	return context.WithValue(ctx, steerCheckpointKey{}, checkpoint)
}

func reserveSteer(ctx context.Context, target api.Engine, in api.Submission) (context.Context, api.SteerReservation, api.Receipt) {
	queue, ok := target.(api.SteerQueue)
	if !ok {
		return ctx, nil, api.Receipt{}
	}
	ctx, slot, prior := queue.ReserveSteer(ctx, in)
	if checkpoint, _ := ctx.Value(steerCheckpointKey{}).(func(string, string) error); slot != nil && checkpoint != nil {
		if slot.ChatOwner() == "" || checkpoint(slot.ChatOwner(), in.ID) != nil {
			slot.Release()
			return ctx, nil, api.Receipt{ID: in.ID, Outcome: "rejected"}
		}
	}
	return ctx, slot, prior
}

// Waiting inputs have their own display and immutable files, but only the
// head can own the composer's dispatch journal or consume a file selection.
func (s *Service) waitSteer(ctx context.Context, slot api.SteerReservation, input api.Submission, files []api.InputFile) (context.Context, api.Receipt) {
	if !s.stageInput(input, files, slot) {
		if prior := s.chatReceipt(ctx, input.ID); prior.ID != "" {
			return ctx, prior
		}
		return ctx, api.Receipt{ID: input.ID, Outcome: "unknown"}
	}
	ctx, stopped := slot.Wait(ctx)
	if stopped.ID != "" {
		s.finishOutgoing(input.ID, stopped)
		s.recordInput(input, files, stopped)
	}
	return ctx, stopped
}

func (s *Service) stageOutgoing(input api.Submission, files []api.InputFile) bool {
	return s.stageInput(input, files, nil)
}

func (s *Service) stageInput(input api.Submission, files []api.InputFile, slot api.SteerReservation) bool {
	var staged bool
	api.InspectInput(s.currentEngine(), func(v api.Snapshot) {
		staged = s.stageInputAt(v, input, files, slot)
	})
	return staged
}

func (s *Service) stageInputAt(v api.Snapshot, input api.Submission, files []api.InputFile, slot api.SteerReservation) bool {
	text := input.Text
	for _, f := range files {
		text += "\n" + f.Name
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v = s.presentOutgoing(v)
	for _, pending := range s.outbox {
		if pending.item.RequestID == input.ID {
			return false
		}
	}
	after := ""
	if len(v.Items) > 0 {
		after = v.Items[len(v.Items)-1].ID
	}
	item := api.Item{ID: "outgoing:" + input.ID, RequestID: input.ID, Kind: "user", Text: strings.TrimSpace(text), Status: "sending", SeenAt: time.Now().UnixMicro(), Artifacts: []api.Artifact{}}
	item.Quoted, item.ChatOwner = api.BoundQuote(input.Quoted), input.SystemOwner
	at := len(s.outbox)
	if slot != nil {
		item.TurnKey, item.SeenAt = slot.TurnKey(), slot.ReceivedAt()
		item.ChatOwner = slot.ChatOwner()
		// An earlier upload can finish staging after a later one. Insert it
		// before that row and preserve the original transcript anchor.
		for i, later := range s.outbox {
			if later.item.ChatOwner == item.ChatOwner && later.item.TurnKey == item.TurnKey && later.item.SeenAt > item.SeenAt {
				at, after, s.outbox[i].after = i, later.after, item.ID
				break
			}
		}
	}
	if !input.ScreenInput {
		item.Media = s.messageMedia.Presentation(input.ID)
	}
	s.outbox = slices.Insert(s.outbox, at, outgoingMessage{item: item, after: after})
	s.presentationRevision++
	return true
}

func outgoingStatus(receipt api.Receipt) string {
	if receipt.Outcome == "" {
		return "unknown"
	}
	if receipt.Outcome == "unknown" && receipt.Pending {
		return "sending"
	}
	return receipt.Outcome
}

// A lookup settles only the caller. It cannot replace the original IM row or
// change an in-flight send when a different channel reuses its request ID.
func (s *Service) settleOutgoing(input api.Submission, files []api.InputFile, receipt api.Receipt, staged bool) {
	if receipt.Replayed {
		if staged {
			s.discardOutgoing(input.ID)
		}
		return
	}
	s.finishOutgoing(input.ID, receipt)
	s.recordInput(input, files, receipt)
}

func (s *Service) finishOutgoing(id string, receipt api.Receipt) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.outbox {
		if s.outbox[i].item.RequestID == id {
			status := outgoingStatus(receipt)
			s.outbox[i].item.Status = status
			s.presentationRevision++
			_ = s.messageMedia.Mark(id, s.outbox[i].item.Text, status)
		}
	}
}

// Persist the user's original display text once the native receipt is known.
// A later native echo updates this same request ID instead of creating a second
// chat message. The quoted model input and internal plugin hints stay out of it.
func (s *Service) recordInput(input api.Submission, files []api.InputFile, receipt api.Receipt) {
	if s.chat == nil || input.ID == "" || receipt.Outcome == "unknown" && receipt.Pending || receipt.Outcome != "accepted" && receipt.Outcome != "rejected" && receipt.Outcome != "unknown" {
		return
	}
	text := input.Text
	for _, f := range files {
		text += "\n" + f.Name
	}
	item := api.Item{ID: "outgoing:" + input.ID, RequestID: input.ID, Kind: "user", Text: strings.TrimSpace(text), Status: receipt.Outcome}
	item.Quoted, item.ChatOwner = api.BoundQuote(input.Quoted), input.SystemOwner
	if item.ChatOwner == "" && receipt.ID == input.ID {
		item.ChatOwner = receipt.ChatOwner
	}
	s.mu.Lock()
	for _, pending := range s.outbox {
		if pending.item.RequestID == input.ID {
			item.SeenAt, item.TurnKey = pending.item.SeenAt, pending.item.TurnKey
			if pending.item.ChatOwner != "" {
				item.ChatOwner = pending.item.ChatOwner
			}
			break
		}
	}
	s.mu.Unlock()
	if !input.ScreenInput {
		item.Media = s.messageMedia.Presentation(input.ID)
	}
	s.chat.Observe([]api.Item{item})
}

// A proven pre-dispatch recovery refusal must leave no local sending bubble.
func (s *Service) discardOutgoing(id string) {
	s.mu.Lock()
	for i := 0; i < len(s.outbox); i++ {
		if s.outbox[i].item.RequestID == id {
			s.outbox = append(s.outbox[:i], s.outbox[i+1:]...)
			s.presentationRevision++
			break
		}
	}
	s.mu.Unlock()
	s.messageMedia.Resolve(id)
}

// Called under mu. Match request identities, never message text (two identical
// messages can be two separate prompts or safe-point inputs in the same turn).
func (s *Service) presentOutgoing(v api.Snapshot) api.Snapshot {
	if len(s.outbox) == 0 {
		return v
	}
	items := append([]api.Item(nil), v.Items...)
	remaining := s.outbox[:0]
	for _, pending := range s.outbox {
		confirmed := false
		awaitingHistory := false
		for _, item := range v.Items {
			if item.Kind == "user" && item.RequestID == pending.item.RequestID &&
				(pending.item.ChatOwner == "" || pending.item.ChatOwner == item.ChatOwner || item.ChatOwner == "" && pending.item.ChatOwner == chatSnapshotOwner(v)) {
				confirmed = true
				break
			}
		}
		if confirmed {
			// The adapter echo and the independent application observer race.
			// Publish this exact, already-visible input to the IM before retiring
			// its outbox row. Otherwise Snapshot drops the echo (IM owns history)
			// while the IM still has no row. This grants no receipt authority.
			if s.chat != nil {
				s.chat.Observe([]api.Item{pending.item})
				// A cache miss waits for the original persisted display. Keep
				// this already-visible outgoing row until that read publishes it.
				confirmed = false
				visible, _ := s.chat.Snapshot()
				for _, item := range visible {
					if item.Kind == "user" && item.RequestID == pending.item.RequestID {
						confirmed = true
						break
					}
				}
				awaitingHistory = !confirmed
			}
			if confirmed {
				s.messageMedia.Resolve(pending.item.RequestID)
				continue
			}
		}
		receipt := v.LastReceipt
		if pending.item.ChatOwner != "" && v.QuotedReceipt != nil && v.QuotedReceipt.ID == pending.item.RequestID {
			receipt = *v.QuotedReceipt
		}
		if receipt.ID != pending.item.RequestID && pending.item.Status == "unknown" {
			// LastReceipt can already belong to the next steer after recovery.
			if reader, ok := s.currentEngine().(api.SubmissionReceiptReader); ok {
				receipt = reader.ReadSubmissionReceipt(pending.item.RequestID)
			}
		}
		if receipt.ID == pending.item.RequestID && receipt.Outcome != "" &&
			(pending.item.ChatOwner == "" || receipt.ChatOwner == pending.item.ChatOwner) {
			status := outgoingStatus(receipt)
			if pending.item.Status != status {
				pending.item.Status = status
				s.presentationRevision++
				_ = s.messageMedia.Mark(pending.item.RequestID, pending.item.Text, status)
				if s.chat != nil && status != "sending" {
					recorded := pending.item
					if recorded.ChatOwner == "" {
						recorded.ChatOwner = receipt.ChatOwner
					}
					s.chat.Observe([]api.Item{recorded})
				}
			}
		}
		// A terminal local bubble may remain beside its original anchor, but
		// a bounded history replacement must not append it as new input.
		// An exact native echo already proves this input belongs to the current
		// window. Keep it while history checks its display, even if a terminal
		// receipt arrived after its original anchor left that window.
		if !awaitingHistory && (pending.item.Status == "accepted" || pending.item.Status == "rejected") {
			anchored := false
			for _, item := range items {
				if item.ID == pending.after || item.RequestID != "" && "outgoing:"+item.RequestID == pending.after {
					anchored = true
					break
				}
			}
			if pending.after == "" {
				anchored = len(v.Items) == 0
			}
			if !anchored {
				continue
			}
		}
		remaining = append(remaining, pending)
		at := len(items)
		if pending.after == "" {
			at = 0
		}
		if pending.after == restoredOutgoingTail {
			at = len(items)
		}
		for i, item := range items {
			if item.ID == pending.after || item.RequestID != "" && "outgoing:"+item.RequestID == pending.after {
				at = i + 1
				break
			}
		}
		items = append(items, api.Item{})
		copy(items[at+1:], items[at:])
		items[at] = pending.item
	}
	if len(remaining) != len(s.outbox) {
		s.presentationRevision++
	}
	s.outbox = remaining
	v.Items = items
	return v
}
