package desktop

import (
	"context"
	"errors"
	"log"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
)

// productAssembly is the one product owner for a native host. It has no Wails
// dependency: only the host creates windows, menus and platform effects.
type productAssembly struct {
	Service     *Service
	Core        *app.Application
	Diagnostics *diagnosticlog.Logger
}

func newProductAssembly(root string, languages []string, effects func(*Service, *diagnosticlog.Logger) app.Host) (*productAssembly, error) {
	diagnostics := diagnosticlog.NewAsync(filepath.Join(root, "Logs"))
	s := newService(fileStore{filepath.Join(root, "placement.json")})
	s.configurePermissionGuide(filepath.Join(root, "permission-guide.json"))
	s.configureFeatureGuide(filepath.Join(root, "feature-guide.json"))
	logError(s.configureCapture(filepath.Join(root, "Captures")))
	logError(s.configureLanguage(filepath.Join(root, "language.json"), languages))
	logError(s.configureDisplay(filepath.Join(root, "display.json")))
	s.content = contentpack.NewRecoveringRegistry(filepath.Join(root, "content"))
	host := effects(s, diagnostics)
	host.Locale = func() i18n.Locale { return s.LanguagePreferences().Locale }
	host.Diagnostics = diagnostics
	host.ResolveFiles = s.resolveDraftFiles
	host.ConsumeFiles = s.consumeDraftFilesChecked
	host.Gesture = s.Gesture
	host.Notify = s.Notify
	host.DismissNotification = s.DismissNotification
	host.Observe = s.observeCharacter
	host.ObserveTasks = func(previews []api.TaskPreview, working bool) {
		s.observeWorkerActivity(working)
		s.observeTasks(previews)
	}
	host.ReportError = logError
	host.RuntimeChanged = func(directory string, first bool) error {
		return s.switchSelection(filepath.Join(directory, "draft-files.json"), first)
	}
	core, err := app.New(root, host)
	if err != nil {
		return nil, err
	}
	back := core.Backend
	s.bindDraftBatches(back)
	backend.ConfigureWorkerDrafts(back, s.resolveWorkerFiles)
	s.workerTasks = back.WorkerTasks
	backend.ConfigureWorkerReads(back, s.registerWorkerRead)
	s.workerTerminalAvailable = func(ctx context.Context, id string) bool {
		_, err := core.WorkTerminal(ctx, id)
		return err == nil
	}
	s.registerSSHIdentity = back.RegisterSSHIdentity
	s.workerTaskView = func(ctx context.Context, id string) (bool, error) {
		for _, task := range back.WorkerTasks() {
			if task.ID != id {
				continue
			}
			// An empty machine is the native local environment. The original
			// terminal controller owns local reuse and launch uncertainty.
			if task.Machine == "" {
				return false, nil
			}
			if s.openWorkerTask == nil {
				return true, errors.New("worker_view_unavailable")
			}
			if err := s.openWorkerTask(task); err != nil {
				return true, err
			}
			s.mu.Lock()
			s.workerTaskSelection = id
			s.mu.Unlock()
			return true, nil
		}
		return true, errors.New("worker_view_unavailable")
	}
	s.originalMediaImage = func(id string) (api.InputFile, []byte, error) { return backend.OriginalMediaImage(back, id) }
	s.revealMediaFile = host.RevealFile
	s.originalScreenImage = func(id string) (api.InputFile, []byte, error) { return backend.OriginalScreenImage(back, id) }
	s.submitLocalImageQuote = func(ctx context.Context, input api.Submission, resolve func(api.Item, string) (api.InputFile, error)) (api.Receipt, error) {
		return backend.SubmitWithLocalImageQuote(ctx, back, input, resolve)
	}
	s.resolveArtifact = func(id string) (string, error) { return backend.ResolveRemoteArtifact(back, id) }
	s.resolveArtifactCopy = func(id string) (api.TaskFileCopy, error) { return backend.ResolveRemoteArtifactCopy(back, id) }
	s.telegram = core.Telegram
	s.weixin = core.Weixin
	s.pluginSnapshot = core.PluginSnapshot
	s.pluginAction = core.PluginAction
	s.pluginConnection = core.PluginConnection
	s.pluginOAuthStart = core.PluginOAuthStart
	s.pluginOAuthCancel = core.PluginOAuthCancel
	s.pluginSkillDetail = core.PluginSkillDetail
	s.pluginServerDetail = core.PluginServerDetail
	s.openExternalURL = back.OpenMessageLink
	s.configureCaptureBackend(back)
	s.needsSetup = core.NeedsSetup
	logError(s.configureSelection(filepath.Join(core.ProviderDirectory(), "draft-files.json")))
	s.storage, s.cleanStorage = core.AttachmentStorage, core.CleanAttachments
	s.diagnosticReport = back.DiagnosticReport
	s.presentationWarning = func(code string) {
		diagnostics.Write(diagnosticlog.Record{Level: "warn", Component: "renderer", Code: code})
	}
	s.activate = func() {
		if core.NeedsSetup() {
			s.showSettings("setup")
			return
		}
		s.PetToggleHistory()
	}
	return &productAssembly{Service: s, Core: core, Diagnostics: diagnostics}, nil
}

func (p *productAssembly) Start() error {
	return p.StartForLaunch(false)
}

func (p *productAssembly) StartForLaunch(atLogin bool) error {
	if !atLogin && p.Core.NeedsSetup() {
		p.Service.showSettings("setup")
	}
	p.Core.StartBackground()
	return nil
}

func logError(err error) {
	if err != nil {
		log.Print(err)
	}
}
