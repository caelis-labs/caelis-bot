package desktop

import (
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func characterActivity(v api.Snapshot) string {
	for _, approval := range v.Approvals {
		if approval.Status != "resolved" {
			return "waiting"
		}
	}
	if v.Maintenance == "dreaming" && v.Connection == "ready" && v.Phase == "working" && v.Message == "" {
		return "dreaming"
	}
	if v.CanInterrupt || (v.Connection == "ready" && (v.Phase == "working" || v.Phase == "sending" || v.Phase == "interrupting")) {
		return "working"
	}
	return "idle"
}

// Facts flow one way from the backend observer into character presentation.
// No work identifiers, message text, or execution commands enter the renderer.
func (s *Service) observeCharacter(v api.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value := characterActivity(v)
	if s.stopped {
		return
	}
	// A brief message can arrive and finish between two idle snapshots. Wake
	// the local pose once, without sending conversation data to the pet.
	wake := false
	for _, item := range slices.Backward(v.Items) {
		if item.ChatHistoryOnly || (item.Kind != "user" && item.Kind != "assistant") || item.ID == "" {
			continue
		}
		wake = value == "idle" && item.ID != s.characterMessage
		s.characterMessage = item.ID
		break
	}
	s.residentActivity = value
	s.projectActivityLocked(wake)
}

func (s *Service) observeWorkerActivity(active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.workerActive == active {
		return
	}
	s.workerActive = active
	s.projectActivityLocked(false)
}

func (s *Service) projectActivityLocked(wake bool) {
	value := s.residentActivity
	if value == "" {
		value = "idle"
	}
	if value == "idle" && s.workerActive {
		value = "working"
	}
	if value == s.characterActivity && !(wake && value == "idle") {
		return
	}
	s.characterActivity = value
	if d, ok := s.native.(activityDriver); ok {
		d.activity(value)
	}
}
func (s *Service) CharacterActivity() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.characterActivity == "" {
		return "idle"
	}
	return s.characterActivity
}
