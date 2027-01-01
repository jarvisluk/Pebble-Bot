package main

import (
	"bot-hub/internal/desktophost"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
	"context"
	"encoding/json"
	"errors"
	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/wailsapp/wails/v3/pkg/application"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeSetupStatusRejectsRemoteAndSecurityHeaders(t *testing.T) {
	dir := t.TempDir()
	d := newDesktop(dir)
	d.host.Load()
	defer d.host.Halt()
	rec := httptest.NewRecorder()
	d.serveSetup(rec, httptest.NewRequest(http.MethodGet, "/api/desktop", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", rec.Header())
	}
	var st map[string]any
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode /api/desktop: %v")
	tbFailIf(t, st["dataDir"] != dir, "expected dataDir=%q got %v", dir, st["dataDir"])
	remRec := httptest.NewRecorder()
	d.serveSetup(remRec, httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(`{"mode":"remote"}`)))
	if remRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when requesting removed remote mode, got %d %s", remRec.Code, remRec.Body.String())
	}
	if _, err := fs.Stat(webassets.DistFS(), "index.html"); err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("PEBBLE_REQUIRE_WEB_DIST") != "1" {
			return
		}
		t.Fatalf("stat embedded index.html: %v", err)
	}
	pageRec := httptest.NewRecorder()
	d.serveSetup(pageRec, httptest.NewRequest(http.MethodGet, "/desktop-setup", nil))
	if pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("expected setup HTML with CSP, got code=%d csp=%q", pageRec.Code, pageRec.Header().Get("Content-Security-Policy"))
	}
}
func TestRequestUpdateRestartExecutesPendingCallback(t *testing.T) {
	dir := t.TempDir()
	d, quitCh := newDesktop(dir), make(chan struct{}, 1)
	d.quitApp = func() { quitCh <- struct{}{} }
	called := false
	d.requestUpdateRestart(update.RestartRequest{
		NewVersion: "9.9.9",
		Exec: func() error {
			called = true
			return nil
		},
	})
	<-quitCh
	tbMustf(t, d.execPendingRestart(), "execPendingRestart failed: %v")
	tbFailIf(t, !called, "expected Exec callback to run")
	_ = context.Background()
	_ = desktophost.Snapshot{}
}

func TestDesktopWindowOptions(t *testing.T) {
	winOpts := desktopWindowOptions(true)
	tbFailIf(t, !winOpts.Frameless, "expected Windows Frameless=true")
	tbFailIf(t, !winOpts.AllowSimpleEventEmit, "expected Windows AllowSimpleEventEmit=true")
	tbFailIf(t, winOpts.Windows.NonClientRegionSupport, "expected Windows NonClientRegionSupport=false so HiDPI titlebar drag/resize runs through DPI-independent shell bridge")
	tbFailIf(t, winOpts.Windows.DisableFramelessWindowDecorations, "expected Windows DisableFramelessWindowDecorations=false")
	tbFailIf(t, winOpts.Windows.Theme != application.SystemDefault, "expected Windows Theme=SystemDefault, got %v", winOpts.Windows.Theme)
	tbFailIf(t, winOpts.BackgroundColour != application.NewRGB(23, 23, 23), "expected dark Windows background, got %+v", winOpts.BackgroundColour)
	tbFailIf(t, !strings.Contains(winOpts.JS, "win-app"), "expected win-app init JS, got %q", winOpts.JS)
	tbFailIf(t, !strings.Contains(winOpts.JS, "__pebbleWinNativeDrag"), "expected __pebbleWinNativeDrag in init JS, got %q", winOpts.JS)
	tbFailIf(t, !strings.Contains(winOpts.JS, "__pebbleDesktopShell"), "expected desktop shell init JS, got %q", winOpts.JS)
	tbFailIf(t, len(appIcon) == 0, "expected embedded appIcon PNG")

	syncJS := winStateSyncJS(true, false)
	tbFailIf(t, !strings.Contains(syncJS, "toggle('win-maximized',true)"), "expected win-maximized=true in syncJS, got %q", syncJS)
	tbFailIf(t, !strings.Contains(syncJS, "toggle('win-fullscreen',false)"), "expected win-fullscreen=false in syncJS, got %q", syncJS)
	fsJS := winStateSyncJS(false, true)
	tbFailIf(t, !strings.Contains(fsJS, "toggle('win-maximized',false)"), "expected win-maximized=false in fsJS, got %q", fsJS)
	tbFailIf(t, !strings.Contains(fsJS, "toggle('win-fullscreen',true)"), "expected win-fullscreen=true in fsJS, got %q", fsJS)

	macOpts := desktopWindowOptions(false)
	tbFailIf(t, macOpts.Frameless, "expected non-Windows Frameless=false")
	tbFailIf(t, !macOpts.AllowSimpleEventEmit, "expected AllowSimpleEventEmit=true across desktop shells for auth refresh bridge")
	tbFailIf(t, macOpts.BackgroundColour != application.NewRGB(255, 255, 255), "expected white non-Windows background, got %+v", macOpts.BackgroundColour)
}

func TestDesktopAuthSyncJSAndHostSnapshotRefresh(t *testing.T) {
	// 1. Only loopback origins are accepted for desktop auth injection.
	tbFailIf(t, loopbackOriginFromURL("http://127.0.0.1:3789/") != "http://127.0.0.1:3789", "expected loopback 127.0.0.1 origin")
	tbFailIf(t, loopbackOriginFromURL("http://localhost:3789/foo") != "http://localhost:3789", "expected loopback localhost origin")
	tbFailIf(t, loopbackOriginFromURL("http://[::1]:3789/") != "http://[::1]:3789", "expected loopback ipv6 origin")
	for _, bad := range []string{"", "/desktop-setup", "https://evil.example/", "http://192.168.1.5:3789/", "javascript:alert(1)"} {
		tbFailIf(t, loopbackOriginFromURL(bad) != "", "expected non-loopback URL %q to be rejected", bad)
		tbFailIf(t, desktopAuthSyncJS(bad, "secret") != "", "expected desktopAuthSyncJS to refuse non-loopback URL %q", bad)
	}

	// 2. Generated JS enforces window.location.origin match and posts JSON token to /api/login.
	js := desktopAuthSyncJS("http://127.0.0.1:3789/", `tok"'\`)
	tbFailIf(t, !strings.Contains(js, `window.location.origin!=="http://127.0.0.1:3789"`), "missing origin check in auth sync JS: %s", js)
	tbFailIf(t, !strings.Contains(js, `fetch('/api/login'`), "missing /api/login fetch in auth sync JS: %s", js)
	tbFailIf(t, !strings.Contains(js, `credentials:'same-origin'`), "missing credentials:'same-origin' in auth sync JS: %s", js)
	tbFailIf(t, !strings.Contains(js, `pebble:desktop-auth-synced`), "missing synced event in auth sync JS: %s", js)

	// 3. Snapshot transitions inject only when needed (token set, rotated, or cleared after non-empty).
	dir := t.TempDir()
	d := newDesktop(dir)
	var scripts []string
	d.execJSFn = func(s string) { scripts = append(scripts, s) }

	// Clean startup with empty token does not fire redundant /api/login.
	d.handleHostSnapshotChange(desktophost.Snapshot{Mode: "local", ActiveURL: "http://127.0.0.1:3789", ActiveToken: ""})
	tbFailIf(t, len(scripts) != 0, "expected no auth injection on clean empty-token startup, got %d", len(scripts))

	// Token configured -> injects login JS.
	d.handleHostSnapshotChange(desktophost.Snapshot{Mode: "local", ActiveURL: "http://127.0.0.1:3789", ActiveToken: "tok-1"})
	tbFailIf(t, len(scripts) != 1 || !strings.Contains(scripts[0], `"tok-1"`), "expected tok-1 injection, got %v", scripts)

	// Duplicate snapshot -> deduplicated.
	d.handleHostSnapshotChange(desktophost.Snapshot{Mode: "local", ActiveURL: "http://127.0.0.1:3789", ActiveToken: "tok-1"})
	tbFailIf(t, len(scripts) != 1, "expected duplicate snapshot to be deduplicated, got %d", len(scripts))

	// Token rotated -> injects new token.
	d.handleHostSnapshotChange(desktophost.Snapshot{Mode: "local", ActiveURL: "http://127.0.0.1:3789", ActiveToken: "tok-2"})
	tbFailIf(t, len(scripts) != 2 || !strings.Contains(scripts[1], `"tok-2"`), "expected tok-2 injection, got %v", scripts)

	// Token cleared -> injects empty token to clear stale cookie.
	d.handleHostSnapshotChange(desktophost.Snapshot{Mode: "local", ActiveURL: "http://127.0.0.1:3789", ActiveToken: ""})
	tbFailIf(t, len(scripts) != 3 || !strings.Contains(scripts[2], `token:""`), "expected empty-token clear injection, got %v", scripts)

	// 4. Force refresh when not in local mode still settles waiting JS callback with false.
	d.syncWebviewAuth(true)
	tbFailIf(t, len(scripts) != 4 || !strings.Contains(scripts[3], "__pebbleDesktopAuthDone(false)"), "expected done(false) when host not active, got %v", scripts)
}

func TestDesktopWindowsOptionsForwardWebView2Env(t *testing.T) {
	empty := desktopWindowsOptions(nil, func(string) string { return "" })
	tbFailIf(t, !empty.DisableQuitOnLastWindowClosed, "expected Windows DisableQuitOnLastWindowClosed=true so destroying WebView keeps tray alive")
	tbFailIf(t, len(empty.AdditionalBrowserArgs) != 0, "expected empty AdditionalBrowserArgs, got %v", empty.AdditionalBrowserArgs)
	tbFailIf(t, empty.WebviewUserDataPath != "", "expected empty WebviewUserDataPath, got %q", empty.WebviewUserDataPath)
	tbFailIf(t, !desktopLinuxOptions().DisableQuitOnLastWindowClosed, "expected Linux DisableQuitOnLastWindowClosed=true")

	env := map[string]string{
		"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": "  --remote-debugging-port=9222   --disable-gpu  ",
		"WEBVIEW2_USER_DATA_FOLDER":             `C:\temp\wv2`,
	}
	opts := desktopWindowsOptions(nil, func(k string) string { return env[k] })
	tbFailIf(t, len(opts.AdditionalBrowserArgs) != 2, "expected 2 AdditionalBrowserArgs, got %v", opts.AdditionalBrowserArgs)
	tbFailIf(t, opts.AdditionalBrowserArgs[0] != "--remote-debugging-port=9222", "unexpected arg[0]: %q", opts.AdditionalBrowserArgs[0])
	tbFailIf(t, opts.AdditionalBrowserArgs[1] != "--disable-gpu", "unexpected arg[1]: %q", opts.AdditionalBrowserArgs[1])
	tbFailIf(t, opts.WebviewUserDataPath != `C:\temp\wv2`, "unexpected WebviewUserDataPath: %q", opts.WebviewUserDataPath)

	pebbleEnv := map[string]string{
		"PEBBLE_WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": "--remote-debugging-port=9333",
		"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS":        "--remote-debugging-port=9222",
		"PEBBLE_WEBVIEW2_USER_DATA_FOLDER":             `C:\pebble\wv2`,
		"WEBVIEW2_USER_DATA_FOLDER":                    `C:\legacy\wv2`,
	}
	pOpts := desktopWindowsOptions(nil, func(k string) string { return pebbleEnv[k] })
	tbFailIf(t, len(pOpts.AdditionalBrowserArgs) != 1 || pOpts.AdditionalBrowserArgs[0] != "--remote-debugging-port=9333", "expected PEBBLE_ env precedence, got %v", pOpts.AdditionalBrowserArgs)
	tbFailIf(t, pOpts.WebviewUserDataPath != `C:\pebble\wv2`, "expected PEBBLE_ user data dir precedence, got %q", pOpts.WebviewUserDataPath)
}

func TestDesktopSingleInstanceOptions(t *testing.T) {
	noEnv := func(string) string { return "" }
	winOpts := desktopSingleInstanceOptions("windows", `C:\custom\pebble`, noEnv, nil)
	tbFailIf(t, winOpts == nil, "expected Windows SingleInstanceOptions")
	tbFailIf(t, !strings.HasPrefix(winOpts.UniqueID, "ai.pebble.desktop.d"), "unexpected custom dir UniqueID: %q", winOpts.UniqueID)

	// Linux without D-Bus session bus must safely disable SingleInstance instead of crashing.
	linuxNoDBus := desktopSingleInstanceOptions("linux", "/tmp/pebble-test", noEnv, nil)
	tbFailIf(t, linuxNoDBus != nil, "expected nil SingleInstanceOptions on Linux without DBUS_SESSION_BUS_ADDRESS")

	linuxDBus := desktopSingleInstanceOptions("linux", "/tmp/pebble-test", func(k string) string {
		if k == "DBUS_SESSION_BUS_ADDRESS" {
			return "unix:path=/run/user/1000/bus"
		}
		return ""
	}, nil)
	tbFailIf(t, linuxDBus == nil, "expected SingleInstanceOptions on Linux with D-Bus")
	for _, seg := range strings.Split(linuxDBus.UniqueID, ".") {
		tbFailIf(t, seg == "" || (seg[0] >= '0' && seg[0] <= '9'), "invalid D-Bus segment %q in %q", seg, linuxDBus.UniqueID)
	}

	disabled := desktopSingleInstanceOptions("windows", "", func(k string) string {
		if k == "PEBBLE_DESKTOP_SINGLE_INSTANCE" {
			return "off"
		}
		return ""
	}, nil)
	tbFailIf(t, disabled != nil, "expected nil SingleInstanceOptions when PEBBLE_DESKTOP_SINGLE_INSTANCE=off")

	hiddenEnvOpts := desktopSingleInstanceOptions("windows", `C:\custom\pebble`, func(k string) string {
		if k == "PEBBLE_START_HIDDEN" {
			return "1"
		}
		return ""
	}, nil)
	tbFailIf(t, hiddenEnvOpts == nil || hiddenEnvOpts.AdditionalData["startHidden"] != "1", "expected AdditionalData.startHidden=1 when PEBBLE_START_HIDDEN=1, got %+v", hiddenEnvOpts)
}

func TestSecondInstanceStartHiddenAndParkedWindowWake(t *testing.T) {
	tbFailIf(t, secondInstanceStartHidden(application.SecondInstanceData{Args: []string{`C:\Program Files\Pebble\Pebble.exe`}}), "normal second launch must wake window")
	tbFailIf(t, !secondInstanceStartHidden(application.SecondInstanceData{Args: []string{`C:\Program Files\Pebble\Pebble.exe`, "--start-hidden"}}), "--start-hidden must suppress window wake")
	tbFailIf(t, !secondInstanceStartHidden(application.SecondInstanceData{Args: []string{"--background"}}), "--background without argv[0] must suppress window wake")
	tbFailIf(t, !secondInstanceStartHidden(application.SecondInstanceData{Args: []string{"Pebble.exe"}, AdditionalData: map[string]string{"startHidden": "1"}}), "AdditionalData startHidden=1 must suppress window wake")

	createdCh := make(chan string, 4)
	destroyedCh := make(chan struct{}, 4)

	d := newDesktop(t.TempDir())
	d.appReady = make(chan struct{})
	d.park = newWebviewParkController(false, 0, true, webviewParkOps{
		createWindow: func(u string) { createdCh <- u },
		destroyWindow: func() {
			destroyedCh <- struct{}{}
		},
		trimMemory: func() {},
	})
	d.park.postDestroyTrimWait = 0
	defer d.park.Stop()

	d.park.EnsureInitialWindow()
	select {
	case <-createdCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial window")
	}

	// Simulate closing to tray and parking (WebView destroyed).
	d.park.SetTargetURL("http://127.0.0.1:3789/#bots")
	d.park.OnHide()
	select {
	case <-destroyedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for parked window destroy")
	}
	tbFailIf(t, !d.park.IsParked(), "expected window parked before second instance launch")

	// Simulate second instance arriving right before appReady closes: must wait and then recreate window.
	go d.handleSecondInstance(application.SecondInstanceData{Args: []string{`C:\Program Files\Pebble\Pebble.exe`}})
	close(d.appReady)

	select {
	case url := <-createdCh:
		tbFailIf(t, url != "http://127.0.0.1:3789/#bots", "expected recreated window at latest URL, got %q", url)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second instance to recreate parked WebView window")
	}
	tbFailIf(t, d.park.IsParked(), "expected window active after second instance wake")
}

func TestDesktopStatusPayloadAndEndpointPassThroughWithoutTokenLeak(t *testing.T) {
	dir := t.TempDir()
	tbMustf(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755), "mkdir state: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-wails-1"}`), 0o600), "write cluster-identity.json: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"mode":"local","deviceName":"DeskA"}`), 0o600), "write desktop.json: %v")

	d := newDesktop(dir)
	d.host.Load()
	defer d.host.Halt()
	const secretTok = "pebble-secret-active-token-never-leak"
	d.host.SetLocalToken(secretTok)

	rec := httptest.NewRecorder()
	d.serveSetup(rec, httptest.NewRequest(http.MethodGet, "/api/desktop", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop failed: %d %s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	tbFailIf(t, strings.Contains(rawBody, secretTok), "GET /api/desktop leaked ActiveToken in body: %s", rawBody)

	var st map[string]any
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode /api/desktop: %v")
	if _, hasTok := st["activeToken"]; hasTok {
		t.Fatalf("GET /api/desktop must not include activeToken key: %+v", st)
	}
	tbFailIf(t, st["hostId"] != "host-wails-1", "expected hostId=host-wails-1, got %v", st["hostId"])
	tbFailIf(t, st["daemonProtocol"] != float64(protocol.CurrentProtocol), "expected daemonProtocol=%d, got %v", protocol.CurrentProtocol, st["daemonProtocol"])

	payload := desktopStatusPayload(desktophost.Snapshot{
		Mode:               "local",
		DataDir:            dir,
		ActiveURL:          "http://127.0.0.1:3789",
		ActiveToken:        secretTok,
		HostID:             "host-wails-2",
		DaemonProtocol:     protocol.CurrentProtocol,
		InitialSyncWarning: "initial sync failed (HTTP 426): peer too old",
		JoinCompat: &compat.Report{
			Status:          compat.StatusDegraded,
			Severity:        compat.SeverityWarning,
			Reason:          compat.ReasonPeerVersionTooOld,
			LocalVersion:    "0.3.43",
			RemoteVersion:   "0.1.0",
			RequiredVersion: "0.3.20",
			CanPair:         true,
		},
	})
	rawPayload, err := json.Marshal(payload)
	tbMustf(t, err, "marshal desktopStatusPayload: %v")
	tbFailIf(t, strings.Contains(string(rawPayload), secretTok), "desktopStatusPayload leaked ActiveToken: %s", string(rawPayload))

	var decoded map[string]any
	tbMustf(t, json.Unmarshal(rawPayload, &decoded), "unmarshal desktopStatusPayload: %v")
	if _, hasTok := decoded["activeToken"]; hasTok {
		t.Fatalf("desktopStatusPayload must not include activeToken: %+v", decoded)
	}
	tbFailIf(t, decoded["hostId"] != "host-wails-2", "expected hostId=host-wails-2, got %v", decoded["hostId"])
	tbFailIf(t, decoded["daemonProtocol"] != float64(protocol.CurrentProtocol), "expected daemonProtocol=%d, got %v", protocol.CurrentProtocol, decoded["daemonProtocol"])
	tbFailIf(t, decoded["initialSyncWarning"] != "initial sync failed (HTTP 426): peer too old", "unexpected initialSyncWarning: %v", decoded["initialSyncWarning"])
	jc, ok := decoded["joinCompat"].(map[string]any)
	tbFailIf(t, !ok || jc["status"] != compat.StatusDegraded || jc["reason"] != compat.ReasonPeerVersionTooOld, "unexpected joinCompat: %+v", decoded["joinCompat"])
}

func TestStartInitialTasksLocalRunsWarmupConcurrently(t *testing.T) {
	dir := t.TempDir()
	tbMustf(t, os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"mode":"local","deviceName":"DevBox","priorityTier":"primary"}`), 0o600), "write desktop.json: %v")

	d := newDesktop(dir)
	d.host.Load()
	defer d.host.Halt()

	warmupCh := make(chan struct{}, 1)
	startCh := make(chan desktophost.Prefs, 1)
	joinCh := make(chan desktophost.JoinMeshRequest, 1)
	d.warmupCaches = func() { warmupCh <- struct{}{} }
	d.startLocalFn = func(p desktophost.Prefs) { startCh <- p }
	d.startJoinMesh = func(req desktophost.JoinMeshRequest) { joinCh <- req }

	d.startInitialTasks()

	select {
	case <-warmupCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WarmupCaches in local mode")
	}
	select {
	case p := <-startCh:
		tbFailIf(t, p.Mode != "local" || p.DeviceName != "DevBox" || p.PriorityTier != "primary", "unexpected start prefs: %+v", p)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for host.Start in local mode")
	}
	select {
	case req := <-joinCh:
		t.Fatalf("unexpected StartJoinMesh in local mode: %+v", req)
	default:
	}
}

func TestStartInitialTasksLegacyRemoteAutoMigrates(t *testing.T) {
	dir := t.TempDir()
	tbMustf(t, os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"mode":"remote","link":"tailcat://legacy.example#token=tok123","remoteToken":"tok123","deviceName":"OldMac","priorityTier":"standard"}`), 0o600), "write desktop.json: %v")

	d := newDesktop(dir)
	d.host.Load()
	defer d.host.Halt()

	warmupCh := make(chan struct{}, 1)
	startCh := make(chan desktophost.Prefs, 1)
	joinCh := make(chan desktophost.JoinMeshRequest, 1)
	d.warmupCaches = func() { warmupCh <- struct{}{} }
	d.startLocalFn = func(p desktophost.Prefs) { startCh <- p }
	d.startJoinMesh = func(req desktophost.JoinMeshRequest) { joinCh <- req }

	d.startInitialTasks()

	select {
	case <-warmupCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WarmupCaches in legacy remote mode")
	}
	select {
	case req := <-joinCh:
		tbFailIf(t, !req.LegacyMigrate, "expected LegacyMigrate=true, got %+v", req)
		tbFailIf(t, req.Link != "tailcat://legacy.example#token=tok123", "unexpected Link: %q", req.Link)
		tbFailIf(t, req.Token != "tok123", "unexpected Token: %q", req.Token)
		tbFailIf(t, req.DeviceName != "OldMac" || req.PriorityTier != "standard", "unexpected device metadata: %+v", req)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for StartJoinMesh in legacy remote mode")
	}
	select {
	case p := <-startCh:
		t.Fatalf("unexpected host.Start in legacy remote mode: %+v", p)
	default:
	}
}

func TestStartInitialTasksFreshRunsWarmupOnly(t *testing.T) {
	dir := t.TempDir()
	d := newDesktop(dir)
	d.host.Load()
	defer d.host.Halt()

	warmupCh := make(chan struct{}, 1)
	startCh := make(chan desktophost.Prefs, 1)
	joinCh := make(chan desktophost.JoinMeshRequest, 1)
	d.warmupCaches = func() { warmupCh <- struct{}{} }
	d.startLocalFn = func(p desktophost.Prefs) { startCh <- p }
	d.startJoinMesh = func(req desktophost.JoinMeshRequest) { joinCh <- req }

	d.startInitialTasks()

	select {
	case <-warmupCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WarmupCaches on fresh start")
	}
	select {
	case p := <-startCh:
		t.Fatalf("unexpected host.Start on fresh start: %+v", p)
	case req := <-joinCh:
		t.Fatalf("unexpected StartJoinMesh on fresh start: %+v", req)
	default:
	}
}
