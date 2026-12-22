package main

import (
	"bot-hub/internal/desktophost"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
	"context"
	"encoding/json"
	"errors"
	"github.com/wailsapp/wails/v3/pkg/application"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
	tbFailIf(t, !winOpts.Windows.NonClientRegionSupport, "expected Windows NonClientRegionSupport=true")
	tbFailIf(t, winOpts.Windows.DisableFramelessWindowDecorations, "expected Windows DisableFramelessWindowDecorations=false")
	tbFailIf(t, winOpts.Windows.Theme != application.SystemDefault, "expected Windows Theme=SystemDefault, got %v", winOpts.Windows.Theme)
	tbFailIf(t, winOpts.BackgroundColour != application.NewRGB(23, 23, 23), "expected dark Windows background, got %+v", winOpts.BackgroundColour)
	tbFailIf(t, !strings.Contains(winOpts.JS, "win-app"), "expected win-app init JS, got %q", winOpts.JS)
	tbFailIf(t, len(appIcon) == 0, "expected embedded appIcon PNG")

	macOpts := desktopWindowOptions(false)
	tbFailIf(t, macOpts.Frameless, "expected non-Windows Frameless=false")
	tbFailIf(t, macOpts.AllowSimpleEventEmit, "expected non-Windows AllowSimpleEventEmit=false")
	tbFailIf(t, macOpts.BackgroundColour != application.NewRGB(255, 255, 255), "expected white non-Windows background, got %+v", macOpts.BackgroundColour)
}

func TestDesktopWindowsOptionsForwardWebView2Env(t *testing.T) {
	empty := desktopWindowsOptions(nil, func(string) string { return "" })
	tbFailIf(t, len(empty.AdditionalBrowserArgs) != 0, "expected empty AdditionalBrowserArgs, got %v", empty.AdditionalBrowserArgs)
	tbFailIf(t, empty.WebviewUserDataPath != "", "expected empty WebviewUserDataPath, got %q", empty.WebviewUserDataPath)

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
