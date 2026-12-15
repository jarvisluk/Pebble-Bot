package main

import (
	"bot-hub/internal/desktophost"
	"bot-hub/internal/update"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/desktop failed: %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbLazyF(t, rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "DENY", "missing security headers: %v", func() []any { return []any{rec.Header()} })
	var st map[string]any
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode /api/desktop: %v")
	tbFailIf(t, st["dataDir"] != dir, "expected dataDir=%q got %v", dir, st["dataDir"])
	remRec := httptest.NewRecorder()
	d.serveSetup(remRec, httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(`{"mode":"remote"}`)))
	tbLazyF(t, remRec.Code != http.StatusBadRequest, "expected 400 when requesting removed remote mode, got %d %s", func() []any { return []any{remRec.Code, remRec.Body.String()} })
	pageRec := httptest.NewRecorder()
	d.serveSetup(pageRec, httptest.NewRequest(http.MethodGet, "/desktop-setup", nil))
	tbLazyF(t, pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Header().Get("Content-Security-Policy"), "default-src 'self'"), "expected setup HTML with CSP, got code=%d csp=%q", func() []any { return []any{pageRec.Code, pageRec.Header().Get("Content-Security-Policy")} })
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
