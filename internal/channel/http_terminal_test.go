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
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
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
	if termID == "" || runOut.Terminal.BotID != "slate" {
		t.Fatalf("unexpected terminal info: %+v", runOut.Terminal)
	}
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
			if err != nil {
				t.Fatalf("ws read waiting for %q failed: %v (got %q)", needle, err, acc.String())
			}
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
	scopedSlate, scopedOther := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "slate"}), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "other"})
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
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("scoped %s %s status = %d, want 403", tc.method, tc.path, r.StatusCode)
		}
		r.Body.Close()
	}
	delResp := doReq(http.MethodDelete, "/api/terminals/"+termID, "admin-secret", "")
	tbFailIf(t, delResp.StatusCode != http.StatusOK, "delete status = %d", delResp.StatusCode)
	delResp.Body.Close()
}
func TestTerminalTargetsAndPeerRemoteTerminal(t *testing.T) {
	peerTmp := t.TempDir()
	peerStore, err := state.NewStore(filepath.Join(peerTmp, "sessions.json"))
	tbFailIf(t, err != nil, "peer NewStore: %v", err)
	peerWS := filepath.Join(peerTmp, "ws-peer")
	tbMustf(t, os.MkdirAll(peerWS, 0o755), "mkdir peer ws: %v")
	peerCfg := &config.HubConfig{Bots: []config.BotConfig{{ID: "slate", Name: "Slate", Harness: "fake", Workspace: peerWS}}, Node: &config.NodeConfig{ID: "mac-mini"}}
	peerHub := hub.New(peerCfg, peerStore, nil, harness.NewRegistry())
	defer peerHub.Close()
	peerSrv := NewHTTPServer(peerHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "peer-secret"})
	defer peerSrv.Shutdown(t.Context())
	peerTS := httptest.NewServer(peerSrv.srv.Handler)
	defer peerTS.Close()
	localTmp := t.TempDir()
	localStore, err := state.NewStore(filepath.Join(localTmp, "sessions.json"))
	tbFailIf(t, err != nil, "local NewStore: %v", err)
	localWS := filepath.Join(localTmp, "ws-local")
	tbMustf(t, os.MkdirAll(localWS, 0o755), "mkdir local ws: %v")
	localCfg := &config.HubConfig{Bots: []config.BotConfig{{ID: "slate", Name: "Slate", Harness: "fake", Workspace: localWS}}, Node: &config.NodeConfig{ID: "macbook-pro"}, Sync: &config.SyncConfig{Peers: []config.SyncPeerConfig{{ID: "mac-mini", Label: "Mac mini", URL: peerTS.URL, Token: "peer-secret"}}}}
	localHub := hub.New(localCfg, localStore, nil, harness.NewRegistry())
	defer localHub.Close()
	localSrv := NewHTTPServer(localHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "local-secret"})
	defer localSrv.Shutdown(t.Context())
	localTS := httptest.NewServer(localSrv.srv.Handler)
	defer localTS.Close()
	doReq := func(method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, localTS.URL+path, strings.NewReader(body))
		tbFailIf(t, err != nil, "new req: %v", err)
		req.Header.Set("Authorization", "Bearer local-secret")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		tbFailIf(t, err != nil, "do req %s %s: %v", method, path, err)
		return resp
	}
	targetsResp := doReq(http.MethodGet, "/api/terminals/targets", "")
	tbFailIf(t, targetsResp.StatusCode != http.StatusOK, "GET /api/terminals/targets = %d", targetsResp.StatusCode)
	var targetsPayload struct {
		Targets []TerminalTarget `json:"targets"`
	}
	tbMustf(t, json.NewDecoder(targetsResp.Body).Decode(&targetsPayload), "decode targets: %v")
	targetsResp.Body.Close()
	if len(targetsPayload.Targets) < 2 {
		t.Fatalf("expected at least 2 terminal targets, got %+v", targetsPayload.Targets)
	}
	wantSelfTarget := "host:" + localSrv.selfHostID()
	tbFailIf(t, targetsPayload.Targets[0].ID != wantSelfTarget || !targetsPayload.Targets[0].Local || targetsPayload.Targets[0].Name == "This Device", "expected first target to be %s, got %+v", wantSelfTarget, targetsPayload.Targets[0])
	tbFailIf(t, targetsPayload.Targets[1].ID != "host:mac-mini" || targetsPayload.Targets[1].Name != "Mac mini", "expected second target host:mac-mini, got %+v", targetsPayload.Targets[1])
	createResp := doReq(http.MethodPost, "/api/bots/slate/terminals", `{"target":"host:mac-mini","command":"echo REMOTE_PEER_TERM_OK"}`)
	tbFailIf(t, createResp.StatusCode != http.StatusOK, "POST remote terminal status = %d", createResp.StatusCode)
	var created struct {
		Terminal struct {
			ID         string `json:"id"`
			Target     string `json:"target"`
			TargetName string `json:"targetName"`
			Cwd        string `json:"cwd"`
		} `json:"terminal"`
	}
	tbMustf(t, json.NewDecoder(createResp.Body).Decode(&created), "decode create: %v")
	createResp.Body.Close()
	tbFailNowIf(t, created.Terminal.ID == "", "expected non-empty remote terminal ID")
	tbFailIf(t, created.Terminal.Target != "host:mac-mini", "terminal.target = %q, want host:mac-mini", created.Terminal.Target)
	tbFailIf(t, created.Terminal.TargetName != "Mac mini", "terminal.targetName = %q, want Mac mini", created.Terminal.TargetName)
	tbFailIf(t, created.Terminal.Cwd != peerWS, "terminal.cwd = %q, want peer workspace %q", created.Terminal.Cwd, peerWS)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(localTS.URL, "http") + "/api/terminals/" + created.Terminal.ID + "/ws"
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer local-secret"}}})
	tbFailIf(t, err != nil, "dial local proxy ws: %v", err)
	defer wsConn.Close(websocket.StatusNormalClosure, "")
	var acc strings.Builder
	for !strings.Contains(acc.String(), "REMOTE_PEER_TERM_OK") {
		_, data, err := wsConn.Read(ctx)
		if err != nil {
			t.Fatalf("ws read failed before REMOTE_PEER_TERM_OK (got %q): %v", acc.String(), err)
		}
		var msg terminalWSServerMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.Type == "output" && msg.Data != "" {
			if raw, err := base64.StdEncoding.DecodeString(msg.Data); err == nil {
				acc.Write(raw)
			}
		}
	}
	delResp := doReq(http.MethodDelete, "/api/terminals/"+created.Terminal.ID, "")
	tbFailIf(t, delResp.StatusCode != http.StatusOK, "delete remote terminal status = %d", delResp.StatusCode)
	delResp.Body.Close()
}
