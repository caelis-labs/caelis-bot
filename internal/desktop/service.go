package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"sync"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/screeninput"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
	"github.com/caelis-labs/caelis-bot/internal/weixin"
)

// driver owns native interaction, coordinate conversion and OS-thread dispatch.
// It must preserve nonactivation/partial hit testing, not silently substitute a
// normal foreground window. Unsupported native hosts fail before service start.
type driver interface {
	screens() []Rect
	apply(Placement)
	prepareWindowRecall() bool
	approval()
	bubble(bool)
	mask([]byte)
	stop()
}

// Service owns surface state, never execution state. P2 attaches a separate backend service.
// All operations (including native drag/display callbacks) serialize through mu.
type Service struct {
	pickSSHIdentity         func() (string, error)
	registerSSHIdentity     func(string) (api.SSHIdentity, error)
	captureMenuChanged      func()
	pluginSnapshot          func(context.Context) (plugins.Snapshot, error)
	pluginAction            func(context.Context, string, string) (plugins.Snapshot, error)
	pluginConnection        func(context.Context, string, string, string, bool) (plugins.Snapshot, error)
	pluginOAuthStart        func(context.Context, string) (plugins.Snapshot, error)
	pluginOAuthCancel       func(context.Context, string) (plugins.Snapshot, error)
	pluginSkillDetail       func(context.Context, string, string) (plugins.SkillDetail, error)
	pluginServerDetail      func(context.Context, string, string, bool) (plugins.ServerDetail, error)
	telegram                *telegram.Bridge
	weixin                  *weixin.Bridge
	openExternalURL         func(string) error
	workerDrafts            map[string]workerDraft
	workerReads             map[string]workerRead
	localChat               localChatFiles
	capture                 captureState
	permissionGuide         permissionGuide
	featureGuide            permissionGuide
	workerTaskView          func(context.Context, string) (bool, error)
	workerTaskSelection     string
	workerTasks             func() []api.Task
	openWorkerHistory       func(id string, toggle bool)
	workerTerminalAvailable func(context.Context, string) bool
	openWorkerTask          func(api.Task) error
	closeWorkerWindow       func(string)
	updateWorkerWindowTitle func(string, string)
	closeWorkerContext      func() bool
	workerWindowsOpen       func() bool
	workerWindowsChanged    func(string)
	terminalChoices         func() []taskterminal.Choice
	taskWindows             taskWindowController
	taskWindowEvents        map[string]taskterminal.WindowEvent
	taskWindowPrompt        string
	displayMu               sync.Mutex
	displaySaveMu           sync.Mutex
	displayFile             string
	display                 DisplayState
	displayChanged          func(DisplayState)
	languageMu              sync.Mutex
	languageSaveMu          sync.Mutex
	persistLanguage         func(string) error
	systemLanguages         []string
	language                LanguageState
	languageChanged         func(LanguageState)
	taskPreviews            []api.TaskPreview
	taskPreviewJSON         string
	taskError               func(string, error)
	needsSetup              func() bool
	content                 *contentpack.Registry
	pickContentFile         func() (string, error)
	contentChanged          func(contentpack.Appearance)
	contentImportMu         sync.Mutex
	shortcutRecoveryStop    chan struct{}
	shortcutRecoveryWake    chan struct{}
	shortcutRetries         [2]shortcutRetry
	surfaceReady            func(string, uint64)
	ready                   chan struct{}
	mu                      sync.Mutex
	native                  driver
	store                   preferences
	placement               Placement
	started                 bool
	stopped                 bool
	pickFiles               func() ([]string, error)
	filesChanged            func()
	readClipboard           func() ([]string, []byte, error)
	picking                 bool
	files                   []draftFile
	reservedDraftFileIDs    func() []string
	nextFile                uint64
	selectionFile           string
	selectionError          error
	openHistory             func()
	openArtifactPreview     func()
	artifactPreview         ArtifactPreviewSelection
	artifactPreviewRequest  uint64
	recallWindows           func()
	closeHistory            func()
	historyVisible          func() bool
	petChatCanHide          func() bool
	activate                func()
	openSettings            func()
	focusSettings           func()
	closeSettings           func()
	settingsVisible         func() bool
	settingsSection         string
	characterActivity       string
	characterMessage        string
	residentActivity        string
	workerActive            bool
	openReleasePage         func() error
	updatePreferences       func() UpdatePreferences
	setAutomaticUpdates     func(bool) error
	checkNativeUpdates      func() error
	installNativeUpdate     func() error
	loginAtLogin            loginAtLoginController
	loginAtLoginMu          sync.Mutex
	pickRuntimeCLI          func() (string, error)
	copyText                func(string) bool
	storage                 func() (api.AttachmentStorage, error)
	cleanStorage            func(context.Context) (api.AttachmentStorage, error)
	diagnosticReport        func() ([]byte, error)
	presentationWarning     func(string)
	presentationWarnings    map[string]bool
	saveDiagnosticPath      func() (string, error)
	resolveArtifact         func(string) (string, error)
	resolveArtifactCopy     func(string) (api.TaskFileCopy, error)
	originalMediaImage      func(string) (api.InputFile, []byte, error)
	revealMediaFile         func(string) error
	originalScreenImage     func(string) (api.InputFile, []byte, error)
	submitLocalImageQuote   func(context.Context, api.Submission, func(api.Item, string) (api.InputFile, error)) (api.Receipt, error)
	openArtifactFile        func(string) error
	openHTMLFile            func(string) error
	saveArtifactPath        func(string) (string, error)
	exportMu                sync.Mutex
}

func (s *Service) CopyText(text string) error {
	if len(text) > 1024*1024 || s.copyText == nil || !s.copyText(text) {
		return errors.New("暂时无法复制")
	}
	return nil
}

func (s *Service) PickRuntimeCLI() (string, error) {
	if s.pickRuntimeCLI == nil {
		return "", errors.New("文件选择暂不可用")
	}
	return s.pickRuntimeCLI()
}

func newService(store preferences) *Service {
	p, err := store.Load()
	if err != nil {
		slog.Warn("Desktop preferences could not be read; using defaults", "error", err)
	}
	return &Service{store: store, placement: p, ready: make(chan struct{})}
}
func (s *Service) start(d driver) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.native = d
	s.started = true
	s.placement = normalize(s.placement, d.screens())
	if capture, ok := d.(captureDriver); ok {
		for i := range s.capture.shortcuts {
			state := &s.capture.shortcuts[i]
			active := state.Shortcut
			active.Enabled = active.Enabled && s.capture.preferences.Enabled
			if s.captureShortcutConflict(active, i) {
				s.shortcutResult(i, active.Enabled, errShortcutConflict)
			} else if err := capture.registerCaptureShortcut(active, i); err != nil {
				s.shortcutResult(i, active.Enabled, err)
			} else {
				s.shortcutResult(i, active.Enabled, nil)
			}
		}
		if s.capture.preferences.Enabled {
			capture.restoreCaptures(screeninput.Pending(s.capture.root))
		}
	}
	d.apply(s.placement)
	close(s.ready)
	s.startShortcutRecovery()
	slog.Info("Desktop native host ready")
}
func (s *Service) persist() error {
	err := s.store.Save(s.placement)
	if err != nil {
		slog.Error("Desktop preferences could not be saved", "error", err)
	}
	return err
}
func (s *Service) SetScale(scale float64) error { return s.setScale(scale, true) }

// PreviewScale updates native geometry without writing a preference per pixel.
func (s *Service) PreviewScale(scale float64) error { return s.setScale(scale, false) }
func (s *Service) CommitScale() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	return s.persist()
}
func (s *Service) setScale(scale float64, persist bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	if !finite(scale) || scale < MinScale || scale > MaxScale {
		return errors.New("invalid pet size")
	}
	// Keep the feet centered when changing scale.
	s.placement.X += BaseWidth * (s.placement.Scale - scale) / 2
	s.placement.Y += 44 * (s.placement.Scale - scale)
	s.placement.Scale = scale
	s.placement = normalize(s.placement, s.native.screens())
	s.native.apply(s.placement)
	if persist {
		return s.persist()
	}
	return nil
}

// resized commits the final native slider geometry as one ordered mutation.
// Preview stays on AppKit's tracking loop; no renderer/Go roundtrip per pixel.
func (s *Service) resized(x, y, scale float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	if !finite(x) || !finite(y) || !finite(scale) || scale < MinScale || scale > MaxScale {
		return errors.New("invalid pet geometry")
	}
	s.placement.X, s.placement.Y, s.placement.Scale = x, y, scale
	s.placement = normalize(s.placement, s.native.screens())
	s.native.apply(s.placement)
	return s.persist()
}

func (s *Service) SetVisible(visible bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	s.placement.Visible = visible
	s.placement = normalize(s.placement, s.native.screens())
	s.native.apply(s.placement)
	return s.persist()
}

// A transition to another Bot window must not restore focus to another app.
// Call this before entering an AppKit transaction, never while on its UI thread:
// other service operations may already hold mu while waiting for AppKit.
func (s *Service) prepareWindowRecall() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started && !s.stopped && s.native.prepareWindowRecall()
}
func (s *Service) OpenApproval() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started && !s.stopped {
		s.native.approval()
	}
}

// Bubble visibility is presentation only; it never owns or stops backend work.
func (s *Service) SetBubbleVisible(ctx context.Context, visible bool) error {
	select {
	case <-s.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	s.native.bubble(visible)
	return nil
}
func (s *Service) SetHitMask(ctx context.Context, encoded string) error {
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(b) != int(BaseWidth*BaseHeight) {
		return errors.New("invalid hit mask")
	}
	return s.setHitMask(ctx, b)
}

// Animated silhouettes use one bit per logical pixel over the renderer bridge.
// Expand only at the native boundary; the driver retains its byte-mask contract.
func (s *Service) SetPackedHitMask(ctx context.Context, encoded string) error {
	const pixels = int(BaseWidth * BaseHeight)
	if len(encoded) != (pixels/8+2)/3*4 {
		return errors.New("invalid hit mask")
	}
	packed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(packed) != pixels/8 {
		return errors.New("invalid hit mask")
	}
	b := make([]byte, pixels)
	for i := range b {
		b[i] = (packed[i/8] >> (i % 8)) & 1
	}
	return s.setHitMask(ctx, b)
}

func (s *Service) setHitMask(ctx context.Context, b []byte) error {
	// A fast renderer may load before ApplicationStarted finishes native setup.
	// Wait for the ownership handoff, never retry on a timer or lose its mask.
	select {
	case <-s.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("desktop is not ready")
	}
	s.native.mask(b)
	return nil
}
func (s *Service) Placement() Placement { s.mu.Lock(); defer s.mu.Unlock(); return s.placement }
func (s *Service) moved(x, y float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return
	}
	s.placement.X, s.placement.Y = x, y
	s.placement = normalize(s.placement, s.native.screens())
	s.native.apply(s.placement)
	_ = s.persist()
}
func (s *Service) recoverDisplay() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return
	}
	s.placement = normalize(s.placement, s.native.screens())
	s.native.apply(s.placement)
	_ = s.persist()
}
func (s *Service) shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return
	}
	s.stopped = true
	if s.shortcutRecoveryStop != nil {
		close(s.shortcutRecoveryStop)
	}
	if s.taskWindows != nil {
		s.taskWindows.CancelAll()
	}
	_ = s.persist()
	s.native.stop()
}

// Chat is an optional interactive surface. Its visibility never owns a task.
func (s *Service) RecallWindows() {
	if s.needsSetup != nil && s.needsSetup() {
		s.showSettings("setup")
		return
	}
	s.mu.Lock()
	f := s.recallWindows
	ready := s.started && !s.stopped
	s.mu.Unlock()
	if ready && f != nil {
		f()
	}
}

// OpenHistory returns false when opening chat is redirected to setup or the
// desktop is unavailable. Onboarding keeps its current route in those cases.
func (s *Service) OpenHistory() bool {
	if s.needsSetup != nil && s.needsSetup() {
		s.showSettings("setup")
		return false
	}
	s.mu.Lock()
	f := s.openHistory
	ready := s.started && !s.stopped
	s.mu.Unlock()
	if !ready || f == nil {
		return false
	}
	f()
	return true
}

// A pet click toggles the chat when it owns focus and recalls it otherwise.
// The native window supplies the current focus and lifecycle state.
func (s *Service) PetToggleHistory() {
	s.mu.Lock()
	canHide := s.petChatCanHide
	ready := s.started && !s.stopped
	s.mu.Unlock()
	if !ready {
		return
	}
	if canHide != nil && canHide() {
		s.CloseHistory()
	} else {
		s.OpenHistory()
	}
}

func (s *Service) CloseHistory() {
	s.mu.Lock()
	f := s.closeHistory
	s.mu.Unlock()
	if f != nil {
		f()
	}
}
func (s *Service) HistoryVisible() bool {
	s.mu.Lock()
	f := s.historyVisible
	s.mu.Unlock()
	return f != nil && f()
}

// The pet click toggles the conversation. Setup is the only prerequisite;
// approvals remain visible inside chat rather than changing click semantics.
func (s *Service) Activate() {
	if s.activate != nil {
		s.activate()
	} else {
		s.PetToggleHistory()
	}
}
func (s *Service) CollapseBubble() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.native.(bubbleDriver); ok && !s.stopped {
		d.expandBubble(false)
	}
}
func (s *Service) SetBubbleHeight(ctx context.Context, height int) error {
	if height < 68 || height > 480 {
		return errors.New("invalid bubble height")
	}
	select {
	case <-s.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.native.(bubbleDriver); ok && !s.stopped {
		d.bubbleHeight(height)
	}
	return nil
}

// Gesture is a bounded character action. It respects placement/visibility and
// cannot approve backend work or activate another application.
func (s *Service) Gesture(action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return errors.New("角色暂不可用")
	}
	if !s.placement.Visible {
		return nil
	}
	if d, ok := s.native.(gestureDriver); ok {
		d.gesture(action)
		return nil
	}
	return errors.New("角色动作暂不可用")
}

func (s *Service) OpenTaskTerminal(id string) error {
	return s.openTask(context.Background(), id)
}
