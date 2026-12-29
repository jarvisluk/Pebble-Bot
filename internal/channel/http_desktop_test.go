package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopTakeoverRoutes(t *testing.T) {
	t.Parallel()
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux, done := s.srv.Handler, make(chan int, 1)
	go func() {
		trReq := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"扫描二维码"}`))
		trReq.Host = "127.0.0.1:3789"
		trRec := httptest.NewRecorder()
		mux.ServeHTTP(trRec, trReq)
		done <- trRec.Code
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(s.desktopCoord().ListTakeovers()) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	list := s.desktopCoord().ListTakeovers()
	tbFailIf(t, len(list) != 1, "expected 1 active takeover, got %d", len(list))
	if st := s.desktopCoord().ScreenState("local"); st.Owner != "human" {
		t.Fatalf("expected human owner during takeover, got %+v", st)
	}
	resReq := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/resolve", bytes.NewBufferString(`{"id":"`+list[0].ID+`","note":"ok-done"}`))
	resReq.Host = "127.0.0.1:3789"
	resRec := httptest.NewRecorder()
	mux.ServeHTTP(resRec, resReq)
	tbFailIf(t, resRec.Code != http.StatusOK, "takeover resolve failed: %d", resRec.Code)
	var resBody struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(resRec.Body.Bytes(), &resBody)
	tbFailIf(t, !resBody.OK, "expected ok=true from resolve")
	if code := <-done; code != http.StatusOK {
		t.Fatalf("expected takeover/request 200 after resolve, got %d", code)
	}
	if st := s.desktopCoord().ScreenState("local"); st.Owner != "idle" {
		t.Fatalf("expected idle owner after resolve, got %+v", st)
	}
	expReq := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"timeout check","timeoutSec":1}`))
	expReq.Host = "127.0.0.1:3789"
	expRec := httptest.NewRecorder()
	mux.ServeHTTP(expRec, expReq)
	tbLazyF(t, expRec.Code != http.StatusRequestTimeout, "expected explicit timeoutSec=1 to return 408, got %d %s", func() []any { return []any{expRec.Code, expRec.Body.String()} })
	blockCtx, blockCancel := context.WithCancel(t.Context())
	blockDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"wait unbounded"}`)).WithContext(blockCtx)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		blockDone <- rec.Code
	}()
	deadline2 := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline2) && len(s.desktopCoord().ListTakeovers()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, len(s.desktopCoord().ListTakeovers()) != 1, "expected unbounded blocking takeover registered")
	time.Sleep(120 * time.Millisecond)
	tbFailIf(t, len(s.desktopCoord().ListTakeovers()) != 1, "expected unbounded blocking takeover to remain active without default timeout")
	blockCancel()
	if code := <-blockDone; code != http.StatusRequestTimeout {
		t.Fatalf("expected 408 on request context cancel, got %d", code)
	}
}
func TestDesktopTakeoverAsyncRoute(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "stub"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux, req := s.srv.Handler, httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"Scan QR","async":true}`))
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "expected 200 for async takeover, got %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var resp struct {
		OK         bool   `json:"ok"`
		Async      bool   `json:"async"`
		TakeoverID string `json:"takeoverId"`
		Note       string `json:"note"`
	}
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &resp), "decode async takeover response: %v")
	tbFailIf(t, !resp.OK || !resp.Async || resp.TakeoverID == "", "unexpected async takeover payload: %+v", resp)
	tbLazyF(t, len(s.desktopCoord().ListTakeovers()) != 1, "expected active takeover retained after async response, got %+v", func() []any { return []any{s.desktopCoord().ListTakeovers()} })
	s.desktopCoord().CancelTakeoversByBot("ops")

	// Async takeover must still use durable suspend even when timeoutSec > 0 is passed.
	reqWithTimeout := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"Scan QR with timeout","async":true,"timeoutSec":1}`))
	reqWithTimeout.Host = "127.0.0.1:3789"
	recWithTimeout := httptest.NewRecorder()
	mux.ServeHTTP(recWithTimeout, reqWithTimeout)
	tbLazyF(t, recWithTimeout.Code != http.StatusOK, "expected 200 for async takeover with timeoutSec, got %d %s", func() []any { return []any{recWithTimeout.Code, recWithTimeout.Body.String()} })
	var resp2 struct {
		OK         bool   `json:"ok"`
		Async      bool   `json:"async"`
		TakeoverID string `json:"takeoverId"`
	}
	tbMustf(t, json.Unmarshal(recWithTimeout.Body.Bytes(), &resp2), "decode async takeover with timeoutSec: %v")
	tbFailIf(t, !resp2.OK || !resp2.Async || resp2.TakeoverID == "", "expected durable async response when timeoutSec>0, got %+v", resp2)
	tbLazyF(t, len(s.desktopCoord().ListTakeovers()) != 1, "expected active takeover retained for async+timeoutSec, got %+v", func() []any { return []any{s.desktopCoord().ListTakeovers()} })
	s.desktopCoord().CancelTakeoversByBot("ops")
}

type blockingDesktopHarness struct {
	started chan struct{}
}

func (b *blockingDesktopHarness) Kind() string                             { return "opencode" }
func (b *blockingDesktopHarness) Label() string                            { return "OpenCode" }
func (b *blockingDesktopHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingDesktopHarness) Close()                                   {}
func (b *blockingDesktopHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if b.started != nil {
		select {
		case <-b.started:
		default:
			close(b.started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "dt_1", Text: "desktop done"}, nil
}
func TestDesktopTaskAndSettingsRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, bh, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &blockingDesktopHarness{}, harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux, putReq := s.srv.Handler, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"desktopHarness":"opencode","desktopModel":"anthropic/claude-haiku-4-5"}`))
	putReq.Host = "127.0.0.1:3789"
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	tbLazyF(t, putRec.Code != http.StatusOK || !strings.Contains(putRec.Body.String(), `"desktopModel":"anthropic/claude-haiku-4-5"`), "PUT /api/settings desktop failed: %d %s", func() []any { return []any{putRec.Code, putRec.Body.String()} })
	taskReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","goal":"open Settings"}`))
	taskReq.Host = "127.0.0.1:3789"
	taskRec := httptest.NewRecorder()
	mux.ServeHTTP(taskRec, taskReq)
	tbLazyF(t, taskRec.Code != http.StatusOK || !strings.Contains(taskRec.Body.String(), `"desktop done"`) || !strings.Contains(taskRec.Body.String(), `"harness":"opencode"`) || !strings.Contains(taskRec.Body.String(), `"model":"anthropic/claude-haiku-4-5"`), "POST /api/desktop/task failed: %d %s", func() []any { return []any{taskRec.Code, taskRec.Body.String()} })
	browserReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","mode":"browser","goal":"read status page"}`))
	browserReq.Host = "127.0.0.1:3789"
	browserRec := httptest.NewRecorder()
	mux.ServeHTTP(browserRec, browserReq)
	tbLazyF(t, browserRec.Code != http.StatusOK || !strings.Contains(browserRec.Body.String(), `"model":"anthropic/claude-haiku-4-5"`), "POST /api/desktop/task mode=browser failed: %d %s", func() []any { return []any{browserRec.Code, browserRec.Body.String()} })
	badModeReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","mode":"bogus","goal":"read status page"}`))
	badModeReq.Host = "127.0.0.1:3789"
	badModeRec := httptest.NewRecorder()
	mux.ServeHTTP(badModeRec, badModeReq)
	tbLazyF(t, badModeRec.Code != http.StatusBadRequest, "expected 400 for invalid mode, got %d %s", func() []any { return []any{badModeRec.Code, badModeRec.Body.String()} })
}
func TestDesktopSetupAndPowerRoutes(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok-123"})
	defer srv.Shutdown(t.Context())
	mux, unauth := srv.srv.Handler, httptest.NewRequest(http.MethodPost, "/api/desktop/power", bytes.NewBufferString(`{"action":"wake"}`))
	unauth.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauth)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 without token, got %d", unauthRec.Code)
	bad := httptest.NewRequest(http.MethodPost, "/api/desktop/power", bytes.NewBufferString(`{}`))
	bad.Host = "127.0.0.1:3789"
	bad.Header.Set("Authorization", "Bearer tok-123")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, bad)
	tbLazyF(t, badRec.Code != http.StatusBadRequest, "expected 400 for missing action, got %d %s", func() []any { return []any{badRec.Code, badRec.Body.String()} })
	// Use a remote peer target so the unit test exercises /api/desktop/setup routing
	// without invoking linuxVirtualBackend.Install (sudo apt-get) on CI runners.
	setupReq := httptest.NewRequest(http.MethodPost, "/api/desktop/setup", bytes.NewBufferString(`{"target":"host:remote-peer"}`))
	setupReq.Host = "127.0.0.1:3789"
	setupReq.Header.Set("Authorization", "Bearer tok-123")
	setupRec := httptest.NewRecorder()
	mux.ServeHTTP(setupRec, setupReq)
	tbLazyF(t, setupRec.Code != http.StatusBadRequest || !strings.Contains(setupRec.Body.String(), "not supported for remote peer hosts"), "unexpected setup status %d: %s", func() []any { return []any{setupRec.Code, setupRec.Body.String()} })
}

type stubHTTPTestHarness struct{}

func (s *stubHTTPTestHarness) Kind() string                             { return "stub" }
func (s *stubHTTPTestHarness) Label() string                            { return "Stub" }
func (s *stubHTTPTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *stubHTTPTestHarness) Close()                                   {}
func (s *stubHTTPTestHarness) RunTurn(_ context.Context, o harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: o.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}
func TestDesktopPermissionsRoutes(t *testing.T) {
	t.Parallel()
	srv, getReq := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"}), httptest.NewRequest(http.MethodGet, "/api/desktop/permissions?target=local", nil)
	getReq.Host = "127.0.0.1:3789"
	getReq.Header.Set("Authorization", "Bearer secret-token")
	getRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(getRec, getReq)
	tbLazyF(t, getRec.Code != http.StatusOK, "GET /api/desktop/permissions status = %d, body = %s", func() []any { return []any{getRec.Code, getRec.Body.String()} })
	var listResp struct {
		Target string `json:"target"`
		Items  []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	tbMustf(t, json.Unmarshal(getRec.Body.Bytes(), &listResp), "decode permissions response: %v")
	tbFailIf(t, listResp.Target != "local" || len(listResp.Items) == 0, "unexpected permissions payload: %+v", listResp)
	badReq := httptest.NewRequest(http.MethodPost, "/api/desktop/permissions/request", strings.NewReader(`{}`))
	badReq.Host = "127.0.0.1:3789"
	badReq.Header.Set("Origin", "http://127.0.0.1:3789")
	badReq.Header.Set("Authorization", "Bearer secret-token")
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(badRec, badReq)
	tbFailIf(t, badRec.Code != http.StatusBadRequest, "expected 400 when permission missing, got %d", badRec.Code)
}
func TestDesktopWebRTCRoutesRetired(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	for _, tc := range []struct {
		path, body string
	}{{"/api/desktop/stream/offer", `{"target":"local","sdp":"v=0"}`}, {"/api/desktop/stream/close", `{"target":"local","session":"rtc_1"}`}} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		tbLazyF(t, rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound && rec.Code != http.StatusGone, "POST %s = %d (%s), want retired non-2xx (404/405/410)", func() []any { return []any{tc.path, rec.Code, rec.Body.String()} })
	}
	targetsReq := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	targetsReq.Host = "127.0.0.1:3789"
	targetsReq.Header.Set("Authorization", "Bearer secret-token")
	targetsRec := httptest.NewRecorder()
	mux.ServeHTTP(targetsRec, targetsReq)
	tbLazyF(t, targetsRec.Code != http.StatusOK, "GET /api/desktop/targets = %d (%s)", func() []any { return []any{targetsRec.Code, targetsRec.Body.String()} })
	tbLazyF(t, strings.Contains(targetsRec.Body.String(), "webrtc"), "GET /api/desktop/targets still advertises webrtc: %s", func() []any { return []any{targetsRec.Body.String()} })
	stateReq := httptest.NewRequest(http.MethodGet, "/api/desktop/state?target=local", nil)
	stateReq.Host = "127.0.0.1:3789"
	stateReq.Header.Set("Authorization", "Bearer secret-token")
	stateRec := httptest.NewRecorder()
	mux.ServeHTTP(stateRec, stateReq)
	tbLazyF(t, stateRec.Code != http.StatusOK, "GET /api/desktop/state = %d (%s)", func() []any { return []any{stateRec.Code, stateRec.Body.String()} })
	tbLazyF(t, strings.Contains(stateRec.Body.String(), "webrtc"), "GET /api/desktop/state still advertises webrtc: %s", func() []any { return []any{stateRec.Body.String()} })
}
func TestDesktopTakeoverScopedTargetAndCoordNormalization(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Sync: &config.SyncConfig{Peers: []config.SyncPeerConfig{{ID: "luks-macbook-pro", Label: "MacBook Pro", URL: "http://127.0.0.1:19999"}}}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "stub", DesktopTarget: "predator-a0c1"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler
	tbGotEq(t, s.normalizeCoordTarget(s.selfHostID()), "local", "normalizeCoordTarget(selfHostID) = %q, want local")
	tbGotEq(t, s.normalizeCoordTarget("luks-macbook-pro"), "host:luks-macbook-pro", "normalizeCoordTarget(peerHostID) = %q, want host:luks-macbook-pro")
	tbGotEq(t, s.normalizeCoordTarget("node:standalone-mac"), "standalone-mac", "normalizeCoordTarget(node:standalone-mac) = %q, want standalone-mac")
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", DeviceID: "standalone-mac", Role: "computer_use"})
	defer h.RevokeScopedToken(cuTok)
	for _, tc := range []struct {
		name, body string
	}{{name: "omitted target uses scoped computer_use deviceId instead of bot DesktopTarget", body: `{"reason":"Touch ID approval needed","async":true}`}, {name: "wrong brain target is pinned to scoped computer_use deviceId", body: `{"target":"predator-a0c1","reason":"Touch ID approval needed","async":true}`}} {
		t.Run(tc.name, func(t *testing.T) {
			s.desktopCoord().CancelTakeoversByBot("ops")
			req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(tc.body))
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer "+cuTok)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			tbLazyF(t, rec.Code != http.StatusOK, "expected 200, got %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
			list := s.desktopCoord().ListTakeovers()
			tbFailIf(t, len(list) != 1, "expected 1 active takeover, got %+v", list)
			tbFailIf(t, list[0].Target != "standalone-mac", "takeover target = %q, want standalone-mac (deviceId=%q)", list[0].Target, list[0].DeviceID)
			tbFailIf(t, list[0].DeviceID != "standalone-mac", "takeover deviceId = %q, want standalone-mac", list[0].DeviceID)
			s.desktopCoord().CancelTakeoversByBot("ops")
		})
	}
	cuPeerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", DeviceID: "luks-macbook-pro", Role: "computer_use"})
	defer h.RevokeScopedToken(cuPeerTok)
	reqPeer := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"reason":"Touch ID","async":true}`))
	reqPeer.Host = "127.0.0.1:3789"
	reqPeer.Header.Set("Authorization", "Bearer "+cuPeerTok)
	recPeer := httptest.NewRecorder()
	mux.ServeHTTP(recPeer, reqPeer)
	tbLazyF(t, recPeer.Code != http.StatusOK, "expected 200 for peer takeover, got %d %s", func() []any { return []any{recPeer.Code, recPeer.Body.String()} })
	peerList := s.desktopCoord().ListTakeovers()
	tbFailIf(t, len(peerList) != 1 || peerList[0].Target != "host:luks-macbook-pro", "expected takeover target host:luks-macbook-pro, got %+v", peerList)
	s.desktopCoord().CancelTakeoversByBot("ops")
}

func TestDesktopTakeoverCancelDoesNotResume(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "stub"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	evID, evCh := h.Subscribe()
	defer h.Unsubscribe(evID)

	// 1. Main-session takeover cancelled via cancelled:true clears banner, broadcasts empty takeovers, and does NOT send Done & Resume AI.
	mainHandle, ok := h.BeginBotTakeover("ops", "local", "Ops", "Confirm payment", "", "")
	tbFailNowIf(t, !ok, "BeginBotTakeover failed")
	tbFailIf(t, len(s.desktopCoord().ListTakeovers()) != 1, "expected 1 active takeover")

	req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/resolve", bytes.NewBufferString(`{"id":"`+mainHandle.ID+`","cancelled":true}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer master-tok")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusOK, "cancel takeover status = %d (%s)", rec.Code, rec.Body.String())

	var cancelResp struct {
		OK        bool  `json:"ok"`
		Cancelled bool  `json:"cancelled"`
		Items     []any `json:"items"`
	}
	tbFailNowIf(t, json.Unmarshal(rec.Body.Bytes(), &cancelResp) != nil, "unmarshal cancel resp failed")
	tbFailIf(t, !cancelResp.OK || !cancelResp.Cancelled, "expected ok=true cancelled=true, got %+v", cancelResp)
	tbFailIf(t, len(cancelResp.Items) != 0, "expected empty items after cancel, got %d", len(cancelResp.Items))
	tbFailIf(t, len(s.desktopCoord().ListTakeovers()) != 0, "expected coordinator takeovers empty")

	// Wait for SSE broadcast of takeovers update.
	sawTakeoverEvent := false
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for !sawTakeoverEvent {
		select {
		case ev := <-evCh:
			if ev.Type == "takeover" {
				sawTakeoverEvent = true
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for takeovers SSE broadcast after cancel")
		}
	}

	// Ensure no "Done & Resume AI" message was enqueued/sent to ops.
	msgs, _ := msgStore.List("ops", 20)
	for _, m := range msgs {
		if strings.Contains(m.Text, "Done & Resume AI") || strings.Contains(m.Text, "[Human Takeover Completed]") {
			t.Fatalf("unexpected resume message sent after cancel: %+v", m)
		}
	}

	// 2. action:"dismiss" cancels a task takeover without cancelling sibling main-session takeover.
	main2 := s.desktopCoord().StartTakeover("local", "ops", "Ops", "Main manual step", "", "", "", "")
	taskH := s.desktopCoord().StartTakeover("local", "ops", "Ops", "Task manual step", "", "tsk_cancel_1", "", "")
	tbFailIf(t, len(s.desktopCoord().ListTakeovers()) != 2, "expected 2 active takeovers")

	reqTask := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/resolve", bytes.NewBufferString(`{"id":"`+taskH.ID+`","action":"dismiss"}`))
	reqTask.Host = "127.0.0.1:3789"
	reqTask.Header.Set("Authorization", "Bearer master-tok")
	recTask := httptest.NewRecorder()
	mux.ServeHTTP(recTask, reqTask)
	tbFailIf(t, recTask.Code != http.StatusOK, "dismiss task takeover status = %d (%s)", recTask.Code, recTask.Body.String())

	// taskH.ResultCh must be closed (ok == false), not resolved.
	select {
	case _, open := <-taskH.ResultCh:
		tbFailIf(t, open, "expected task takeover ResultCh to be closed on dismiss, not resolved")
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for task takeover ResultCh close")
	}

	remaining := s.desktopCoord().ListTakeovers()
	tbFailIf(t, len(remaining) != 1 || remaining[0].ID != main2.ID, "expected only main takeover remaining, got %+v", remaining)
	s.desktopCoord().CancelTakeoversByBot("ops")
}

func TestDesktopTakeoverRequestOverridesLocalForRemoteTaskAndSetsTargetName(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Node:        &config.NodeConfig{Name: "Local Studio"},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: "luks-macbook-pro", Label: "MacBook Pro", URL: "http://127.0.0.1:19999"}},
		},
		Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "stub"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	// Create a remote task bound to host:luks-macbook-pro.
	remoteTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindDesktop,
		Title:    "Remote login",
		Prompt:   "Sign in",
		Status:   state.TaskStatusRunning,
		DeviceID: "host:luks-macbook-pro",
	})
	tbMust(t, err)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Worker on remote host passes target:"local" — hub must override to host:luks-macbook-pro and populate TargetName="MacBook Pro".
	done := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","taskId":"`+remoteTask.ID+`","reason":"Scan QR"}`))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer master-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		done <- rec.Code
	}()

	waitTimer := time.NewTimer(2 * time.Second)
	defer waitTimer.Stop()
	for len(s.desktopCoord().ListTakeovers()) == 0 {
		select {
		case <-evCh:
		case <-waitTimer.C:
			t.Fatal("timed out waiting for active takeover registration")
		}
	}
	items := s.desktopCoord().ListTakeovers()
	if len(items) != 1 {
		t.Fatalf("expected 1 active takeover, got %+v", items)
	}
	tbFailIf(t, items[0].Target != "host:luks-macbook-pro", "expected Target='host:luks-macbook-pro', got %q", items[0].Target)
	tbFailIf(t, items[0].DeviceID != "host:luks-macbook-pro", "expected DeviceID='host:luks-macbook-pro', got %q", items[0].DeviceID)
	tbFailIf(t, items[0].TargetName != "MacBook Pro", "expected TargetName='MacBook Pro', got %q", items[0].TargetName)
	tbFailIf(t, items[0].OriginHostID == "", "expected OriginHostID set on sync takeover, got %+v", items[0])

	// Verify TaskEventTakeover carries deviceId and targetName.
	var sawMeta bool
	metaDeadline := time.NewTimer(2 * time.Second)
	defer metaDeadline.Stop()
	for !sawMeta {
		events, evErr := store.ListBotTaskEvents(remoteTask.ID, 0, 20)
		tbMust(t, evErr)
		for _, ev := range events {
			if ev.EventType == state.TaskEventTakeover {
				if m, ok := ev.Payload.(map[string]any); ok && m["deviceId"] == "host:luks-macbook-pro" && m["targetName"] == "MacBook Pro" {
					sawMeta = true
				}
			}
		}
		if sawMeta {
			break
		}
		select {
		case <-evCh:
		case <-metaDeadline.C:
			t.Fatalf("timed out waiting for TaskEventTakeover with deviceId and targetName")
		}
	}

	tbFailNowIf(t, !s.desktopCoord().ResolveTakeover(items[0].ID, "done"), "ResolveTakeover failed")
	select {
	case code := <-done:
		tbFailIf(t, code != http.StatusOK, "expected 200 after resolve, got %d", code)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sync takeover request to finish")
	}
}
