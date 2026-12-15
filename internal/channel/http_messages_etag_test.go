package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBotMessagesETagAndNotModified(t *testing.T) {
	t.Parallel()
	const tok = "etag-test-tok"
	tmp := t.TempDir()
	wsA, wsPriv := filepath.Join(tmp, "workspaces", "a"), filepath.Join(tmp, "workspaces", "priv")
	tbMust(t, os.MkdirAll(wsA, 0o755))
	tbMust(t, os.MkdirAll(wsPriv, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: tok}, Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: wsA, Harness: "mock", Model: "m1"}, {ID: "priv", Name: "Private Bot", Workspace: wsPriv, Harness: "mock", Model: "m1", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	s := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	doGet := func(target, authToken, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:3789"
		tbIf(authToken != "", func() { req.Header.Set("Authorization", "Bearer "+authToken) })
		tbIf(ifNoneMatch != "", func() { req.Header.Set("If-None-Match", ifNoneMatch) })
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	m1, err := store.AppendMessage(state.ChatMessage{BotID: "a", Role: "user", Text: "hello"})
	tbMust(t, err)
	m2, err := store.AppendMessage(state.ChatMessage{BotID: "a", Role: "assistant", Text: "world"})
	tbMust(t, err)
	rec1 := doGet("/api/bots/a/messages?limit=200", tok, "")
	tbLazyF(t, rec1.Code != http.StatusOK, "GET messages = %d body=%s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	etag1 := rec1.Header().Get("ETag")
	tbFailIf(t, !strings.HasPrefix(etag1, `"`) || !strings.HasSuffix(etag1, `"`) || len(etag1) < 10, "expected strong quoted ETag, got %q", etag1)
	tbGotEq(t, rec1.Header().Get("Cache-Control"), "no-cache", "Cache-Control = %q, want no-cache")
	for _, header := range []string{etag1, "W/" + etag1, `"other", ` + etag1, "*"} {
		rec304 := doGet("/api/bots/a/messages?limit=200", tok, header)
		tbFailIf(t, rec304.Code != http.StatusNotModified, "If-None-Match=%q -> status %d, want 304", header, rec304.Code)
		tbLazyF(t, rec304.Body.Len() != 0, "If-None-Match=%q -> expected empty body, got %d bytes", func() []any { return []any{header, rec304.Body.Len()} })
		if got := rec304.Header().Get("ETag"); got != etag1 {
			t.Fatalf("304 ETag = %q, want %q", got, etag1)
		}
	}
	recLimit1 := doGet("/api/bots/a/messages?limit=1", tok, etag1)
	tbFailIf(t, recLimit1.Code != http.StatusOK, "limit=1 with limit=200 ETag status = %d, want 200", recLimit1.Code)
	if etagLimit1 := recLimit1.Header().Get("ETag"); etagLimit1 == "" || etagLimit1 == etag1 {
		t.Fatalf("expected distinct ETag for limit=1, got %q (same as %q)", etagLimit1, etag1)
	}
	if _, ok, err := store.UpdateMessageTurnMeta(m2.ID, state.MessageTurnMeta{Tools: []string{"read_file"}, DurationMs: 250, CostUSD: 0.012, ContextTokens: 4096}); err != nil || !ok {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	}
	recUpdated := doGet("/api/bots/a/messages?limit=200", tok, etag1)
	tbFailIf(t, recUpdated.Code != http.StatusOK, "after UpdateMessageTurnMeta status = %d, want 200", recUpdated.Code)
	etag2 := recUpdated.Header().Get("ETag")
	tbFailIf(t, etag2 == "" || etag2 == etag1, "expected new ETag after metadata update, got %q (old %q)", etag2, etag1)
	m3, rec3 := tbVal(store.AppendMessage(state.ChatMessage{BotID: "a", Role: "user", Text: "follow-up"}))(t), doGet("/api/bots/a/messages?limit=200", tok, etag2)
	tbFailIf(t, rec3.Code != http.StatusOK, "after AppendMessage status = %d, want 200", rec3.Code)
	var payload struct {
		Messages []state.ChatMessage `json:"messages"`
	}
	tbMust(t, json.Unmarshal(rec3.Body.Bytes(), &payload))
	tbLazyF(t, len(payload.Messages) != 3 || payload.Messages[0].ID != m1.ID || payload.Messages[2].ID != m3.ID, "unexpected messages after append: %+v", func() []any { return []any{payload.Messages} })
	unauth := doGet("/api/bots/a/messages?limit=200", "", "*")
	tbFailIf(t, unauth.Code != http.StatusUnauthorized, "unauth status = %d, want 401", unauth.Code)
	tbLazyF(t, unauth.Header().Get("ETag") != "", "unauth leaked ETag %q", func() []any { return []any{unauth.Header().Get("ETag")} })
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "a"})
	privRec := doGet("/api/bots/priv/messages?limit=200", scopedTok, "*")
	tbFailIf(t, privRec.Code != http.StatusForbidden, "scoped private bot status = %d, want 403", privRec.Code)
	tbLazyF(t, privRec.Header().Get("ETag") != "", "private 403 leaked ETag %q", func() []any { return []any{privRec.Header().Get("ETag")} })
	wantHostID := h.HostID()
	tbFailNowIf(t, wantHostID == "", "expected non-empty hub.HostID()")
	metaRec := doGet("/api/meta", tok, "")
	tbFailIf(t, metaRec.Code != http.StatusOK, "GET /api/meta = %d", metaRec.Code)
	var meta protocol.ServerInfo
	tbMust(t, json.Unmarshal(metaRec.Body.Bytes(), &meta))
	tbFailIf(t, meta.HostID != wantHostID, "/api/meta hostId = %q, want %q", meta.HostID, wantHostID)
	botsRec := doGet("/api/bots", tok, "")
	tbFailIf(t, botsRec.Code != http.StatusOK, "GET /api/bots = %d", botsRec.Code)
	var botsResp struct {
		Server protocol.ServerInfo `json:"server"`
	}
	tbMust(t, json.Unmarshal(botsRec.Body.Bytes(), &botsResp))
	tbFailIf(t, botsResp.Server.HostID != wantHostID, "/api/bots server.hostId = %q, want %q", botsResp.Server.HostID, wantHostID)
}
