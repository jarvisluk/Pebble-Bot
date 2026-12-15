package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"bot-hub/internal/desktophost"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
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
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode /api/desktop: %v", err)
	}
	if st["dataDir"] != dir {
		t.Fatalf("expected dataDir=%q got %v", dir, st["dataDir"])
	}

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
	d := newDesktop(dir)
	quitCh := make(chan struct{}, 1)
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
	if err := d.execPendingRestart(); err != nil {
		t.Fatalf("execPendingRestart failed: %v", err)
	}
	if !called {
		t.Fatalf("expected Exec callback to run")
	}
	_ = context.Background()
	_ = desktophost.Snapshot{}
}
