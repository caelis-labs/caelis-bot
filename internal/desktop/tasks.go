package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"slices"
)

type taskDriver interface {
	tasks(string)
	taskFailure(string)
	taskOpening(string, string)
}

func (s *Service) observeTasks(tasks []api.TaskPreview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	data, _ := json.Marshal(tasks)
	current := make(map[string]api.TaskPreview, len(tasks))
	for _, task := range tasks {
		current[task.ID] = task
	}
	generationChanged := false
	for _, previous := range s.taskPreviews {
		if next, exists := current[previous.ID]; exists && previous.NoticeGeneration != next.NoticeGeneration {
			generationChanged = true
			break
		}
	}
	presentationChanged := string(data) != s.taskPreviewJSON
	if !presentationChanged && !generationChanged {
		return
	}
	if d, ok := s.native.(notificationDriver); ok {
		if len(s.taskPreviews) == 0 {
			// A prior process can leave A's notice behind after B was saved.
			for _, task := range tasks {
				if task.Status == "unknown" && task.NoticeGeneration != "" && !task.NoticeClaimed {
					d.dismissNotification("task-unknown-" + task.ID)
				}
			}
		}
		for _, previous := range s.taskPreviews {
			next := current[previous.ID]
			if previous.Status == "unknown" && (next.Status != "unknown" || previous.NoticeGeneration != "" && next.NoticeGeneration != "" && previous.NoticeGeneration != next.NoticeGeneration) {
				d.dismissNotification("task-unknown-" + previous.ID)
			}
		}
	}
	s.taskPreviewJSON = string(data)
	s.taskPreviews = slices.Clone(tasks)
	if d, ok := s.native.(taskDriver); ok && presentationChanged {
		d.tasks(string(data))
	}
}

// Explicit clicks are the only terminal-launch path. Presentation never chooses
// a toggle direction; the per-window controller reconciles the native state.
func (s *Service) openTask(ctx context.Context, id string) error {
	if !s.taskSurfaceActive() {
		return errors.New("task is unavailable")
	}
	if s.workerTaskView != nil {
		if handled, err := s.workerTaskView(ctx, id); handled || err != nil {
			return err
		}
		// The original task catalog admitted this local task. A completed
		// task can leave the dock while its chat entry remains actionable.
	} else if !s.taskWindowAllowed(id) {
		return errors.New("task is unavailable")
	}
	if s.taskWindows == nil {
		return errors.New("task is unavailable")
	}
	return s.taskWindows.Click(ctx, id)
}
