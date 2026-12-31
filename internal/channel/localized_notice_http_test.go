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
	"path/filepath"
	"strings"
	"testing"
)

type noticeHTTPTestHarness struct {
	noopHarness
}

func (n *noticeHTTPTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_http_1", Text: "ok"}, nil
}

func TestHTTPResetAndStructuredErrorCodes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&noticeHTTPTestHarness{noopHarness: noopHarness{kind: "fake"}})
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   filepath.Join(dir, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(dir, "workspaces", "alpha"), Harness: "fake"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	doReq := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reset unknown bot returns structured code=bot_not_found.
	rec404 := doReq(http.MethodPost, "/api/bots/unknown/reset", "{}")
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown bot reset status = %d, want 404 (body=%s)", rec404.Code, rec404.Body.String())
	}
	var errBody map[string]any
	_ = json.Unmarshal(rec404.Body.Bytes(), &errBody)
	if errBody["code"] != "bot_not_found" {
		t.Fatalf("unknown bot reset code = %v, want bot_not_found", errBody["code"])
	}

	// 2. Empty message returns structured code=message_required.
	recEmpty := doReq(http.MethodPost, "/api/bots/alpha/message", `{"message":""}`)
	if recEmpty.Code != http.StatusBadRequest {
		t.Fatalf("empty message status = %d, want 400 (body=%s)", recEmpty.Code, recEmpty.Body.String())
	}
	errBody = nil
	_ = json.Unmarshal(recEmpty.Body.Bytes(), &errBody)
	if errBody["code"] != "message_required" {
		t.Fatalf("empty message code = %v, want message_required", errBody["code"])
	}

	// 3. Reset with no active session returns notice.code = session_reset_none.
	recNone := doReq(http.MethodPost, "/api/bots/alpha/reset", "{}")
	if recNone.Code != http.StatusOK {
		t.Fatalf("reset(none) status = %d, want 200 (body=%s)", recNone.Code, recNone.Body.String())
	}
	var resetResp struct {
		Reset  bool                   `json:"reset"`
		Notice *state.LocalizedNotice `json:"notice"`
	}
	if err := json.Unmarshal(recNone.Body.Bytes(), &resetResp); err != nil {
		t.Fatalf("decode reset(none): %v", err)
	}
	if resetResp.Reset || resetResp.Notice == nil || resetResp.Notice.Code != state.NoticeSessionResetNone {
		t.Fatalf("unexpected reset(none) response: %+v", resetResp)
	}

	// 4. Create active session then reset via /api/bots/alpha/reset returns session_reset + sessionId.
	if _, err := h.HandleInput(context.Background(), "alpha", "hi", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("seed turn: %v", err)
	}
	recActive := doReq(http.MethodPost, "/api/bots/alpha/reset", "{}")
	if recActive.Code != http.StatusOK {
		t.Fatalf("reset(active) status = %d, want 200 (body=%s)", recActive.Code, recActive.Body.String())
	}
	resetResp = struct {
		Reset  bool                   `json:"reset"`
		Notice *state.LocalizedNotice `json:"notice"`
	}{}
	if err := json.Unmarshal(recActive.Body.Bytes(), &resetResp); err != nil {
		t.Fatalf("decode reset(active): %v", err)
	}
	if !resetResp.Reset || resetResp.Notice == nil || resetResp.Notice.Code != state.NoticeSessionReset || resetResp.Notice.Params["sessionId"] == "" {
		t.Fatalf("unexpected reset(active) response: %+v", resetResp)
	}

	// 5. Unknown task returns structured code=task_not_found via writeHubErr.
	recTask := doReq(http.MethodPost, "/api/tasks/tsk_missing/cancel", "{}")
	if recTask.Code != http.StatusNotFound {
		t.Fatalf("cancel missing task status = %d, want 404 (body=%s)", recTask.Code, recTask.Body.String())
	}
	errBody = nil
	_ = json.Unmarshal(recTask.Body.Bytes(), &errBody)
	if errBody["code"] != "task_not_found" {
		t.Fatalf("missing task code = %v, want task_not_found", errBody["code"])
	}
}
