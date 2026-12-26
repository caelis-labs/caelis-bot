package caelis

import "github.com/caelis-labs/caelis-bot/internal/backend/api"

// RecentSnapshot uses the existing event-published snapshot, filtering before
// cloning. It neither refreshes history nor becomes a second state owner.
func (s *Session) RecentSnapshot() api.Snapshot {
	if cached := s.cached.Load(); cached != nil {
		return cached.RecentView()
	}
	return s.Snapshot().RecentView()
}

func (s *Session) refreshProjectionLocked() *api.Snapshot {
	fresh := s.snapshotLocked()
	s.cached.Store(&fresh)
	s.projectionPending = false
	return &fresh
}

// InspectInput borrows the immutable published view for the duration of
// read. As with Snapshot, concurrent disk I/O cannot stall observation.
func (s *Session) InspectInput(read func(api.Snapshot)) {
	var v *api.Snapshot
	if s.mu.TryLock() {
		v = s.cached.Load()
		if v == nil || s.projectionPending || v.Revision != s.revision || v.ChatOwner != s.chatOwner(s.state.Session.SessionId) {
			v = s.refreshProjectionLocked()
		}
		s.mu.Unlock()
	} else {
		v = s.cached.Load()
	}
	if v == nil {
		read(s.Snapshot())
		return
	}
	read(*v)
}

// ComposerSnapshot exposes interaction state without message bodies,
// private receipt sources or the native approval catalog.
func (s *Session) ComposerSnapshot() api.Snapshot {
	v := api.Snapshot{Connection: "connecting", Phase: "idle"}
	if cached := s.cached.Load(); cached != nil {
		v = *cached
	}
	return v.ComposerView()
}
