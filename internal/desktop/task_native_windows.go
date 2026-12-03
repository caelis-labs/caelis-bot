package desktop

import (
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type WindowsTaskDockSnapshot struct {
	Tasks    []api.TaskPreview `json:"tasks"`
	Expanded bool              `json:"expanded"`
	Layout   WindowsTaskLayout `json:"layout"`
}

func (s *Service) WindowsTaskDockState() WindowsTaskDockSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := WindowsTaskDockSnapshot{Layout: WindowsTaskLayout{Width: 248, Height: 36}}
	if d, ok := s.native.(*windowsDriver); ok && !s.stopped {
		state.Tasks = slices.Clone(s.taskPreviews)
		state.Expanded = d.taskExpanded.Load()
		if value := d.taskLayout.Load(); value != nil {
			state.Layout = value.(WindowsTaskLayout)
		}
	}
	return state
}

func (s *Service) SetWindowsTaskDockExpanded(expanded bool) {
	s.mu.Lock()
	d, ok := s.native.(*windowsDriver)
	stopped := s.stopped
	s.mu.Unlock()
	if ok && !stopped {
		d.setTaskDockExpanded(expanded, false)
	}
}

func (s *Service) SetWindowsTaskPromptVisible(visible bool) {
	s.mu.Lock()
	d, ok := s.native.(*windowsDriver)
	s.mu.Unlock()
	if !ok {
		return
	}
	application.InvokeSync(func() {
		if d.taskWindow == nil || d.stopped.Load() || !d.taskExpanded.Load() || d.taskPromptVisible == visible {
			return
		}
		d.taskPromptVisible = visible
		if layout := d.taskLayout.Load(); layout != nil {
			d.updateTaskDockRegion(layout.(WindowsTaskLayout), int(d.taskCount.Load()), true)
		}
	})
}
