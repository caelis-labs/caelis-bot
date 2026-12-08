package caelis

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

type workspaceRulesKey struct{}

func (s *Session) workspaceRules(ctx context.Context, sid string) (string, error) {
	s.mu.Lock()
	if s.tools == nil || s.tools.ReadWorkspaceRules == nil {
		s.mu.Unlock()
		return "", nil
	}
	path := "/sessions/" + idPath(sid) + "/prompt"
	for _, original := range s.state.Operations {
		outcome := productOutcome(wire.Outcome(original.Outcome))
		if original.Path == path && original.WorkspaceRules && (outcome == "accepted" || outcome == "unknown") {
			s.mu.Unlock()
			return "", nil
		}
	}
	readRules := s.tools.ReadWorkspaceRules
	config := s.state.Configurations[sid]
	s.mu.Unlock()

	// Connect and model selection read back the original Session's effective
	// configuration. Unknown configurations require affirmative readback.
	if config.Profile == nil {
		var err error
		config, err = s.configuration(ctx, sid)
		if err != nil {
			return "", fmt.Errorf("reconnect Caelis to confirm the session profile: %w", err)
		}
	}
	profile := config.Profile
	if profile == nil {
		return "", errors.New("reconnect Caelis to confirm the session profile before sending")
	}
	if strings.HasPrefix(strings.ToLower(profile.Model), "acp:antigravity:") ||
		profile.Inherit != nil && value(profile.Inherit.CwdInstructions) {
		return "", nil // The effective Session uses native CWD instructions.
	}
	// The explicit Application profile does not implement CWD instruction
	// inheritance. The original prompt receipt records this compatibility input.
	rules, err := readRules()
	if err != nil {
		return "", err
	}
	return "Workspace rules from Notebook/AGENTS.md\n\n" + rules + "\n\n", nil
}
