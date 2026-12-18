package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setupR14BootstrapServer(tb testing.TB) (*HTTPServer, string) {
	tb.Helper()
	const tok = "r14-bootstrap-tok"
	tmp := tb.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		tb.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	tb.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	for i := 0; i < 10; i++ {
		if _, err := store.AppendMessage(state.ChatMessage{
			BotID: "alpha",
			Role:  "assistant",
			From:  "alpha",
			Text:  "bootstrap benchmark message payload",
		}); err != nil {
			tb.Fatal(err)
		}
	}
	return srv, tok
}

func BenchmarkR14_HandleBootstrap_Warm(b *testing.B) {
	srv, tok := setupR14BootstrapServer(b)
	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha&messagesLimit=50", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)

	// Warm once.
	warmRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(warmRec, req)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warmup status=%d body=%s", warmRec.Code, warmRec.Body.String())
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR14_HandleBootstrap_Warm304(b *testing.B) {
	srv, tok := setupR14BootstrapServer(b)
	warmReq := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha&messagesLimit=50", nil)
	warmReq.Host = "127.0.0.1:3789"
	warmReq.Header.Set("Authorization", "Bearer "+tok)
	warmRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(warmRec, warmReq)
	etag := warmRec.Header().Get("ETag")
	if warmRec.Code != http.StatusOK || etag == "" {
		b.Fatalf("warmup status=%d etag=%q", warmRec.Code, etag)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha&messagesLimit=50", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("If-None-Match", etag)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR14_QueryBool(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/api/bots?foo=bar&validate=1&limit=50", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !queryBool(req, "validate") {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkR14_IsSafeInlineImageMIME(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !isSafeInlineImageMIME("image/png; charset=binary") {
			b.Fatal("expected true")
		}
	}
}

func TestR14_BootstrapWireParity(t *testing.T) {
	srv, tok := setupR14BootstrapServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha&messagesLimit=50", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{
		"bots", "server", "botPreviewsIncluded", "tasksByBot", "ripplesByBot",
		"settings", "nodes", "takeovers", "desktopTargets", "questions",
		"secrets", "approvals", "tailcat", "tailscale", "update", "lanJoinRequests",
		"activeBotId", "activeMessagesEtag", "activeMessages",
	} {
		if _, ok := doc[key]; !ok {
			t.Fatalf("missing expected key %q in bootstrap payload", key)
		}
	}
	for _, arrKey := range []string{"nodes", "takeovers", "questions", "secrets", "approvals", "lanJoinRequests"} {
		if string(doc[arrKey]) != "[]" {
			t.Fatalf("expected %q to be [], got %s", arrKey, string(doc[arrKey]))
		}
	}
}
