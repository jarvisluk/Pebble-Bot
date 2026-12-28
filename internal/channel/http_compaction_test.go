package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newCompactionTestServer(t *testing.T, apiToken string) (*HTTPServer, *hub.Hub, *state.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "claude"})
	alphaWS := filepath.Join(tmp, "alpha")
	betaWS := filepath.Join(tmp, "beta")
	if err := os.MkdirAll(alphaWS, 0o755); err != nil {
		t.Fatalf("mkdir alpha: %v", err)
	}
	if err := os.MkdirAll(betaWS, 0o755); err != nil {
		t.Fatalf("mkdir beta: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "pebble.db"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		DefaultHarness: "claude",
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: alphaWS, Harness: "claude", Model: "claude-sonnet-4-6"},
			{ID: "beta", Name: "Beta", Workspace: betaWS, Harness: "claude", Model: "claude-sonnet-4-6"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(h.Close)
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken})
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	return s, h, store, tmp
}

func seedBotMessages(t *testing.T, store *state.Store, botID string, texts ...string) state.SessionRecord {
	t.Helper()
	sess, err := store.EnsureActiveSession(botID, "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("EnsureActiveSession(%s): %v", botID, err)
	}
	for i, txt := range texts {
		role := "user"
		from := "user"
		if i%2 == 1 {
			role = "assistant"
			from = "bot:" + botID
		}
		if _, err := store.AppendMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: sess.ID,
			Turn:      i/2 + 1,
			Role:      role,
			From:      from,
			Text:      txt,
		}); err != nil {
			t.Fatalf("AppendMessage(%s, %d): %v", botID, i, err)
		}
	}
	return sess
}

func TestCompactionScopedTokenAuthMatrix(t *testing.T) {
	t.Parallel()
	alpha := authPrincipal{Kind: principalScoped, BotID: "alpha"}
	cu := authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_cu", DeviceID: "node:node-a", Role: "computer_use"}

	cases := []struct {
		name        string
		p           authPrincipal
		method      string
		path        string
		wantAllowed bool
	}{
		// Self-bot allowed routes
		{name: "self_checkpoint", p: alpha, method: http.MethodPost, path: "/api/bots/alpha/checkpoint", wantAllowed: true},
		{name: "self_context_status", p: alpha, method: http.MethodGet, path: "/api/bots/alpha/context-status", wantAllowed: true},
		{name: "self_compaction_blocks", p: alpha, method: http.MethodGet, path: "/api/bots/alpha/compaction-blocks", wantAllowed: true},
		{name: "self_context_receipts", p: alpha, method: http.MethodGet, path: "/api/bots/alpha/context-receipts", wantAllowed: true},
		{name: "self_expand_block", p: alpha, method: http.MethodPost, path: "/api/bots/alpha/compaction-blocks/cmp_0001/expand", wantAllowed: true},
		{name: "self_rotate", p: alpha, method: http.MethodPost, path: "/api/bots/alpha/rotate", wantAllowed: true},
		{name: "self_sessions", p: alpha, method: http.MethodGet, path: "/api/sessions", wantAllowed: true},

		// Cross-bot strictly denied
		{name: "cross_checkpoint", p: alpha, method: http.MethodPost, path: "/api/bots/beta/checkpoint", wantAllowed: false},
		{name: "cross_context_status", p: alpha, method: http.MethodGet, path: "/api/bots/beta/context-status", wantAllowed: false},
		{name: "cross_compaction_blocks", p: alpha, method: http.MethodGet, path: "/api/bots/beta/compaction-blocks", wantAllowed: false},
		{name: "cross_context_receipts", p: alpha, method: http.MethodGet, path: "/api/bots/beta/context-receipts", wantAllowed: false},
		{name: "cross_expand_block", p: alpha, method: http.MethodPost, path: "/api/bots/beta/compaction-blocks/cmp_0001/expand", wantAllowed: false},
		{name: "cross_rotate", p: alpha, method: http.MethodPost, path: "/api/bots/beta/rotate", wantAllowed: false},

		// computer_use strictly denied
		{name: "cu_checkpoint", p: cu, method: http.MethodPost, path: "/api/bots/alpha/checkpoint", wantAllowed: false},
		{name: "cu_context_status", p: cu, method: http.MethodGet, path: "/api/bots/alpha/context-status", wantAllowed: false},
		{name: "cu_compaction_blocks", p: cu, method: http.MethodGet, path: "/api/bots/alpha/compaction-blocks", wantAllowed: false},
		{name: "cu_context_receipts", p: cu, method: http.MethodGet, path: "/api/bots/alpha/context-receipts", wantAllowed: false},
		{name: "cu_expand_block", p: cu, method: http.MethodPost, path: "/api/bots/alpha/compaction-blocks/cmp_0001/expand", wantAllowed: false},
		{name: "cu_rotate", p: cu, method: http.MethodPost, path: "/api/bots/alpha/rotate", wantAllowed: false},
		{name: "cu_sessions", p: cu, method: http.MethodGet, path: "/api/sessions", wantAllowed: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopedTokenAllowsRequest(tc.p, tc.method, tc.path); got != tc.wantAllowed {
				t.Fatalf("scopedTokenAllowsRequest(%+v, %s, %s) = %v, want %v", tc.p, tc.method, tc.path, got, tc.wantAllowed)
			}
		})
	}

	// Verify MCP device token scope also permits the 4 new compaction routes.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/bots/alpha/checkpoint"},
		{http.MethodGet, "/api/bots/alpha/context-status"},
		{http.MethodGet, "/api/bots/alpha/compaction-blocks"},
		{http.MethodGet, "/api/bots/alpha/context-receipts"},
		{http.MethodGet, "/api/tasks/tsk_1/context-receipt"},
		{http.MethodPost, "/api/bots/alpha/compaction-blocks/cmp_0001/expand"},
	} {
		if !deviceTokenAllowsRequest([]string{"mcp"}, tc.method, tc.path) {
			t.Fatalf("deviceTokenAllowsRequest(mcp, %s, %s) = false, want true", tc.method, tc.path)
		}
	}
}

func TestCompactionEndpointsAdminAndScopedAuth(t *testing.T) {
	t.Parallel()
	const adminTok = "admin-compaction-secret"
	s, h, store, _ := newCompactionTestServer(t, adminTok)
	mux := s.srv.Handler

	seedBotMessages(t, store, "alpha", "Alpha first question", "Alpha detailed answer")
	seedBotMessages(t, store, "beta", "Beta first question", "Beta detailed answer")

	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_cu", DeviceID: "node:node-a", Role: "computer_use"})

	doReq := func(token, method, path, body string) *httptest.ResponseRecorder {
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Host = "127.0.0.1:3789"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	// 1. Admin auth: checkpoint beta, check context-status, list blocks, expand file + inline.
	rec := doReq(adminTok, http.MethodPost, "/api/bots/beta/checkpoint", `{"topic":"Beta milestone","summary":"Completed beta setup","keyFiles":["beta.go"],"openTasks":["test"],"timing":"now","defer":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin POST /checkpoint: got %d %s", rec.Code, rec.Body.String())
	}
	var betaCP hub.CheckpointSessionResult
	if err := json.Unmarshal(rec.Body.Bytes(), &betaCP); err != nil {
		t.Fatalf("unmarshal beta checkpoint: %v", err)
	}
	if betaCP.Block.ID == "" || !betaCP.Rotated || betaCP.Deferred {
		t.Fatalf("unexpected beta checkpoint result: %+v", betaCP)
	}

	rec = doReq(adminTok, http.MethodGet, "/api/bots/beta/context-status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /context-status: got %d %s", rec.Code, rec.Body.String())
	}
	var betaStatus hub.ContextStatusResult
	if err := json.Unmarshal(rec.Body.Bytes(), &betaStatus); err != nil {
		t.Fatalf("unmarshal beta status: %v", err)
	}
	if betaStatus.BotID != "beta" || len(betaStatus.ActiveBlocks) != 1 || betaStatus.ActiveBlocks[0].ID != betaCP.Block.ID {
		t.Fatalf("unexpected beta status: %+v", betaStatus)
	}

	rec = doReq(adminTok, http.MethodGet, "/api/bots/beta/compaction-blocks?activeOnly=true&limit=10", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /compaction-blocks: got %d %s", rec.Code, rec.Body.String())
	}
	var betaBlocks struct {
		Blocks []state.CompactionBlock `json:"blocks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &betaBlocks); err != nil {
		t.Fatalf("unmarshal beta blocks: %v", err)
	}
	if len(betaBlocks.Blocks) != 1 || betaBlocks.Blocks[0].ID != betaCP.Block.ID {
		t.Fatalf("unexpected beta blocks: %+v", betaBlocks)
	}

	rec = doReq(adminTok, http.MethodPost, "/api/bots/beta/compaction-blocks/"+betaCP.Block.ID+"/expand", `{"mode":"inline"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin POST /expand inline: got %d %s", rec.Code, rec.Body.String())
	}
	var betaExp hub.ExpandCompactedBlockResult
	if err := json.Unmarshal(rec.Body.Bytes(), &betaExp); err != nil {
		t.Fatalf("unmarshal beta expand: %v", err)
	}
	if betaExp.Mode != "inline" || betaExp.ReturnedMessages != 2 {
		t.Fatalf("unexpected beta expand result: %+v", betaExp)
	}

	// 2. Self-bot scoped token auth: all 4 endpoints + /rotate + /api/sessions for alpha.
	rec = doReq(alphaTok, http.MethodPost, "/api/bots/alpha/checkpoint", `{"topic":"Alpha milestone","summary":"Completed alpha setup","timing":"now","defer":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped POST /checkpoint: got %d %s", rec.Code, rec.Body.String())
	}
	var alphaCP hub.CheckpointSessionResult
	if err := json.Unmarshal(rec.Body.Bytes(), &alphaCP); err != nil {
		t.Fatalf("unmarshal alpha checkpoint: %v", err)
	}
	if alphaCP.Block.ID == "" || !alphaCP.Rotated {
		t.Fatalf("unexpected alpha checkpoint: %+v", alphaCP)
	}

	rec = doReq(alphaTok, http.MethodGet, "/api/bots/alpha/context-status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped GET /context-status: got %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(alphaTok, http.MethodGet, "/api/bots/alpha/compaction-blocks?activeOnly=true&limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped GET /compaction-blocks: got %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(alphaTok, http.MethodPost, "/api/bots/alpha/compaction-blocks/"+alphaCP.Block.ID+"/expand", `{"mode":"file"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped POST /expand file: got %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(alphaTok, http.MethodPost, "/api/bots/alpha/rotate", `{"handoffNote":"self rotate","defer":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped POST /rotate self: got %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(alphaTok, http.MethodGet, "/api/sessions", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped GET /api/sessions: got %d %s", rec.Code, rec.Body.String())
	}

	// 3. Cross-bot denial: alpha's scoped token calling beta's endpoints -> strictly 403.
	crossCalls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/bots/beta/checkpoint", `{"topic":"hijack","summary":"nope"}`},
		{http.MethodPost, "/api/bots/beta/rotate", `{"handoffNote":"hijack"}`},
		{http.MethodPost, "/api/bots/beta/compaction-blocks/" + betaCP.Block.ID + "/expand", `{"mode":"inline"}`},
		{http.MethodGet, "/api/bots/beta/context-status", ""},
		{http.MethodGet, "/api/bots/beta/compaction-blocks", ""},
	}
	for _, cc := range crossCalls {
		rec := doReq(alphaTok, cc.method, cc.path, cc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-bot %s %s: expected 403, got %d %s", cc.method, cc.path, rec.Code, rec.Body.String())
		}
	}

	// 4. computer_use scoped token denial -> strictly 403.
	cuCalls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/bots/alpha/checkpoint", `{"topic":"cu","summary":"nope"}`},
		{http.MethodGet, "/api/bots/alpha/context-status", ""},
		{http.MethodGet, "/api/bots/alpha/compaction-blocks", ""},
		{http.MethodPost, "/api/bots/alpha/compaction-blocks/" + alphaCP.Block.ID + "/expand", `{"mode":"inline"}`},
		{http.MethodPost, "/api/bots/alpha/rotate", `{"handoffNote":"cu"}`},
		{http.MethodGet, "/api/sessions", ""},
	}
	for _, cc := range cuCalls {
		rec := doReq(cuTok, cc.method, cc.path, cc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use %s %s: expected 403, got %d %s", cc.method, cc.path, rec.Code, rec.Body.String())
		}
	}

	// 5. Optional topic/summary + timing forwarding & validation/not-found status codes.
	if rec := doReq(adminTok, http.MethodPost, "/api/bots/alpha/checkpoint", `{bad-json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed json, got %d", rec.Code)
	}
	if rec := doReq(adminTok, http.MethodPost, "/api/bots/alpha/checkpoint", `{"timing":"on_cold"}`); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for optional topic/summary with timing=on_cold, got %d %s", rec.Code, rec.Body.String())
	} else {
		var optCP hub.CheckpointSessionResult
		if err := json.Unmarshal(rec.Body.Bytes(), &optCP); err != nil {
			t.Fatalf("unmarshal optional checkpoint: %v", err)
		}
		if optCP.Block.ID == "" || optCP.Block.Topic == "" || optCP.Block.Summary == "" || optCP.Rotated {
			t.Fatalf("expected on_cold checkpoint with synthesized topic/summary and no immediate rotation, got %+v", optCP)
		}
	}
	if rec := doReq(adminTok, http.MethodGet, "/api/bots/alpha/compaction-blocks?activeOnly=notabool", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid activeOnly, got %d", rec.Code)
	}
	if rec := doReq(adminTok, http.MethodGet, "/api/bots/alpha/compaction-blocks?limit=-5", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative limit, got %d", rec.Code)
	}
	if rec := doReq(adminTok, http.MethodGet, "/api/bots/nonexistent/context-status", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown bot context-status, got %d", rec.Code)
	}
	if rec := doReq(adminTok, http.MethodPost, "/api/bots/alpha/compaction-blocks/cmp_does_not_exist/expand", `{"mode":"inline"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown block expand, got %d", rec.Code)
	}
	if rec := doReq(adminTok, http.MethodPost, "/api/bots/alpha/compaction-blocks/"+alphaCP.Block.ID+"/expand", `{"mode":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid expand mode, got %d", rec.Code)
	}
}

func TestCompactionExpandBlockIDPathTraversalRejected(t *testing.T) {
	t.Parallel()
	const adminTok = "admin-traversal-secret"
	s, h, _, _ := newCompactionTestServer(t, adminTok)
	mux := s.srv.Handler
	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})

	badSingleSegmentIDs := []string{
		"..secret",
		"cmp..1",
		"foo.bar",
		"..%5Cetc",
		"bad%20id",
	}
	for _, tok := range []string{adminTok, alphaTok} {
		for _, badID := range badSingleSegmentIDs {
			r := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/compaction-blocks/"+badID+"/expand", bytes.NewBufferString(`{"mode":"file"}`))
			r.Host = "127.0.0.1:3789"
			r.Header.Set("Authorization", "Bearer "+tok)
			r.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, r)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for path-traversal/invalid blockId %q, got %d %s", badID, rec.Code, rec.Body.String())
			}
		}
	}

	// Direct handler invocation with slash-based path traversal must also return 400.
	for _, slashID := range []string{"../secret", "../../etc/passwd", "a/b", `..\secret`} {
		r := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/compaction-blocks/placeholder/expand", bytes.NewBufferString(`{"mode":"file"}`))
		r.SetPathValue("id", "alpha")
		r.SetPathValue("blockId", slashID)
		rec := httptest.NewRecorder()
		s.handleExpandCompactedBlock(rec, r)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("direct handler expected 400 for blockId %q, got %d %s", slashID, rec.Code, rec.Body.String())
		}
	}
}

func TestCompactionEndToEndPebbleAPIClient(t *testing.T) {
	t.Parallel()
	const adminTok = "admin-e2e-secret"
	s, h, store, _ := newCompactionTestServer(t, adminTok)
	ts := httptest.NewServer(s.srv.Handler)
	t.Cleanup(ts.Close)

	msg1Text := "Please inspect internal/channel/http_compaction.go\nline two of prompt"
	msg2Text := strings.Repeat("VERBATIM_PAYLOAD_", 12)
	seedBotMessages(t, store, "alpha", msg1Text, msg2Text)
	seedBotMessages(t, store, "beta", "Beta private work", "Beta response")

	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	client := pebbleapi.NewClient(pebbleapi.Options{
		HubURL: ts.URL,
		Token:  alphaTok,
		BotID:  "alpha",
	})

	ctx := context.Background()

	// 1. CheckpointSession (timing=now, defer=false -> immediate rollover + compaction block created)
	deferFalse := false
	cpRaw, err := client.CheckpointSession(ctx, pebbleapi.CheckpointSessionRequest{
		Topic:     "Wave 2b E2E",
		Summary:   "Verified HTTP compaction routes and scoped token auth.",
		KeyFiles:  []string{"internal/channel/http_compaction.go", "internal/channel/auth.go"},
		OpenTasks: []string{"Run make check-arch and make check-i18n"},
		Timing:    "now",
		Defer:     &deferFalse,
	})
	if err != nil {
		t.Fatalf("client.CheckpointSession: %v", err)
	}
	var cpRes hub.CheckpointSessionResult
	if err := json.Unmarshal(cpRaw, &cpRes); err != nil {
		t.Fatalf("unmarshal CheckpointSessionResult: %v (raw=%s)", err, string(cpRaw))
	}
	if cpRes.Block.ID == "" || !cpRes.Rotated || cpRes.Deferred {
		t.Fatalf("unexpected CheckpointSessionResult: %+v", cpRes)
	}
	if cpRes.Block.Topic != "Wave 2b E2E" || cpRes.Block.MsgCount != 2 {
		t.Fatalf("unexpected block metadata: %+v", cpRes.Block)
	}

	// 2. ContextStatus
	statusRaw, err := client.ContextStatus(ctx, "")
	if err != nil {
		t.Fatalf("client.ContextStatus: %v", err)
	}
	var statusRes hub.ContextStatusResult
	if err := json.Unmarshal(statusRaw, &statusRes); err != nil {
		t.Fatalf("unmarshal ContextStatusResult: %v (raw=%s)", err, string(statusRaw))
	}
	if statusRes.BotID != "alpha" || len(statusRes.ActiveBlocks) != 1 || statusRes.ActiveBlocks[0].ID != cpRes.Block.ID {
		t.Fatalf("unexpected ContextStatusResult: %+v", statusRes)
	}

	// 3. ListCompactionBlocks
	listRaw, err := client.ListCompactionBlocks(ctx, "", true, 10)
	if err != nil {
		t.Fatalf("client.ListCompactionBlocks: %v", err)
	}
	var listRes struct {
		Blocks []state.CompactionBlock `json:"blocks"`
	}
	if err := json.Unmarshal(listRaw, &listRes); err != nil {
		t.Fatalf("unmarshal ListCompactionBlocks: %v (raw=%s)", err, string(listRaw))
	}
	if len(listRes.Blocks) != 1 || listRes.Blocks[0].ID != cpRes.Block.ID {
		t.Fatalf("unexpected ListCompactionBlocks: %+v", listRes)
	}

	// 4. ExpandCompactedBlock in mode="file"
	fileRaw, err := client.ExpandCompactedBlock(ctx, pebbleapi.ExpandCompactedBlockRequest{
		BlockID: cpRes.Block.ID,
		Mode:    "file",
	})
	if err != nil {
		t.Fatalf("client.ExpandCompactedBlock(file): %v", err)
	}
	var fileRes hub.ExpandCompactedBlockResult
	if err := json.Unmarshal(fileRaw, &fileRes); err != nil {
		t.Fatalf("unmarshal ExpandCompactedBlockResult(file): %v (raw=%s)", err, string(fileRaw))
	}
	if fileRes.Mode != "file" || fileRes.FilePath == "" || fileRes.TotalMessages != 2 || fileRes.ReturnedMessages != 2 || len(fileRes.LineIndex) != 2 {
		t.Fatalf("unexpected file expand result: %+v", fileRes)
	}
	contentBytes, err := os.ReadFile(fileRes.FilePath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", fileRes.FilePath, err)
	}
	content := string(contentBytes)
	if !strings.Contains(content, msg1Text) || !strings.Contains(content, msg2Text) {
		t.Fatalf("expanded file missing verbatim messages:\n%s", content)
	}

	// 5. ExpandCompactedBlock in mode="inline" with maxChars cap
	inlineRaw, err := client.ExpandCompactedBlock(ctx, pebbleapi.ExpandCompactedBlockRequest{
		BlockID:  cpRes.Block.ID,
		Mode:     "inline",
		MaxChars: 80,
	})
	if err != nil {
		t.Fatalf("client.ExpandCompactedBlock(inline): %v", err)
	}
	var inlineRes hub.ExpandCompactedBlockResult
	if err := json.Unmarshal(inlineRaw, &inlineRes); err != nil {
		t.Fatalf("unmarshal ExpandCompactedBlockResult(inline): %v (raw=%s)", err, string(inlineRaw))
	}
	if inlineRes.Mode != "inline" || inlineRes.TotalMessages != 2 || len(inlineRes.Messages) != 1 || !inlineRes.Truncated {
		t.Fatalf("unexpected inline expand result: %+v", inlineRes)
	}
	if inlineRes.Messages[0].Text != msg1Text {
		t.Fatalf("unexpected first inline message text: %q", inlineRes.Messages[0].Text)
	}

	// 6. Cross-bot calls via pebbleapi.Client must fail with HTTP 403.
	var httpErr *pebbleapi.HTTPStatusError
	if _, err := client.CheckpointSession(ctx, pebbleapi.CheckpointSessionRequest{
		BotID:   "beta",
		Topic:   "cross",
		Summary: "denied",
	}); err == nil || !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for cross-bot CheckpointSession, got %v", err)
	}
	httpErr = nil
	if _, err := client.ContextStatus(ctx, "beta"); err == nil || !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for cross-bot ContextStatus, got %v", err)
	}
}

func TestCompactionContextReceiptsPrivateBotACL(t *testing.T) {
	t.Parallel()
	const adminTok = "admin-receipts-acl-secret"
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "claude"})
	secretWS := filepath.Join(tmp, "secret")
	otherWS := filepath.Join(tmp, "other")
	if err := os.MkdirAll(secretWS, 0o755); err != nil {
		t.Fatalf("mkdir secret: %v", err)
	}
	if err := os.MkdirAll(otherWS, 0o755); err != nil {
		t.Fatalf("mkdir other: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "pebble.db"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		DefaultHarness: "claude",
		Bots: []config.BotConfig{
			{ID: "secret", Name: "Secret", Workspace: secretWS, Harness: "claude", Model: "claude-sonnet-4-6", PrivateSessions: true},
			{ID: "other", Name: "Other", Workspace: otherWS, Harness: "claude", Model: "claude-sonnet-4-6"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(h.Close)
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminTok})
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	sess, err := store.EnsureActiveSession("secret", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	if err := store.InsertContextReceipt(state.ContextReceipt{
		OwnerKind:   "session",
		OwnerID:     sess.ID,
		BotID:       "secret",
		SessionID:   sess.ID,
		Turn:        1,
		Harness:     "claude",
		ReceiptJSON: "{}",
	}); err != nil {
		t.Fatalf("InsertContextReceipt: %v", err)
	}

	doGet := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Authorization", "Bearer "+adminTok)
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, r)
		return rec
	}

	// Cross-bot callerBotId on PrivateSessions=true bot -> 403.
	if rec := doGet("/api/bots/secret/context-receipts?callerBotId=other"); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-bot callerBotId, got %d %s", rec.Code, rec.Body.String())
	}

	// Self callerBotId -> 200 with 1 receipt.
	rec := doGet("/api/bots/secret/context-receipts?callerBotId=secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for self callerBotId, got %d %s", rec.Code, rec.Body.String())
	}
	var selfResp struct {
		Receipts []state.ContextReceipt `json:"receipts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &selfResp); err != nil {
		t.Fatalf("unmarshal self receipts: %v", err)
	}
	if len(selfResp.Receipts) != 1 {
		t.Fatalf("expected 1 receipt for self callerBotId, got %d", len(selfResp.Receipts))
	}

	// Admin (no callerBotId) -> 200 with 1 receipt.
	rec = doGet("/api/bots/secret/context-receipts")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin (no callerBotId), got %d %s", rec.Code, rec.Body.String())
	}
	var adminResp struct {
		Receipts []state.ContextReceipt `json:"receipts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &adminResp); err != nil {
		t.Fatalf("unmarshal admin receipts: %v", err)
	}
	if len(adminResp.Receipts) != 1 {
		t.Fatalf("expected 1 receipt for admin, got %d", len(adminResp.Receipts))
	}
}
