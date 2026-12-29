//go:build (darwin && cgo) || windows

package desktop

import (
	"context"
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
	"github.com/caelis-labs/caelis-bot/internal/updates"
	"github.com/caelis-labs/caelis-bot/internal/weixin"
)

// Renderer is the native surface exposed to Wails. Web uploads, notification
// delivery and other host operations stay on the private Service instance.
type Renderer struct{ rendererMethods }

type rendererMethods interface {
	platformRendererMethods

	// Windows, pet and desktop behavior
	Activate()
	CloseHistory()
	CollapseBubble()
	CommitScale() error
	CopyText(text string) error
	HistoryVisible() bool
	OpenApproval()
	OpenHistory() bool
	PickRuntimeCLI() (string, error)
	Placement() Placement
	PreviewScale(scale float64) error
	SetBubbleHeight(ctx context.Context, height int) error
	SetBubbleVisible(ctx context.Context, visible bool) error
	SetPackedHitMask(ctx context.Context, encoded string) error
	CharacterActivity() string
	DesktopContext() json.RawMessage
	FinishPlane(id string, completed bool)
	LaunchPlane(id string, x, y float64) (bool, error)
	PlaneReady(ready bool)

	// Task presentation
	OpenWorkerTask(id string) error
	ToggleWorkerTask(id string) error
	UpdateWorkerTaskWindowTitle(id, title string)
	WorkerTerminalAvailable(ctx context.Context, id string) bool
	OpenWorkerTerminal(ctx context.Context, id, terminal string) error
	WorkerTerminalChoices(id string) ([]taskterminal.Choice, error)
	PreviewWorkerRead(id string) (ArtifactPreview, error)
	PasteWorkerAttachments(task string) (PasteResult, error)
	RemoveWorkerFiles(task string, ids []string)

	// Local conversation and attachments
	CopyLocalChatFilePath(id string) error
	LocalChatImage(id string, thumbnail bool) (string, error)
	LocalChatSnapshot(revision uint64, botStatus, processEpoch string) api.ChatUpdate
	OpenLocalChatFile(id string) error
	PreviewLocalChatA2UI(id string) (ArtifactPreview, error)
	RevealLocalChatFile(id string) error
	SaveLocalChatFileAs(id string) error
	CopyLocalDocumentContent(id string) error
	OpenHTMLDocument(id string) error
	PreviewLocalDocument(id string) (ArtifactPreview, error)
	ArtifactExcerpt(id string) (string, error)
	CopyArtifactContent(id string) error
	CopyArtifactPath(id string) error
	CurrentArtifactPreview() (ArtifactPreviewSelection, error)
	OpenArtifact(id string) error
	PreviewArtifact(id string) (ArtifactPreview, error)
	SaveArtifactAs(id, name string) error
	ShowArtifactPreview(id string) error
	DraftFiles() []DraftFile
	DraftImage(id string) (string, error)
	DraftImagePreview(id string) (string, error)
	PasteAttachments() (PasteResult, error)
	PickFiles() ([]DraftFile, error)
	RemoveFile(id string) ([]DraftFile, error)
	DraftTextPreview(id string) (ArtifactPreview, error)
	StagePastedText(request, text string) ([]DraftFile, error)
	CopyChatImage(id string) error
	CopyChatImagePath(id string) error
	CopyScreenImagePath(id string) error
	RevealChatImage(id string) error
	RevealScreenImage(id string) error
	SaveChatImageAs(id string) error
	SaveScreenImageAs(id string) error
	SubmitLocalImageQuote(ctx context.Context, input api.Submission) (api.Receipt, error)

	// Settings and permissions
	DisplayPreferences() DisplayState
	SaveDisplay(mode, theme string) (DisplayState, error)
	LanguagePreferences() LanguageState
	SaveLanguage(preference string) (LanguageState, error)
	LoginAtLoginStatus() LoginAtLoginStatus
	OpenLoginItemsSettings() error
	SetLoginAtLogin(enabled bool) (LoginAtLoginStatus, error)
	AppVersion() string
	CheckUpdates(ctx context.Context) updates.Result
	CloseSettings()
	InstallUpdate() error
	OpenReleasePage() error
	OpenRuntimeSettings()
	OpenSettings()
	SetAutomaticUpdates(enabled bool) error
	SettingsSection() string
	SettingsVisible() bool
	SurfaceReady(surface string, token uint64)
	UpdatePreferences() UpdatePreferences
	ExportDiagnostics() (string, error)
	ReportPresentationWarning(code string)
	Appearance() (contentpack.Appearance, error)
	ContentState() (contentpack.State, error)
	FallbackAppearance(revision uint64) (contentpack.Appearance, error)
	ImportContent() (contentpack.State, error)
	SetContentEnabled(id string, enabled bool) (contentpack.State, error)
	RemoveContent(id string) (contentpack.State, error)
	SelectAppearance(character, avatar string) (contentpack.State, error)
	FeatureCapabilities() FeatureCapabilities
	FeatureGuidePending() bool
	FinishFeatureGuide() error
	OpenSystemPermissionSettings(id string) error
	RequestSystemPermission(ctx context.Context, id string) (PermissionRequestResult, error)
	ResetSystemPermission(ctx context.Context, id string) error
	RevealPermissionApp() error
	SystemPermissions() SystemPermissionState
	CapturePreferences() CapturePreferences
	CaptureShortcutSettings() ShortcutState
	CopyScreenImage(id string) error
	PasteShortcutSettings() ShortcutState
	SaveCaptureShortcut(v Shortcut) (ShortcutState, error)
	SavePasteShortcut(v Shortcut) (ShortcutState, error)
	SetCaptureEnabled(enabled bool) (CapturePreferences, error)
	SetCaptureIncludeBot(include bool) (CapturePreferences, error)

	// Connections and plugins
	PluginAction(id, action string) (plugins.Snapshot, error)
	PluginConnection(id, secret, caPEM string, clear bool) (plugins.Snapshot, error)
	PluginOAuthCancel(id string) (plugins.Snapshot, error)
	PluginOAuthStart(id string) (plugins.Snapshot, error)
	PluginServerDetail(id, server string, refresh bool) (plugins.ServerDetail, error)
	PluginSkillDetail(id, skill string) (plugins.SkillDetail, error)
	Plugins() (plugins.Snapshot, error)
	PickSSHIdentity() (api.SSHIdentity, error)
	ConfirmTelegram(confirmationID string) (telegram.Status, error)
	ConnectTelegram(token string, takeOver bool) (telegram.Status, error)
	DisconnectTelegram() (telegram.Status, error)
	FinishTelegramRemoval(removalID string) (telegram.Status, error)
	ForgetTelegram(target string) (telegram.Status, error)
	OpenTelegramSetup(pair bool) error
	TelegramStatus() telegram.Status
	ConfirmWeixinPairing(confirmationID string) (weixin.Status, error)
	FinishWeixinRemoval(removalID string) (weixin.Status, error)
	ForgetWeixin(target string) (weixin.Status, error)
	PauseWeixin() (weixin.Status, error)
	ResumeWeixin() (weixin.Status, error)
	StartWeixinPairing() (weixin.Status, error)
	VerifyWeixinPairing(code string) (weixin.Status, error)
	WeixinStatus() weixin.Status
}
