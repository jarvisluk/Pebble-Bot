package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTelegramP0TestEnv(t *testing.T, bots []config.BotConfig, nodeID string, peers []config.SyncPeerConfig) (*hub.Hub, *HTTPServer, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	autoSync := len(peers) > 0
	cfg := &config.HubConfig{
		Bots: bots,
		Node: &config.NodeConfig{ID: nodeID},
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     0,
			APIToken: "admin-tok",
			DeviceTokens: []config.DeviceTokenConfig{
				{ID: "dt_restricted", Token: "dev-restricted-tok", Scopes: []string{"mcp"}},
			},
		},
		Sync: &config.SyncConfig{
			AutoSync: &autoSync,
			Peers:    peers,
		},
	}
	h := hub.NewWithOptions(cfg, st, nil, nil, hub.HubOptions{SkipStartupSettlement: true, DisableAutoRecovery: true})
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.presenceSyncDebounceOverride = 5 * time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return h, srv, "admin-tok"
}

func doAuthReq(t *testing.T, srv *HTTPServer, method, target, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Host = "127.0.0.1:3789"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	return rec
}

func TestTelegramP0PaginationReadSyncAndGlobalSearchHTTP(t *testing.T) {
	t.Parallel()
	h, srv, tok := newTelegramP0TestEnv(t, []config.BotConfig{
		{ID: "alpha", Name: "Alpha"},
		{ID: "beta", Name: "Beta"},
		{ID: "secretbot", Name: "Secret", PrivateSessions: true},
	}, "host-http", nil)

	base := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	alphaIDs := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		saved, err := h.Store().AppendMessage(state.ChatMessage{
			BotID:     "alpha",
			SessionID: "ses_a",
			Role:      "assistant",
			Text:      fmt.Sprintf("alpha deploy step %02d", i),
			CreatedAt: base.Add(time.Duration(i) * time.Second).Format(state.FixedWidthUTCFormat),
		})
		if err != nil {
			t.Fatalf("AppendMessage alpha %d: %v", i, err)
		}
		alphaIDs = append(alphaIDs, saved.ID)
	}
	// Internal message on alpha (must never leak in pagination or search).
	_, _ = h.Store().AppendMessage(state.ChatMessage{
		BotID: "alpha", SessionID: "ses_a", Role: "internal",
		Text:      "alpha deploy internal secret token",
		CreatedAt: base.Add(70 * time.Second).Format(state.FixedWidthUTCFormat),
	})
	// Visible message on beta, private bot, and an orphaned/deleted bot.
	_, _ = h.Store().AppendMessage(state.ChatMessage{
		BotID: "beta", SessionID: "ses_b", Role: "assistant",
		Text:      "beta deploy checklist",
		CreatedAt: base.Add(80 * time.Second).Format(state.FixedWidthUTCFormat),
	})
	_, _ = h.Store().AppendMessage(state.ChatMessage{
		BotID: "secretbot", SessionID: "ses_s", Role: "assistant",
		Text:      "secretbot deploy private",
		CreatedAt: base.Add(90 * time.Second).Format(state.FixedWidthUTCFormat),
	})
	_, _ = h.Store().AppendMessage(state.ChatMessage{
		BotID: "deleted_ghost", SessionID: "ses_d", Role: "assistant",
		Text:      "ghost deploy residual",
		CreatedAt: base.Add(95 * time.Second).Format(state.FixedWidthUTCFormat),
	})

	// 1. Default latest messages + ETag 304 + hasMoreBefore + afterId delta compatibility.
	rec := doAuthReq(t, srv, http.MethodGet, "/api/bots/alpha/messages?limit=20", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET messages latest status=%d body=%s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag on default latest messages response")
	}
	var latestResp struct {
		Messages      []state.ChatMessage `json:"messages"`
		HasMoreBefore bool                `json:"hasMoreBefore"`
		HasMoreAfter  bool                `json:"hasMoreAfter"`
		OldestID      string              `json:"oldestId"`
		NewestID      string              `json:"newestId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &latestResp); err != nil {
		t.Fatalf("decode latest: %v", err)
	}
	if len(latestResp.Messages) != 20 || !latestResp.HasMoreBefore || latestResp.HasMoreAfter || latestResp.OldestID != alphaIDs[40] || latestResp.NewestID != alphaIDs[59] {
		t.Fatalf("unexpected latest response: len=%d before=%v after=%v oldest=%s newest=%s", len(latestResp.Messages), latestResp.HasMoreBefore, latestResp.HasMoreAfter, latestResp.OldestID, latestResp.NewestID)
	}
	// Conditional 304 still works.
	req304 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/messages?limit=20", nil)
	req304.Host = "127.0.0.1:3789"
	req304.Header.Set("Authorization", "Bearer "+tok)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}

	// 2. Cursor pagination: beforeId, direction=after, aroundId, missing anchor.
	recBefore := doAuthReq(t, srv, http.MethodGet, "/api/bots/alpha/messages?beforeId="+alphaIDs[40]+"&limit=15", tok, nil)
	if recBefore.Code != http.StatusOK {
		t.Fatalf("GET beforeId status=%d body=%s", recBefore.Code, recBefore.Body.String())
	}
	var pageBefore state.MessagePageResult
	if err := json.Unmarshal(recBefore.Body.Bytes(), &pageBefore); err != nil {
		t.Fatalf("decode beforeId: %v", err)
	}
	if len(pageBefore.Messages) != 15 || !pageBefore.HasMoreBefore || !pageBefore.HasMoreAfter || pageBefore.OldestID != alphaIDs[25] || pageBefore.NewestID != alphaIDs[39] {
		t.Fatalf("unexpected beforeId page: %+v", pageBefore)
	}

	recAfter := doAuthReq(t, srv, http.MethodGet, "/api/bots/alpha/messages?afterId="+alphaIDs[24]+"&direction=after&limit=10", tok, nil)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("GET afterId status=%d body=%s", recAfter.Code, recAfter.Body.String())
	}
	var pageAfter state.MessagePageResult
	if err := json.Unmarshal(recAfter.Body.Bytes(), &pageAfter); err != nil {
		t.Fatalf("decode afterId: %v", err)
	}
	if len(pageAfter.Messages) != 10 || !pageAfter.HasMoreBefore || !pageAfter.HasMoreAfter || pageAfter.OldestID != alphaIDs[25] || pageAfter.NewestID != alphaIDs[34] {
		t.Fatalf("unexpected afterId page: %+v", pageAfter)
	}

	recAround := doAuthReq(t, srv, http.MethodGet, "/api/bots/alpha/messages?aroundId="+alphaIDs[30]+"&before=5&after=5", tok, nil)
	if recAround.Code != http.StatusOK {
		t.Fatalf("GET aroundId status=%d body=%s", recAround.Code, recAround.Body.String())
	}
	var pageAround state.MessagePageResult
	if err := json.Unmarshal(recAround.Body.Bytes(), &pageAround); err != nil {
		t.Fatalf("decode aroundId: %v", err)
	}
	if pageAround.AnchorFound == nil || !*pageAround.AnchorFound || len(pageAround.Messages) != 11 || pageAround.Messages[5].ID != alphaIDs[30] {
		t.Fatalf("unexpected aroundId page: %+v", pageAround)
	}

	recMissing := doAuthReq(t, srv, http.MethodGet, "/api/bots/alpha/messages?aroundId=msg_nonexistent", tok, nil)
	if recMissing.Code != http.StatusOK {
		t.Fatalf("GET missing aroundId status=%d body=%s", recMissing.Code, recMissing.Body.String())
	}
	var pageMissing state.MessagePageResult
	_ = json.Unmarshal(recMissing.Body.Bytes(), &pageMissing)
	if pageMissing.AnchorFound == nil || *pageMissing.AnchorFound || len(pageMissing.Messages) != 0 {
		t.Fatalf("expected anchorFound=false for missing anchor, got %+v", pageMissing)
	}

	// 3. PUT /api/bots/{id}/read -> GET /api/bots & GET /api/bootstrap reflect updated read cursor.
	recRead := doAuthReq(t, srv, http.MethodPut, "/api/bots/alpha/read", tok, map[string]any{
		"lastReadMsgId": alphaIDs[57],
	})
	if recRead.Code != http.StatusOK {
		t.Fatalf("PUT read status=%d body=%s", recRead.Code, recRead.Body.String())
	}
	var readPayload hub.BotReadPayload
	if err := json.Unmarshal(recRead.Body.Bytes(), &readPayload); err != nil {
		t.Fatalf("decode read payload: %v", err)
	}
	if readPayload.UnreadCount != 2 || readPayload.FirstUnreadMsgID != alphaIDs[58] || readPayload.LastReadMsgID != alphaIDs[57] {
		t.Fatalf("unexpected read payload: %+v", readPayload)
	}

	recBots := doAuthReq(t, srv, http.MethodGet, "/api/bots", tok, nil)
	if recBots.Code != http.StatusOK {
		t.Fatalf("GET /api/bots status=%d", recBots.Code)
	}
	var botsResp struct {
		Bots   []hub.BotStatus     `json:"bots"`
		Server protocol.ServerInfo `json:"server"`
	}
	if err := json.Unmarshal(recBots.Body.Bytes(), &botsResp); err != nil {
		t.Fatalf("decode /api/bots: %v", err)
	}
	if !protocol.HasCapability(botsResp.Server.Capabilities, protocol.CapChatMessagePagination) ||
		!protocol.HasCapability(botsResp.Server.Capabilities, protocol.CapChatReadSync) ||
		!protocol.HasCapability(botsResp.Server.Capabilities, protocol.CapChatGlobalSearch) {
		t.Fatalf("missing new chat capabilities in /api/bots server info: %v", botsResp.Server.Capabilities)
	}
	var alphaSt *hub.BotStatus
	for i := range botsResp.Bots {
		if botsResp.Bots[i].ID == "alpha" {
			alphaSt = &botsResp.Bots[i]
		}
	}
	if alphaSt == nil || alphaSt.UnreadCount != 2 || alphaSt.FirstUnreadMsgID != alphaIDs[58] || alphaSt.LastReadMsgID != alphaIDs[57] {
		t.Fatalf("unexpected alpha BotStatus: %+v", alphaSt)
	}

	// Empty body PUT /api/bots/alpha/read marks up to latest visible message (0 unread).
	recReadAll := doAuthReq(t, srv, http.MethodPut, "/api/bots/alpha/read", tok, nil)
	if recReadAll.Code != http.StatusOK {
		t.Fatalf("PUT read empty body status=%d body=%s", recReadAll.Code, recReadAll.Body.String())
	}
	var readAllPayload hub.BotReadPayload
	_ = json.Unmarshal(recReadAll.Body.Bytes(), &readAllPayload)
	if readAllPayload.UnreadCount != 0 || readAllPayload.LastReadMsgID != alphaIDs[59] {
		t.Fatalf("expected 0 unread after empty PUT read, got %+v", readAllPayload)
	}

	// 4. GET /api/search/messages: excludes deleted bots, internal messages, and private bots for restricted tokens.
	recBad := doAuthReq(t, srv, http.MethodGet, "/api/search/messages?q=", tok, nil)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty q, got %d", recBad.Code)
	}

	recSearchAdmin := doAuthReq(t, srv, http.MethodGet, "/api/search/messages?q=deploy&limit=5", tok, nil)
	if recSearchAdmin.Code != http.StatusOK {
		t.Fatalf("GET search admin status=%d body=%s", recSearchAdmin.Code, recSearchAdmin.Body.String())
	}
	var searchAdmin state.HistorySearchResult
	if err := json.Unmarshal(recSearchAdmin.Body.Bytes(), &searchAdmin); err != nil {
		t.Fatalf("decode search admin: %v", err)
	}
	if !searchAdmin.HasMore || searchAdmin.NextBefore == "" || len(searchAdmin.Hits) != 5 {
		t.Fatalf("unexpected admin search result: total=%d returned=%d hasMore=%v nextBefore=%q", searchAdmin.Total, searchAdmin.Returned, searchAdmin.HasMore, searchAdmin.NextBefore)
	}
	for _, hit := range searchAdmin.Hits {
		if hit.Role == "internal" {
			t.Fatalf("internal message leaked into /api/search/messages: %+v", hit)
		}
		if hit.BotID == "deleted_ghost" {
			t.Fatalf("deleted/inactive bot leaked into /api/search/messages: %+v", hit)
		}
	}

	// Restricted device token must NOT see secretbot messages.
	recSearchRestricted := doAuthReq(t, srv, http.MethodGet, "/api/search/messages?q=deploy&limit=10", "dev-restricted-tok", nil)
	if recSearchRestricted.Code != http.StatusOK {
		t.Fatalf("GET search restricted status=%d body=%s", recSearchRestricted.Code, recSearchRestricted.Body.String())
	}
	var searchRestricted state.HistorySearchResult
	_ = json.Unmarshal(recSearchRestricted.Body.Bytes(), &searchRestricted)
	for _, hit := range searchRestricted.Hits {
		if hit.BotID == "secretbot" || hit.BotID == "deleted_ghost" || hit.Role == "internal" {
			t.Fatalf("restricted token saw forbidden hit: %+v", hit)
		}
	}
	// Restricted device token explicitly querying secretbot gets 403.
	recSecretForbid := doAuthReq(t, srv, http.MethodGet, "/api/search/messages?q=deploy&botId=secretbot", "dev-restricted-tok", nil)
	if recSecretForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for restricted token searching private bot, got %d", recSecretForbid.Code)
	}
}

func TestTelegramP0PresenceSSEDisconnectAndPeerRelay(t *testing.T) {
	t.Parallel()

	// Peer B receives forwarded presence updates from Peer A.
	hubB, srvB, tokB := newTelegramP0TestEnv(t, []config.BotConfig{{ID: "alpha", Name: "Alpha"}}, "host-b", nil)
	tsB := httptest.NewServer(srvB.srv.Handler)
	defer tsB.Close()

	hubA, srvA, tokA := newTelegramP0TestEnv(t, []config.BotConfig{{ID: "alpha", Name: "Alpha"}}, "host-a", []config.SyncPeerConfig{
		{ID: "peer-b", URL: tsB.URL, Token: tokB},
	})
	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()

	// Open SSE stream on Peer A with clientId=web-tab-1.
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, tsA.URL+"/api/events?clientId=web-tab-1", nil)
	if err != nil {
		t.Fatalf("new SSE req: %v", err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+tokA)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	reader := bufio.NewReader(sseResp.Body)
	// Wait for the initial ready frame so handleEvents has registered clientId tracking.
	readyLine, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(readyLine, ": epoch=") {
		cancelSSE()
		_ = sseResp.Body.Close()
		t.Fatalf("expected SSE ready frame (: epoch=...), got %q err=%v", readyLine, err)
	}

	// Report focused presence on Peer A via PUT /api/presence.
	rec := doAuthReq(t, srvA, http.MethodPut, "/api/presence", tokA, map[string]any{
		"clientId":    "web-tab-1",
		"deviceId":    "mac-web",
		"platform":    "web",
		"activeBotId": "alpha",
		"focused":     true,
	})
	if rec.Code != http.StatusOK {
		cancelSSE()
		_ = sseResp.Body.Close()
		t.Fatalf("PUT /api/presence status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Poll Peer B (bounded 2s wait) until cross-host presence arrives.
	waitCond(t, 2*time.Second, "peer B to receive forwarded presence", func() bool {
		focused, devs := hubB.ActivePresenceForBot("alpha")
		_, hasDev := devs["mac-web"]
		return focused && hasDev
	})

	// Close SSE connection on Peer A -> presence should be removed immediately on A and propagated to B.
	cancelSSE()
	_ = sseResp.Body.Close()

	waitCond(t, 2*time.Second, "hub A local presence removed on SSE disconnect", func() bool {
		focused, _ := hubA.ActivePresenceForBot("alpha")
		return !focused
	})
	waitCond(t, 2*time.Second, "peer B remote presence cleared after SSE disconnect", func() bool {
		focused, _ := hubB.ActivePresenceForBot("alpha")
		return !focused
	})
}

func waitCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if cond() {
				return
			}
		case <-deadline.C:
			if cond() {
				return
			}
			t.Fatalf("timed out after %s waiting for %s", timeout, desc)
		}
	}
}
