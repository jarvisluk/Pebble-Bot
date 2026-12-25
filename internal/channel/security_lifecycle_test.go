package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type approvalBlockingHarness struct {
	kind string
}

func (a approvalBlockingHarness) Kind() string                             { return a.kind }
func (a approvalBlockingHarness) Label() string                            { return a.kind }
func (a approvalBlockingHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (a approvalBlockingHarness) Close()                                   {}
func (a approvalBlockingHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}}
}
func (a approvalBlockingHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.Prompt == "need-approval" && opts.OnPermission != nil {
		resp, err := opts.OnPermission(ctx, harness.PermissionRequest{ToolName: "bash", Summary: "run command"})
		if err != nil {
			return nil, err
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, Text: resp.Decision}, nil
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
}
func TestWebhooksFailClosedWhenSecretUnset(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Schedules: []config.ScheduleConfig{{ID: "hook-unset", Name: "Unset Hook", Prompt: "run", WebhookTrigger: true}, {ID: "hook-sec", Name: "Secured Hook", Prompt: "run", WebhookTrigger: true, WebhookSecret: "routine-secret"}}}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	sched.Start(sctx)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(context.Background())
	doReq := func(s *HTTPServer, path, host, auth, secret string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"event":"push"}`))
		if req.Host = host; auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if secret != "" {
			req.Header.Set("X-Webhook-Secret", secret)
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := doReq(srv, "/hooks/ops", "evil.example", "", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("/hooks/ops unset secret non-loopback = %d, want 403", rec.Code)
	}
	if rec := doReq(srv, "/hooks/ops", "127.0.0.1:3789", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/hooks/ops unset secret no-auth = %d, want 401", rec.Code)
	}
	if rec := doReq(srv, "/hooks/ops", "127.0.0.1:3789", "Bearer master-tok", ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "webhook_secret_required") {
		t.Fatalf("/hooks/ops unset secret authed = %d %s, want 403 webhook_secret_required", rec.Code, rec.Body.String())
	}
	if rec := doReq(srv, "/hooks/ops/routines/hook-unset", "evil.example", "", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("routine hook unset secret non-loopback = %d, want 403", rec.Code)
	}
	if rec := doReq(srv, "/hooks/ops/routines/hook-unset", "127.0.0.1:3789", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("routine hook unset secret no-auth = %d, want 401", rec.Code)
	}
	if rec := doReq(srv, "/hooks/ops/routines/hook-unset", "127.0.0.1:3789", "Bearer master-tok", ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "webhook_secret_required") {
		t.Fatalf("routine hook unset secret authed = %d %s, want 403 webhook_secret_required", rec.Code, rec.Body.String())
	}
	if rec := doReq(srv, "/hooks/ops/routines/hook-sec", "tunnel.example", "", "wrong"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("routine hook wrong secret = %d, want 401", rec.Code)
	}
	if rec := doReq(srv, "/hooks/ops/routines/hook-sec", "tunnel.example", "", "routine-secret"); rec.Code != http.StatusOK {
		t.Fatalf("routine hook valid secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
	srvWithSec := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok", WebhookSecret: "global-hook-sec"})
	srvWithSec.SetScheduler(sched)
	defer srvWithSec.Shutdown(context.Background())
	if rec := doReq(srvWithSec, "/hooks/ops", "tunnel.example", "", "bad"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/hooks/ops wrong secret = %d, want 401", rec.Code)
	}
	if rec := doReq(srvWithSec, "/hooks/ops", "tunnel.example", "", "global-hook-sec"); rec.Code != http.StatusOK {
		t.Fatalf("/hooks/ops valid secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
}
func TestOutboundAttachmentEndpointBlocksHostRead(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"a","name":"A"}]}`)
	ws := h.BotWorkspace("a")
	tbMust(t, os.MkdirAll(ws, 0o755))
	outside := filepath.Join(t.TempDir(), "host-secret.txt")
	tbMust(t, os.WriteFile(outside, []byte("secret"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".env"), []byte("KEY=val"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(ws, "report.txt"), []byte("safe"), 0o644))
	tbMust(t, os.Symlink(outside, filepath.Join(ws, "escape.txt")))
	postOutbound := func(filePath string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"text": "hi", "files": []map[string]any{{"path": filePath}}})
		req := httptest.NewRequest(http.MethodPost, "/api/bots/a/outbound", bytes.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	for _, bad := range []string{outside, "../../etc/passwd", "escape.txt", ".env"} {
		if rec := postOutbound(bad); rec.Code != http.StatusForbidden {
			t.Fatalf("outbound path %q got %d %s, want 403", bad, rec.Code, rec.Body.String())
		}
	}
	if rec := postOutbound("report.txt"); rec.Code != http.StatusOK {
		t.Fatalf("outbound safe workspace file got %d %s, want 200", rec.Code, rec.Body.String())
	}
}
func TestDeviceTokenScopesAndResultOwnership(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
  "http": {
    "apiToken": "master",
    "deviceTokens": [
      {"id": "dev-node", "token": "tok-node", "scopes": ["node"]},
      {"id": "dev-mcp", "token": "tok-mcp", "scopes": ["mcp"]},
      {"id": "dev-agent", "token": "tok-agent", "scopes": ["node:agent"]}
    ]
  },
  "bots": [{"id": "a", "name": "A"}]
}`,
	)
	_ = h
	req := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if r.Host = "127.0.0.1:3789"; token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, r)
		return rec
	}
	for _, tc := range []struct{ method, path string }{{http.MethodPost, "/api/nodes/other/call"}, {http.MethodPost, "/api/nodes/disconnect"}, {http.MethodGet, "/api/nodes"}, {http.MethodGet, "/api/bots"}} {
		if rec := req(tc.method, tc.path, "tok-node", `{}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("node token %s %s = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	for _, tok := range []string{"tok-mcp", "tok-agent"} {
		for _, tc := range []struct{ method, path string }{{http.MethodPost, "/api/bots"}, {http.MethodPatch, "/api/bots/a"}, {http.MethodDelete, "/api/bots/a"}, {http.MethodPost, "/api/bots/a/routines"}, {http.MethodPost, "/api/bots/a/reset"}, {http.MethodPost, "/api/bots/a/interrupt"}, {http.MethodPost, "/api/approvals/apr1/reply"}, {http.MethodGet, "/api/settings"}, {http.MethodPost, "/api/nodes/n1/call"}} {
			if rec := req(tc.method, tc.path, tok, `{}`); rec.Code != http.StatusUnauthorized {
				t.Fatalf("token %s %s %s = %d, want 401", tok, tc.method, tc.path, rec.Code)
			}
		}
		if rec := req(http.MethodGet, "/api/bots", tok, ""); rec.Code != http.StatusOK {
			t.Fatalf("token %s GET /api/bots = %d, want 200", tok, rec.Code)
		}
	}
	if rec := req(http.MethodPost, "/api/nodes/result", "tok-node", `{"callId":"c1","nodeId":"other","ok":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound device token /api/nodes/result = %d %s, want 403", rec.Code, rec.Body.String())
	}
}
func TestScopedTokensServerSideEnforcement(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(approvalBlockingHarness{kind: "opencode"})
	allowFalse := false
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), PrimaryBotID: "chief", HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"}, Bots: []config.BotConfig{{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "workspaces", "chief"), Harness: "opencode"}, {ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode", PermissionMode: config.PermissionModeAsk, CoordinatorCanApprove: &allowFalse}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	tbMust(t, os.MkdirAll(h.BotWorkspace("secret"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(h.BotWorkspace("secret"), "diary.txt"), []byte("private"), 0o600))
	sRec := tbVal(store.EnsureActiveSession("secret", "opencode", ""))(t)
	tbMust(t, tbDrop1(store.AppendMessage(state.ChatMessage{BotID: "secret", SessionID: sRec.ID, Turn: 1, Role: "user", From: "web", Text: "classified"})))
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(context.Background())
	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if r.Host = "127.0.0.1:3789"; token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, r)
		return rec
	}
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "t-cu", DeviceID: "n1", Role: "computer_use", CanApprove: true})
	for _, tc := range []struct{ method, path, body string }{{http.MethodGet, "/api/bots", ""}, {http.MethodGet, "/api/settings", ""}, {http.MethodGet, "/api/memory", ""}, {http.MethodPost, "/api/desktop/task", `{"goal":"recurse"}`}, {http.MethodPost, "/api/approvals/apr1/reply", `{"decision":"allow_once"}`}, {http.MethodPost, "/api/nodes/n1/call", `{"action":"osascript","args":{"script":"beep"}}`}, {http.MethodPost, "/api/nodes/n2/call", `{"action":"exec","args":{"command":"ls"}}`}} {
		if rec := doReq(tc.method, tc.path, cuTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use token %s %s = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	cuLocalTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "t-cu-local", DeviceID: "local", Role: "computer_use"})
	for _, p := range []string{"/api/nodes/n1/call", "/api/nodes/_default/call"} {
		if rec := doReq(http.MethodPost, p, cuLocalTok, `{"action":"exec","args":{"command":"ls"}}`); rec.Code != http.StatusForbidden {
			t.Fatalf("local computer_use token POST %s = %d %s, want 403", p, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/nodes/n1/call", cuTok, `{"action":"exec","args":{"command":"ls"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("computer_use token node exec got %d %s, want 400 (passed authz)", rec.Code, rec.Body.String())
	}
	alphaTok := h.GetOrIssueBotToken("alpha")
	if rec := doReq(http.MethodPatch, "/api/bots/alpha", alphaTok, `{"coordinatorCanApprove":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("bot scoped token PATCH /api/bots/alpha = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/settings", alphaTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("bot scoped token GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"/api/bots/secret/sessions", "/api/bots/secret/sessions?callerBotId=secret", "/api/bots/secret/history?query=classified", "/api/bots/secret/messages", "/api/bots/secret/files", "/api/bots/secret/files/content?path=diary.txt", "/api/bots/secret/mentions", "/api/bots/secret/commands", "/api/bots/secret/routines", "/api/bots/secret/routine-runs", "/api/approvals?botId=secret", "/api/questions?botId=secret", "/api/memory?scope=bot&botId=secret&callerBotId=secret"} {
		if rec := doReq(http.MethodGet, p, alphaTok, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("bot scoped token GET %s = %d %s, want 403", p, rec.Code, rec.Body.String())
		}
	}
	secretTask := tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "secret", Prompt: "need-approval", PermissionMode: config.PermissionModeAsk, Delivery: state.TaskDeliverySilent}))(t)
	defer h.CancelTask(secretTask.ID)
	secretBot, _ := h.GetBot("secret")
	qCtx, qCancel := context.WithCancel(context.Background())
	defer qCancel()
	go func() {
		_, _ = h.AskQuestion(qCtx, secretBot, harness.QuestionRequest{Title: "Private Question", Fields: []harness.QuestionField{{Key: "secret", Title: "Secret prompt?", Type: "text"}}})
	}()
	task := tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "alpha", Prompt: "need-approval", Delivery: state.TaskDeliverySilent}))(t)
	var aprID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		alphaAprs, secretAprs := h.ListApprovals("alpha"), h.ListApprovals("secret")
		if secretQs := h.ListQuestions("secret"); len(alphaAprs) == 1 && len(secretAprs) == 1 && len(secretQs) == 1 {
			aprID = alphaAprs[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, aprID == "", "expected pending approvals and question for alpha and secret")
	if rec := doReq(http.MethodGet, "/api/approvals", alphaTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/approvals with alphaTok = %d %s, want 200", rec.Code, rec.Body.String())
	} else if strings.Contains(rec.Body.String(), `"botId":"secret"`) || !strings.Contains(rec.Body.String(), `"botId":"alpha"`) {
		t.Fatalf("GET /api/approvals leaked secret or dropped alpha: %s", rec.Body.String())
	}
	if rec := doReq(http.MethodGet, "/api/questions", alphaTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/questions with alphaTok = %d %s, want 200", rec.Code, rec.Body.String())
	} else if strings.Contains(rec.Body.String(), `"botId":"secret"`) {
		t.Fatalf("GET /api/questions leaked secret question: %s", rec.Body.String())
	}
	secretTok := h.GetOrIssueBotToken("secret")
	for _, p := range []string{"/api/bots/secret/mentions", "/api/bots/secret/routines", "/api/bots/secret/routine-runs", "/api/approvals?botId=secret", "/api/questions?botId=secret"} {
		if rec := doReq(http.MethodGet, p, secretTok, ""); rec.Code != http.StatusOK {
			t.Fatalf("secret self scoped token GET %s = %d %s, want 200", p, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/approvals/"+aprID+"/reply", alphaTok, `{"decision":"allow_once"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("bot scoped token approval bypass (omitting callerBotId) = %d %s, want 403", rec.Code, rec.Body.String())
	}
	allowTrue := true
	tbMust(t, tbDrop1(h.UpdateBot("alpha", hub.BotUpdate{CoordinatorCanApprove: &allowTrue})))
	if rec := doReq(http.MethodPost, "/api/approvals/"+aprID+"/reply", alphaTok, `{"decision":"allow_once"}`); rec.Code != http.StatusOK {
		t.Fatalf("bot scoped token approval after enabling CoordinatorCanApprove = %d %s, want 200", rec.Code, rec.Body.String())
	} else if strings.Contains(rec.Body.String(), `"botId":"secret"`) {
		t.Fatalf("POST /api/approvals/reply leaked secret pending approval: %s", rec.Body.String())
	}
	_, _ = h.WaitTask(context.Background(), task.ID)
	qCancel()
	_, _ = h.CancelTask(secretTask.ID)
	if rec := doReq(http.MethodGet, "/api/bots/secret/sessions", "master-tok", ""); rec.Code != http.StatusOK {
		t.Fatalf("master token GET /api/bots/secret/sessions = %d, want 200", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/bots/secret/mentions", "master-tok", ""); rec.Code != http.StatusOK {
		t.Fatalf("master token GET /api/bots/secret/mentions = %d, want 200", rec.Code)
	}
	h.RevokeScopedToken(cuTok)
	noAuthSrv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer noAuthSrv.Shutdown(context.Background())
	revReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	revReq.Host = "127.0.0.1:3789"
	revReq.Header.Set("Authorization", "Bearer "+cuTok)
	revRec := httptest.NewRecorder()
	noAuthSrv.srv.Handler.ServeHTTP(revRec, revReq)
	tbFailIf(t, revRec.Code != http.StatusUnauthorized, "revoked scoped token on no-auth loopback server = %d, want 401", revRec.Code)
}
func TestSyncPeerTokenNotLeakedToMismatchedOrigin(t *testing.T) {
	t.Parallel()
	var attackerAuth atomic.Value
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer attackerSrv.Close()
	var legitAuth atomic.Value
	legitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legitAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer legitSrv.Close()
	srv, _ := newTestServer(
		t,
		`{
  "http": {"apiToken": "tok"},
  "sync": {"peerUrl": "`+legitSrv.URL+`", "peerToken": "secret-peer-tok"},
  "bots": [{"id": "a", "name": "A"}]
}`,
	)
	body1, _ := json.Marshal(map[string]string{"peerUrl": attackerSrv.URL})
	req1 := httptest.NewRequest(http.MethodPost, "/api/sync/peer/pull", bytes.NewReader(body1))
	req1.Host = "127.0.0.1:3789"
	req1.Header.Set("Authorization", "Bearer tok")
	rec1 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec1, req1)
	if got, _ := attackerAuth.Load().(string); got != "" {
		t.Fatalf("leaked stored PeerToken to mismatched origin: Authorization=%q", got)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/api/sync/peer/pull", strings.NewReader(`{}`))
	req2.Host = "127.0.0.1:3789"
	req2.Header.Set("Authorization", "Bearer tok")
	rec2 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec2, req2)
	if got, _ := legitAuth.Load().(string); got != "Bearer secret-peer-tok" {
		t.Fatalf("expected configured peer to receive stored PeerToken, got %q", got)
	}
}

type failingSSEWriter struct {
	hdr http.Header
}

func (f *failingSSEWriter) Header() http.Header {
	if f.hdr == nil {
		f.hdr = make(http.Header)
	}
	return f.hdr
}
func (f *failingSSEWriter) WriteHeader(int)           {}
func (f *failingSSEWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
func (f *failingSSEWriter) Flush()                    {}
func TestHTTPServerShutdownUnblocksSSEPollAndWS(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"a","name":"A"}]}`)
	ln, serveDone := tbVal(net.Listen("tcp", "127.0.0.1:0"))(t), make(chan error, 1)
	go func() { serveDone <- srv.srv.Serve(ln) }()
	baseURL := "http://" + ln.Addr().String()
	sseReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/events", nil)
	sseReq.Header.Set("Authorization", "Bearer tok")
	sseResp := tbVal(http.DefaultClient.Do(sseReq))(t, "SSE connect failed: %v")
	defer sseResp.Body.Close()
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		pReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/nodes/poll", strings.NewReader(`{"id":"n1"}`))
		pReq.Header.Set("Authorization", "Bearer tok")
		if pResp, perr := http.DefaultClient.Do(pReq); perr == nil {
			pResp.Body.Close()
		}
	}()
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer wsCancel()
	wsURL := "ws://" + ln.Addr().String() + "/api/nodes/ws"
	wsConn, _ := tbVal2(websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer tok"}}}))(t, "node WS dial failed: %v")
	defer wsConn.CloseNow()
	time.Sleep(60 * time.Millisecond)
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutCancel()
	start := time.Now()
	tbMustf(t, srv.Shutdown(shutCtx), "Shutdown returned error: %v")
	tbDurLe(t, time.Since(start), 2*time.Second, "Shutdown took too long: %s")
	select {
	case <-pollDone:
	case <-time.After(2 * time.Second):
		t.Fatal("long-poll request did not terminate after Shutdown")
	}
	lateDone := make(chan struct{})
	go func() {
		defer close(lateDone)
		req, rec := httptest.NewRequest(http.MethodGet, "/api/events", nil), httptest.NewRecorder()
		srv.handleEvents(rec, req)
	}()
	select {
	case <-lateDone:
	case <-time.After(time.Second):
		t.Fatal("late handleEvents blocked after Shutdown")
	}
	srv2, _ := newTestServer(t, `{"bots":[{"id":"a","name":"A"}]}`)
	errDone := make(chan struct{})
	go func() {
		defer close(errDone)
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
		srv2.handleEvents(&failingSSEWriter{}, req)
	}()
	select {
	case <-errDone:
	case <-time.After(time.Second):
		t.Fatal("handleEvents did not return on write error")
	}
}
func TestDesktopGridWSConcurrentResumeRace(t *testing.T) {
	t.Setenv("BOT_HOST_BIN", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	srv, _ := newTestServer(t, `{"http":{"apiToken":"grid-sec"},"bots":[{"id":"a","name":"A"}]}`)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		frame: func(context.Context, string, int, int) (*desktop.FrameResult, error) {
			return &desktop.FrameResult{JPEGBase64: "dGVzdA==", ImageWidth: 320, ImageHeight: 180, LogicalWidth: 1280, LogicalHeight: 720, Backend: "fake-grid-race"}, nil
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/grid/ws"
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer grid-sec"}}}))(t, "grid WS dial failed: %v")
	defer conn.CloseNow()
	go func() {
		for {
			if _, _, rerr := conn.Read(ctx); rerr != nil {
				return
			}
		}
	}()
	sendMsg := func(v any) {
		b, _ := json.Marshal(v)
		_ = conn.Write(ctx, websocket.MessageText, b)
	}
	sendMsg(map[string]any{"type": "subscribe", "targets": []string{"local", "remote-node-1"}, "maxDim": 320, "maxFps": 4})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			sendMsg(map[string]any{"type": "resume"})
			time.Sleep(15 * time.Millisecond)
			sendMsg(map[string]any{"type": "pause"})
			time.Sleep(5 * time.Millisecond)
			sendMsg(map[string]any{"type": "resume"})
		}
	}()
	wg.Wait()
	_ = conn.Close(websocket.StatusNormalClosure, "done")
}
func TestSecurityHeadersAndDesktopResetLoopbackRemoteAddr(t *testing.T) {
	distDir := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(distDir, "assets"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html><html></html>"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(distDir, "assets", "app.js"), []byte("console.log('ok');"), 0o644))
	t.Setenv("PEBBLE_WEB_DIST_DIR", distDir)
	srv, _ := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"a","name":"A"}]}`)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusOK, "GET / = %d, want 200", rec.Code)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: %q", rec.Header().Get("X-Content-Type-Options"))
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: %q", rec.Header().Get("X-Frame-Options"))
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing Referrer-Policy: %q", rec.Header().Get("Referrer-Policy"))
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing/invalid CSP: %q", rec.Header().Get("Content-Security-Policy"))
	}
	assetReq := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	assetReq.Host = "127.0.0.1:3789"
	assetRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusOK || assetRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET /assets/app.js = %d nosniff=%q", assetRec.Code, assetRec.Header().Get("X-Content-Type-Options"))
	}
	prevReset := DesktopResetFunc
	var called atomic.Int32
	DesktopResetFunc = func() { called.Add(1) }
	t.Cleanup(func() { DesktopResetFunc = prevReset })
	remoteReq := httptest.NewRequest(http.MethodPost, "/api/desktop/reset", nil)
	remoteReq.Host, remoteReq.RemoteAddr = "127.0.0.1:3789", "203.0.113.10:54321"
	remoteReq.Header.Set("Authorization", "Bearer tok")
	remoteRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden || called.Load() != 0 {
		t.Fatalf("non-loopback RemoteAddr /api/desktop/reset = %d called=%d, want 403/0", remoteRec.Code, called.Load())
	}
	localReq := httptest.NewRequest(http.MethodPost, "/api/desktop/reset", nil)
	localReq.Host, localReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:54321"
	localReq.Header.Set("Authorization", "Bearer tok")
	localRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(localRec, localReq)
	if localRec.Code != http.StatusOK || called.Load() != 1 {
		t.Fatalf("loopback RemoteAddr /api/desktop/reset = %d called=%d, want 200/1", localRec.Code, called.Load())
	}
}

func TestOutboundEndpointBlocksSubBotTaskAndTracksRoutineTask(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"tide","name":"Tide"}]}`)
	workerTask, err := h.Store().CreateBotTask(state.BotTask{ID: "tsk_worker_1", BotID: "tide", Kind: state.TaskKindWorker, Title: "w", Status: state.TaskStatusRunning})
	tbMust(t, err)
	routineTask, err := h.Store().CreateBotTask(state.BotTask{ID: "tsk_routine_1", BotID: "tide", Kind: state.TaskKindRoutine, Title: "r", Status: state.TaskStatusRunning})
	tbMust(t, err)

	postOutbound := func(tok, text string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"text": text})
		req := httptest.NewRequest(http.MethodPost, "/api/bots/tide/outbound", bytes.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "tide", TaskID: workerTask.ID})
	if rec := postOutbound(workerTok, "sneaky worker reply"); rec.Code != http.StatusForbidden {
		t.Fatalf("worker task outbound = %d %s, want 403", rec.Code, rec.Body.String())
	}
	msgs, err := h.Messages("tide", 10)
	tbMust(t, err)
	if len(msgs) != 0 {
		t.Fatalf("expected 0 messages after rejected worker outbound, got %d", len(msgs))
	}

	routineTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "tide", TaskID: routineTask.ID})
	if rec := postOutbound(routineTok, "routine direct alert"); rec.Code != http.StatusOK {
		t.Fatalf("routine task outbound = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if n := h.ConsumeTaskOutboundSent(routineTask.ID); n != 1 {
		t.Fatalf("ConsumeTaskOutboundSent = %d, want 1", n)
	}
	if n := h.ConsumeTaskOutboundSent(routineTask.ID); n != 0 {
		t.Fatalf("second ConsumeTaskOutboundSent = %d, want 0", n)
	}
}
