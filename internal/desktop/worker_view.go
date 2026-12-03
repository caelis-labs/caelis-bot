package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// OpenWorkerTask recalls the shared chat window with the original task selected.
// The native presentation token also covers a renderer that has yet to mount.
func (s *Service) OpenWorkerTask(id string) error {
	return s.presentWorkerTask(id, false)
}

// ToggleWorkerTask is the desktop pet capsule action.
func (s *Service) ToggleWorkerTask(id string) error {
	return s.presentWorkerTask(id, true)
}

func (s *Service) presentWorkerTask(id string, toggle bool) error {
	if _, found := s.workerTask(id); !found || s.openWorkerHistory == nil || !s.taskSurfaceActive() {
		return errors.New("worker_view_unavailable")
	}
	if s.needsIntroduction != nil && s.needsIntroduction() {
		s.showSettings("setup")
		return nil
	}
	s.openWorkerHistory(id, toggle)
	return nil
}

func workerHistorySection(id string, toggle bool) string {
	if toggle {
		return "toggle-worker:" + id
	}
	return "worker:" + id
}

func (s *Service) WorkerTerminalAvailable(ctx context.Context, id string) bool {
	task, found := s.workerTask(id)
	if !found || task.Machine != "" || s.workerTerminalAvailable == nil || s.taskWindows == nil || !s.taskSurfaceActive() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.workerTerminalAvailable(ctx, id)
}

func (s *Service) workerTask(id string) (api.Task, bool) {
	if id != "" && s.workerTasks != nil {
		for _, task := range s.workerTasks() {
			if task.ID == id {
				return task, true
			}
		}
	}
	return api.Task{}, false
}

func (s *Service) WorkerTaskSelection() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workerTaskSelection
}
func (s *Service) CloseWorkerTask() { s.mu.Lock(); s.workerTaskSelection = ""; s.mu.Unlock() }

// CloseWorkerTaskWindow releases presentation only. Task ownership, decisions
// and the Runtime remain with the original task services.
func (s *Service) CloseWorkerTaskWindow(id string) {
	if s.closeWorkerWindow != nil {
		s.closeWorkerWindow(id)
	}
}

func (s *Service) notifyWorkerWindows(script string) {
	if s.workerWindowsChanged != nil {
		s.workerWindowsChanged(script)
	}
}

// UpdateWorkerTaskWindowTitle changes only an already-open presentation. The
// shared reader supplies the original Runtime status; no task record is written.
func (s *Service) UpdateWorkerTaskWindowTitle(id, title string) {
	if s.updateWorkerWindowTitle != nil {
		s.updateWorkerWindowTitle(id, title)
	}
}
