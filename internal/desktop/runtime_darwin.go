//go:build darwin && cgo

package desktop

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/runtimeenv"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
	"github.com/caelis-labs/caelis-bot/internal/updates"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed assets/app-icon.png
var appIcon []byte

func Run(assets fs.FS) error {
	if err := prepareDevelopmentProfileEnvironment(); err != nil {
		return err
	}
	env, report, envErr := runtimeenv.ResolveWithReport(context.Background(), os.Environ(), environmentNotebookHomes()...)
	if err := runtimeenv.Install(env); err != nil {
		envErr = err
	}

	appName, _ := applicationIdentity()
	root, err := applicationDataDirectory()
	if err != nil {
		return err
	}
	authoring, err := fs.Sub(assets, "frontend/dist/a2ui-authoring")
	if err != nil {
		return err
	}
	assembly, err := newProductAssembly(root, macPreferredLanguages(), func(s *Service, diagnostics *diagnosticlog.Logger) app.Host {
		return app.Host{SkillAuthoring: authoring, OpenURL: func(url string) error { return exec.Command("/usr/bin/open", url).Run() },
			RevealFile: func(path string) error { return exec.Command("/usr/bin/open", "-R", path).Run() },
			TrashFile:  trashNativePath}
	})
	if err != nil {
		return err
	}
	s, core, diagnostics := assembly.Service, assembly.Core, assembly.Diagnostics
	s.loginAtLogin = newMacLoginAtLogin()
	defer core.Close()
	back := core.Backend
	s.localChat.snapshot = back.ChatSnapshot
	if envErr != nil {
		// Resolve returns only locally generated causes, never shell output/values.
		diagnostics.Write(diagnosticlog.Record{Level: "error", Component: "environment", Code: "shell_environment_failed", Reason: envErr.Error()})
	} else if report.HomeRestored || report.RecoveredPathEntries > 0 {
		diagnostics.Write(diagnosticlog.Record{Level: "info", Component: "environment", Code: "shell_environment_recovered", Reason: fmt.Sprintf("account home restored: %t; inherited PATH entries recovered: %d", report.HomeRestored, report.RecoveredPathEntries)})
	} else {
		diagnostics.Write(diagnosticlog.Record{Level: "info", Component: "environment", Code: "shell_environment_loaded", Reason: "user login and interactive shell exports loaded for native runtimes"})
	}
	s.terminalChoices = func() []taskterminal.Choice { return taskterminal.Choices(terminalInstalled) }
	terminalWindows := taskterminal.NewWindowManager(filepath.Join(root, "Terminal"), func(ctx context.Context, path string) (taskterminal.Window, error) {
		p, err := s.TaskPreferences()
		if err != nil {
			return nil, taskterminal.NotLaunched(err)
		}
		if p.Terminal == "custom" {
			return nil, taskterminal.LaunchCustom(ctx, p.CustomCommand, path)
		}
		return s.openManagedTerminal(ctx, p.Terminal, path)
	}, core.WorkTerminal, s.taskWindowChanged, taskterminal.InputEpoch)

	defer terminalWindows.Close()
	s.taskWindows = terminalWindows
	s.taskError = func(id string, err error) {
		diagnostics.Write(diagnosticlog.Record{Level: "error", Component: "terminal", Code: "task_open_failed", Item: id, Reason: diagnosticlog.Reason(err.Error()), Fingerprint: diagnosticlog.Fingerprint([]byte(err.Error()))})
	}
	s.readClipboard = readMacClipboard
	var nativeApp *application.App
	var closeContextWindow func()
	var quitting, finished atomic.Bool
	quit := func() {
		if quitting.CompareAndSwap(false, true) {
			go func() {
				logError(core.Close())
				// Drain/stop native surfaces while the AppKit loop is still alive.
				// A permission poll can hold s.mu while awaiting InvokeSync; doing
				// the first shutdown only on AppKit's OnShutdown can invert that wait.
				terminalWindows.CancelAll()
				terminalWindows.Close()
				s.shutdown()
				finished.Store(true)
				nativeApp.Quit()
			}()
		}
	}
	assetHandler := application.AssetFileServerFS(assets)
	if s.content != nil {
		assetHandler = s.content.Handler(assetHandler)
	}
	nativeApp = application.New(application.Options{
		Name: appName, Description: "A quiet desktop companion",
		Icon:                        appIcon,
		Assets:                      application.AssetOptions{Handler: assetHandler},
		Services:                    []application.Service{application.NewService(s), application.NewService(back)},
		Mac:                         application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory, ApplicationShouldTerminateAfterLastWindowClosed: false},
		DisableDefaultSignalHandler: true,
		ShouldQuit: func() bool {
			if finished.Load() {
				return true
			}
			if macSystemTermination() {
				quit()
			} else if !quitting.Load() && closeContextWindow != nil {
				closeContextWindow()
			}
			return false
		},
		OnShutdown: func() {
			stopMacUpdater()
			logError(core.Close())
			s.shutdown()
		},
		SingleInstance: &application.SingleInstanceOptions{UniqueID: applicationInstanceID(root), OnSecondInstanceLaunch: func(application.SecondInstanceData) { _ = s.SetVisible(true) }},
	})
	signals := make(chan os.Signal, 1)
	s.copyText = nativeApp.Clipboard.SetText
	s.openArtifactFile = func(path string) error { return exec.Command("/usr/bin/open", path).Run() }

	s.openReleasePage = func() error { return exec.Command("/usr/bin/open", updates.ReleasePage).Run() }
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() { <-signals; quit() }()
	pet := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "pet", Title: s.text("native.petTitle", nil), Width: 180, Height: 240, Frameless: true, DisableResize: true, Hidden: true,
		IgnoreMouseEvents: true, URL: "/?surface=pet", BackgroundType: application.BackgroundTypeTransparent,
		Mac: application.MacWindow{Backdrop: application.MacBackdropTransparent, DisableShadow: true, CornerType: application.MacWindowCornerTypeSquare,
			WindowLevel: application.MacWindowLevelFloating, CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces | application.MacWindowCollectionBehaviorStationary | application.MacWindowCollectionBehaviorFullScreenAuxiliary | application.MacWindowCollectionBehaviorIgnoresCycle},
	})
	history := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "history", Title: appName, Width: 640, Height: 700, MinWidth: 420, MinHeight: 360,
		Hidden: true, URL: "/?surface=context&chrome=native", EnableFileDrop: true, BackgroundType: application.BackgroundTypeTransparent,
		Mac: application.MacWindow{Backdrop: application.MacBackdropTransparent, TitleBar: application.MacTitleBar{AppearsTransparent: true}},
	})
	preview := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "artifact-preview", Title: appName, Width: 820, Height: 620, MinWidth: 520, MinHeight: 360,
		Hidden: true, URL: "/?surface=artifact-preview", BackgroundType: application.BackgroundTypeSolid,
		Mac: application.MacWindow{TitleBar: application.MacTitleBar{UseToolbar: true, ToolbarStyle: application.MacToolbarStyleUnifiedCompact}},
	})
	preview.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); preview.Hide() })
	s.openArtifactPreview = func() {
		application.InvokeSync(func() {
			selection, err := s.CurrentArtifactPreview()
			if err != nil {
				return
			}
			preview.SetTitle(selection.Name)
			macArtifactPreviewToolbarSelection(preview, selection)
			preview.UnMinimise()
			preview.Show()
			preview.Focus()
			preview.ExecJS("window.dispatchEvent(new Event('artifact-preview-changed'))")
		})
	}
	bubble := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "bubble", Title: s.text("native.bubbleTitle", nil), Width: 360, Height: 68, Frameless: true, DisableResize: true, Hidden: true,
		URL: "/?surface=bubble", BackgroundType: application.BackgroundTypeTransparent,
		Mac: application.MacWindow{Backdrop: application.MacBackdropTransparent, DisableShadow: true},
	})
	prop := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "prop", Title: s.text("native.propTitle", nil), Width: 520, Height: 360, Frameless: true, DisableResize: true, Hidden: true,
		URL: "/?surface=prop", BackgroundType: application.BackgroundTypeTransparent,
		Mac: application.MacWindow{Backdrop: application.MacBackdropTransparent, DisableShadow: true},
	})
	// Each contextual surface owns its dimensions and retained WebView.
	settings := nativeApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "settings", Title: appName, Width: 1040, Height: 740, MinWidth: 520, MinHeight: 560,
		Hidden: true, URL: "/?surface=settings&chrome=native", BackgroundType: application.BackgroundTypeSolid,
	})
	syncDock := func(opening bool) {
		if s.workerWindowsOpen != nil && s.workerWindowsOpen() {
			opening = true
		}
		syncMacDock(history, settings, opening)
	}
	var settingsMode, setupMode atomic.Bool
	var presentation surfacePresentations
	prepare := func(window *application.WebviewWindow, surface, section string) {
		token := presentation.prepare(surface)
		window.ExecJS(fmt.Sprintf("(function prepare(){if(window.prepareSurface)window.prepareSurface(%q,%d,%q);else setTimeout(prepare,50)})()", surface, token, section))
	}
	s.surfaceReady = func(surface string, token uint64) {
		application.InvokeSync(func() {
			if !presentation.accept(surface, token) {
				return
			}
			if surface != "settings" {
				return // Chat is already shown by its native open request.
			}
			syncDock(true)
			settings.UnMinimise()
			settings.Show()
			settings.Focus()
		})
	}
	for _, window := range []*application.WebviewWindow{bubble, history} {
		window.OnWindowEvent(events.Mac.WebViewDidFinishNavigation, func(*application.WindowEvent) { syncMacMaterials() })
	}
	configureWorkerWindows(nativeApp, s, func(window *application.WebviewWindow) {
		syncDock(true)
		window.Focus()
	}, func() { syncDock(false) }, macWindowDisplay)
	s.focusSettings = func() { application.InvokeSync(func() { settings.UnMinimise(); settings.Show(); settings.Focus() }) }
	s.openSettings = func() {
		if !s.prepareWindowRecall() {
			return
		}
		s.presentSettings(application.InvokeSync, func(welcome bool, title, section string) {
			settingsMode.Store(true)
			if welcome {
				presentation.cancel("chat")
				history.Hide()
				history.ExecJS("window.dispatchEvent(new Event('history-close'))")
			}
			if setupMode.Swap(welcome) != welcome {
				settings.Hide()
				if welcome {
					resizeMacContextWindow(settings, 640, 660)
				} else {
					resizeMacContextWindow(settings, 1040, 740)
				}
			}
			settings.SetTitle(strings.Replace(title, "Caelis Bot", appName, 1))
			syncDock(true)
			prepare(settings, "settings", section)
		})
	}
	s.closeSettings = func() {
		application.InvokeSync(func() {
			// Onboarding may already have opened chat before its completion
			// callback closes settings. Do not hide that new chat view.
			if !settingsMode.Load() {
				return
			}
			presentation.cancel("settings") // Ignore acknowledgements after dismissal.
			settingsMode.Store(false)
			settings.ExecJS("window.dispatchEvent(new Event('settings-close'))")
			settings.Hide()
			syncDock(false)
		})
	}
	s.settingsVisible = func() bool { return settingsMode.Load() && macWindowVisible(settings) }
	s.saveDiagnosticPath = func() (string, error) {
		return nativeApp.Dialog.SaveFile().AttachToWindow(settings).SetFilename("Caelis-Bot-diagnostics.json").
			SetMessage(s.text("native.diagnosticExportMessage", nil)).
			AddFilter("JSON", "*.json").CanCreateDirectories(true).PromptForSingleSelection()
	}

	s.pickSSHIdentity = func() (string, error) {
		picker := nativeApp.Dialog.OpenFile().AttachToWindow(settings).CanChooseFiles(true).CanChooseDirectories(false).ShowHiddenFiles(true).SetTitle(s.text("native.pickSSHKeyTitle", nil)).SetButtonText(s.text("native.choose", nil))
		if home, err := os.UserHomeDir(); err == nil {
			directory := filepath.Join(home, ".ssh")
			if info, err := os.Stat(directory); err == nil && info.IsDir() {
				picker.SetDirectory(directory)
			}
		}
		return picker.PromptForSingleSelection()
	}
	s.pickRuntimeCLI = func() (string, error) {
		return nativeApp.Dialog.OpenFile().AttachToWindow(settings).CanChooseFiles(true).CanChooseDirectories(false).SetTitle(s.text("native.pickRuntimeTitle", nil)).SetButtonText(s.text("native.choose", nil)).PromptForSingleSelection()
	}
	s.pickContentFile = func() (string, error) {
		return nativeApp.Dialog.OpenFile().AttachToWindow(settings).CanChooseFiles(true).CanChooseDirectories(false).AddFilter(s.text("native.contentPackFilter", nil), "*.caelispack").SetTitle(s.text("native.importContentTitle", nil)).SetButtonText(s.text("native.import", nil)).PromptForSingleSelection()
	}
	s.contentChanged = func(value contentpack.Appearance) {
		data, _ := json.Marshal(value)
		s.notifyWorkerWindows("window.dispatchEvent(new CustomEvent('appearance-changed',{detail:" + string(data) + "}))")
		for _, window := range []*application.WebviewWindow{pet, history, settings, bubble} {
			window.ExecJS("window.dispatchEvent(new CustomEvent('appearance-changed',{detail:" + string(data) + "}))")
		}
	}
	showHistory := func(section string) {
		// A hidden WKWebView may defer its first layout acknowledgement.
		// Order chat in before retiring the welcome window so AppKit keeps
		// the application active through the transition.
		syncDock(true)
		history.UnMinimise()
		history.Show()
		history.Focus()
		if setupMode.Swap(false) {
			presentation.cancel("settings")
			settingsMode.Store(false)
			settings.Hide()
			settings.ExecJS("window.dispatchEvent(new Event('settings-close'))")
		}
		prepare(history, "chat", section)
		if os.Getenv("CAELIS_BOT_DESKTOP_TRACE") != "" {
			log.Printf("Chat presentation visible=%t focused=%t", macWindowVisible(history), history.IsFocused())
		}
	}
	s.openHistory = func() {
		if s.prepareWindowRecall() {
			application.InvokeSync(func() { showHistory("") })
		}
	}
	s.openWorkerHistory = func(id string, toggle bool) {
		if s.prepareWindowRecall() {
			application.InvokeSync(func() {
				showHistory(workerHistorySection(id, toggle && macWindowVisible(history)))
			})
		}
	}
	s.closeHistory = func() {
		application.InvokeSync(func() {
			presentation.cancel("chat")
			history.ExecJS("window.dispatchEvent(new Event('history-close'))")
			history.Hide()
			syncDock(false)
		})
	}
	s.historyVisible = func() bool { return macWindowVisible(history) }
	s.historyCanHide = func() bool { return macWindowCanHide(history) }
	s.petChatCanHide = func() bool { return macWindowPetCanHide(history) }
	s.recallWindows = func() {
		if !s.prepareWindowRecall() {
			return
		}
		application.InvokeSync(func() {
			if settingsMode.Load() && macWindowOpen(settings) {
				settings.UnMinimise()
				settings.Show()
				settings.Focus()
				settings.ExecJS("window.dispatchEvent(new Event('settings-open'))")
			} else {
				showHistory("")
			}
		})
	}
	history.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		s.closeHistory()
	})
	settings.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); s.closeSettings() })
	// Dock Quit is a contextual-window action. Only the status menu requests
	// user-initiated process shutdown; updater/restart/system cleanup stays intact.
	closeContextWindow = func() {
		if s.closeWorkerContext != nil && s.closeWorkerContext() {
			return
		}
		if preview.IsFocused() {
			preview.Hide()
			return
		}
		closeMacContextWindow(history, settings)
	}
	// Wails' default Dock callback reveals every hidden window, including the
	// private pet/prop webviews. Cancel it and recall only open panels.
	nativeApp.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
		e.Cancel()
		if !s.prepareWindowRecall() {
			return
		}
		application.InvokeSync(func() {
			if !macWindowOpen(history) && !macWindowOpen(settings) {
				return
			}
			if settingsMode.Load() {
				syncDock(true)
				settings.UnMinimise()
				settings.Show()
				settings.Focus()
			} else {
				showHistory("")
			}
		})
	})
	for _, window := range []*application.WebviewWindow{history, settings} {
		window.OnWindowEvent(events.Mac.WindowDidBecomeKey, func(*application.WindowEvent) {
			// AppKit can reveal a window without Wails.Show (for example, an
			// accessibility activation). Wails otherwise keeps Hidden=true and
			// discards the native close button before our closing hook sees it.
			application.InvokeSync(func() {
				if !window.IsFocused() {
					return // A queued activation must not reopen or refocus a window.
				}
				window.Show()
				syncDock(false)
				if window == history {
					// Ordinary app focus must not reset an existing history read.
					history.ExecJS("window.dispatchEvent(new Event('history-visible'))")
				} else {
					settings.ExecJS("window.dispatchEvent(new Event('settings-focus'))")
				}
			})
		})
	}
	history.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		s.mu.Lock()
		before := len(s.files)
		_, err := s.stageFiles(e.Context().DroppedFiles())
		added := len(s.files) - before
		s.mu.Unlock()
		message := ""
		if err != nil {
			message = err.Error()
		}
		encoded, _ := json.Marshal(map[string]any{"error": message, "added": added})
		history.ExecJS("window.dispatchEvent(new CustomEvent('files-changed',{detail:" + string(encoded) + "}))")
	})
	s.pickFiles = func() ([]string, error) {
		return nativeApp.Dialog.OpenFile().AttachToWindow(history).CanChooseFiles(true).CanChooseDirectories(false).
			SetTitle(s.text("native.addFileTitle", nil)).SetButtonText(s.text("native.add", nil)).PromptForMultipleSelection()
	}
	s.saveArtifactPath = func(name string) (string, error) {
		owner := history
		if preview.IsFocused() {
			owner = preview
		}
		return nativeApp.Dialog.SaveFile().AttachToWindow(owner).SetFilename(name).
			SetMessage(s.text("native.saveArtifactTitle", nil)).CanCreateDirectories(true).PromptForSingleSelection()
	}
	s.filesChanged = func() {
		history.ExecJS("window.dispatchEvent(new Event('files-changed'))")
	}
	pet.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); _ = s.SetVisible(false) })
	// AppKit owns the tray and pet context menus; Wails owns keyboard commands.
	// Drop Wails' unrelated File/View/Window/Help fixture menus.
	populate := func(menu *application.Menu, locale i18n.Locale) {
		text := func(key string) string { return i18n.Text(locale, "native."+key, nil) }
		menu.Add(text("openChat")).OnClick(func(*application.Context) { s.OpenHistory() })
		menu.Add(text("settings")).SetAccelerator("Cmd+,").OnClick(func(*application.Context) { s.OpenSettings() })
		menu.Add(text("updates")).OnClick(func(*application.Context) { s.OpenUpdates() })
		menu.Add(text("showPet")).OnClick(func(*application.Context) { logError(s.SetVisible(true)) })
		menu.Add(text("hidePet")).OnClick(func(*application.Context) { logError(s.SetVisible(false)) })
		menu.AddSeparator()
		menu.Add(text("closeWindow")).SetAccelerator("Cmd+W").OnClick(func(*application.Context) { closeContextWindow() })
	}
	updateLanguage := func(state LanguageState) {
		applicationMenu := nativeApp.Menu.New()
		populate(applicationMenu.AddSubmenu(appName), state.Locale)
		applicationMenu.AddRole(application.EditMenu)
		nativeApp.Menu.Set(applicationMenu)
		if settingsMode.Load() {
			key := "native.settingsTitle"
			if setupMode.Load() {
				key = "native.welcomeTitle"
			}
			settings.SetTitle(strings.Replace(i18n.Text(state.Locale, key, nil), "Caelis Bot", appName, 1))
		}
		pet.SetTitle(strings.Replace(i18n.Text(state.Locale, "native.petTitle", nil), "Caelis Bot", appName, 1))
		bubble.SetTitle(strings.Replace(i18n.Text(state.Locale, "native.bubbleTitle", nil), "Caelis Bot", appName, 1))
		prop.SetTitle(strings.Replace(i18n.Text(state.Locale, "native.propTitle", nil), "Caelis Bot", appName, 1))
	}
	updateLanguage(s.LanguagePreferences())
	s.displayChanged = func(state DisplayState) {
		s.mu.Lock()
		d, ok := s.native.(*macDriver)
		s.mu.Unlock()
		if ok {
			d.taskDisplay(state)
		}
		for _, window := range []*application.WebviewWindow{history, settings, preview} {
			macWindowDisplay(window, state)
		}
		data, _ := json.Marshal(state)
		s.notifyWorkerWindows("window.dispatchEvent(new CustomEvent('display-changed',{detail:" + string(data) + "}))")
		for _, window := range []*application.WebviewWindow{pet, history, settings, bubble, prop, preview} {
			window.ExecJS("window.dispatchEvent(new CustomEvent('display-changed',{detail:" + string(data) + "}))")
		}
	}
	s.languageChanged = func(state LanguageState) {
		data, _ := json.Marshal(state)
		s.notifyWorkerWindows("window.dispatchEvent(new CustomEvent('language-changed',{detail:" + string(data) + "}))")
		application.InvokeSync(func() {
			updateLanguage(state)
			macArtifactPreviewToolbarLanguage(preview, state.Locale)
			for _, window := range []*application.WebviewWindow{pet, history, bubble, prop} {
				window.ExecJS("window.dispatchEvent(new CustomEvent('language-changed',{detail:" + string(data) + "}))")
			}
		})
		s.mu.Lock()
		d, ok := s.native.(*macDriver)
		s.mu.Unlock()
		if ok {
			d.language(state.Locale)
		}
	}
	macTrackLoginLaunch()
	nativeApp.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		for _, window := range []*application.WebviewWindow{history, settings, preview} {
			macWindowDisplay(window, s.DisplayPreferences())
		}
		if !installMacAppIcon() {
			log.Print("Desktop application icon could not be decoded")
		}
		driver := newMacDriver(pet, bubble, history, prop, s, quit, core.RequestReconnectProbe)
		driver.taskDisplay(s.DisplayPreferences())
		s.start(driver)
		installMacArtifactPreviewToolbar(preview, s.LanguagePreferences().Locale)
		styleMacSettings(settings)
		startMacUpdater(s, core.PrepareUpdate, core.CancelUpdate, func() error {
			quitting.Store(true)
			err := core.Close()
			terminalWindows.CancelAll()
			terminalWindows.Close()
			s.shutdown()
			// Sparkle owns the following Apple quit event. Wails must permit
			// that exact event after native shutdown, without sending its own
			// competing Quit before invoking Sparkle's install handler.
			finished.Store(true)
			return err
		})
		if err := assembly.StartForLaunch(macLaunchedAtLogin()); err != nil {
			logError(err)
		}
	})
	return nativeApp.Run()
}
