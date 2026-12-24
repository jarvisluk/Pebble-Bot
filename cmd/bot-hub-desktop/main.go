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
	_ "embed"
	"encoding/json"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed assets/tray_mac_template.png
var trayMacTemplateIcon []byte

//go:embed assets/tray_color.png
var trayColorIcon []byte

//go:embed assets/app_icon.png
var appIcon []byte

const (
	macShellInitJS = "if(/Mac/.test(navigator.platform)){window.__bothubMacShell=true;document.documentElement.classList.add('mac-app');}"
	winShellInitJS = "if(/Win/i.test(navigator.platform)||/Windows/i.test(navigator.userAgent)){window.__pebbleWinShell=true;document.documentElement.classList.add('win-app');}"
)

func desktopWindowOptions(isWin bool) application.WebviewWindowOptions {
	bg := application.NewRGB(255, 255, 255)
	if isWin {
		bg = application.NewRGB(23, 23, 23)
	}
	return application.WebviewWindowOptions{
		Title:                "Pebble",
		Width:                1100,
		Height:               760,
		MinWidth:             680,
		MinHeight:            520,
		Frameless:            isWin,
		AllowSimpleEventEmit: isWin,
		BackgroundColour:     bg,
		URL:                  "/desktop-setup",
		JS:                   macShellInitJS + winShellInitJS,
		Mac: application.MacWindow{
			TitleBar:           application.MacTitleBarHiddenInset,
			WebviewPreferences: application.MacWebviewPreferences{FullscreenEnabled: application.Enabled},
		},
		Windows: application.WindowsWindow{
			Theme:                             application.SystemDefault,
			DisableFramelessWindowDecorations: false,
			NonClientRegionSupport:            true,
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
	dir              string
	startHidden      bool
	host             *desktophost.Host
	app              *application.App
	win              *application.WebviewWindow
	park             *webviewParkController
	trayMu           sync.Mutex
	menu             *application.Menu
	serveWithRestart func(ctx context.Context, root string, onRestart func(update.RestartRequest)) error
	quitApp          func()
	warmupCaches     func()
	startLocalFn     func(desktophost.Prefs)
	startJoinMesh    func(desktophost.JoinMeshRequest)
	restartMu        sync.Mutex
	pendingRestart   *update.RestartRequest
}

func newDesktop(dir string) *desktop {
	d := &desktop{dir: dir, serveWithRestart: cli.ServeWithRestart}
	d.host = desktophost.New(dir, d.hostHooks())
	return d
}
func (d *desktop) hostHooks() desktophost.Hooks {
	return desktophost.Hooks{
		ServeLocal: d.serveLocal, OnUpdateRestart: d.requestUpdateRestart, OnModeURL: func(u string) { d.setWindowURL(u) }, OnReset: func() { d.setWindowURL("/desktop-setup") },
		OnOpenURL: func(u string) {
			d.restartMu.Lock()
			app := d.app
			d.restartMu.Unlock()
			zzIf(app != nil, func() { _ = app.Browser.OpenURL(u) })
		},
	}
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
		go quit()
		return
	}
	if app != nil {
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
	zzIf(d.win != nil, func() { d.win.SetURL(u) })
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
		WndProcInterceptor:    wndProc,
		AdditionalBrowserArgs: webview2AdditionalBrowserArgs(getenv),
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

func (d *desktop) run() {
	d.park = newWebviewParkController(d.startHidden, desktopHideParkDelay(os.Getenv), webviewParkOps{
		setURL: func(u string) { zzIf(d.win != nil, func() { d.win.SetURL(u) }) },
		execJS: func(js string) { zzIf(d.win != nil, func() { d.win.ExecJS(js) }) },
	})
	app := application.New(application.Options{Name: "Pebble", Description: "Personal bot hub", Icon: appIcon, Assets: application.AssetOptions{Handler: http.HandlerFunc(d.serveSetup), DisableLogging: true}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false}, Windows: desktopWindowsOptions(d.winWndProcInterceptor(), os.Getenv), OnShutdown: func() { d.park.Stop(); d.host.Halt() }})
	d.restartMu.Lock()
	d.app = app
	d.restartMu.Unlock()
	isWin := runtime.GOOS == "windows"
	winOpts := desktopWindowOptions(isWin)
	winOpts.Hidden = d.startHidden
	winOpts.URL = d.park.initialURL()
	d.win = d.app.Window.NewWithOptions(winOpts)
	d.win.RegisterHook(events.Mac.WindowDidOrderOnScreen, func(*application.WindowEvent) { configureMacWindow(d.win.NativeWindow()) })
	d.win.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(*application.WindowEvent) {
		configureMacWindow(d.win.NativeWindow())
		if runtime.GOOS == "darwin" {
			d.win.ExecJS(macShellInitJS)
		}
	})
	if isWin {
		syncWinMax := func(max bool) {
			d.win.ExecJS("document.documentElement.classList.toggle('win-maximized'," + strconv.FormatBool(max) + ");")
		}
		d.win.RegisterHook(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
			d.win.ExecJS(winShellInitJS + "document.documentElement.classList.toggle('win-maximized'," + strconv.FormatBool(d.win.IsMaximised()) + ");")
		})
		d.win.RegisterHook(events.Windows.WindowMaximise, func(*application.WindowEvent) { syncWinMax(true) })
		d.win.RegisterHook(events.Windows.WindowUnMaximise, func(*application.WindowEvent) { syncWinMax(false) })
		d.win.RegisterHook(events.Windows.WindowRestore, func(*application.WindowEvent) { syncWinMax(d.win.IsMaximised()) })
		d.app.Event.On("pebble:win:minimize", func(*application.CustomEvent) { d.win.Minimise() })
		d.app.Event.On("pebble:win:maximize", func(*application.CustomEvent) { d.win.ToggleMaximise() })
		d.app.Event.On("pebble:win:close", func(*application.CustomEvent) { d.win.Close() })
	}
	d.win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { d.win.Hide(); d.park.OnHide(); e.Cancel() })
	d.win.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) { d.park.OnHide() })
	d.win.RegisterHook(events.Common.WindowMinimise, func(*application.WindowEvent) { d.park.OnHide() })
	d.win.RegisterHook(events.Common.WindowShow, func(*application.WindowEvent) { d.park.OnShow() })
	d.win.RegisterHook(events.Common.WindowUnMinimise, func(*application.WindowEvent) { d.park.OnShow() })
	d.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { d.park.OnShow(); d.win.Show() })
	tray := d.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayMacTemplateIcon)
	} else {
		tray.SetIcon(trayColorIcon)
	}
	menu := d.app.NewMenu()
	menu.Add("Open Pebble").OnClick(func(*application.Context) { d.park.OnShow(); d.win.Show(); d.win.Focus() })
	menu.Add("Open Data Folder").OnClick(func(*application.Context) { _ = d.app.Browser.OpenFile(d.dir) })
	menu.AddSeparator()
	autoPrefs := loadAutostartPrefs(d.dir)
	autoEnabled := isAutostartEnabled()
	var launchItem, hiddenItem *application.MenuItem
	launchItem = menu.AddCheckbox("Launch at Login", autoEnabled)
	hiddenItem = menu.AddCheckbox("Start Without Window", autoPrefs.StartWithoutWindow)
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
	menu.Add("Quit").OnClick(func(*application.Context) { d.app.Quit() })
	d.trayMu.Lock()
	d.menu = menu
	d.trayMu.Unlock()
	tray.SetMenu(menu)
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
