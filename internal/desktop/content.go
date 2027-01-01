package desktop

import (
	"errors"
	"fmt"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
)

func (s *Service) ContentState() (contentpack.State, error) {
	if s.content == nil {
		return contentpack.State{}, errors.New(s.text("native.contentStorageUnavailable", nil))
	}
	return s.content.BotState(), nil
}
func (s *Service) Appearance() (contentpack.Appearance, error) {
	state, e := s.ContentState()
	return state.Appearance, e
}

// Keep the previous input policy while a new pet is loading. Only the
// registry can select a model. Late acknowledgements do not change it.
func (s *Service) petPresented(revision uint64) {
	s.mu.Lock()
	d, ok := s.native.(interface{ petInput(contentpack.Appearance) })
	ready := ok && s.started && !s.stopped && s.content != nil
	s.mu.Unlock()
	if !ready {
		return
	}
	if value, err := s.Appearance(); err == nil && value.Revision == revision {
		d.petInput(value)
	}
}

func (s *Service) publishContent(state contentpack.State, err error) (contentpack.State, error) {
	if s.content != nil {
		s.mu.Lock()
		state = s.content.BotState()
		if base := state.Appearance.PetScale(); s.started && !s.stopped && base != s.petScale {
			s.resizePet(s.placement.Scale, base)
		}
		s.mu.Unlock()
	}
	if err == nil && s.contentChanged != nil {
		s.contentChanged(state.Appearance)
	}
	return state, err
}
func (s *Service) SelectAppearance(character, avatar string) (contentpack.State, error) {
	if s.content == nil {
		return s.ContentState()
	}
	state, err := s.content.Select(contentpack.Selection{Character: character, Avatar: "follow"})
	if errors.Is(err, contentpack.ErrSelectionRejected) {
		err = &api.ActionRejectedError{Code: "appearance_rejected"}
	}
	return s.publishContent(state, err)
}
func (s *Service) FallbackAppearance(revision uint64) (contentpack.Appearance, error) {
	if s.content == nil {
		return s.Appearance()
	}
	state, e := s.publishContent(s.content.Fallback(revision))
	return state.Appearance, e
}
func (s *Service) ImportContent() (contentpack.State, error) {
	if s.content == nil {
		return s.ContentState()
	}
	if !s.contentImportMu.TryLock() {
		return s.content.BotState(), errors.New(s.text("native.importInProgress", nil))
	}
	defer s.contentImportMu.Unlock()
	if s.pickContentFile == nil {
		return s.content.BotState(), errors.New(s.text("native.fileSelectionUnavailable", nil))
	}
	name, e := s.pickContentFile()
	if e != nil {
		return s.content.BotState(), e
	}
	if name == "" {
		return s.content.BotState(), nil
	}
	state, e := s.content.Install(name)
	if e != nil {
		return state, fmt.Errorf("%s", s.text("native.importFailed", map[string]any{"error": e.Error()}))
	}
	return s.publishContent(state, nil)
}
func (s *Service) RemoveContent(id string) (contentpack.State, error) {
	if s.content == nil {
		return s.ContentState()
	}
	return s.publishContent(s.content.Remove(id))
}

func (s *Service) SetContentEnabled(id string, enabled bool) (contentpack.State, error) {
	if s.content == nil {
		return s.ContentState()
	}
	state, err := s.content.SetEnabled(id, enabled)
	if err != nil && s.contentChanged != nil {
		s.contentChanged(state.Appearance)
	}
	return s.publishContent(state, err)
}
