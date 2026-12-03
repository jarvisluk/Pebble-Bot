// bot-hub-desktop is the desktop app: a window showing the chat page and a
// tray icon. It either runs the hub on this computer ("local") or opens a
// remote bot-hub through a Tailcat link ("remote"). Given arguments, it runs
// the CLI instead, so bots' `<exe> mcp ...` calls work from inside the app.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"bot-hub/internal/channel"
	"bot-hub/internal/cli"
	"bot-hub/internal/desktophost"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
)

//go:embed assets/tray_mac_template.png
var trayMacTemplateIcon []byte

//go:embed assets/tray_color.png
var trayColorIcon []byte

func main() {
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-psn") { // -psn_: old macOS Finder launch arg
		cli.Main(os.Args[1:])
		return
	}
	desktophost.ShellEnv()
	dir, err := desktophost.DataDir()
	if err != nil {
		log.Fatal(err)
	}
	d := newDesktop(dir)
	d.host.Load()
	channel.DesktopResetFunc = func() { go d.host.Reset() }
	channel.OnAPITokenChanged = func(tok string) { d.host.SetLocalToken(tok) }
	d.run()
}

type desktop struct {
	dir          string
	host         *desktophost.Host
	app          *application.App
	win          *application.WebviewWindow
	trayMu       sync.Mutex
	menu         *application.Menu
	nodeItem     *application.MenuItem
	takeoverItem *application.MenuItem
	pushbackItem *application.MenuItem

	serveWithRestart func(ctx context.Context, root string, onRestart func(update.RestartRequest)) error
	quitApp          func()

	restartMu      sync.Mutex
	pendingRestart *update.RestartRequest
}

func newDesktop(dir string) *desktop {
	d := &desktop{
		dir:              dir,
		serveWithRestart: cli.ServeWithRestart,
	}
	d.host = desktophost.New(dir, d.hostHooks())
	return d
}

func (d *desktop) hostHooks() desktophost.Hooks {
	return desktophost.Hooks{
		ServeLocal: d.serveLocal,
		OnChange:   func(snap desktophost.Snapshot) { d.syncTrayFromSnapshot(snap) },
		OnModeURL:  func(u string) { d.setWindowURL(u) },
		OnReset:    func() { d.setWindowURL("/desktop-setup") },
		OnOpenURL: func(u string) {
			d.restartMu.Lock()
			app := d.app
			d.restartMu.Unlock()
			if app != nil {
				_ = app.Browser.OpenURL(u)
			}
		},
	}
}

func (d *desktop) serveLocal(ctx context.Context, dir string) error {
	fn := d.serveWithRestart
	if fn == nil {
		fn = cli.ServeWithRestart
	}
	return fn(ctx, dir, d.requestUpdateRestart)
}

func (d *desktop) requestUpdateRestart(req update.RestartRequest) {
	d.restartMu.Lock()
	cp := req
	d.pendingRestart = &cp
	quit := d.quitApp
	app := d.app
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
	if d.win != nil {
		d.win.SetURL(u)
	}
}

func (d *desktop) run() {
	app := application.New(application.Options{
		Name:        "Pebble",
		Description: "Personal bot hub",
		Assets:      application.AssetOptions{Handler: http.HandlerFunc(d.serveSetup), DisableLogging: true},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		OnShutdown: func() {
			d.host.Halt()
			d.host.CloseTailscale()
		},
	})
	d.restartMu.Lock()
	d.app = app
	d.restartMu.Unlock()
	d.win = d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Pebble",
		Width:            1100,
		Height:           760,
		MinWidth:         680,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(255, 255, 255),
		URL:              "/desktop-setup",
		JS:               "if(/Mac/.test(navigator.platform)){window.__bothubMacShell=true;document.documentElement.classList.add('mac-app');}",
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInset,
			WebviewPreferences: application.MacWebviewPreferences{
				FullscreenEnabled: application.Enabled,
			},
		},
	})
	d.win.RegisterHook(events.Mac.WindowDidOrderOnScreen, func(*application.WindowEvent) {
		configureMacWindow(d.win.NativeWindow())
	})
	d.win.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(*application.WindowEvent) {
		configureMacWindow(d.win.NativeWindow())
		if runtime.GOOS == "darwin" {
			d.win.ExecJS("if(/Mac/.test(navigator.platform)){window.__bothubMacShell=true;document.documentElement.classList.add('mac-app');}")
		}
	})
	d.win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { d.win.Hide(); e.Cancel() })
	d.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { d.win.Show() })

	snap := d.host.Snapshot()
	tray := d.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayMacTemplateIcon)
	} else {
		tray.SetIcon(trayColorIcon)
	}
	menu := d.app.NewMenu()
	menu.Add("Open Pebble").OnClick(func(*application.Context) { d.win.Show(); d.win.Focus() })
	menu.Add("Switch Mode...").OnClick(func(*application.Context) { d.host.Reset(); d.win.Show() })
	menu.Add("Open Data Folder").OnClick(func(*application.Context) { _ = d.app.Browser.OpenFile(d.dir) })
	nodeItem := menu.AddCheckbox("Allow Primary Host to Control This Mac", snap.AllowNode)
	nodeItem.SetHidden(snap.Mode != "remote")
	nodeItem.OnClick(func(*application.Context) {
		d.trayMu.Lock()
		next := d.nodeItem.Checked()
		d.trayMu.Unlock()
		d.host.SetLocalNode(&next, nil, nil)
	})
	takeoverItem := menu.Add("Take Over Locally (Failover)")
	takeoverItem.SetHidden(!snap.CanFailover)
	takeoverItem.OnClick(func(*application.Context) { go d.host.FailoverToLocal() })
	pushbackItem := menu.Add("Sync Changes & Return to Primary Host")
	pushbackItem.SetHidden(!snap.CanFailback)
	pushbackItem.OnClick(func(*application.Context) { go d.host.FailbackToRemote() })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { d.app.Quit() })
	d.trayMu.Lock()
	d.nodeItem = nodeItem
	d.takeoverItem = takeoverItem
	d.pushbackItem = pushbackItem
	d.menu = menu
	d.trayMu.Unlock()
	tray.SetMenu(menu)

	p := d.host.Prefs()
	if p.TailscaleBound {
		go func() {
			_, _ = d.host.TailscaleStart(context.Background(), "", p.TailscaleControlURL, false)
		}()
	}
	if p.Mode != "" {
		go d.host.Start(p)
	} else {
		go d.host.WarmupCaches()
	}

	if err := d.app.Run(); err != nil {
		log.Fatal(err)
	}
	if err := d.execPendingRestart(); err != nil {
		log.Fatalf("[update] restart failed: %v", err)
	}
}

func (d *desktop) syncTrayFromSnapshot(snap desktophost.Snapshot) {
	d.trayMu.Lock()
	defer d.trayMu.Unlock()
	if d.nodeItem != nil {
		d.nodeItem.SetHidden(snap.Mode != "remote")
		d.nodeItem.SetChecked(snap.AllowNode)
	}
	if d.takeoverItem != nil {
		d.takeoverItem.SetHidden(!snap.CanFailover)
	}
	if d.pushbackItem != nil {
		d.pushbackItem.SetHidden(!snap.CanFailback)
	}
	if d.menu != nil {
		d.menu.Update()
	}
}

const desktopSetupCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

func setSetupSecurityHeaders(w http.ResponseWriter, includeCSP bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if includeCSP {
		w.Header().Set("Content-Security-Policy", desktopSetupCSP)
	}
}

// serveSetup is the in-app page shown before a mode runs (wails:// origin).
func (d *desktop) serveSetup(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/desktop" && r.Method == http.MethodGet:
		setSetupSecurityHeaders(w, false)
		snap := d.host.Snapshot()
		desktophost.WriteJSON(w, map[string]any{
			"mode":        snap.Mode,
			"link":        snap.Link,
			"status":      snap.Status,
			"statusState": snap.StatusState,
			"statusError": snap.StatusError,
			"dataDir":     snap.DataDir,
		})
	case r.URL.Path == "/api/desktop/start" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req struct {
			Mode        string `json:"mode"`
			Link        string `json:"link"`
			RemoteToken string `json:"remoteToken"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		p := d.host.Prefs()
		p.Mode = strings.TrimSpace(req.Mode)
		p.Link = strings.TrimSpace(req.Link)
		if tok := strings.TrimSpace(req.RemoteToken); tok != "" {
			p.RemoteToken = tok
		}
		go d.host.Start(p)
		desktophost.WriteJSON(w, map[string]any{"ok": true})
	case r.URL.Path == "/api/desktop/tailscale" && r.Method == http.MethodGet:
		setSetupSecurityHeaders(w, false)
		includePeers := r.URL.Query().Get("peers") == "1"
		desktophost.WriteJSON(w, d.host.TailscaleStatus(r.Context(), includePeers))
	case r.URL.Path == "/api/desktop/tailscale/start" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		var req struct {
			AuthKey    string `json:"authKey"`
			ControlURL string `json:"controlUrl"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
		st, _ := d.host.TailscaleStart(r.Context(), req.AuthKey, req.ControlURL, true)
		desktophost.WriteJSON(w, st)
	case r.URL.Path == "/api/desktop/tailscale/logout" && r.Method == http.MethodPost:
		setSetupSecurityHeaders(w, false)
		desktophost.WriteJSON(w, d.host.TailscaleLogout(r.Context()))
	default:
		distFS := webassets.DistFS()
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean != "" && clean != "." {
			if info, err := fs.Stat(distFS, clean); err == nil && !info.IsDir() {
				setSetupSecurityHeaders(w, false)
				http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
				return
			}
		}
		raw, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.Error(w, "desktop setup assets missing", http.StatusInternalServerError)
			return
		}
		setSetupSecurityHeaders(w, true)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(raw)
	}
}
