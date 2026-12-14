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
	mux := s.srv.Handler

	done := make(chan int, 1)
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
	if len(list) != 1 {
		t.Fatalf("expected 1 active takeover, got %d", len(list))
	}
	if st := s.desktopCoord().ScreenState("local"); st.Owner != "human" {
		t.Fatalf("expected human owner during takeover, got %+v", st)
	}

	resReq := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/resolve", bytes.NewBufferString(`{"id":"`+list[0].ID+`","note":"ok-done"}`))
	resReq.Host = "127.0.0.1:3789"
	resRec := httptest.NewRecorder()
	mux.ServeHTTP(resRec, resReq)
	if resRec.Code != http.StatusOK {
		t.Fatalf("takeover resolve failed: %d", resRec.Code)
	}
	var resBody struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(resRec.Body.Bytes(), &resBody)
	if !resBody.OK {
		t.Fatalf("expected ok=true from resolve")
	}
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
	if expRec.Code != http.StatusRequestTimeout {
		t.Fatalf("expected explicit timeoutSec=1 to return 408, got %d %s", expRec.Code, expRec.Body.String())
	}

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
	if len(s.desktopCoord().ListTakeovers()) != 1 {
		t.Fatalf("expected unbounded blocking takeover registered")
	}
	time.Sleep(120 * time.Millisecond)
	if len(s.desktopCoord().ListTakeovers()) != 1 {
		t.Fatalf("expected unbounded blocking takeover to remain active without default timeout")
	}
	blockCancel()
	if code := <-blockDone; code != http.StatusRequestTimeout {
		t.Fatalf("expected 408 on request context cancel, got %d", code)
	}
}

func TestDesktopTakeoverAsyncRoute(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "stub"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"target":"local","botId":"ops","reason":"Scan QR","async":true}`))
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for async takeover, got %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK         bool   `json:"ok"`
		Async      bool   `json:"async"`
		TakeoverID string `json:"takeoverId"`
		Note       string `json:"note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode async takeover response: %v", err)
	}
	if !resp.OK || !resp.Async || resp.TakeoverID == "" {
		t.Fatalf("unexpected async takeover payload: %+v", resp)
	}
	if len(s.desktopCoord().ListTakeovers()) != 1 {
		t.Fatalf("expected active takeover retained after async response, got %+v", s.desktopCoord().ListTakeovers())
	}
	s.desktopCoord().CancelTakeoversByBot("ops")
}

type blockingDesktopHarness struct {
	started chan struct{}
}

func (b *blockingDesktopHarness) Kind() string { return "opencode" }

func (b *blockingDesktopHarness) Label() string { return "OpenCode" }

func (b *blockingDesktopHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (b *blockingDesktopHarness) Close() {}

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
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	bh := &blockingDesktopHarness{}
	reg := harness.NewRegistry()
	reg.Register(bh)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	putReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"desktopHarness":"opencode","desktopModel":"anthropic/claude-haiku-4-5"}`))
	putReq.Host = "127.0.0.1:3789"
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK || !strings.Contains(putRec.Body.String(), `"desktopModel":"anthropic/claude-haiku-4-5"`) {
		t.Fatalf("PUT /api/settings desktop failed: %d %s", putRec.Code, putRec.Body.String())
	}

	taskReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","goal":"open Settings"}`))
	taskReq.Host = "127.0.0.1:3789"
	taskRec := httptest.NewRecorder()
	mux.ServeHTTP(taskRec, taskReq)
	if taskRec.Code != http.StatusOK ||
		!strings.Contains(taskRec.Body.String(), `"desktop done"`) ||
		!strings.Contains(taskRec.Body.String(), `"harness":"opencode"`) ||
		!strings.Contains(taskRec.Body.String(), `"model":"anthropic/claude-haiku-4-5"`) {
		t.Fatalf("POST /api/desktop/task failed: %d %s", taskRec.Code, taskRec.Body.String())
	}

	browserReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","mode":"browser","goal":"read status page"}`))
	browserReq.Host = "127.0.0.1:3789"
	browserRec := httptest.NewRecorder()
	mux.ServeHTTP(browserRec, browserReq)
	if browserRec.Code != http.StatusOK || !strings.Contains(browserRec.Body.String(), `"model":"anthropic/claude-haiku-4-5"`) {
		t.Fatalf("POST /api/desktop/task mode=browser failed: %d %s", browserRec.Code, browserRec.Body.String())
	}

	badModeReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","mode":"bogus","goal":"read status page"}`))
	badModeReq.Host = "127.0.0.1:3789"
	badModeRec := httptest.NewRecorder()
	mux.ServeHTTP(badModeRec, badModeReq)
	if badModeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode, got %d %s", badModeRec.Code, badModeRec.Body.String())
	}
}

func TestDesktopSetupAndPowerRoutes(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok-123"})
	mux := srv.srv.Handler

	unauth := httptest.NewRequest(http.MethodPost, "/api/desktop/power", bytes.NewBufferString(`{"action":"wake"}`))
	unauth.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauth)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthRec.Code)
	}

	bad := httptest.NewRequest(http.MethodPost, "/api/desktop/power", bytes.NewBufferString(`{}`))
	bad.Host = "127.0.0.1:3789"
	bad.Header.Set("Authorization", "Bearer tok-123")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing action, got %d %s", badRec.Code, badRec.Body.String())
	}

	setupReq := httptest.NewRequest(http.MethodPost, "/api/desktop/setup", bytes.NewBufferString(`{"target":"local"}`))
	setupReq.Host = "127.0.0.1:3789"
	setupReq.Header.Set("Authorization", "Bearer tok-123")
	setupRec := httptest.NewRecorder()
	mux.ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusBadRequest && setupRec.Code != http.StatusOK {
		t.Fatalf("unexpected setup status %d: %s", setupRec.Code, setupRec.Body.String())
	}
}

type stubHTTPTestHarness struct{}

func (s *stubHTTPTestHarness) Kind() string { return "stub" }

func (s *stubHTTPTestHarness) Label() string { return "Stub" }

func (s *stubHTTPTestHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (s *stubHTTPTestHarness) Close() {}

func (s *stubHTTPTestHarness) RunTurn(_ context.Context, o harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: o.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}

func TestDesktopPermissionsRoutes(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})

	getReq := httptest.NewRequest(http.MethodGet, "/api/desktop/permissions?target=local", nil)
	getReq.Host = "127.0.0.1:3789"
	getReq.Header.Set("Authorization", "Bearer secret-token")
	getRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/permissions status = %d, body = %s", getRec.Code, getRec.Body.String())
	}
	var listResp struct {
		Target string `json:"target"`
		Items  []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode permissions response: %v", err)
	}
	if listResp.Target != "local" || len(listResp.Items) == 0 {
		t.Fatalf("unexpected permissions payload: %+v", listResp)
	}

	badReq := httptest.NewRequest(http.MethodPost, "/api/desktop/permissions/request", strings.NewReader(`{}`))
	badReq.Host = "127.0.0.1:3789"
	badReq.Header.Set("Origin", "http://127.0.0.1:3789")
	badReq.Header.Set("Authorization", "Bearer secret-token")
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when permission missing, got %d", badRec.Code)
	}
}

func TestDesktopWebRTCRoutesRetired(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/desktop/stream/offer", `{"target":"local","sdp":"v=0"}`},
		{"/api/desktop/stream/close", `{"target":"local","session":"rtc_1"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound && rec.Code != http.StatusGone {
			t.Fatalf("POST %s = %d (%s), want retired non-2xx (404/405/410)", tc.path, rec.Code, rec.Body.String())
		}
	}

	targetsReq := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	targetsReq.Host = "127.0.0.1:3789"
	targetsReq.Header.Set("Authorization", "Bearer secret-token")
	targetsRec := httptest.NewRecorder()
	mux.ServeHTTP(targetsRec, targetsReq)
	if targetsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/targets = %d (%s)", targetsRec.Code, targetsRec.Body.String())
	}
	if strings.Contains(targetsRec.Body.String(), "webrtc") {
		t.Fatalf("GET /api/desktop/targets still advertises webrtc: %s", targetsRec.Body.String())
	}

	stateReq := httptest.NewRequest(http.MethodGet, "/api/desktop/state?target=local", nil)
	stateReq.Host = "127.0.0.1:3789"
	stateReq.Header.Set("Authorization", "Bearer secret-token")
	stateRec := httptest.NewRecorder()
	mux.ServeHTTP(stateRec, stateReq)
	if stateRec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/state = %d (%s)", stateRec.Code, stateRec.Body.String())
	}
	if strings.Contains(stateRec.Body.String(), "webrtc") {
		t.Fatalf("GET /api/desktop/state still advertises webrtc: %s", stateRec.Body.String())
	}
}

func TestDesktopTakeoverScopedTargetAndCoordNormalization(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "luks-macbook-pro", Label: "MacBook Pro", URL: "http://127.0.0.1:19999"},
			},
		},
		Bots: []config.BotConfig{
			{
				ID:            "ops",
				Name:          "Ops",
				Workspace:     filepath.Join(tmp, "workspaces", "ops"),
				Harness:       "stub",
				DesktopTarget: "predator-a0c1",
			},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	if got := s.normalizeCoordTarget(s.selfHostID()); got != "local" {
		t.Fatalf("normalizeCoordTarget(selfHostID) = %q, want local", got)
	}
	if got := s.normalizeCoordTarget("luks-macbook-pro"); got != "host:luks-macbook-pro" {
		t.Fatalf("normalizeCoordTarget(peerHostID) = %q, want host:luks-macbook-pro", got)
	}
	if got := s.normalizeCoordTarget("node:standalone-mac"); got != "standalone-mac" {
		t.Fatalf("normalizeCoordTarget(node:standalone-mac) = %q, want standalone-mac", got)
	}

	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "ops",
		DeviceID: "standalone-mac",
		Role:     "computer_use",
	})
	defer h.RevokeScopedToken(cuTok)

	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "omitted target uses scoped computer_use deviceId instead of bot DesktopTarget",
			body: `{"reason":"Touch ID approval needed","async":true}`,
		},
		{
			name: "wrong brain target is pinned to scoped computer_use deviceId",
			body: `{"target":"predator-a0c1","reason":"Touch ID approval needed","async":true}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.desktopCoord().CancelTakeoversByBot("ops")
			req := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(tc.body))
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer "+cuTok)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
			}
			list := s.desktopCoord().ListTakeovers()
			if len(list) != 1 {
				t.Fatalf("expected 1 active takeover, got %+v", list)
			}
			if list[0].Target != "standalone-mac" {
				t.Fatalf("takeover target = %q, want standalone-mac (deviceId=%q)", list[0].Target, list[0].DeviceID)
			}
			if list[0].DeviceID != "standalone-mac" {
				t.Fatalf("takeover deviceId = %q, want standalone-mac", list[0].DeviceID)
			}
			s.desktopCoord().CancelTakeoversByBot("ops")
		})
	}

	cuPeerTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "ops",
		DeviceID: "luks-macbook-pro",
		Role:     "computer_use",
	})
	defer h.RevokeScopedToken(cuPeerTok)

	reqPeer := httptest.NewRequest(http.MethodPost, "/api/desktop/takeover/request", bytes.NewBufferString(`{"reason":"Touch ID","async":true}`))
	reqPeer.Host = "127.0.0.1:3789"
	reqPeer.Header.Set("Authorization", "Bearer "+cuPeerTok)
	recPeer := httptest.NewRecorder()
	mux.ServeHTTP(recPeer, reqPeer)
	if recPeer.Code != http.StatusOK {
		t.Fatalf("expected 200 for peer takeover, got %d %s", recPeer.Code, recPeer.Body.String())
	}
	peerList := s.desktopCoord().ListTakeovers()
	if len(peerList) != 1 || peerList[0].Target != "host:luks-macbook-pro" {
		t.Fatalf("expected takeover target host:luks-macbook-pro, got %+v", peerList)
	}
	s.desktopCoord().CancelTakeoversByBot("ops")
}
