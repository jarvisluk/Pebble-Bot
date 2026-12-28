package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuard(t *testing.T) {
	t.Parallel()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	cases := []struct {
		name                             string
		cfg                              config.HTTPConfig
		method, path, host, origin, auth string
		want                             int
	}{{"same-origin ok", config.HTTPConfig{Host: "127.0.0.1"}, "POST", "/api/bots/a/message", "127.0.0.1:3789", "http://127.0.0.1:3789", "", 200}, {"cross-site POST blocked", config.HTTPConfig{Host: "127.0.0.1"}, "POST", "/api/bots/a/message", "127.0.0.1:3789", "https://evil.example", "", 403}, {"cross-site webhook blocked", config.HTTPConfig{Host: "127.0.0.1", WebhookSecret: "wh-sec"}, "POST", "/hooks/a", "127.0.0.1:3789", "https://evil.example", "", 403}, {"webhook with secret any host ok", config.HTTPConfig{Host: "127.0.0.1", WebhookSecret: "wh-sec"}, "POST", "/hooks/a", "tunnel.example", "", "", 200}, {"webhook without secret dns rebinding blocked", config.HTTPConfig{Host: "127.0.0.1"}, "POST", "/hooks/a", "tunnel.example", "", "", 403}, {"webhook without secret requires auth when apiToken set", config.HTTPConfig{Host: "127.0.0.1", APIToken: "t"}, "POST", "/hooks/a", "127.0.0.1:3789", "", "", 401}, {"dns rebinding blocked", config.HTTPConfig{Host: "127.0.0.1"}, "GET", "/api/bots", "evil.example:3789", "", "", 403}, {"token missing", config.HTTPConfig{Host: "127.0.0.1", APIToken: "t"}, "GET", "/api/bots", "localhost:3789", "", "", 401}, {"token ok", config.HTTPConfig{Host: "127.0.0.1", APIToken: "t"}, "GET", "/api/bots", "localhost:3789", "", "Bearer t", 200}, {"index without token ok", config.HTTPConfig{Host: "127.0.0.1", APIToken: "t"}, "GET", "/", "localhost:3789", "", "", 200}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, req := &HTTPServer{cfg: c.cfg}, httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
			req.Host = c.host
			tbIf(c.origin != "", func() { req.Header.Set("Origin", c.origin) })
			tbIf(c.auth != "", func() { req.Header.Set("Authorization", c.auth) })
			rec := httptest.NewRecorder()
			s.guard(ok).ServeHTTP(rec, req)
			tbFailIf(t, rec.Code != c.want, "got %d, want %d", rec.Code, c.want)
		})
	}
}
func TestSessionRecallRotatePrivateAndMemoryRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "opencode", PrivateSessions: true}, {ID: "b", Name: "B", Workspace: filepath.Join(tmp, "workspaces", "b"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s1 := tbVal(store.EnsureActiveSession("a", "opencode", ""))(t)
	tbMust(t, tbDrop1(store.AppendMessage(state.ChatMessage{BotID: "a", SessionID: s1.ID, Turn: 1, Role: "user", From: "web", Text: "排查 Nginx 502 错误"})))
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux, rotReq := s.srv.Handler, httptest.NewRequest(http.MethodPost, "/api/bots/a/rotate", bytes.NewBufferString(`{"handoffNote":"handoff nginx","defer":false}`))
	rotReq.Host = "127.0.0.1:3789"
	rotRec := httptest.NewRecorder()
	mux.ServeHTTP(rotRec, rotReq)
	tbLazyF(t, rotRec.Code != http.StatusOK || !strings.Contains(rotRec.Body.String(), `"rotated":true`), "POST /api/bots/a/rotate failed: %d %s", func() []any { return []any{rotRec.Code, rotRec.Body.String()} })
	listReq := httptest.NewRequest(http.MethodGet, "/api/sessions?query=Nginx", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	tbLazyF(t, listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), s1.ID), "GET /api/sessions failed: %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	recallReq := httptest.NewRequest(http.MethodGet, "/api/bots/a/sessions/previous", nil)
	recallReq.Host = "127.0.0.1:3789"
	recallRec := httptest.NewRecorder()
	mux.ServeHTTP(recallRec, recallReq)
	tbLazyF(t, recallRec.Code != http.StatusOK || !strings.Contains(recallRec.Body.String(), "handoff nginx"), "GET /api/bots/a/sessions/previous failed: %d %s", func() []any { return []any{recallRec.Code, recallRec.Body.String()} })
	forbReq := httptest.NewRequest(http.MethodGet, "/api/sessions/"+s1.ID+"?callerBotId=b", nil)
	forbReq.Host = "127.0.0.1:3789"
	forbRec := httptest.NewRecorder()
	mux.ServeHTTP(forbRec, forbReq)
	tbLazyF(t, forbRec.Code != http.StatusForbidden, "expected 403 for private bot session recall, got %d %s", func() []any { return []any{forbRec.Code, forbRec.Body.String()} })
	memReq := httptest.NewRequest(http.MethodGet, "/api/memory?scope=global", nil)
	memReq.Host = "127.0.0.1:3789"
	memRec := httptest.NewRecorder()
	mux.ServeHTTP(memRec, memReq)
	tbLazyF(t, memRec.Code != http.StatusOK || !strings.Contains(memRec.Body.String(), `"items":`), "GET /api/memory failed: %d %s", func() []any { return []any{memRec.Code, memRec.Body.String()} })
}

type rotateCountingHarness struct {
	noopHarness
	calls int
}

func (r *rotateCountingHarness) SupportsCompact() bool { return true }
func (r *rotateCountingHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	r.calls++
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "unexpected upstream call"}, nil
}

func TestRotateContextClearsSessionWithoutCallingUpstreamCompact(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	msgStore := tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t)
	ch := &rotateCountingHarness{noopHarness: noopHarness{kind: "claude"}}
	reg := harness.NewRegistry()
	reg.Register(ch)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "claude"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	s1 := tbVal(store.EnsureActiveSession("a", "claude", ""))(t)
	tbMust(t, tbDrop1(store.RecordTurnDetail(s1.ID, state.TurnRecordUpdate{
		RuntimeSessionID:    "upstream-sid-123",
		Harness:             "claude",
		ContextTokens:       73100,
		ContextWindowTokens: 400000,
		CacheTTLSec:         500,
	})))
	tbMust(t, tbDrop1(store.AppendMessage(state.ChatMessage{BotID: "a", SessionID: s1.ID, Turn: 1, Role: "user", From: "web", Text: "hello before rotate"})))

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	rotReq := httptest.NewRequest(http.MethodPost, "/api/bots/a/rotate", bytes.NewBufferString(`{"handoffNote":"","defer":false}`))
	rotReq.Host = "127.0.0.1:3789"
	rotRec := httptest.NewRecorder()
	mux.ServeHTTP(rotRec, rotReq)
	if rotRec.Code != http.StatusOK || !strings.Contains(rotRec.Body.String(), `"rotated":true`) {
		t.Fatalf("POST /api/bots/a/rotate failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	if ch.calls != 0 {
		t.Fatalf("expected 0 upstream harness calls on rotate, got %d", ch.calls)
	}
	if active, ok := store.Get("a"); ok && active.ID != "" {
		t.Fatalf("expected active session cleared after rotate, got %+v", active)
	}
	botReq := httptest.NewRequest(http.MethodGet, "/api/bots/a", nil)
	botReq.Host = "127.0.0.1:3789"
	botRec := httptest.NewRecorder()
	mux.ServeHTTP(botRec, botReq)
	if botRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots/a failed: %d %s", botRec.Code, botRec.Body.String())
	}
	var botBody struct {
		Session state.SessionRecord `json:"session"`
	}
	if err := json.Unmarshal(botRec.Body.Bytes(), &botBody); err != nil {
		t.Fatalf("decode GET /api/bots/a: %v", err)
	}
	if botBody.Session.RuntimeSessionID != "" || botBody.Session.LastContextTokens != 0 || botBody.Session.LastCacheTouchAt != "" {
		t.Fatalf("expected context meter reset to 0/cold after rotate, got %+v", botBody.Session)
	}
	msgs, err := h.Messages("a", 20)
	if err != nil {
		t.Fatalf("h.Messages failed: %v", err)
	}
	var sawUser, sawSystemDivider bool
	for _, m := range msgs {
		if m.Role == "user" && m.Text == "hello before rotate" {
			sawUser = true
		}
		if m.Role == "context_rotation" && m.From == "system" && m.Rotation != nil && m.Rotation.Reason == "manual" && m.Rotation.OldSessionID == s1.ID {
			sawSystemDivider = true
		}
	}
	if !sawUser || !sawSystemDivider {
		t.Fatalf("expected preserved user message and context_rotation divider after rotate, got %+v", msgs)
	}
}
func TestOutboundCollabAndMediaEndpoints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: "opencode"}, {ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "beta"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux, b64 := srv.srv.Handler, "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	outReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/outbound", bytes.NewBufferString(`{"text":"look at this","images":[{"dataBase64":"`+b64+`","filename":"dot.png","alt":"dot"}]}`))
	outReq.Host = "127.0.0.1:3789"
	outRec := httptest.NewRecorder()
	mux.ServeHTTP(outRec, outReq)
	tbLazyF(t, outRec.Code != http.StatusOK, "POST /api/bots/alpha/outbound failed: %d %s", func() []any { return []any{outRec.Code, outRec.Body.String()} })
	var sent state.ChatMessage
	tbMust(t, json.Unmarshal(outRec.Body.Bytes(), &sent))
	tbFailIf(t, sent.Role != "assistant" || len(sent.Media) != 1 || !strings.HasPrefix(sent.Media[0].URL, "/api/media/"), "unexpected outbound message: %+v", sent)
	medReq := httptest.NewRequest(http.MethodGet, sent.Media[0].URL, nil)
	medReq.Host = "127.0.0.1:3789"
	medRec := httptest.NewRecorder()
	mux.ServeHTTP(medRec, medReq)
	tbLazyF(t, medRec.Code != http.StatusOK || medRec.Header().Get("Content-Type") != "image/png", "GET media failed: %d ct=%s", func() []any { return []any{medRec.Code, medRec.Header().Get("Content-Type")} })
	badReq := httptest.NewRequest(http.MethodGet, "/api/media/..secret.png", nil)
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	tbFailIf(t, badRec.Code != http.StatusBadRequest, "expected 400 for invalid media id, got %d", badRec.Code)
	colReq := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/collab/beta", nil)
	colReq.Host = "127.0.0.1:3789"
	colRec := httptest.NewRecorder()
	mux.ServeHTTP(colRec, colReq)
	tbLazyF(t, colRec.Code != http.StatusOK || !strings.Contains(colRec.Body.String(), `"messages"`), "GET collab failed: %d %s", func() []any { return []any{colRec.Code, colRec.Body.String()} })
	fileReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/outbound", bytes.NewBufferString(`{"text":"report","files":[{"dataBase64":"JVBERi0xLjQK","filename":"report.html"}]}`))
	fileReq.Host = "127.0.0.1:3789"
	fileRec := httptest.NewRecorder()
	mux.ServeHTTP(fileRec, fileReq)
	tbLazyF(t, fileRec.Code != http.StatusOK, "POST file outbound failed: %d %s", func() []any { return []any{fileRec.Code, fileRec.Body.String()} })
	var fileMsg state.ChatMessage
	_ = json.Unmarshal(fileRec.Body.Bytes(), &fileMsg)
	tbLazyF(t, len(fileMsg.Media) != 1 || fileMsg.Media[0].Kind != "file", "expected 1 file media, got %+v", func() []any { return []any{fileMsg.Media} })
	dlReq := httptest.NewRequest(http.MethodGet, fileMsg.Media[0].URL+"?name=report.html", nil)
	dlReq.Host = "127.0.0.1:3789"
	dlRec := httptest.NewRecorder()
	mux.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || !strings.Contains(dlRec.Header().Get("Content-Disposition"), "attachment") || dlRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected attachment + sandbox CSP for non-image file, got code=%d cd=%q csp=%q", dlRec.Code, dlRec.Header().Get("Content-Disposition"), dlRec.Header().Get("Content-Security-Policy"))
	}
	authSrv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sec-tok"})
	defer authSrv.Shutdown(t.Context())
	authMux, unauthReq := authSrv.srv.Handler, httptest.NewRequest(http.MethodGet, fileMsg.Media[0].URL, nil)
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	authMux.ServeHTTP(unauthRec, unauthReq)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 without token or ticket, got %d", unauthRec.Code)
	tktReq := httptest.NewRequest(http.MethodPost, "/api/media/"+fileMsg.Media[0].ID+"/ticket", nil)
	tktReq.Host = "127.0.0.1:3789"
	tktReq.Header.Set("Authorization", "Bearer sec-tok")
	tktRec := httptest.NewRecorder()
	authMux.ServeHTTP(tktRec, tktReq)
	tbLazyF(t, tktRec.Code != http.StatusOK, "POST ticket failed: %d %s", func() []any { return []any{tktRec.Code, tktRec.Body.String()} })
	var tktBody struct {
		Ticket string `json:"ticket"`
	}
	_ = json.Unmarshal(tktRec.Body.Bytes(), &tktBody)
	tbFailIf(t, tktBody.Ticket == "", "expected non-empty ticket")
	okTktReq := httptest.NewRequest(http.MethodGet, fileMsg.Media[0].URL+"?ticket="+tktBody.Ticket, nil)
	okTktReq.Host = "127.0.0.1:3789"
	okTktRec := httptest.NewRecorder()
	authMux.ServeHTTP(okTktRec, okTktReq)
	tbFailIf(t, okTktRec.Code != http.StatusOK, "expected 200 with valid ticket, got %d", okTktRec.Code)
	wrongTktReq := httptest.NewRequest(http.MethodGet, sent.Media[0].URL+"?ticket="+tktBody.Ticket, nil)
	wrongTktReq.Host = "127.0.0.1:3789"
	wrongTktRec := httptest.NewRecorder()
	authMux.ServeHTTP(wrongTktRec, wrongTktReq)
	tbFailIf(t, wrongTktRec.Code != http.StatusUnauthorized, "expected 401 for mismatched media ticket, got %d", wrongTktRec.Code)
}
func TestHTTPCommandsMentionsAndAttachmentUpload(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "a")
	_ = os.MkdirAll(ws, 0o755)
	_ = os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("hi"), 0o644)
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	h := hub.New(&config.HubConfig{SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: ws, Harness: "stub"}, {ID: "b", Name: "B", Workspace: filepath.Join(tmp, "b"), Harness: "stub"}}}, store, msgStore, reg)
	defer h.Close()
	srv, cmdReq := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"}), httptest.NewRequest(http.MethodGet, "/api/bots/a/commands", nil)
	cmdReq.Host = "127.0.0.1:3789"
	cmdRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(cmdRec, cmdReq)
	tbLazyF(t, cmdRec.Code != http.StatusOK || !strings.Contains(cmdRec.Body.String(), `"status"`), "GET commands failed: %d %s", func() []any { return []any{cmdRec.Code, cmdRec.Body.String()} })
	mReq := httptest.NewRequest(http.MethodGet, "/api/bots/a/mentions?q=hello", nil)
	mReq.Host = "127.0.0.1:3789"
	mRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(mRec, mReq)
	tbLazyF(t, mRec.Code != http.StatusOK || !strings.Contains(mRec.Body.String(), `"hello.txt"`), "GET mentions failed: %d %s", func() []any { return []any{mRec.Code, mRec.Body.String()} })
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "sample.txt")
	_, _ = fw.Write([]byte("attachment body"))
	_ = mw.Close()
	upReq := httptest.NewRequest(http.MethodPost, "/api/bots/a/attachments", &buf)
	upReq.Host = "127.0.0.1:3789"
	upReq.Header.Set("Origin", "http://127.0.0.1:3789")
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(upRec, upReq)
	tbLazyF(t, upRec.Code != http.StatusOK, "POST attachments failed: %d %s", func() []any { return []any{upRec.Code, upRec.Body.String()} })
	var upResp struct {
		Media state.MessageMedia `json:"media"`
	}
	_ = json.Unmarshal(upRec.Body.Bytes(), &upResp)
	tbLazyF(t, upResp.Media.ID == "", "expected media id, got %s", func() []any { return []any{upRec.Body.String()} })
	msgReq := httptest.NewRequest(http.MethodPost, "/api/bots/a/message", strings.NewReader(fmt.Sprintf(`{"message":"","mediaIds":["%s"]}`, upResp.Media.ID)))
	msgReq.Host = "127.0.0.1:3789"
	msgReq.Header.Set("Origin", "http://127.0.0.1:3789")
	msgRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(msgRec, msgReq)
	tbLazyF(t, msgRec.Code != http.StatusOK, "POST message with mediaIds failed: %d %s", func() []any { return []any{msgRec.Code, msgRec.Body.String()} })
}
func TestHTTPPushEndpoints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: filepath.Join(tmp, "assistant"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer secret-token")
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := doReq(http.MethodPost, "/api/push/register", `{"deviceId":"ios-1","platform":"ios","env":"sandbox","bundleId":"local.pebble.mobile","pushToken":"pt-1","liveActivityStartToken":"st-1"}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/push/register status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/push/activity-token", `{"deviceId":"ios-1","activityKey":"bot:assistant","token":"at-1"}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/push/activity-token status = %d, body = %s", rec.Code, rec.Body.String())
	}
	statusRec := doReq(http.MethodGet, "/api/push/status", "")
	tbLazyF(t, statusRec.Code != http.StatusOK, "GET /api/push/status status = %d, body = %s", func() []any { return []any{statusRec.Code, statusRec.Body.String()} })
	var st struct {
		Configured  bool   `json:"configured"`
		Mode        string `json:"mode"`
		DeviceCount int    `json:"deviceCount"`
	}
	tbMust(t, json.Unmarshal(statusRec.Body.Bytes(), &st))
	tbFailIf(t, st.Mode != "disabled" || st.DeviceCount != 1, "unexpected push status: %+v", st)
	if rec := doReq(http.MethodDelete, "/api/push/devices/ios-1", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/push/devices/ios-1 status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

type blockingTestHarness struct {
	kind             string
	started, release chan struct{}
	done             chan error
}

func (b *blockingTestHarness) Kind() string                             { return b.kind }
func (b *blockingTestHarness) Label() string                            { return b.kind }
func (b *blockingTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingTestHarness) Close()                                   {}
func (b *blockingTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		tbIf(b.done != nil, func() { b.done <- nil })
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses-ok", Text: "completed reply"}, nil
	case <-ctx.Done():
		tbIf(b.done != nil, func() { b.done <- ctx.Err() })
		return nil, ctx.Err()
	}
}
func TestHTTPMessageDetachesFromRequestContextAndSupportsAsync(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, bh, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &blockingTestHarness{kind: "opencode", started: make(chan struct{}, 2), release: make(chan struct{}, 2), done: make(chan error, 2)}, harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	reqCtx, reqCancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/bots/a/message", strings.NewReader(`{"message":"slow sync","source":"mobile"}`)).WithContext(reqCtx)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Origin", "http://127.0.0.1:3789")
	rec, httpDone := httptest.NewRecorder(), make(chan struct{})
	go func() {
		srv.srv.Handler.ServeHTTP(rec, req)
		close(httpDone)
	}()
	select {
	case <-bh.started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for sync turn to start")
	}
	reqCancel()
	select {
	case <-httpDone:
	case <-time.After(10 * time.Second):
		t.Fatal("HTTP handler did not exit promptly after client disconnect")
	}
	bh.release <- struct{}{}
	select {
	case turnErr := <-bh.done:
		tbFailIf(t, turnErr != nil, "expected detached turn to succeed after client disconnect, got %v", turnErr)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for detached turn to finish")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _ := h.Messages("a", 20)
		foundReply := false
		for _, m := range msgs {
			tbFailIf(t, m.Role == "system" && m.Text == "Stopped", "unexpected Stopped message after client disconnect: %+v", msgs)
			tbIf((m.Role == "assistant" || m.Role == "agent_reply") && m.Text == "completed reply", func() { foundReply = true })
		}
		if foundReply {
			if sts, serr := h.Status("a"); serr == nil && len(sts) == 1 && !sts[0].Busy {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	asyncReq := httptest.NewRequest(http.MethodPost, "/api/bots/a/message", strings.NewReader(`{"message":"hello async","source":"mobile","async":true}`))
	asyncReq.Host = "127.0.0.1:3789"
	asyncReq.Header.Set("Origin", "http://127.0.0.1:3789")
	asyncRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(asyncRec, asyncReq)
	tbLazyF(t, asyncRec.Code != http.StatusAccepted, "expected 202 Accepted for async user message, got %d %s", func() []any { return []any{asyncRec.Code, asyncRec.Body.String()} })
	tbLazyF(t, !strings.Contains(asyncRec.Body.String(), `"accepted":true`) || !strings.Contains(asyncRec.Body.String(), `"messageId"`), "unexpected async response body: %s", func() []any { return []any{asyncRec.Body.String()} })
	select {
	case <-bh.started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for async turn to start")
	}
	bh.release <- struct{}{}
	select {
	case turnErr := <-bh.done:
		tbFailIf(t, turnErr != nil, "async turn failed: %v", turnErr)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for async turn to finish")
	}
	cmdReq := httptest.NewRequest(http.MethodPost, "/api/bots/a/message", strings.NewReader(`{"message":"/status","source":"mobile","async":true}`))
	cmdReq.Host = "127.0.0.1:3789"
	cmdReq.Header.Set("Origin", "http://127.0.0.1:3789")
	cmdRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(cmdRec, cmdReq)
	tbLazyF(t, cmdRec.Code != http.StatusOK || !strings.Contains(cmdRec.Body.String(), "Bot: A (a)"), "expected 200 OK instant /status response, got %d %s", func() []any { return []any{cmdRec.Code, cmdRec.Body.String()} })
}
