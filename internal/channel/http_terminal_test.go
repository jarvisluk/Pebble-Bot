//go:build !windows

package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTerminalRunWSPassiveSyncHandbackAndAuth(t *testing.T) {
	tmp := t.TempDir()
	wsSlate, wsOther, sharedDir := filepath.Join(tmp, "workspaces", "slate"), filepath.Join(tmp, "workspaces", "other"), filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsSlate, wsOther, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	fake, reg := &httpCardFakeHarness{kind: "codex", models: []string{"codex/test"}}, harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{ConfigPath: filepath.Join(tmp, "bots.json"), DefaultModel: "codex/test", HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"}, Bots: []config.BotConfig{{ID: "slate", Name: "Slate", Harness: "codex", Model: "codex/test", Workspace: wsSlate}, {ID: "other", Name: "Other", Harness: "codex", Model: "codex/test", Workspace: wsOther}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req := tbVal(http.NewRequest(method, ts.URL+path, strings.NewReader(body)))(t)
		tbIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		resp := tbVal(http.DefaultClient.Do(req))(t)
		return resp
	}
	resp := doReq(http.MethodPost, "/api/bots/slate/terminals/run", "admin-secret", `{"command":"echo FIRST_RUN_MARKER"}`)
	tbFailIf(t, resp.StatusCode != http.StatusOK, "run terminal status = %d", resp.StatusCode)
	var runOut struct {
		Terminal struct {
			ID     string `json:"id"`
			BotID  string `json:"botId"`
			Status string `json:"status"`
		} `json:"terminal"`
	}
	tbMust(t, json.NewDecoder(resp.Body).Decode(&runOut))
	resp.Body.Close()
	termID := runOut.Terminal.ID
	tbLazyF(t, termID == "" || runOut.Terminal.BotID != "slate", "unexpected terminal info: %+v", func() []any { return []any{runOut.Terminal} })
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/terminals/" + termID + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer admin-secret"}}})
	tbFailIf(t, err != nil, "ws dial failed: %v", err)
	defer conn.Close(websocket.StatusNormalClosure, "")
	readUntil := func(needle string) {
		t.Helper()
		var acc strings.Builder
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
			_, data, err := conn.Read(rctx)
			rcancel()
			tbLazyF(t, err != nil, "ws read waiting for %q failed: %v (got %q)", func() []any { return []any{needle, err, acc.String()} })
			var frame terminalWSServerMsg
			if json.Unmarshal(data, &frame) == nil && frame.Type == "output" {
				raw, _ := base64.StdEncoding.DecodeString(frame.Data)
				acc.Write(raw)
				if strings.Contains(acc.String(), needle) {
					return
				}
			}
		}
		t.Fatalf("timed out waiting for %q; got %q", needle, acc.String())
	}
	readUntil("FIRST_RUN_MARKER")
	inputFrame, _ := json.Marshal(terminalWSClientMsg{Type: "input", Data: "echo SECONDARY_INPUT_OK\n"})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, inputFrame), "ws write failed: %v")
	readUntil("SECONDARY_INPUT_OK")
	msgResp := doReq(http.MethodPost, "/api/bots/slate/message", "admin-secret", `{"message":"done"}`)
	tbFailIf(t, msgResp.StatusCode != http.StatusOK, "message status = %d", msgResp.StatusCode)
	msgResp.Body.Close()
	fake.mu.Lock()
	if len(fake.calls) == 0 {
		fake.mu.Unlock()
		t.Fatal("expected harness call after user message")
	}
	firstPrompt := fake.calls[0].Prompt
	fake.mu.Unlock()
	tbFailIf(t, !strings.Contains(firstPrompt, "SECONDARY_INPUT_OK"), "expected passive terminal output injected into prompt, got %q", firstPrompt)
	execResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/exec", "admin-secret", `{"command":"echo HANDBACK_STEP_OK"}`)
	tbFailIf(t, execResp.StatusCode != http.StatusOK, "exec status = %d", execResp.StatusCode)
	execResp.Body.Close()
	readUntil("HANDBACK_STEP_OK")
	hbResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/handback", "admin-secret", `{}`)
	tbFailIf(t, hbResp.StatusCode != http.StatusOK, "handback status = %d", hbResp.StatusCode)
	hbResp.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	var handbackPrompt string
	for time.Now().Before(deadline) {
		fake.mu.Lock()
		if len(fake.calls) >= 2 {
			handbackPrompt = fake.calls[1].Prompt
			fake.mu.Unlock()
			break
		}
		fake.mu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	tbFailIf(t, !strings.Contains(handbackPrompt, "HANDBACK_STEP_OK"), "expected handback prompt to contain HANDBACK_STEP_OK, got %q", handbackPrompt)
	scopedSlate, scopedOther := h.GetOrIssueBotToken("slate"), h.GetOrIssueBotToken("other")
	rListOwn := doReq(http.MethodGet, "/api/bots/slate/terminals", scopedSlate, "")
	tbFailIf(t, rListOwn.StatusCode != http.StatusOK, "scoped own list status = %d", rListOwn.StatusCode)
	rListOwn.Body.Close()
	rOutOwn := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedSlate, "")
	tbFailIf(t, rOutOwn.StatusCode != http.StatusOK, "scoped own output status = %d", rOutOwn.StatusCode)
	rOutOwn.Body.Close()
	rOutOther := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedOther, "")
	tbFailIf(t, rOutOther.StatusCode != http.StatusForbidden, "scoped cross-bot output status = %d, want 403", rOutOther.StatusCode)
	rOutOther.Body.Close()
	for _, tc := range []struct {
		method, path, body string
	}{{http.MethodPost, "/api/bots/slate/terminals", `{}`}, {http.MethodPost, "/api/bots/slate/terminals/run", `{"command":"id"}`}, {http.MethodPost, "/api/terminals/" + termID + "/exec", `{"command":"id"}`}, {http.MethodPost, "/api/terminals/" + termID + "/handback", `{}`}, {http.MethodDelete, "/api/terminals/" + termID, ""}} {
		r := doReq(tc.method, tc.path, scopedSlate, tc.body)
		tbLazyF(t, r.StatusCode != http.StatusForbidden, "scoped %s %s status = %d, want 403", func() []any { return []any{tc.method, tc.path, r.StatusCode} })
		r.Body.Close()
	}
	delResp := doReq(http.MethodDelete, "/api/terminals/"+termID, "admin-secret", "")
	tbFailIf(t, delResp.StatusCode != http.StatusOK, "delete status = %d", delResp.StatusCode)
	delResp.Body.Close()
}
