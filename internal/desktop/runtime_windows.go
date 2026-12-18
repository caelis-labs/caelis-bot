package desktop

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/app"
	"github.com/caelis-labs/caelis-bot/internal/appicon"
	"github.com/caelis-labs/caelis-bot/internal/contentpack"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/runtimeenv"
	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
	"github.com/caelis-labs/caelis-bot/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

//go:embed assets/app-icon.png
var appIcon []byte

func (t *launchTrace) failureMessage(stage string, err error) string {
	t.stop(stage, err)
	// Keep the original quit source and the later failure stage separately.
	t.note(stage, 1, err)
	t.note("exit", 1, err)
	hint := "Please check the application files and WebView2 Runtime."
	switch stage {
	case "compatibility":
		hint = "Use Windows 10 22H2 / Server 2022 or later, x64, with a desktop session and WebView2 Runtime."
	case "package":
		hint = "Check the package metadata. Extract the entire ZIP or repair Setup."
	case "data_directory", "portable_data", "webview_data":
		hint = "Check that the data folder is writable and supports private Windows permissions. For ZIP, use a writable NTFS folder for the complete package and its Data folder."
	case "instance_lock", "instance_notify", "instance_window", "instance_register":
		hint = "Check whether Caelis Bot is already running in the tray. The existing instance was left untouched."
	}
	if (stage == "data_directory" || stage == "portable_data" || stage == "webview_data") && strings.HasPrefix(windowsPreferredLanguages()[0], "zh") {
		hint = "请确认数据目录允许当前用户写入并支持私有权限。便携版请将完整 ZIP 解压到可写的 NTFS 目录，并保留程序旁的 Data 文件夹。"
	}
	if t.path != "" {
		hint += "\nDiagnostics: " + t.path
	}
	return fmt.Sprintf("Caelis Bot could not continue. %s\n%s · %s · PID %d · %s · %s", hint, stage, launchCause(err), os.Getpid(), t.id, time.Now().UTC().Format(time.RFC3339))
}

// Run owns only the Windows shell. Product state, backend assembly and the
// retained contextual views use the same contracts as the shipped Mac host.
func Run(assets fs.FS) error {
	return runWindows(assets, func(message string) {
		_, _ = windows.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr("Caelis Bot"), windows.MB_ICONERROR)
	})
}

func runWindows(assets fs.FS, showError func(string)) (result error) {
	trace := newLaunchTrace()
	stage := "package"
	defer func() {
		if result != nil {
			showError(trace.failureMessage(stage, result))
			result = errors.New("Caelis Bot startup or shutdown failed")
			return
		}
		trace.note("exit", 0, nil)
	}()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_, identity := applicationIdentity()
	root, portable, err := windowsProfile(filepath.Dir(exe), identity, windowsReleaseUpdates == "true")
	if err != nil {
		return err
	}
	stage = "data_directory"
	if err = localstate.EnsurePrivateDirectory(root); err != nil {
		return err
	}
	if err = os.Unsetenv("CAELIS_BOT_PORTABLE_ROOT"); err != nil {
		return err
	}
	if portable {
		stage = "portable_data"
		if err = preparePortableEnvironment(root); err != nil {
			return err
		}
	}
	// A blocked diagnostic file must not disable an otherwise healthy shell.
	if err = trace.open(root); err != nil {
		fmt.Fprintln(os.Stderr, "Startup log unavailable", launchCause(err))
	}
	trace.note("start", 0, nil)
	if assets == nil {
		stage = "assets"
		return errors.New("embedded product assets unavailable")
	}
	stage = "compatibility"
	if err = windowsCompatibility(); err != nil {
		return err
	}
	requests := make(chan string, 8)
	release, instance, err := acquireInstance(applicationInstanceID(root), root, os.Args[1:], requests)
	stage = instance
	if err != nil {
		return err
	}
	if release == nil {
		trace.stop(stage, nil)
		return nil
	}
	defer release()
	trace.note(stage, 0, nil)

	stage = "environment"
	env, _, err := runtimeenv.ResolveWithReport(context.Background(), os.Environ(), environmentNotebookHomes()...)
	if err != nil {
		return err
	}
	if err = runtimeenv.Install(env); err != nil {
		return err
	}

	stage = "assets"
	productAssets, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return err
	}
	authoring, err := fs.Sub(productAssets, "a2ui-authoring")
	if err != nil {
		return err
	}
	stage = "assembly"
	trace.note(stage, 0, nil)
	assembly, err := newProductAssembly(root, windowsPreferredLanguages(), func(*Service, *diagnosticlog.Logger) app.Host {
		return app.Host{SkillAuthoring: authoring, ProductAssets: productAssets, OpenURL: windowsOpenURL, RevealFile: windowsRevealFile, TrashFile: windowsTrashFile}
	})
	if err != nil {
		return err
	}
	s, core := assembly.Service, assembly.Core
	s.localChat.snapshot = core.Backend.ChatSnapshot
	defer core.Close()
	s.loginAtLogin = newWindowsLoginAtLogin()
	s.readClipboard = readWindowsClipboard
	s.terminalChoices = taskterminal.WindowsChoices
	terminalGate := &windowsTerminalGate{}
	openConsole := func(ctx context.Context, path, terminal string) (taskterminal.Window, error) {
		return terminalGate.launch(ctx, func() (taskterminal.Window, error) {
			switch terminal {
			case "system":
				return taskterminal.LaunchConsole(ctx, path)
			case "windows-console":
				return taskterminal.LaunchClassicConsole(ctx, path)
			case "windows-terminal":
				return taskterminal.LaunchHostedConsole(ctx, "wt.exe -w -1 -- {script}", path)
			default:
				return nil, taskterminal.NotLaunched(taskterminal.ErrWindowUnsupported)
			}
		})
	}
	terminalWindows := taskterminal.NewWindowManager(filepath.Join(root, "Terminal"), openConsole, core.WorkTerminal, s.taskWindowChanged, taskterminal.InputEpoch)
	defer terminalWindows.Close()
	s.taskWindows = terminalWindows
	s.taskError = func(id string, err error) {
		assembly.Diagnostics.Write(diagnosticlog.Record{Level: "error", Component: "terminal", Code: "task_open_failed", Item: id, Reason: diagnosticlog.Reason(err.Error())})
	}
	// Remote SSH transport remains explicitly unsupported. Machine setup does
	// not borrow a local task's runtime endpoint when a remote route is absent.
	s.openHTMLFile = windowsOpenHTMLFile
	s.openArtifactFile = windowsOpenURL
	s.openReleasePage = func() error { return windowsOpenURL(updates.ReleasePage) }
	appName, _ := applicationIdentity()
	var native *application.App
	stopUpdater := func() {}
	var updaterMu sync.Mutex
	stopUpdates := func() { updaterMu.Lock(); defer updaterMu.Unlock(); stopUpdater() }
	defer stopUpdates()
	var quitting, finished atomic.Bool
	quit := func(source string, failure error) {
		if quitting.CompareAndSwap(false, true) {
			trace.stop(source, failure)
			go func() {
				stopUpdates()
				if err := core.Close(); err != nil {
					trace.note("core_close", 1, err)
				}
				terminalWindows.CancelAll()
				terminalWindows.Close()
				s.shutdown()
				finished.Store(true)
				native.Quit()
			}()
		}
	}
	handler := application.AssetFileServerFS(assets)
	if s.content != nil {
		handler = s.content.Handler(handler)
	}
	handler = s.windowsCapturePreviewHandler(handler)
	stage = "webview_data"
	opts := application.WindowsOptions{DisableQuitOnLastWindowClosed: true, WebviewUserDataPath: filepath.Join(root, "WebView2")}
	if err = localstate.EnsurePrivateDirectory(opts.WebviewUserDataPath); err != nil {
		return err
	}
	stage = "windows_host"
	// A direct go build without the pinned host patch must never launch
	// a renderer with the upstream blanket permission policy.
	host, ok := any(&opts).(interface {
		ObserveWindowsHost(func(string, int, error), func(string) bool)
	})
	if !ok {
		return errors.New("Windows host patch required")
	}
	host.ObserveWindowsHost(func(event string, code int, err error) {
		switch event {
		case "wm_close", "wm_destroy", "wm_endsession", "get_message", "wm_quit":
			trace.stop(event, err)
		}
		trace.note(event, code, err)
	}, func(name string) bool { return strings.HasPrefix(name, "capture-slot-") })
	trace.note(stage, 0, nil)
	native = application.New(application.Options{
		Name: appName, Description: "A quiet desktop companion", Icon: appIcon,
		Assets:                      application.AssetOptions{Handler: handler},
		Services:                    []application.Service{application.NewService(s), application.NewService(core.Backend)},
		Windows:                     opts,
		DisableDefaultSignalHandler: true,
		ShouldQuit: func() bool {
			if finished.Load() {
				return true
			}
			quit("wails_quit", nil)
			return false
		},
		OnShutdown: func() { logError(core.Close()); s.shutdown() },
		ErrorHandler: func(err error) {
			if _, fatal := errors.AsType[*application.FatalError](err); fatal {
				showError(trace.failureMessage("wails_fatal", err))
				return
			}
			trace.note("wails_error", 0, err)
		},
		PanicHandler: func(*application.PanicDetails) {
			showError(trace.failureMessage("wails_panic", errors.New("desktop panic")))
			os.Exit(1)
		},
	})
	s.copyText = native.Clipboard.SetText
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-signals:
			quit("interrupt", nil)
		case <-done:
		}
	}()
	// Assign the menu before Wails creates the native tray, so OpenMenu keeps
	// its owner and the renderer never gains quit/menu authority.
	tray := native.SystemTray.New()
	if icon, err := png.Decode(bytes.NewReader(appIcon)); err == nil {
		tray.SetIcon(appicon.ICO(icon))
	} else {
		return err
	}
	tray.SetTooltip(appName)
	populate := func(state LanguageState) {
		menu := native.Menu.New()
		label := func(key string) string { return i18n.Text(state.Locale, "native."+key, nil) }
		menu.Add(label("chat")).OnClick(func(*application.Context) { go s.OpenHistory() })
		visible := s.Placement().Visible
		key := "showPet"
		if visible {
			key = "hidePet"
		}
		menu.Add(label(key)).OnClick(func(*application.Context) { go func() { logError(s.SetVisible(!visible)) }() })
		menu.AddSeparator()
		capture := s.FeatureCapabilities().Capture
		if capture.Available && capture.Enabled {
			menu.Add(label("capture.start")).OnClick(func(*application.Context) { go s.CaptureScreen() })
			menu.AddSeparator()
		}
		menu.Add(label("settings")).OnClick(func(*application.Context) { go s.OpenSettings() })
		menu.Add(label("updates")).OnClick(func(*application.Context) { go s.OpenUpdates() })
		menu.AddSeparator()
		menu.Add(label("quit")).OnClick(func(*application.Context) { quit("tray", nil) })
		tray.SetMenu(menu)
	}
	s.captureMenuChanged = func() { populate(s.LanguagePreferences()) }
	populate(s.LanguagePreferences())
	openMenu := func() { go func() { populate(s.LanguagePreferences()); tray.OpenMenu() }() }
	tray.OnClick(func() { go s.OpenHistory() })
	tray.OnRightClick(openMenu)
	// Native HWNDs must exist before installing pointer handling; delayed
	// creation also avoids reentrant pending WebView startup on Windows.
	native.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		trace.note("create_windows", 0, nil)
		pet := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "pet", Title: s.text("native.petTitle", nil), Width: 180, Height: 240, Frameless: true, DisableResize: true, Hidden: true,
			URL: "/?surface=pet", BackgroundType: application.BackgroundTypeTransparent, AlwaysOnTop: true,
			Windows: application.WindowsWindow{HiddenOnTaskbar: true, DisableFramelessWindowDecorations: true, WebView2CompositionHosting: true, ExStyle: windowsPetStyle, WindowDidMoveDebounceMS: 120}})
		bubble := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "bubble", Title: s.text("native.bubbleTitle", nil), Width: 360, Height: 68, Frameless: true, DisableResize: true, Hidden: true,
			URL: "/?surface=bubble", BackgroundType: application.BackgroundTypeTransparent, AlwaysOnTop: true,
			Windows: application.WindowsWindow{HiddenOnTaskbar: true, DisableFramelessWindowDecorations: true, WebView2CompositionHosting: true, ExStyle: windowsPetStyle}})
		history := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "history", Title: appName, Width: 640, Height: 700, MinWidth: 420, MinHeight: 360,
			Hidden: true, URL: "/?surface=context", EnableFileDrop: true, BackgroundColour: application.NewRGB(247, 247, 247)})
		settings := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "settings", Title: appName, Width: 1040, Height: 740, MinWidth: 520, MinHeight: 560,
			Hidden: true, URL: "/?surface=settings", BackgroundColour: application.NewRGB(247, 247, 247)})
		preview := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "artifact-preview", Title: appName, Width: 820, Height: 620, MinWidth: 520, MinHeight: 360,
			Hidden: true, URL: "/?surface=artifact-preview&chrome=web", BackgroundColour: application.NewRGB(247, 247, 247)})
		dock := native.Window.NewWithOptions(application.WebviewWindowOptions{Name: "tasks", Title: s.text("native.tasksTitle", nil), Width: 280, Height: 300,
			Frameless: true, DisableResize: true, Hidden: true, URL: "/?surface=windows-tasks", HideOnEscape: true, AlwaysOnTop: true,
			BackgroundType: application.BackgroundTypeTransparent,
			Windows:        application.WindowsWindow{HiddenOnTaskbar: true, DisableFramelessWindowDecorations: true, WebView2CompositionHosting: true, ExStyle: windowsPetStyle}})
		dock.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); dock.Hide() })
		windows := []*application.WebviewWindow{pet, bubble, history, settings, preview, dock}
		s.configureWindowsContext(native, appName, history, settings, preview)
		configureWorkerWindows(native, s, func(window *application.WebviewWindow) { window.Focus() }, nil, nil)
		broadcast := func(event string, value any) {
			data, _ := json.Marshal(value)
			s.notifyWorkerWindows("window.dispatchEvent(new CustomEvent('" + event + "',{detail:" + string(data) + "}))")
			for _, window := range windows {
				window.ExecJS("window.dispatchEvent(new CustomEvent('" + event + "',{detail:" + string(data) + "}))")
			}
		}
		s.contentChanged = func(value contentpack.Appearance) { broadcast("appearance-changed", value) }
		s.displayChanged = func(value DisplayState) { broadcast("display-changed", value) }
		s.languageChanged = func(value LanguageState) { populate(value); broadcast("language-changed", value) }
		pet.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); go func() { logError(s.SetVisible(false)) }() })
		d, err := newWindowsDriver(native, pet, bubble, history, s)
		if err != nil {
			quit("native_driver", err)
			return
		}
		d.taskWindow = dock
		d.diagnostic = func(code, reason string) {
			assembly.Diagnostics.Write(diagnosticlog.Record{Level: "info", Component: "desktop", Code: code, Reason: reason})
		}
		s.start(d)
		d.startNotifications(root, appName, trace)
		updaterMu.Lock()
		stopUpdater = s.startWindowsUpdater(root, core, terminalGate.pause, terminalWindows.CloseClientsForUpdate, func() { quit("updater", nil) }, func() {
			s.Notify("windows-update-ready", appName, s.text("native.windowsUpdateReady", nil), true)
		})
		if quitting.Load() {
			stopUpdater()
		}
		updaterMu.Unlock()
		atLogin := false
		for _, arg := range os.Args[1:] {
			atLogin = atLogin || arg == "--login-launch"
		}
		logError(assembly.StartForLaunch(atLogin))
		if !atLogin {
			go s.windowsLaunchAction(os.Args[1:])
		}
		d.diagnostic("native_ready", "Windows contextual shell initialized")
		if quitting.Load() {
			return
		}
		trace.note("native_ready", 0, nil)
		go func() {
			for {
				select {
				case action := <-requests:
					if !s.windowsLaunchAction([]string{action}) {
						logError(s.SetVisible(true))
					}
				case <-done:
					return
				}
			}
		}()
		d.capture.schedulePrewarm()
	})
	stage = "message_loop"
	trace.note(stage, 0, nil)
	err = native.Run()
	trace.note("loop_return", 0, err)
	source, failure := trace.outcome()
	if failure != nil {
		stage = source
		return failure
	}
	if source == "" {
		trace.stop("run_return", err)
	}
	return err
}

func (s *Service) configureWindowsContext(native *application.App, name string, history, settings, preview *application.WebviewWindow) {
	// Presentation tokens are confined to the UI thread. Closing a panel
	// invalidates delayed renderer acknowledgements without cancelling work.
	var presentation surfacePresentations
	var settingsMode settingsWindowMode
	prepare := func(window *application.WebviewWindow, surface, section string) {
		token := presentation.prepare(surface)
		window.ExecJS(fmt.Sprintf("(function prepare(){if(window.prepareSurface)window.prepareSurface(%q,%d,%q);else setTimeout(prepare,50)})()", surface, token, section))
	}
	s.surfaceReady = func(surface string, token uint64) {
		application.InvokeSync(func() {
			if !presentation.accept(surface, token) {
				return
			}
			target := history
			if surface == "settings" {
				target = settings
			}
			activateWindowsWindow(target)
		})
	}
	showHistory := func(section string) {
		if settingsMode.dismissWelcome() {
			presentation.cancel("settings")
			settings.Hide()
			settings.ExecJS("window.dispatchEvent(new Event('settings-close'))")
		}
		prepare(history, "chat", section)
	}
	s.openHistory = func() {
		if s.prepareWindowRecall() {
			application.InvokeSync(func() { showHistory("") })
		}
	}
	s.openWorkerHistory = func(id string, toggle bool) {
		if s.prepareWindowRecall() {
			application.InvokeSync(func() {
				presenting := presentation.tokens["chat"] != 0
				showHistory(workerHistorySection(id, toggle && (presenting || history.IsVisible() && !history.IsMinimised())))
			})
		}
	}
	s.focusSettings = func() { application.InvokeSync(func() { activateWindowsWindow(settings) }) }
	s.openSettings = func() {
		if !s.prepareWindowRecall() {
			return
		}
		s.presentSettings(application.InvokeSync, func(welcome bool, title, section string) {
			resize := settingsMode.open(welcome)
			if welcome {
				presentation.cancel("chat")
				history.Hide()
				history.ExecJS("window.dispatchEvent(new Event('history-close'))")
			}
			if resize {
				settings.Hide()
				if welcome {
					settings.SetSize(640, 660)
				} else {
					settings.SetSize(1040, 740)
				}
			}
			settings.SetTitle(strings.Replace(title, "Caelis Bot", name, 1))
			prepare(settings, "settings", section)
		})
	}
	s.closeHistory = func() {
		application.InvokeSync(func() {
			presentation.cancel("chat")
			history.ExecJS("window.dispatchEvent(new Event('history-close'))")
			history.Hide()
		})
	}
	s.closeSettings = func() {
		application.InvokeSync(func() {
			if !settingsMode.visible.Load() {
				return
			}
			presentation.cancel("settings")
			settingsMode.visible.Store(false)
			settings.ExecJS("window.dispatchEvent(new Event('settings-close'))")
			settings.Hide()
		})
	}
	s.settingsVisible = func() bool { return settingsMode.visible.Load() && settings.IsVisible() }
	s.historyVisible = func() bool { return history.IsVisible() }
	s.petChatCanHide = func() bool {
		return history.IsVisible() && history.IsFocused() && !history.IsMinimised()
	}
	s.recallWindows = func() {
		if !s.prepareWindowRecall() {
			return
		}
		application.InvokeSync(func() {
			if settingsMode.visible.Load() && settings.IsVisible() {
				activateWindowsWindow(settings)
				settings.ExecJS("window.dispatchEvent(new Event('settings-open'))")
			} else {
				showHistory("")
			}
		})
	}
	history.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); go s.CloseHistory() })
	settings.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); go s.CloseSettings() })
	preview.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); preview.Hide() })
	s.openArtifactPreview = func() {
		application.InvokeSync(func() {
			selection, err := s.CurrentArtifactPreview()
			if err != nil {
				return
			}
			preview.SetTitle(selection.Name)
			activateWindowsWindow(preview)
			preview.ExecJS("window.dispatchEvent(new Event('artifact-preview-changed'))")
		})
	}
	s.pickFiles = func() ([]string, error) {
		return native.Dialog.OpenFile().AttachToWindow(history).CanChooseFiles(true).CanChooseDirectories(false).SetTitle(s.text("native.addFileTitle", nil)).PromptForMultipleSelection()
	}
	s.pickRuntimeCLI = func() (string, error) {
		return native.Dialog.OpenFile().AttachToWindow(settings).CanChooseFiles(true).AddFilter("Program", "*.exe").PromptForSingleSelection()
	}

	s.pickContentFile = func() (string, error) {
		return native.Dialog.OpenFile().AttachToWindow(settings).CanChooseFiles(true).AddFilter(s.text("native.contentPackFilter", nil), "*.caelispack").PromptForSingleSelection()
	}
	s.saveDiagnosticPath = func() (string, error) {
		return native.Dialog.SaveFile().AttachToWindow(settings).SetFilename("Caelis-Bot-diagnostics.json").AddFilter("JSON", "*.json").PromptForSingleSelection()
	}
	s.saveArtifactPath = func(name string) (string, error) {
		owner := history
		if preview.IsFocused() {
			owner = preview
		}
		return native.Dialog.SaveFile().AttachToWindow(owner).SetFilename(name).CanCreateDirectories(true).PromptForSingleSelection()
	}
	s.filesChanged = func() { history.ExecJS("window.dispatchEvent(new Event('files-changed'))") }
	history.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		paths := append([]string(nil), e.Context().DroppedFiles()...)
		go func() {
			s.mu.Lock()
			before := len(s.files)
			_, err := s.stageFiles(paths)
			added := len(s.files) - before
			s.mu.Unlock()
			message := ""
			if err != nil {
				message = err.Error()
			}
			data, _ := json.Marshal(map[string]any{"error": message, "added": added})
			history.ExecJS("window.dispatchEvent(new CustomEvent('files-changed',{detail:" + string(data) + "}))")
		}()
	})
}

func (s *Service) windowsLaunchAction(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--chat":
			s.OpenHistory()
		case "--settings":
			s.OpenSettings()
		case "--updates":
			s.OpenUpdates()
		case "--capture":
			s.CaptureScreen()
		case "--paste-image":
			s.PasteImage()
		default:
			continue
		}
		return true
	}
	return false
}
