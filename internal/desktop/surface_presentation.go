package desktop

import "sync/atomic"

// The retained settings window keeps its last frame even when opening chat
// hides it. Resize only when switching between welcome and regular settings.
type settingsWindowMode struct {
	visible atomic.Bool
	welcome atomic.Bool
}

func (m *settingsWindowMode) open(welcome bool) (resize bool) {
	m.visible.Store(true)
	return m.welcome.Swap(welcome) != welcome
}

func (m *settingsWindowMode) dismissWelcome() bool {
	return m.welcome.Load() && m.visible.Swap(false)
}

// UI-thread owned. Closing one retained window invalidates only that window's
// outstanding paint acknowledgement, never its sibling's presentation or work.
type surfacePresentations struct {
	serial uint64
	tokens map[string]uint64
}

func (p *surfacePresentations) prepare(surface string) uint64 {
	p.serial++
	if p.tokens == nil {
		p.tokens = make(map[string]uint64)
	}
	p.tokens[surface] = p.serial
	return p.serial
}
func (p *surfacePresentations) cancel(surface string) { delete(p.tokens, surface) }
func (p *surfacePresentations) accept(surface string, token uint64) bool {
	if token == 0 || p.tokens[surface] != token {
		return false
	}
	delete(p.tokens, surface)
	return true
}
