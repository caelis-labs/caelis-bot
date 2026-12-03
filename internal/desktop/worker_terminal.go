package desktop

import (
	"context"
	"errors"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
)

// WorkerTerminalChoices is called by the local Workbench terminal button.
// Availability of terminal applications is independent of the original task.
func (s *Service) WorkerTerminalChoices(id string) ([]taskterminal.Choice, error) {
	if !s.localWorkerTerminal(id) || s.terminalChoices == nil {
		return nil, errors.New(s.text("native.taskTerminalUnsupported", nil))
	}
	return slices.DeleteFunc(s.terminalChoices(), func(choice taskterminal.Choice) bool {
		return !choice.Available || choice.ID == "system"
	}), nil
}

func (s *Service) OpenWorkerTerminal(ctx context.Context, id, terminal string) error {
	if !s.localWorkerTerminal(id) {
		return errors.New(s.text("native.taskTerminalUnsupported", nil))
	}
	if terminal != "system" {
		choices, err := s.WorkerTerminalChoices(id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(choices, func(choice taskterminal.Choice) bool { return choice.ID == terminal }) {
			return errors.New(s.text("native.preferredTerminalUnavailable", nil))
		}
	}
	// The same controller resolves the original session/directory and retains
	// ownership of an existing window and any uncertain launch.
	return s.taskWindows.ClickWithTerminal(ctx, id, terminal)
}

func (s *Service) localWorkerTerminal(id string) bool {
	task, found := s.workerTask(id)
	return found && task.Machine == "" && s.taskWindows != nil && s.taskSurfaceActive()
}
