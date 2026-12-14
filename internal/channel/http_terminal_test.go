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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTerminalRunWSPassiveSyncHandbackAndAuth(t *testing.T) {
	tmp := t.TempDir()
	wsSlate := filepath.Join(tmp, "workspaces", "slate")
	wsOther := filepath.Join(tmp, "workspaces", "other")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsSlate, wsOther, sharedDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}

	fake := &httpCardFakeHarness{kind: "codex", models: []string{"codex/test"}}
	reg := harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{
		ConfigPath:   filepath.Join(tmp, "bots.json"),
		DefaultModel: "codex/test",
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     3789,
			APIToken: "admin-secret",
		},
		Bots: []config.BotConfig{
			{ID: "slate", Name: "Slate", Harness: "codex", Model: "codex/test", Workspace: wsSlate},
			{ID: "other", Name: "Other", Harness: "codex", Model: "codex/test", Workspace: wsOther},
		},
	}

	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := doReq(http.MethodPost, "/api/bots/slate/terminals/run", "admin-secret", `{"command":"echo FIRST_RUN_MARKER"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run terminal status = %d", resp.StatusCode)
	}
	var runOut struct {
		Terminal struct {
			ID     string `json:"id"`
			BotID  string `json:"botId"`
			Status string `json:"status"`
		} `json:"terminal"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&runOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	termID := runOut.Terminal.ID
	if termID == "" || runOut.Terminal.BotID != "slate" {
		t.Fatalf("unexpected terminal info: %+v", runOut.Terminal)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/terminals/" + termID + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer admin-secret"}},
	})
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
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
	if err := conn.Write(ctx, websocket.MessageText, inputFrame); err != nil {
		t.Fatalf("ws write failed: %v", err)
	}
	readUntil("SECONDARY_INPUT_OK")

	msgResp := doReq(http.MethodPost, "/api/bots/slate/message", "admin-secret", `{"message":"done"}`)
	if msgResp.StatusCode != http.StatusOK {
		t.Fatalf("message status = %d", msgResp.StatusCode)
	}
	msgResp.Body.Close()

	fake.mu.Lock()
	if len(fake.calls) == 0 {
		fake.mu.Unlock()
		t.Fatal("expected harness call after user message")
	}
	firstPrompt := fake.calls[0].Prompt
	fake.mu.Unlock()

	if !strings.Contains(firstPrompt, "SECONDARY_INPUT_OK") {
		t.Fatalf("expected passive terminal output injected into prompt, got %q", firstPrompt)
	}

	execResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/exec", "admin-secret", `{"command":"echo HANDBACK_STEP_OK"}`)
	if execResp.StatusCode != http.StatusOK {
		t.Fatalf("exec status = %d", execResp.StatusCode)
	}
	execResp.Body.Close()
	readUntil("HANDBACK_STEP_OK")

	hbResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/handback", "admin-secret", `{}`)
	if hbResp.StatusCode != http.StatusOK {
		t.Fatalf("handback status = %d", hbResp.StatusCode)
	}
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
	if !strings.Contains(handbackPrompt, "HANDBACK_STEP_OK") {
		t.Fatalf("expected handback prompt to contain HANDBACK_STEP_OK, got %q", handbackPrompt)
	}

	scopedSlate := h.GetOrIssueBotToken("slate")
	scopedOther := h.GetOrIssueBotToken("other")

	rListOwn := doReq(http.MethodGet, "/api/bots/slate/terminals", scopedSlate, "")
	if rListOwn.StatusCode != http.StatusOK {
		t.Fatalf("scoped own list status = %d", rListOwn.StatusCode)
	}
	rListOwn.Body.Close()

	rOutOwn := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedSlate, "")
	if rOutOwn.StatusCode != http.StatusOK {
		t.Fatalf("scoped own output status = %d", rOutOwn.StatusCode)
	}
	rOutOwn.Body.Close()

	rOutOther := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedOther, "")
	if rOutOther.StatusCode != http.StatusForbidden {
		t.Fatalf("scoped cross-bot output status = %d, want 403", rOutOther.StatusCode)
	}
	rOutOther.Body.Close()

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/bots/slate/terminals", `{}`},
		{http.MethodPost, "/api/bots/slate/terminals/run", `{"command":"id"}`},
		{http.MethodPost, "/api/terminals/" + termID + "/exec", `{"command":"id"}`},
		{http.MethodPost, "/api/terminals/" + termID + "/handback", `{}`},
		{http.MethodDelete, "/api/terminals/" + termID, ""},
	} {
		r := doReq(tc.method, tc.path, scopedSlate, tc.body)
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("scoped %s %s status = %d, want 403", tc.method, tc.path, r.StatusCode)
		}
		r.Body.Close()
	}

	delResp := doReq(http.MethodDelete, "/api/terminals/"+termID, "admin-secret", "")
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", delResp.StatusCode)
	}
	delResp.Body.Close()
}

func TestTerminalTargetsAndPeerRemoteTerminal(t *testing.T) {
	peerTmp := t.TempDir()
	peerStore, err := state.NewStore(filepath.Join(peerTmp, "sessions.json"))
	if err != nil {
		t.Fatalf("peer NewStore: %v", err)
	}
	peerWS := filepath.Join(peerTmp, "ws-peer")
	if err := os.MkdirAll(peerWS, 0o755); err != nil {
		t.Fatalf("mkdir peer ws: %v", err)
	}
	peerCfg := &config.HubConfig{
		Bots: []config.BotConfig{
			{ID: "slate", Name: "Slate", Harness: "fake", Workspace: peerWS},
		},
		Node: &config.NodeConfig{ID: "mac-mini"},
	}
	peerHub := hub.New(peerCfg, peerStore, nil, harness.NewRegistry())
	defer peerHub.Close()
	peerSrv := NewHTTPServer(peerHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "peer-secret"})
	defer peerSrv.Shutdown(t.Context())
	peerTS := httptest.NewServer(peerSrv.srv.Handler)
	defer peerTS.Close()

	localTmp := t.TempDir()
	localStore, err := state.NewStore(filepath.Join(localTmp, "sessions.json"))
	if err != nil {
		t.Fatalf("local NewStore: %v", err)
	}
	localWS := filepath.Join(localTmp, "ws-local")
	if err := os.MkdirAll(localWS, 0o755); err != nil {
		t.Fatalf("mkdir local ws: %v", err)
	}
	localCfg := &config.HubConfig{
		Bots: []config.BotConfig{
			{ID: "slate", Name: "Slate", Harness: "fake", Workspace: localWS},
		},
		Node: &config.NodeConfig{ID: "macbook-pro"},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "mac-mini", Label: "Mac mini", URL: peerTS.URL, Token: "peer-secret"},
			},
		},
	}
	localHub := hub.New(localCfg, localStore, nil, harness.NewRegistry())
	defer localHub.Close()
	localSrv := NewHTTPServer(localHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "local-secret"})
	defer localSrv.Shutdown(t.Context())
	localTS := httptest.NewServer(localSrv.srv.Handler)
	defer localTS.Close()

	doReq := func(method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, localTS.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		req.Header.Set("Authorization", "Bearer local-secret")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do req %s %s: %v", method, path, err)
		}
		return resp
	}

	targetsResp := doReq(http.MethodGet, "/api/terminals/targets", "")
	if targetsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/terminals/targets = %d", targetsResp.StatusCode)
	}
	var targetsPayload struct {
		Targets []TerminalTarget `json:"targets"`
	}
	if err := json.NewDecoder(targetsResp.Body).Decode(&targetsPayload); err != nil {
		t.Fatalf("decode targets: %v", err)
	}
	targetsResp.Body.Close()
	if len(targetsPayload.Targets) < 2 {
		t.Fatalf("expected at least 2 terminal targets, got %+v", targetsPayload.Targets)
	}
	if targetsPayload.Targets[0].ID != "local" || !targetsPayload.Targets[0].Local {
		t.Fatalf("expected first target to be local, got %+v", targetsPayload.Targets[0])
	}
	if targetsPayload.Targets[1].ID != "host:mac-mini" || targetsPayload.Targets[1].Name != "Mac mini" {
		t.Fatalf("expected second target host:mac-mini, got %+v", targetsPayload.Targets[1])
	}

	createResp := doReq(http.MethodPost, "/api/bots/slate/terminals", `{"target":"host:mac-mini","command":"echo REMOTE_PEER_TERM_OK"}`)
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("POST remote terminal status = %d", createResp.StatusCode)
	}
	var created struct {
		Terminal struct {
			ID         string `json:"id"`
			Target     string `json:"target"`
			TargetName string `json:"targetName"`
			Cwd        string `json:"cwd"`
		} `json:"terminal"`
	}
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	createResp.Body.Close()
	if created.Terminal.ID == "" {
		t.Fatal("expected non-empty remote terminal ID")
	}
	if created.Terminal.Target != "host:mac-mini" {
		t.Fatalf("terminal.target = %q, want host:mac-mini", created.Terminal.Target)
	}
	if created.Terminal.TargetName != "Mac mini" {
		t.Fatalf("terminal.targetName = %q, want Mac mini", created.Terminal.TargetName)
	}
	if created.Terminal.Cwd != peerWS {
		t.Fatalf("terminal.cwd = %q, want peer workspace %q", created.Terminal.Cwd, peerWS)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(localTS.URL, "http") + "/api/terminals/" + created.Terminal.ID + "/ws"
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer local-secret"}},
	})
	if err != nil {
		t.Fatalf("dial local proxy ws: %v", err)
	}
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
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete remote terminal status = %d", delResp.StatusCode)
	}
	delResp.Body.Close()
}
