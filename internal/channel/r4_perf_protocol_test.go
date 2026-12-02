package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type r4MockHarness struct {
	kind string
}

func (m *r4MockHarness) Kind() string                                 { return m.kind }
func (m *r4MockHarness) Label() string                                { return m.kind }
func (m *r4MockHarness) Models(_ context.Context) ([]string, error)   { return []string{"m1"}, nil }
func (m *r4MockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt-" + opts.Bot.ID,
		Provider:  "mock",
		Model:     opts.Bot.Model,
		Text:      "reply:" + opts.Prompt,
	}, nil
}
func (m *r4MockHarness) Close() {}

func newR4TestServer(t *testing.T, apiToken string) (*HTTPServer, *hub.Hub) {
	t.Helper()
	tmp := t.TempDir()
	wsA := filepath.Join(tmp, "workspaces", "a")
	wsB := filepath.Join(tmp, "workspaces", "b")
	if err := os.MkdirAll(wsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsB, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken},
		Bots: []config.BotConfig{
			{ID: "a", Name: "Bot A", Workspace: wsA, Harness: "mock", Model: "m1"},
			{ID: "b", Name: "Bot B", Workspace: wsB, Harness: "mock", Model: "m1"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	s := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return s, h
}

func TestGETBotsCacheInvalidationViaHTTP(t *testing.T) {
	t.Parallel()
	const tok = "r4-cache-tok"
	s, _ := newR4TestServer(t, tok)

	doReq := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	getBots := func() map[string]hub.BotStatus {
		rec := doReq(http.MethodGet, "/api/bots", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/bots = %d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Bots []hub.BotStatus `json:"bots"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		m := make(map[string]hub.BotStatus, len(resp.Bots))
		for _, b := range resp.Bots {
			m[b.ID] = b
		}
		return m
	}

	// Prime cache.
	if b := getBots()["a"]; b.Session != nil || b.ArchivedSessions != 0 {
		t.Fatalf("expected clean initial bot a, got %+v", b)
	}

	// Send message -> GET /api/bots sees active session with turnCount=1.
	if rec := doReq(http.MethodPost, "/api/bots/a/message", `{"message":"hello"}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/bots/a/message = %d body=%s", rec.Code, rec.Body.String())
	}
	if b := getBots()["a"]; b.Session == nil || b.Session.TurnCount != 1 {
		t.Fatalf("expected turnCount=1 after message, got %+v", b)
	}

	// Reset -> GET /api/bots sees nil session and archivedSessions=1.
	if rec := doReq(http.MethodPost, "/api/bots/a/reset", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/bots/a/reset = %d body=%s", rec.Code, rec.Body.String())
	}
	if b := getBots()["a"]; b.Session != nil || b.ArchivedSessions != 1 {
		t.Fatalf("expected archivedSessions=1 and nil session after reset, got %+v", b)
	}

	// Routine create + sync delta import + create/delete bot.
	if rec := doReq(http.MethodPost, "/api/bots/a/routines", `{"name":"hourly","everyMinutes":60,"prompt":"check"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/bots/a/routines = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/sync/delta", `{"messages":[{"msgUid":"m_sync_1","botId":"a","role":"user","sender":"user","text":"synced","createdAt":"2026-12-01T00:00:00.000000000Z"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/delta = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots", `{"id":"c","name":"Bot C","harness":"mock","model":"m1"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/bots = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := getBots()["c"]; !ok {
		t.Fatal("expected bot c in GET /api/bots after CreateBot")
	}
	if rec := doReq(http.MethodDelete, "/api/bots/c", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/c = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := getBots()["c"]; ok {
		t.Fatal("expected bot c removed from GET /api/bots after DeleteBot")
	}
}

type cancelAfterNWritesRecorder struct {
	header      http.Header
	status      int
	buf         bytes.Buffer
	writes      atomic.Int32
	cancelAfter int32
	cancel      context.CancelFunc
}

func (r *cancelAfterNWritesRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *cancelAfterNWritesRecorder) WriteHeader(code int) { r.status = code }
func (r *cancelAfterNWritesRecorder) Flush()               {}

func (r *cancelAfterNWritesRecorder) Write(p []byte) (int, error) {
	n := r.writes.Add(1)
	r.buf.Write(p)
	if r.cancelAfter > 0 && n >= r.cancelAfter && r.cancel != nil {
		r.cancel()
	}
	return len(p), nil
}

func TestSSEReplayPreEncodedAndDisconnectAbort(t *testing.T) {
	t.Parallel()
	const tok = "r4-sse-tok"
	s, h := newR4TestServer(t, tok)

	// Broadcast 200 events before client connects.
	for i := 1; i <= 200; i++ {
		h.BroadcastEvent("replay_evt", "a", map[string]any{"i": i})
	}

	// 1. Replay from ?since=197 delivers events 198, 199, 200 cleanly.
	ctx1, cancel1 := context.WithCancel(context.Background())
	rec1 := &cancelAfterNWritesRecorder{cancelAfter: 4, cancel: cancel1} // ready + 3 frames
	req1 := httptest.NewRequest(http.MethodGet, "/api/events?since=197&proto=2", nil).WithContext(ctx1)
	req1.Host = "127.0.0.1:3789"
	req1.Header.Set("Authorization", "Bearer "+tok)

	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		s.srv.Handler.ServeHTTP(rec1, req1)
	}()
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		cancel1()
		t.Fatal("handleEvents did not exit promptly after context cancel")
	}
	body := rec1.buf.String()
	epoch := h.Epoch()
	for _, want := range []string{
		": epoch=" + epoch + "\nevent: ready\ndata: {}\n\n",
		"id: " + epoch + ":198\nevent: replay_evt\ndata: ",
		"id: " + epoch + ":199\nevent: replay_evt\ndata: ",
		"id: " + epoch + ":200\nevent: replay_evt\ndata: ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing expected SSE frame %q in output:\n%s", want, body)
		}
	}

	// 2. Client disconnect mid-replay (?since=0 with 200 missed frames) aborts immediately
	// instead of continuing through all 200 frames.
	ctx2, cancel2 := context.WithCancel(context.Background())
	rec2 := &cancelAfterNWritesRecorder{cancelAfter: 3, cancel: cancel2} // ready + 2 frames
	req2 := httptest.NewRequest(http.MethodGet, "/api/events?since=0", nil).WithContext(ctx2)
	req2.Host = "127.0.0.1:3789"
	req2.Header.Set("Authorization", "Bearer "+tok)

	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		s.srv.Handler.ServeHTTP(rec2, req2)
	}()
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		cancel2()
		t.Fatal("handleEvents did not abort replay on disconnect")
	}
	if gotWrites := rec2.writes.Load(); gotWrites > 4 {
		t.Fatalf("expected replay to abort promptly after disconnect (<=4 writes), got %d writes", gotWrites)
	}
}

func TestProtocolVersionEnforcementAllEndpoints(t *testing.T) {
	t.Parallel()
	const tok = "r4-proto-tok"
	s, _ := newR4TestServer(t, tok)

	doAuthReq := func(method, target, body, protoHeader string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if protoHeader != "" {
			req.Header.Set(protocol.HeaderProtocol, protoHeader)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	assertUpgradeRequired := func(label string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusUpgradeRequired {
			t.Fatalf("%s: status = %d, want 426; body=%s", label, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(protocol.HeaderProtocol); got != "2" {
			t.Fatalf("%s: %s = %q, want 2", label, protocol.HeaderProtocol, got)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: invalid json %q: %v", label, rec.Body.String(), err)
		}
		if payload["code"] != protocol.ErrCodeProtocolUpgradeRequired {
			t.Fatalf("%s: code = %v, want %q; body=%s", label, payload["code"], protocol.ErrCodeProtocolUpgradeRequired, rec.Body.String())
		}
	}

	// 1. Unauthenticated request with ?proto=1 still fails auth with 401 and no protocol header leak.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/bots?proto=1", nil)
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth ?proto=1 status = %d, want 401", unauthRec.Code)
	}
	if got := unauthRec.Header().Get(protocol.HeaderProtocol); got != "" {
		t.Fatalf("unauth ?proto=1 leaked %s=%q", protocol.HeaderProtocol, got)
	}

	// 2. Explicit proto=1 rejected with 426 across REST, SSE, Desktop WS, Grid WS, and Node WS/Poll.
	assertUpgradeRequired("GET /api/bots?proto=1", doAuthReq(http.MethodGet, "/api/bots?proto=1", "", ""))
	assertUpgradeRequired("GET /api/bots header=1", doAuthReq(http.MethodGet, "/api/bots", "", "1"))
	assertUpgradeRequired("GET /api/events?proto=1", doAuthReq(http.MethodGet, "/api/events?proto=1", "", ""))
	assertUpgradeRequired("GET /api/desktop/stream/ws?proto=1", doAuthReq(http.MethodGet, "/api/desktop/stream/ws?proto=1", "", ""))
	assertUpgradeRequired("GET /api/desktop/grid/ws?proto=1", doAuthReq(http.MethodGet, "/api/desktop/grid/ws?proto=1", "", ""))
	assertUpgradeRequired("GET /api/nodes/ws?proto=1", doAuthReq(http.MethodGet, "/api/nodes/ws?proto=1", "", ""))
	assertUpgradeRequired("POST /api/nodes/poll?proto=1", doAuthReq(http.MethodPost, "/api/nodes/poll?proto=1", `{"id":"n1"}`, ""))
	assertUpgradeRequired("POST /api/nodes/poll body proto=1", doAuthReq(http.MethodPost, "/api/nodes/poll", `{"id":"n1","protocolVersion":1}`, ""))

	// 3. proto=2 and omitted proto remain allowed across client & node endpoints.
	if rec := doAuthReq(http.MethodGet, "/api/bots?proto=2", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots?proto=2 = %d, want 200", rec.Code)
	}
	if rec := doAuthReq(http.MethodGet, "/api/bots", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots (omitted) = %d, want 200", rec.Code)
	}
	if rec := doAuthReq(http.MethodGet, "/api/bots", "", "2"); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots header=2 = %d, want 200", rec.Code)
	}
	// Non-WS HTTP requests to WS endpoints pass protocol check (failing only at WS upgrade with 426? No, coder/websocket returns 426 Upgrade Required only for missing Upgrade header — check code != protocol_upgrade_required!).
	for _, wsPath := range []string{
		"/api/desktop/stream/ws?proto=2",
		"/api/desktop/stream/ws",
		"/api/desktop/grid/ws?proto=2",
		"/api/desktop/grid/ws",
		"/api/nodes/ws?proto=2",
		"/api/nodes/ws",
	} {
		rec := doAuthReq(http.MethodGet, wsPath, "", "")
		if strings.Contains(rec.Body.String(), protocol.ErrCodeProtocolUpgradeRequired) {
			t.Fatalf("%s unexpectedly rejected with protocol_upgrade_required: %d %s", wsPath, rec.Code, rec.Body.String())
		}
	}

	// Node poll with protocolVersion=2 and omitted protocolVersion=0 both pass protocol validation.
	for _, body := range []string{`{"id":"n2","protocolVersion":2}`, `{"id":"n-legacy"}`} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		req := httptest.NewRequest(http.MethodPost, "/api/nodes/poll", strings.NewReader(body)).WithContext(ctx)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		cancel()
		if rec.Code == http.StatusUpgradeRequired || strings.Contains(rec.Body.String(), protocol.ErrCodeProtocolUpgradeRequired) {
			t.Fatalf("POST /api/nodes/poll body=%s unexpectedly rejected: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestDynamicCapDesktopWSHEVCInMetaAndBots(t *testing.T) {
	t.Parallel()
	const tok = "r4-hevc-tok"
	s, _ := newR4TestServer(t, tok)

	fetchMeta := func() protocol.ServerInfo {
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/meta = %d body=%s", rec.Code, rec.Body.String())
		}
		var info protocol.ServerInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}

	// Default matches host platform support.
	defInfo := fetchMeta()
	if protocol.HasCapability(defInfo.Capabilities, protocol.CapDesktopWSHEVC) != protocol.HostSupportsDesktopWSHEVC() {
		t.Fatalf("default /api/meta HEVC=%v, want %v",
			protocol.HasCapability(defInfo.Capabilities, protocol.CapDesktopWSHEVC), protocol.HostSupportsDesktopWSHEVC())
	}

	// Explicitly disabled -> CapDesktopWSHEVC omitted while H.264 stays advertised.
	fVal := false
	s.hevcSupportedOverride = &fVal
	noHEVC := fetchMeta()
	if protocol.HasCapability(noHEVC.Capabilities, protocol.CapDesktopWSHEVC) {
		t.Fatalf("expected %s omitted when HEVC disabled: %v", protocol.CapDesktopWSHEVC, noHEVC.Capabilities)
	}
	if !protocol.HasCapability(noHEVC.Capabilities, protocol.CapDesktopWSH264) {
		t.Fatalf("expected %s retained when HEVC disabled: %v", protocol.CapDesktopWSH264, noHEVC.Capabilities)
	}

	// Explicitly enabled -> CapDesktopWSHEVC advertised in both /api/meta and /api/bots.
	tVal := true
	s.hevcSupportedOverride = &tVal
	withHEVC := fetchMeta()
	if !protocol.HasCapability(withHEVC.Capabilities, protocol.CapDesktopWSHEVC) {
		t.Fatalf("expected %s advertised when HEVC enabled: %v", protocol.CapDesktopWSHEVC, withHEVC.Capabilities)
	}

	botsReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	botsReq.Host = "127.0.0.1:3789"
	botsReq.Header.Set("Authorization", "Bearer "+tok)
	botsRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(botsRec, botsReq)
	var botsResp struct {
		Server protocol.ServerInfo `json:"server"`
	}
	if err := json.Unmarshal(botsRec.Body.Bytes(), &botsResp); err != nil {
		t.Fatal(err)
	}
	if !protocol.HasCapability(botsResp.Server.Capabilities, protocol.CapDesktopWSHEVC) {
		t.Fatalf("expected %s in /api/bots server info when HEVC enabled", protocol.CapDesktopWSHEVC)
	}
}

func TestPublicFaviconUnauthenticatedOnLoginPage(t *testing.T) {
	const tok = "r4-favicon-tok"
	s, _ := newR4TestServer(t, tok)
	t.Setenv("PEBBLE_WEB_DIST_DIR", "")

	doUnauth := func(method, reqPath string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, reqPath, nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated GET /favicon.svg returns 200 (not 401).
	svgRec := doUnauth(http.MethodGet, "/favicon.svg")
	if svgRec.Code != http.StatusOK {
		t.Fatalf("unauth GET /favicon.svg status = %d, want 200; body=%s", svgRec.Code, svgRec.Body.String())
	}
	if !strings.Contains(svgRec.Body.String(), "<svg") {
		t.Fatalf("expected SVG body for /favicon.svg, got %q", svgRec.Body.String())
	}
	if got := svgRec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected nosniff header on /favicon.svg, got %q", got)
	}

	// Unauthenticated GET /apple-touch-icon.png and /favicon.png also succeed without 401.
	for _, p := range []string{"/apple-touch-icon.png", "/favicon.png"} {
		rec := doUnauth(http.MethodGet, p)
		if rec.Code != http.StatusOK {
			t.Fatalf("unauth GET %s status = %d, want 200", p, rec.Code)
		}
	}

	// Unauthenticated GET /favicon.ico returns 404 when absent (never 401), and 200 when present.
	icoMissing := doUnauth(http.MethodGet, "/favicon.ico")
	if icoMissing.Code != http.StatusNotFound {
		t.Fatalf("unauth GET /favicon.ico (absent) status = %d, want 404 (not 401)", icoMissing.Code)
	}
	distDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(distDir, "favicon.ico"), []byte("ICO"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PEBBLE_WEB_DIST_DIR", distDir)
	icoPresent := doUnauth(http.MethodGet, "/favicon.ico")
	if icoPresent.Code != http.StatusOK || icoPresent.Body.String() != "ICO" {
		t.Fatalf("unauth GET /favicon.ico (present) = (%d, %q), want (200, ICO)", icoPresent.Code, icoPresent.Body.String())
	}

	// Non-GET/HEAD methods and API routes stay strictly protected with 401.
	if postFav := doUnauth(http.MethodPost, "/favicon.svg"); postFav.Code != http.StatusUnauthorized {
		t.Fatalf("unauth POST /favicon.svg status = %d, want 401", postFav.Code)
	}
	if apiRec := doUnauth(http.MethodGet, "/api/bots"); apiRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET /api/bots status = %d, want 401", apiRec.Code)
	}
}
