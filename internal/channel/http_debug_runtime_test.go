package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDebugRuntimeAuthHealthAndTelemetryEndpoints(t *testing.T) {
	cfg := &config.HubConfig{
		ProjectRoot: t.TempDir(),
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     0,
			APIToken: "test-admin-token-12345",
		},
		Bots: []config.BotConfig{
			{ID: "bot1", Name: "Bot One"},
		},
	}
	store, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer store.Close()

	h := hub.NewWithOptions(cfg, store, nil, nil, hub.HubOptions{DisableAutoRecovery: true, SkipStartupSettlement: true})
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	defer func() { _ = srv.Shutdown(context.Background()) }()

	// Exercise SSE history-gap resync counter on Hub.
	subID, _, resume := h.SubscribeSSEWithResume("bad-epoch:999")
	h.Unsubscribe(subID)
	if !resume.NeedsResync {
		t.Fatalf("expected bad-epoch resume to require resync")
	}
	sseStats := h.SSEStats()
	if sseStats.HistoryGapResyncs < 1 {
		t.Fatalf("expected HistoryGapResyncs >= 1, got %+v", sseStats)
	}

	// 1. Unauthenticated /api/debug/runtime and /api/debug/pprof/goroutine must fail with 401.
	for _, path := range []string{"/api/debug/runtime", "/api/debug/pprof/goroutine"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated GET %s status = %d, want 401", path, rec.Code)
		}
	}

	// 2. Scoped bot token must be rejected with 403 on /api/debug/runtime.
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "bot1", TaskID: "tsk_test", Role: "worker"})
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/debug/runtime", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+scopedTok)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("scoped GET /api/debug/runtime status = %d, want 403", rec.Code)
		}
	}

	// 3. Authenticated admin request to /api/health returns HealthReport.Runtime.
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/health?checkHarnesses=0&fresh=1", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/health status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var rep HealthReport
		if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal health: %v", err)
		}
		if rep.Runtime == nil {
			t.Fatalf("expected HealthReport.Runtime to be populated")
		}
		if rep.Runtime.NumGoroutine <= 0 {
			t.Fatalf("expected Runtime.NumGoroutine > 0, got %+v", rep.Runtime)
		}
	}

	// 4. Authenticated admin request to /api/debug/runtime returns full telemetry payload + HTTP latency buckets.
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/debug/runtime", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/debug/runtime status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var rt DebugRuntimeResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &rt); err != nil {
			t.Fatalf("unmarshal debug runtime: %v", err)
		}
		if rt.Runtime.Current.NumGoroutine <= 0 {
			t.Fatalf("expected runtime current NumGoroutine > 0: %+v", rt.Runtime.Current)
		}
		if rt.SSE.HistoryGapResyncs < 1 {
			t.Fatalf("expected SSE.HistoryGapResyncs >= 1: %+v", rt.SSE)
		}
		if len(rt.HTTPLatency) == 0 {
			t.Fatalf("expected HTTPLatency to record prior /api/health request")
		}
	}

	// 5. Authenticated admin request to /api/debug/pprof/goroutine?debug=1 succeeds.
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/debug/pprof/goroutine?debug=1", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET /api/debug/pprof/goroutine status = %d len = %d", rec.Code, rec.Body.Len())
		}
	}

	// 6. Verify DesktopMeshBridge forward queue depth & drop tracking.
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()
	q.Enqueue(meshVideoStreamMsgJSON, []byte(`{"type":"ping"}`))
	frames, bytes, _ := q.RuntimeDepth()
	if frames != 1 || bytes == 0 {
		t.Fatalf("RuntimeDepth = (%d, %d), want (1, >0)", frames, bytes)
	}
}
