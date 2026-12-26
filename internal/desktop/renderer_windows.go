package desktop

// The Windows capture and task windows use their own native surface.
type platformRendererMethods interface {
	CloseWindowsCapture(id string) error
	EditWindowsCapture(id string) error
	ExportWindowsCapture(v WindowsCaptureExport) error
	RefreshWindowsCapture(id string)
	ResizeWindowsPin(id string, factor float64)
	SetWindowsTaskDockExpanded(expanded bool)
	SetWindowsTaskPromptVisible(visible bool)
	WindowsCaptureDocument(id string) (WindowsCaptureDocument, error)
	WindowsCaptureInput(id, phase string)
	WindowsCaptureReady(id string, presentation uint64)
	WindowsCaptureSlot(slot string) string
	WindowsTaskDockState() WindowsTaskDockSnapshot
	WindowsUIPerformance(phase string, milliseconds float64)
}
