package main

import (
	"bot-hub/internal/channel"
	"bot-hub/internal/cli"
	"bot-hub/internal/desktophost"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed assets/tray_mac_template.png
var trayMacTemplateIcon []byte

//go:embed assets/tray_color.png
var trayColorIcon []byte

//go:embed assets/app_icon.png
var appIcon []byte

const (
	desktopShellInitJS = "window.__pebbleDesktopShell=true;"
	macShellInitJS     = "if(/Mac/.test(navigator.platform)){window.__bothubMacShell=true;document.documentElement.classList.add('mac-app');}"
	winShellInitJS     = "if(/Win/i.test(navigator.platform)||/Windows/i.test(navigator.userAgent)){window.__pebbleWinShell=true;window.__pebbleWinNativeDrag=true;document.documentElement.classList.add('win-app');}"
)

func winStateSyncJS(maximized, fullscreen bool) string {
	return "document.documentElement.classList.toggle('win-maximized'," + strconv.FormatBool(maximized) + ");" +
		"document.documentElement.classList.toggle('win-fullscreen'," + strconv.FormatBool(fullscreen) + ");"
}

func desktopWindowOptions(isWin bool) application.WebviewWindowOptions {
	bg := application.NewRGB(255, 255, 255)
	if isWin {
		bg = application.NewRGB(23, 23, 23)
	}
	return application.WebviewWindowOptions{
		Title:                "Pebble",
		Width:                desktopWindowDefaultWidth,
		Height:               desktopWindowDefaultHeight,
		MinWidth:             desktopWindowMinWidth,
		MinHeight:            desktopWindowMinHeight,
		Frameless:            isWin,
		AllowSimpleEventEmit: true,
		BackgroundColour:     bg,
		URL:                  "/desktop-setup",
		JS:                   desktopShellInitJS + macShellInitJS + winShellInitJS,
		Mac: application.MacWindow{
			TitleBar:           application.MacTitleBarHiddenInset,
			WebviewPreferences: application.MacWebviewPreferences{FullscreenEnabled: application.Enabled},
		},
		Windows: application.WindowsWindow{
			Theme:                             application.SystemDefault,
			DisableFramelessWindowDecorations: false,
			// Keep WebView2's HWND-hosted NonClientRegionSupport disabled: under
			// COREWEBVIEW2_BOUNDS_MODE_USE_RAW_PIXELS on HiDPI displays (125%/150%/200%),
			// WebView2's native app-region hit-testing shrinks to the top-left 1/scale
			// portion of the titlebar and intercepts the top resize border. Instead,
			// WinWindowControls + winShell.ts handle CSS-pixel hit-testing and invoke
			// native Win32 drag/resize/sysmenu via pebble:win:* events.
			NonClientRegionSupport: false,
		},
	}
}

func main() {
	if os.Getenv("PEBBLE_PRINT_STAMP") == "1" {
		_, _ = os.Stdout.WriteString(protocol.EmbeddedVersionStamp + "\n")
		return
	}
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	startHidden, cliArgs := parseDesktopLaunchArgs(os.Args[1:])
	if len(cliArgs) > 0 {
		cli.Main(cliArgs)
		return
	}
	if os.Getenv("PEBBLE_START_HIDDEN") == "1" {
		startHidden = true
	}
	runtimeenv.ConfigureProcessMemoryOnce(runtimeenv.ProfileDesktop)
	desktophost.ShellEnv()
	dir, err := desktophost.DataDir()
	zzIf(err != nil, func() { log.Fatal(err) })
	d := newDesktop(dir)
	d.startHidden = startHidden
	d.host.Load()
	channel.DesktopResetFunc = func() { go d.host.Reset() }
	channel.OnAPITokenChanged = func(tok string) { d.host.SetLocalToken(tok) }
	d.run()
}

type desktop struct {
	dir                   string
	startHidden           bool
	host                  *desktophost.Host
	app                   *application.App
	appReady              chan struct{}
	appReadyOnce          sync.Once
	winMu                 sync.Mutex
	win                   *application.WebviewWindow
	destroyingWinIDs      map[uint]struct{}
	imeGuard              *winIMEFocusGuard
	winChrome             *winChromeController
	windowState           *desktopWindowStateStore
	suppressWindowCapture atomic.Bool
	quitting              atomic.Bool
	park                  *webviewParkController
	fallbackGuard         *fallbackSingleInstanceGuard
	trayMu           sync.Mutex
	menu             *application.Menu
	serveWithRestart func(ctx context.Context, root string, onRestart func(update.RestartRequest)) error
	quitApp          func()
	warmupCaches     func()
	startLocalFn     func(desktophost.Prefs)
	startJoinMesh    func(desktophost.JoinMeshRequest)
	execJSFn         func(string)
	authSyncMu       sync.Mutex
	lastSyncedOrigin string
	lastSyncedToken  string
	hasSyncedAuth    bool
	restartMu        sync.Mutex
	pendingRestart   *update.RestartRequest
}

func (d *desktop) currentWindow() *application.WebviewWindow {
	d.winMu.Lock()
	defer d.winMu.Unlock()
	return d.win
}

func (d *desktop) setWindow(win *application.WebviewWindow) {
	d.winMu.Lock()
	d.win = win
	if win != nil && d.destroyingWinIDs != nil {
		delete(d.destroyingWinIDs, win.ID())
	}
	d.winMu.Unlock()
}

func (d *desktop) consumeDestroyingWindow(win *application.WebviewWindow) bool {
	if d.quitting.Load() {
		return true
	}
	if win == nil {
		return false
	}
	d.winMu.Lock()
	defer d.winMu.Unlock()
	if _, ok := d.destroyingWinIDs[win.ID()]; ok {
		delete(d.destroyingWinIDs, win.ID())
		return true
	}
	return false
}

func newDesktop(dir string) *desktop {
	d := &desktop{
		dir:              dir,
		windowState:      newDesktopWindowStateStore(dir),
		serveWithRestart: cli.ServeWithRestart,
	}
	d.host = desktophost.New(dir, d.hostHooks())
	return d
}
func (d *desktop) hostHooks() desktophost.Hooks {
	return desktophost.Hooks{
		ServeLocal: d.serveLocal, OnUpdateRestart: d.requestUpdateRestart, OnChange: d.handleHostSnapshotChange, OnModeURL: func(u string) { d.setWindowURL(u) }, OnReset: func() { d.setWindowURL("/desktop-setup") },
		OnOpenURL: func(u string) {
			d.restartMu.Lock()
			app := d.app
			d.restartMu.Unlock()
			zzIf(app != nil, func() { _ = app.Browser.OpenURL(u) })
		},
	}
}

func isLoopbackHostnameForAuth(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func loopbackOriginFromURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return ""
	}
	if !isLoopbackHostnameForAuth(u.Hostname()) {
		return ""
	}
	return scheme + "://" + u.Host
}

func desktopAuthSyncJS(rawURL, token string) string {
	origin := loopbackOriginFromURL(rawURL)
	if origin == "" {
		return ""
	}
	originJSON, err1 := json.Marshal(origin)
	tokenJSON, err2 := json.Marshal(token)
	if err1 != nil || err2 != nil {
		return ""
	}
	return "(function(){var cb=window.__pebbleDesktopAuthDone;try{if(window.location.origin!==" + string(originJSON) + "){if(typeof cb==='function')cb(false);return;}fetch('/api/login',{method:'POST',credentials:'same-origin',cache:'no-store',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:" + string(tokenJSON) + "})}).then(function(r){var ok=Boolean(r&&r.ok);if(typeof cb==='function')cb(ok);if(ok){window.dispatchEvent(new Event('pebble:desktop-auth-synced'));}}).catch(function(){if(typeof cb==='function')cb(false);});}catch(e){if(typeof cb==='function')cb(false);}})();"
}

const desktopAuthDoneFalseJS = "(function(){if(typeof window.__pebbleDesktopAuthDone==='function'){window.__pebbleDesktopAuthDone(false);}})();"

func (d *desktop) execWebviewJS(js string) {
	if js == "" {
		return
	}
	if d.execJSFn != nil {
		d.execJSFn(js)
		return
	}
	if win := d.currentWindow(); win != nil {
		win.ExecJS(js)
	}
}

func (d *desktop) handleHostSnapshotChange(snap desktophost.Snapshot) {
	origin := loopbackOriginFromURL(snap.ActiveURL)
	if snap.Mode != "local" || origin == "" {
		d.authSyncMu.Lock()
		hadSynced := d.hasSyncedAuth
		d.hasSyncedAuth = false
		d.lastSyncedOrigin = ""
		d.lastSyncedToken = ""
		d.authSyncMu.Unlock()
		if hadSynced && snap.StatusState == "error" && !d.quitting.Load() {
			d.setWindowURL("/desktop-setup")
		}
		return
	}
	d.authSyncMu.Lock()
	unchanged := d.hasSyncedAuth && d.lastSyncedOrigin == origin && d.lastSyncedToken == snap.ActiveToken
	needInject := snap.ActiveToken != "" || (d.hasSyncedAuth && d.lastSyncedToken != "")
	d.lastSyncedOrigin = origin
	d.lastSyncedToken = snap.ActiveToken
	d.hasSyncedAuth = true
	d.authSyncMu.Unlock()
	if unchanged || !needInject {
		return
	}
	d.execWebviewJS(desktopAuthSyncJS(snap.ActiveURL, snap.ActiveToken))
}

func (d *desktop) syncWebviewAuth(forceRefresh bool) {
	if d.host == nil {
		if forceRefresh {
			d.execWebviewJS(desktopAuthDoneFalseJS)
		}
		return
	}
	if forceRefresh {
		d.host.RefreshLocalToken(true)
	}
	snap := d.host.Snapshot()
	origin := loopbackOriginFromURL(snap.ActiveURL)
	if snap.Mode != "local" || origin == "" {
		if forceRefresh {
			d.execWebviewJS(desktopAuthDoneFalseJS)
		}
		return
	}
	d.authSyncMu.Lock()
	hadNonEmpty := d.hasSyncedAuth && d.lastSyncedToken != ""
	d.lastSyncedOrigin = origin
	d.lastSyncedToken = snap.ActiveToken
	d.hasSyncedAuth = true
	d.authSyncMu.Unlock()
	if !forceRefresh && snap.ActiveToken == "" && !hadNonEmpty {
		return
	}
	d.execWebviewJS(desktopAuthSyncJS(snap.ActiveURL, snap.ActiveToken))
}
func (d *desktop) serveLocal(ctx context.Context, dir string) error {
	fn := d.serveWithRestart
	zzIf(fn == nil, func() { fn = cli.ServeWithRestart })
	return fn(ctx, dir, d.requestUpdateRestart)
}
func (d *desktop) requestUpdateRestart(req update.RestartRequest) {
	d.restartMu.Lock()
	cp := req
	d.pendingRestart = &cp
	quit, app := d.quitApp, d.app
	d.restartMu.Unlock()
	log.Printf("[update] restarting desktop app into v%s", req.NewVersion)
	if quit != nil {
		d.quitting.Store(true)
		go quit()
		return
	}
	if app != nil {
		d.quitting.Store(true)
		go app.Quit()
	}
}
func (d *desktop) execPendingRestart() error {
	d.restartMu.Lock()
	req := d.pendingRestart
	d.pendingRestart = nil
	d.restartMu.Unlock()
	if req == nil || req.Exec == nil {
		return nil
	}
	log.Printf("[update] executing restart into v%s", req.NewVersion)
	return req.Exec()
}
func (d *desktop) setWindowURL(u string) {
	if d.park != nil {
		d.park.SetTargetURL(u)
		return
	}
	if win := d.currentWindow(); win != nil {
		win.SetURL(u)
	}
}
func webview2AdditionalBrowserArgs(getenv func(string) string) []string {
	if getenv == nil {
		return nil
	}
	raw := strings.TrimSpace(getenv("PEBBLE_WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"))
	if raw == "" {
		raw = strings.TrimSpace(getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"))
	}
	if raw == "" {
		return nil
	}
	return strings.Fields(raw)
}

func desktopWindowsOptions(wndProc func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool), getenv func(string) string) application.WindowsOptions {
	opts := application.WindowsOptions{
		WndProcInterceptor:            wndProc,
		DisableQuitOnLastWindowClosed: true,
		AdditionalBrowserArgs:         webview2AdditionalBrowserArgs(getenv),
	}
	if getenv != nil {
		userDataDir := strings.TrimSpace(getenv("PEBBLE_WEBVIEW2_USER_DATA_FOLDER"))
		if userDataDir == "" {
			userDataDir = strings.TrimSpace(getenv("WEBVIEW2_USER_DATA_FOLDER"))
		}
		if userDataDir != "" {
			opts.WebviewUserDataPath = userDataDir
		}
	}
	return opts
}

func desktopLinuxOptions() application.LinuxOptions {
	return application.LinuxOptions{
		DisableQuitOnLastWindowClosed: true,
	}
}

func desktopSingleInstanceUniqueID(dir string) string {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return "ai.pebble.desktop"
	}
	clean = filepath.Clean(clean)
	if defDir, err := desktophost.DataDir(); err == nil && filepath.Clean(defDir) == clean {
		return "ai.pebble.desktop"
	}
	sum := sha256.Sum256([]byte(clean))
	return "ai.pebble.desktop.d" + hex.EncodeToString(sum[:6])
}

func desktopSingleInstanceDisabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv("PEBBLE_DESKTOP_SINGLE_INSTANCE"))) {
	case "0", "false", "off", "disable", "disabled":
		return true
	default:
		return false
	}
}

func desktopSingleInstanceOptions(goos, dir string, getenv func(string) string, onSecond func(application.SecondInstanceData)) *application.SingleInstanceOptions {
	if getenv == nil {
		getenv = os.Getenv
	}
	if desktopSingleInstanceDisabled(getenv) {
		return nil
	}
	if goos == "linux" && strings.TrimSpace(getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		return nil
	}
	var extra map[string]string
	if strings.TrimSpace(getenv("PEBBLE_START_HIDDEN")) == "1" {
		extra = map[string]string{"startHidden": "1"}
	}
	return &application.SingleInstanceOptions{
		UniqueID:               desktopSingleInstanceUniqueID(dir),
		OnSecondInstanceLaunch: onSecond,
		AdditionalData:         extra,
	}
}

func secondInstanceStartHidden(data application.SecondInstanceData) bool {
	if data.AdditionalData != nil && strings.TrimSpace(data.AdditionalData["startHidden"]) == "1" {
		return true
	}
	args := data.Args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	hidden, _ := parseDesktopLaunchArgs(args)
	return hidden
}

func (d *desktop) currentApp() *application.App {
	d.restartMu.Lock()
	defer d.restartMu.Unlock()
	return d.app
}

func (d *desktop) handleSecondInstance(data application.SecondInstanceData) {
	if d.quitting.Load() || secondInstanceStartHidden(data) {
		return
	}
	if d.appReady != nil {
		<-d.appReady
	}
	if d.quitting.Load() {
		return
	}
	d.openOrFocusWindow()
}

func (d *desktop) captureWindowState(win *application.WebviewWindow, flushNow bool) {
	if win == nil || d.windowState == nil || d.suppressWindowCapture.Load() {
		return
	}
	if d.currentWindow() != win {
		return
	}
	d.windowState.Capture(snapshotFromWebviewWindow(win), flushNow)
}

func (d *desktop) attachWindowHooks(win *application.WebviewWindow) {
	isWin := runtime.GOOS == "windows"
	win.RegisterHook(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		if isWin {
			win.ExecJS(desktopShellInitJS + winShellInitJS + winStateSyncJS(win.IsMaximised(), win.IsFullscreen()))
		} else {
			win.ExecJS(desktopShellInitJS)
		}
		go d.syncWebviewAuth(false)
	})
	win.RegisterHook(events.Mac.WindowDidOrderOnScreen, func(*application.WindowEvent) { configureMacWindow(win.NativeWindow()) })
	win.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(*application.WindowEvent) {
		configureMacWindow(win.NativeWindow())
		if runtime.GOOS == "darwin" {
			win.ExecJS(desktopShellInitJS + macShellInitJS)
		}
		go d.syncWebviewAuth(false)
	})
	if isWin {
		syncWinState := func(max, fs bool) {
			win.ExecJS(winStateSyncJS(max, fs))
			if d.imeGuard != nil {
				d.imeGuard.requestPositionSync()
			}
		}
		win.RegisterHook(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
			win.ExecJS(desktopShellInitJS + winShellInitJS + winStateSyncJS(win.IsMaximised(), win.IsFullscreen()))
			if d.imeGuard != nil {
				d.imeGuard.requestPositionSync()
			}
			go d.syncWebviewAuth(false)
		})
		win.RegisterHook(events.Windows.WindowMaximise, func(*application.WindowEvent) { syncWinState(true, win.IsFullscreen()) })
		win.RegisterHook(events.Windows.WindowUnMaximise, func(*application.WindowEvent) { syncWinState(false, win.IsFullscreen()) })
		win.RegisterHook(events.Windows.WindowRestore, func(*application.WindowEvent) { syncWinState(win.IsMaximised(), win.IsFullscreen()) })
		win.RegisterHook(events.Windows.WindowFullscreen, func(*application.WindowEvent) { syncWinState(win.IsMaximised(), true) })
		win.RegisterHook(events.Windows.WindowUnFullscreen, func(*application.WindowEvent) { syncWinState(win.IsMaximised(), false) })
		win.RegisterHook(events.Windows.WindowDPIChanged, func(*application.WindowEvent) {
			if d.imeGuard != nil {
				d.imeGuard.requestPositionSync()
			}
		})
	}
	for _, ev := range []events.WindowEventType{
		events.Common.WindowDidMove,
		events.Common.WindowDidResize,
		events.Common.WindowMaximise,
		events.Common.WindowUnMaximise,
		events.Common.WindowRestore,
	} {
		win.RegisterHook(ev, func(*application.WindowEvent) {
			d.captureWindowState(win, false)
		})
	}
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if win.IsVisible() {
			d.captureWindowState(win, true)
		} else if d.windowState != nil {
			d.windowState.Flush()
		}
		if d.consumeDestroyingWindow(win) {
			return
		}
		win.Hide()
		d.park.OnHide()
		e.Cancel()
	})
	win.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) {
		if d.currentWindow() != win {
			return
		}
		d.park.OnHide()
	})
	win.RegisterHook(events.Common.WindowMinimise, func(*application.WindowEvent) {
		if d.currentWindow() != win {
			return
		}
		d.park.NotifySoftHidden()
	})
	win.RegisterHook(events.Common.WindowShow, func(*application.WindowEvent) {
		if d.currentWindow() == win {
			d.park.OnShow()
		}
	})
	win.RegisterHook(events.Common.WindowUnMinimise, func(*application.WindowEvent) {
		if d.currentWindow() == win {
			d.park.OnShow()
		}
	})
}

func (d *desktop) createWindow(targetURL string) {
	app := d.currentApp()
	if app == nil {
		return
	}
	if d.imeGuard != nil {
		d.imeGuard.reset()
	}
	winOpts := desktopWindowOptions(runtime.GOOS == "windows")
	winOpts.Hidden = false
	winOpts.URL = targetURL
	var screens []*application.Screen
	if app.Screen != nil {
		screens = app.Screen.GetAll()
	}
	restoreMaximised := false
	if d.windowState != nil {
		restoreMaximised = d.windowState.ApplyToOptions(&winOpts, screens)
	}
	d.suppressWindowCapture.Store(true)
	defer d.suppressWindowCapture.Store(false)
	win := app.Window.NewWithOptions(winOpts)
	win.Show()
	if restoreMaximised {
		win.Maximise()
	}
	d.focusWindow(win)
}

func (d *desktop) showWindow() {
	win := d.currentWindow()
	if win == nil {
		return
	}
	if win.IsMinimised() {
		win.UnMinimise()
	}
	win.Show()
	d.focusWindow(win)
}

func (d *desktop) destroyWindow() {
	d.winMu.Lock()
	win := d.win
	if win == nil {
		d.winMu.Unlock()
		return
	}
	if d.destroyingWinIDs == nil {
		d.destroyingWinIDs = make(map[uint]struct{})
	}
	d.destroyingWinIDs[win.ID()] = struct{}{}
	d.win = nil
	d.winMu.Unlock()
	if d.windowState != nil {
		if win.IsVisible() {
			d.windowState.Capture(snapshotFromWebviewWindow(win), true)
		} else {
			d.windowState.Flush()
		}
	}
	if d.imeGuard != nil {
		d.imeGuard.reset()
	}
	win.Close()
}

func (d *desktop) openOrFocusWindow() {
	if d.park != nil {
		go d.park.OpenOrShow()
		return
	}
	d.showWindow()
}

func (d *desktop) run() {
	d.appReady = make(chan struct{})
	parkDelay, parkEnabled := desktopHideParkPolicy(os.Getenv)
	d.park = newWebviewParkController(d.startHidden, parkDelay, parkEnabled, webviewParkOps{
		createWindow:  d.createWindow,
		showWindow:    d.showWindow,
		destroyWindow: d.destroyWindow,
		setURL: func(u string) {
			if win := d.currentWindow(); win != nil {
				win.SetURL(u)
			}
		},
		execJS: func(js string) {
			if win := d.currentWindow(); win != nil {
				win.ExecJS(js)
			}
		},
	})
	siOpts := desktopSingleInstanceOptions(runtime.GOOS, d.dir, os.Getenv, d.handleSecondInstance)
	if siOpts == nil && !desktopSingleInstanceDisabled(os.Getenv) {
		guard, alreadyRunning, err := acquireFallbackSingleInstance(d.dir, os.Args, d.startHidden, d.handleSecondInstance)
		if alreadyRunning {
			os.Exit(0)
		}
		if err != nil {
			log.Printf("[single-instance] fallback lock unavailable: %v", err)
		} else {
			d.fallbackGuard = guard
		}
	}
	app := application.New(application.Options{
		Name:           "Pebble",
		Description:    "Personal bot hub",
		Icon:           appIcon,
		Assets:         application.AssetOptions{Handler: http.HandlerFunc(d.serveSetup), DisableLogging: true},
		Mac:            application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		Windows:        desktopWindowsOptions(d.winWndProcInterceptor(), os.Getenv),
		Linux:          desktopLinuxOptions(),
		SingleInstance: siOpts,
		OnShutdown: func() {
			d.quitting.Store(true)
			d.appReadyOnce.Do(func() { close(d.appReady) })
			if d.fallbackGuard != nil {
				d.fallbackGuard.Close()
			}
			if win := d.currentWindow(); win != nil && win.IsVisible() {
				d.captureWindowState(win, true)
			}
			if d.windowState != nil {
				d.windowState.Stop()
			}
			d.park.Stop()
			d.host.Halt()
		},
	})
	d.restartMu.Lock()
	d.app = app
	d.restartMu.Unlock()
	isWin := runtime.GOOS == "windows"
	d.app.Window.OnCreate(func(w application.Window) {
		win, ok := w.(*application.WebviewWindow)
		if !ok || win == nil {
			return
		}
		d.setWindow(win)
		d.attachWindowHooks(win)
	})
	d.appReadyOnce.Do(func() { close(d.appReady) })
	d.app.Event.On("pebble:desktop:auth-refresh", func(*application.CustomEvent) {
		go d.syncWebviewAuth(true)
	})
	if isWin {
		d.winChrome = d.newPlatformWinChrome()
		d.app.Event.On("pebble:win:minimize", func(*application.CustomEvent) {
			if win := d.currentWindow(); win != nil {
				win.Minimise()
			}
		})
		d.app.Event.On("pebble:win:maximize", func(*application.CustomEvent) {
			if win := d.currentWindow(); win != nil {
				if win.IsFullscreen() {
					win.UnFullscreen()
					return
				}
				win.ToggleMaximise()
			}
		})
		d.app.Event.On("pebble:win:close", func(*application.CustomEvent) {
			if win := d.currentWindow(); win != nil {
				win.Close()
			}
		})
		d.app.Event.On("pebble:win:drag", func(*application.CustomEvent) {
			if d.winChrome != nil {
				d.winChrome.startDrag()
			}
		})
		d.app.Event.On("pebble:win:sysmenu", func(*application.CustomEvent) {
			if d.winChrome != nil {
				d.winChrome.showSystemMenu()
			}
		})
		for _, edge := range winResizeEdges {
			edgeName := edge
			d.app.Event.On("pebble:win:resize:"+edgeName, func(*application.CustomEvent) {
				if d.winChrome != nil {
					d.winChrome.startResize(edgeName)
				}
			})
		}
	}
	d.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { d.openOrFocusWindow() })
	tray := d.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayMacTemplateIcon)
	} else {
		tray.SetIcon(trayColorIcon)
	}
	if isWin {
		tray.OnClick(func() { d.openOrFocusWindow() })
	}
	trayText := resolveTrayLabels(os.Getenv)
	menu := d.app.NewMenu()
	menu.Add(trayText.OpenPebble).OnClick(func(*application.Context) { d.openOrFocusWindow() })
	menu.Add(trayText.OpenDataFolder).OnClick(func(*application.Context) { _ = d.app.Browser.OpenFile(d.dir) })
	menu.AddSeparator()
	autoPrefs := loadAutostartPrefs(d.dir)
	autoEnabled := isAutostartEnabled()
	var launchItem, hiddenItem *application.MenuItem
	launchItem = menu.AddCheckbox(trayText.LaunchAtLogin, autoEnabled)
	hiddenItem = menu.AddCheckbox(trayText.StartWithoutWindow, autoPrefs.StartWithoutWindow)
	launchItem.OnClick(func(*application.Context) {
		next := launchItem.Checked()
		if err := setAutostartEnabled(next, autoPrefs.StartWithoutWindow); err != nil {
			log.Printf("[autostart] update failed: %v", err)
			launchItem.SetChecked(isAutostartEnabled())
			return
		}
		autoEnabled = isAutostartEnabled()
		launchItem.SetChecked(autoEnabled)
	})
	hiddenItem.OnClick(func(*application.Context) {
		autoPrefs.StartWithoutWindow = hiddenItem.Checked()
		_ = saveAutostartPrefs(d.dir, autoPrefs)
		if isAutostartEnabled() {
			if err := setAutostartEnabled(true, autoPrefs.StartWithoutWindow); err != nil {
				log.Printf("[autostart] update hidden failed: %v", err)
			}
		}
	})
	menu.AddSeparator()
	menu.Add(trayText.Quit).OnClick(func(*application.Context) {
		d.quitting.Store(true)
		d.app.Quit()
	})
	d.trayMu.Lock()
	d.menu = menu
	d.trayMu.Unlock()
	tray.SetMenu(menu)
	d.park.EnsureInitialWindow()
	d.startInitialTasks()
	if err := d.app.Run(); err != nil {
		log.Fatal(err)
	}
	if err := d.execPendingRestart(); err != nil {
		log.Fatalf("[update] restart failed: %v", err)
	}
}

func (d *desktop) startInitialTasks() {
	warmup := d.warmupCaches
	if warmup == nil {
		warmup = d.host.WarmupCaches
	}
	go warmup()
	if p := d.host.Prefs(); p.Mode == "local" {
		start := d.startLocalFn
		if start == nil {
			start = d.host.Start
		}
		go start(p)
	} else if strings.TrimSpace(p.LegacyRemoteLink) != "" {
		join := d.startJoinMesh
		if join == nil {
			join = d.host.StartJoinMesh
		}
		go join(desktophost.JoinMeshRequest{
			Link:          p.LegacyRemoteLink,
			Token:         p.LegacyRemoteToken,
			DeviceName:    p.DeviceName,
			PriorityTier:  p.PriorityTier,
			LegacyMigrate: true,
		})
	}
}

func desktopStatusPayload(snap desktophost.Snapshot) map[string]any {
	return map[string]any{
		"mode":               snap.Mode,
		"status":             snap.Status,
		"statusState":        snap.StatusState,
		"statusError":        snap.StatusError,
		"dataDir":            snap.DataDir,
		"hostId":             snap.HostID,
		"deviceName":         snap.DeviceName,
		"priorityTier":       snap.PriorityTier,
		"legacyRemoteLink":   snap.LegacyRemoteLink,
		"pendingLanJoin":     snap.PendingLANJoin,
		"localSiblingMesh":   snap.LocalSiblingMesh,
		"daemonProtocol":     snap.DaemonProtocol,
		"joinCompat":         snap.JoinCompat,
		"initialSyncWarning": snap.InitialSyncWarning,
	}
}

const desktopSetupCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

func setSetupSecurityHeaders(w http.ResponseWriter, includeCSP bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	zzIf(includeCSP, func() { w.Header().Set("Content-Security-Policy", desktopSetupCSP) })
}
func (d *desktop) serveSetup(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/desktop" && r.Method == http.MethodGet:
		setSetupSecurityHeaders(w, false)
		snap := d.host.Snapshot()
		desktophost.WriteJSON(w, desktopStatusPayload(snap))
	case r.URL.Path == "/api/desktop/link-local-sibling" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req struct {
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req)
		}
		if err := d.host.StartLinkLocalSibling(req.DeviceName, req.PriorityTier); err != nil {
			w.WriteHeader(http.StatusNotFound)
			desktophost.WriteJSON(w, map[string]any{"error": err.Error()})
			return
		}
		desktophost.WriteJSON(w, map[string]any{"ok": true})
	case r.URL.Path == "/api/desktop/start" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req struct {
			Mode         string `json:"mode"`
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if mode := strings.ToLower(strings.TrimSpace(req.Mode)); mode != "" && mode != "local" {
			w.WriteHeader(http.StatusBadRequest)
			desktophost.WriteJSON(w, map[string]any{"error": "remote proxy mode has been removed", "code": "remote_mode_removed"})
			return
		}
		go d.host.StartCreateMesh(req.DeviceName, req.PriorityTier)
		desktophost.WriteJSON(w, map[string]any{"ok": true})
	case r.URL.Path == "/api/desktop/join" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req desktophost.JoinMeshRequest
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		go d.host.StartJoinMesh(req)
		desktophost.WriteJSON(w, map[string]any{"ok": true})
	case r.URL.Path == "/api/desktop/lan-peers" && r.Method == http.MethodGet:
		setSetupSecurityHeaders(w, false)
		timeout := 1500 * time.Millisecond
		if raw := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); raw != "" {
			if ms, err := strconv.Atoi(raw); err == nil && ms >= 200 && ms <= 5000 {
				timeout = time.Duration(ms) * time.Millisecond
			}
		}
		desktophost.WriteJSON(w, d.host.DiscoverLANPeers(r.Context(), timeout))
	case r.URL.Path == "/api/desktop/lan-join/start" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req struct {
			TargetLink   string `json:"targetLink"`
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		pending, err := d.host.StartLANJoinRequest(r.Context(), req.TargetLink, req.DeviceName, req.PriorityTier)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			desktophost.WriteJSON(w, map[string]any{"error": err.Error()})
			return
		}
		desktophost.WriteJSON(w, pending)
	case r.URL.Path == "/api/desktop/lan-join/cancel" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		d.host.CancelLANJoinRequest()
		desktophost.WriteJSON(w, map[string]any{"ok": true})
	default:
		distFS, clean := webassets.DistFS(), strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean != "" && clean != "." {
			if info, err := fs.Stat(distFS, clean); err == nil && !info.IsDir() {
				setSetupSecurityHeaders(w, false)
				http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
				return
			}
		}
		b, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.Error(w, "desktop UI bundle missing", http.StatusInternalServerError)
			return
		}
		setSetupSecurityHeaders(w, true)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	}
}
