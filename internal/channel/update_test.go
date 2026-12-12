package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
)

func TestUpdateRoutesAndCapability(t *testing.T) {
	t.Parallel()
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/jarvisluk/pebble/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v9.1.0",
				"name":         "Pebble v9.1.0",
				"body":         "- Added update notifications",
				"html_url":     "https://github.com/jarvisluk/pebble/releases/tag/v9.1.0",
				"published_at": "2026-11-26T00:00:00Z",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	stateDir := t.TempDir()
	mgr := update.NewManager(update.Options{
		StateDir:       stateDir,
		CurrentVersion: "0.1.0",
		APIBase:        ghSrv.URL,
	})
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	do := func(method, path, body, auth string) *httptest.ResponseRecorder {
		var rBody *bytes.Buffer
		if body != "" {
			rBody = bytes.NewBufferString(body)
		} else {
			rBody = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, rBody)
		req.Host = "127.0.0.1:3789"
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodGet, "/api/update", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	metaRec := do(http.MethodGet, "/api/meta", "", "Bearer tok-1")
	if metaRec.Code != http.StatusOK {
		t.Fatalf("GET /api/meta status = %d", metaRec.Code)
	}
	var info protocol.ServerInfo
	if err := json.Unmarshal(metaRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if !slices.Contains(info.Capabilities, protocol.CapUpdateCheck) {
		t.Fatalf("expected capability %q in %v", protocol.CapUpdateCheck, info.Capabilities)
	}

	chkRec := do(http.MethodPost, "/api/update/check", `{}`, "Bearer tok-1")
	if chkRec.Code != http.StatusOK {
		t.Fatalf("POST /api/update/check failed: %d %s", chkRec.Code, chkRec.Body.String())
	}
	var st update.Status
	if err := json.Unmarshal(chkRec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.HasUpdate || st.State != update.StateAvailable || st.Latest == nil || st.Latest.Version != "9.1.0" {
		t.Fatalf("unexpected check status: %+v", st)
	}

	getRec := do(http.MethodGet, "/api/update", "", "Bearer tok-1")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/update failed: %d", getRec.Code)
	}
	var st2 update.Status
	_ = json.Unmarshal(getRec.Body.Bytes(), &st2)
	if !st2.HasUpdate || st2.Latest == nil || st2.Latest.Version != "9.1.0" {
		t.Fatalf("unexpected GET /api/update status: %+v", st2)
	}

	if badRec := do(http.MethodPatch, "/api/update/config", `{"interval":"2m"}`, "Bearer tok-1"); badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad interval, got %d", badRec.Code)
	}
	cfgRec := do(http.MethodPatch, "/api/update/config", `{"autoCheck":false,"interval":"24h","channel":"prerelease"}`, "Bearer tok-1")
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/update/config failed: %d %s", cfgRec.Code, cfgRec.Body.String())
	}
	var st3 update.Status
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &st3)
	if st3.Config.AutoCheck || st3.Config.Interval != "24h" || st3.Config.Channel != update.ChannelPrerelease {
		t.Fatalf("unexpected updated config: %+v", st3.Config)
	}
}

func TestUpdateApplyAndCancelHTTPRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	targetBin := tmp + "/pebble"
	mgrUnsupported := update.NewManager(update.Options{
		StateDir:       tmp + "/s1",
		CurrentVersion: "0.1.0",
	})
	s1 := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s1.SetUpdater(mgrUnsupported)
	defer s1.Shutdown(t.Context())

	req := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewBufferString(`{}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-1")
	rec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("expected 501 for dev_build apply, got %d %s", rec.Code, rec.Body.String())
	}
	var errPayload map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &errPayload)
	if errPayload["code"] != update.ErrCodeSelfUpdateUnsupported {
		t.Fatalf("expected error code %q, got %+v", update.ErrCodeSelfUpdateUnsupported, errPayload)
	}

	metaReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	metaReq.Host = "127.0.0.1:3789"
	metaReq.Header.Set("Authorization", "Bearer tok-1")
	metaRec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(metaRec, metaReq)
	var info protocol.ServerInfo
	_ = json.Unmarshal(metaRec.Body.Bytes(), &info)
	if !slices.Contains(info.Capabilities, protocol.CapUpdateApply) {
		t.Fatalf("expected capability %q in %v", protocol.CapUpdateApply, info.Capabilities)
	}

	cancelReq := httptest.NewRequest(http.MethodPost, "/api/update/cancel", bytes.NewBufferString(`{}`))
	cancelReq.Host = "127.0.0.1:3789"
	cancelReq.Header.Set("Authorization", "Bearer tok-1")
	cancelRec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on idle cancel, got %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	_ = targetBin
}

func TestUpdateApplyLocalPathLoopbackGuardAndIdleWait(t *testing.T) {
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	localBuild := filepath.Join(tmp, "staged-pebble")
	if err := os.WriteFile(localBuild, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"new999\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) update.DrainStatus { return update.DrainStatus{} },
		},
	})
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())

	bodyJSON, _ := json.Marshal(map[string]any{
		"localPath":   localBuild,
		"idleSeconds": 30,
	})

	remoteReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	remoteReq.Host = "127.0.0.1:3789"
	remoteReq.RemoteAddr = "192.0.2.10:55555"
	remoteReq.Header.Set("Authorization", "Bearer tok-1")
	remoteRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback localPath, got %d %s", remoteRec.Code, remoteRec.Body.String())
	}
	var errPayload map[string]any
	_ = json.Unmarshal(remoteRec.Body.Bytes(), &errPayload)
	if errPayload["code"] != update.ErrCodeLocalUpdateForbidden {
		t.Fatalf("expected code %q, got %+v", update.ErrCodeLocalUpdateForbidden, errPayload)
	}

	fwdReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	fwdReq.Host = "127.0.0.1:3789"
	fwdReq.RemoteAddr = "127.0.0.1:55555"
	fwdReq.Header.Set("X-Forwarded-For", "203.0.113.5")
	fwdReq.Header.Set("Authorization", "Bearer tok-1")
	fwdRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(fwdRec, fwdReq)
	if fwdRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for forwarded localPath, got %d %s", fwdRec.Code, fwdRec.Body.String())
	}

	localReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	localReq.Host = "127.0.0.1:3789"
	localReq.RemoteAddr = "127.0.0.1:55555"
	localReq.Header.Set("Authorization", "Bearer tok-1")
	localRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(localRec, localReq)
	if localRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for loopback localPath apply, got %d %s", localRec.Code, localRec.Body.String())
	}
	var st update.Status
	_ = json.Unmarshal(localRec.Body.Bytes(), &st)
	if st.State != update.StateWaitingIdle || !st.LocalSource || st.TargetVersion != "0.4.5+new999" || st.Drain == nil || st.Drain.IdleSeconds != 30 {
		t.Fatalf("unexpected waiting_idle status: %+v", st)
	}

	cancelReq := httptest.NewRequest(http.MethodPost, "/api/update/cancel", bytes.NewBufferString(`{}`))
	cancelReq.Host = "127.0.0.1:3789"
	cancelReq.RemoteAddr = "127.0.0.1:55555"
	cancelReq.Header.Set("Authorization", "Bearer tok-1")
	cancelRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cancel, got %d %s", cancelRec.Code, cancelRec.Body.String())
	}
}
