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
	wsA := filepath.Join(tmp, "workspaces", "a")
	wsPriv := filepath.Join(tmp, "workspaces", "priv")
	if err := os.MkdirAll(wsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsPriv, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots: []config.BotConfig{
			{ID: "a", Name: "Bot A", Workspace: wsA, Harness: "mock", Model: "m1"},
			{ID: "priv", Name: "Private Bot", Workspace: wsPriv, Harness: "mock", Model: "m1", PrivateSessions: true},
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

	doGet := func(target, authToken, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:3789"
		if authToken != "" {
			req.Header.Set("Authorization", "Bearer "+authToken)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	m1, err := store.AppendMessage(state.ChatMessage{
		BotID: "a",
		Role:  "user",
		Text:  "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := store.AppendMessage(state.ChatMessage{
		BotID: "a",
		Role:  "assistant",
		Text:  "world",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. First GET returns 200 with strong ETag and Cache-Control: no-cache.
	rec1 := doGet("/api/bots/a/messages?limit=200", tok, "")
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET messages = %d body=%s", rec1.Code, rec1.Body.String())
	}
	etag1 := rec1.Header().Get("ETag")
	if !strings.HasPrefix(etag1, `"`) || !strings.HasSuffix(etag1, `"`) || len(etag1) < 10 {
		t.Fatalf("expected strong quoted ETag, got %q", etag1)
	}
	if got := rec1.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}

	// 2. Conditional GET with exact ETag, weak ETag, multi-value header, and wildcard all return 304 with empty body.
	for _, header := range []string{etag1, "W/" + etag1, `"other", ` + etag1, "*"} {
		rec304 := doGet("/api/bots/a/messages?limit=200", tok, header)
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match=%q -> status %d, want 304", header, rec304.Code)
		}
		if rec304.Body.Len() != 0 {
			t.Fatalf("If-None-Match=%q -> expected empty body, got %d bytes", header, rec304.Body.Len())
		}
		if got := rec304.Header().Get("ETag"); got != etag1 {
			t.Fatalf("304 ETag = %q, want %q", got, etag1)
		}
	}

	// 3. Different limit produces a distinct ETag (cannot match limit=200 ETag).
	recLimit1 := doGet("/api/bots/a/messages?limit=1", tok, etag1)
	if recLimit1.Code != http.StatusOK {
		t.Fatalf("limit=1 with limit=200 ETag status = %d, want 200", recLimit1.Code)
	}
	if etagLimit1 := recLimit1.Header().Get("ETag"); etagLimit1 == "" || etagLimit1 == etag1 {
		t.Fatalf("expected distinct ETag for limit=1, got %q (same as %q)", etagLimit1, etag1)
	}

	// 4. Updating metadata on an existing message invalidates the ETag.
	if _, ok, err := store.UpdateMessageTurnMeta(m2.ID, state.MessageTurnMeta{
		Tools:         []string{"read_file"},
		DurationMs:    250,
		CostUSD:       0.012,
		ContextTokens: 4096,
	}); err != nil || !ok {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	}
	recUpdated := doGet("/api/bots/a/messages?limit=200", tok, etag1)
	if recUpdated.Code != http.StatusOK {
		t.Fatalf("after UpdateMessageTurnMeta status = %d, want 200", recUpdated.Code)
	}
	etag2 := recUpdated.Header().Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("expected new ETag after metadata update, got %q (old %q)", etag2, etag1)
	}

	// 5. Appending a new message invalidates ETag2 and returns the new message.
	m3, err := store.AppendMessage(state.ChatMessage{
		BotID: "a",
		Role:  "user",
		Text:  "follow-up",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec3 := doGet("/api/bots/a/messages?limit=200", tok, etag2)
	if rec3.Code != http.StatusOK {
		t.Fatalf("after AppendMessage status = %d, want 200", rec3.Code)
	}
	var payload struct {
		Messages []state.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Messages) != 3 || payload.Messages[0].ID != m1.ID || payload.Messages[2].ID != m3.ID {
		t.Fatalf("unexpected messages after append: %+v", payload.Messages)
	}

	// 6. Auth & scoped privacy checks run before ETag/304 (never return 304 or leak ETag).
	unauth := doGet("/api/bots/a/messages?limit=200", "", "*")
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauth.Code)
	}
	if unauth.Header().Get("ETag") != "" {
		t.Fatalf("unauth leaked ETag %q", unauth.Header().Get("ETag"))
	}

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "a"})
	privRec := doGet("/api/bots/priv/messages?limit=200", scopedTok, "*")
	if privRec.Code != http.StatusForbidden {
		t.Fatalf("scoped private bot status = %d, want 403", privRec.Code)
	}
	if privRec.Header().Get("ETag") != "" {
		t.Fatalf("private 403 leaked ETag %q", privRec.Header().Get("ETag"))
	}

	// 7. ServerInfo in /api/bots and /api/meta exposes stable hostId matching hub.HostID().
	wantHostID := h.HostID()
	if wantHostID == "" {
		t.Fatal("expected non-empty hub.HostID()")
	}
	metaRec := doGet("/api/meta", tok, "")
	if metaRec.Code != http.StatusOK {
		t.Fatalf("GET /api/meta = %d", metaRec.Code)
	}
	var meta protocol.ServerInfo
	if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.HostID != wantHostID {
		t.Fatalf("/api/meta hostId = %q, want %q", meta.HostID, wantHostID)
	}

	botsRec := doGet("/api/bots", tok, "")
	if botsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots = %d", botsRec.Code)
	}
	var botsResp struct {
		Server protocol.ServerInfo `json:"server"`
	}
	if err := json.Unmarshal(botsRec.Body.Bytes(), &botsResp); err != nil {
		t.Fatal(err)
	}
	if botsResp.Server.HostID != wantHostID {
		t.Fatalf("/api/bots server.hostId = %q, want %q", botsResp.Server.HostID, wantHostID)
	}
}
