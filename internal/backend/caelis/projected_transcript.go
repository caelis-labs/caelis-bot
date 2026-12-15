package caelis

import (
	"crypto/sha256"
	"maps"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Each checkpoint validates every member of the immutable receipt batch.
// The remaining live operations are always re-encoded. Reusing the pair
// cannot conceal a changed request, pending input, notice or schedule.
type receiptVersion struct {
	batch *byte
	live  [sha256.Size]byte
}

// Only the correlation of durable transcript items and their input sources
// is reusable. Run status, approval and scheduling are evaluated every time.
type projectedTranscript struct {
	receipts     receiptVersion
	chatOwner    string
	stateSession string
	captions     map[string]string
	contexts     map[string]int
	items        []api.Item
	sources      []api.InputSource
}

// A successful feed checkpoint checked the input scopes and each transcript
// page while holding s.mu. The caller must not mutate the view between that
// checkpoint and publication. Uncheckpointed and detached reads pass nil.
func (s *Session) projectResidentLocked(out *api.Snapshot, v *view, h *encodedHistory) {
	sid := s.state.Session.SessionId
	version := s.receiptCache.version
	if h != nil && h.projected != nil && version.batch != nil {
		a := h.projected
		if a.receipts == version && a.chatOwner == out.ChatOwner && a.stateSession == v.State.SessionId &&
			maps.Equal(a.captions, s.state.AttachmentCaptions) && maps.Equal(a.contexts, s.state.ContextInputs) {
			out.Items, out.InputSources = a.items, a.sources
			return
		}
	}
	out.Items = projectItems(v.Items)
	s.correlateSessionInputs(out, sid)
	s.appendInputSources(out, v, sid)
	if h != nil && version.batch != nil {
		out.Items = slices.Clip(out.Items)
		out.InputSources = slices.Clip(out.InputSources)
		h.projected = &projectedTranscript{receipts: version, chatOwner: out.ChatOwner, stateSession: v.State.SessionId,
			captions: maps.Clone(s.state.AttachmentCaptions), contexts: maps.Clone(s.state.ContextInputs),
			items: out.Items, sources: out.InputSources}
	}
}
