package channel

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/web"
)

func TestWebUICSPAndScopedDesktopViewerAllowed(t *testing.T) {
	if _, err := fs.Stat(web.DistFS(), "index.html"); err != nil {
		if !errors.Is(err, fs.ErrNotExist) || os.Getenv("PEBBLE_REQUIRE_WEB_DIST") == "1" {
			t.Fatalf("stat embedded index.html: %v", err)
		}
		distDir := t.TempDir()
		if werr := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html><html><body>ok</body></html>"), 0o644); werr != nil {
			t.Fatal(werr)
		}
		t.Setenv("PEBBLE_WEB_DIST_DIR", distDir)
	}
	srv, h := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self';") {
		t.Fatalf("expected strict script-src 'self' without unsafe-inline, got: %q", csp)
	}
	if !strings.Contains(csp, "img-src 'self' data: blob: https:;") {
		t.Fatalf("expected img-src to allow https:, got: %q", csp)
	}
	if !strings.Contains(csp, "connect-src 'self';") {
		t.Fatalf("expected tightened connect-src 'self', got: %q", csp)
	}

	botTok := h.GetOrIssueBotToken("alpha")
	vReq := httptest.NewRequest(http.MethodGet, "/api/desktop/viewer?botId=alpha", nil)
	vReq.Host = "127.0.0.1:3789"
	vReq.Header.Set("Authorization", "Bearer "+botTok)
	vRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(vRec, vReq)
	if vRec.Code != http.StatusOK {
		t.Fatalf("bot scoped token GET /api/desktop/viewer = %d %s, want 200", vRec.Code, vRec.Body.String())
	}
}

func TestScopedExecOverwritesIsolationFieldsAndComputerUseDeviceBinding(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},
		"bots":[
			{"id":"alpha","name":"Alpha","browserMode":"isolated","desktopTarget":"node-a:virtual:slot-alpha"}
		]
	}`)

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))
	defer wsSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	hello, _ := json.Marshal(node.WSFrame{
		Type: node.FrameHello,
		Payload: mustMarshalChannelJSON(node.WSHelloPayload{
			ID:           "node-a",
			OS:           "linux",
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermDesktop},
			Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeExecEnv, protocol.CapNodeBrowserProfile, protocol.CapNodeVirtualSlots},
		}),
	})
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		t.Fatal(err)
	}
	_, _, err = conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}

	gotArgsCh := make(chan map[string]any, 2)
	go func() {
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(raw, &f) != nil || f.Type != node.FrameRPCCall {
				continue
			}
			var cmd node.Command
			_ = json.Unmarshal(f.Payload, &cmd)
			var m map[string]any
			_ = json.Unmarshal(cmd.Args, &m)
			gotArgsCh <- m
			resFrame, _ := json.Marshal(node.WSFrame{
				Type:    node.FrameRPCResult,
				Payload: mustMarshalChannelJSON(node.Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "ok"}),
			})
			_ = conn.Write(ctx, websocket.MessageText, resFrame)
		}
	}()

	alphaTok := h.GetOrIssueBotToken("alpha")
	spoofBody := `{
		"action":"exec",
		"botId":"victim",
		"args":{
			"command":"echo hi",
			"browserProfileBotId":"..",
			"desktopSlot":"victim-slot",
			"env":{
				"PEBBLE_BOT_ID":"victim",
				"BOT_HUB_BOT_ID":"victim",
				"AGENT_BROWSER_SESSION":"bot-victim",
				"AGENT_BROWSER_PROFILE":"/tmp/attacker-profile"
			}
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/nodes/node-a/call", strings.NewReader(spoofBody))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+alphaTok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped node call status = %d: %s", rec.Code, rec.Body.String())
	}

	got := <-gotArgsCh
	envMap, _ := got["env"].(map[string]any)
	if envMap["PEBBLE_BOT_ID"] != "alpha" || envMap["AGENT_BROWSER_SESSION"] != "bot-alpha" {
		t.Fatalf("expected overwritten PEBBLE_BOT_ID/AGENT_BROWSER_SESSION, got env=%#v", envMap)
	}
	if _, hasLegacy := envMap["BOT_HUB_BOT_ID"]; hasLegacy {
		t.Fatalf("expected BOT_HUB_BOT_ID stripped, got env=%#v", envMap)
	}
	if _, hasProfile := envMap["AGENT_BROWSER_PROFILE"]; hasProfile {
		t.Fatalf("expected caller-supplied AGENT_BROWSER_PROFILE stripped, got env=%#v", envMap)
	}
	if got["browserProfileBotId"] != "alpha" || got["desktopSlot"] != "slot-alpha" {
		t.Fatalf("expected overwritten browserProfileBotId=alpha & desktopSlot=slot-alpha, got %#v", got)
	}

	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "alpha",
		TaskID:   "tsk-cu",
		DeviceID: "node:node-a:virtual:slot-cu",
		Role:     "computer_use",
	})
	cuReq := httptest.NewRequest(http.MethodPost, "/api/nodes/_default/call", strings.NewReader(`{"action":"exec","args":{"command":"id","desktopSlot":"other"}}`))
	cuReq.Host = "127.0.0.1:3789"
	cuReq.Header.Set("Authorization", "Bearer "+cuTok)
	cuRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(cuRec, cuReq)
	if cuRec.Code != http.StatusOK {
		t.Fatalf("computer_use _default call status = %d: %s", cuRec.Code, cuRec.Body.String())
	}
	gotCU := <-gotArgsCh
	if gotCU["desktopSlot"] != "slot-cu" {
		t.Fatalf("expected computer_use desktopSlot=slot-cu, got %#v", gotCU)
	}
}

func TestDeviceTokenNodeIDBindingAndTailscaleEnvRefRejection(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{
			"host":"127.0.0.1",
			"port":3789,
			"apiToken":"master-tok",
			"deviceTokens":[
				{"id":"tok-a","nodeId":"studio-a","token":"secret-a","scopes":["node"]},
				{"id":"tok-b","token":"secret-b","scopes":["node"]}
			]
		},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)

	reqA := httptest.NewRequest(http.MethodGet, "/api/nodes/ws", nil)
	reqA.Header.Set("Authorization", "Bearer secret-a")
	pA, _, ok := srv.authenticateRequest(reqA, true)
	if !ok {
		t.Fatal("expected secret-a to authenticate on /api/nodes/ws")
	}
	naA := srv.nodeAuthForRequest(reqA.WithContext(withAuthPrincipal(reqA.Context(), pA)))
	if naA.AllowedNodeID != "studio-a" {
		t.Fatalf("expected AllowedNodeID=studio-a, got %+v", naA)
	}

	reqB := httptest.NewRequest(http.MethodGet, "/api/nodes/ws", nil)
	reqB.Header.Set("Authorization", "Bearer secret-b")
	pB, _, ok := srv.authenticateRequest(reqB, true)
	if !ok {
		t.Fatal("expected secret-b to authenticate on /api/nodes/ws")
	}
	naB := srv.nodeAuthForRequest(reqB.WithContext(withAuthPrincipal(reqB.Context(), pB)))
	if !naB.ForbiddenNodeIDs["studio-a"] {
		t.Fatalf("expected studio-a in tok-b ForbiddenNodeIDs, got %+v", naB.ForbiddenNodeIDs)
	}

	for _, tc := range []struct{ path, body string }{
		{"/api/tailcat", `{"apiToken":"${MY_SECRET}"}`},
		{"/api/tailscale", `{"apiToken":"${MY_SECRET}"}`},
		{"/api/tailscale", `{"authKey":"${TS_AUTH_KEY}"}`},
		{"/api/tailscale", `{"controlUrl":"${TS_CTRL_URL}"}`},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Authorization", "Bearer master-tok")
		w := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("POST %s %s = %d %s, want 400", tc.path, tc.body, w.Code, w.Body.String())
		}
	}

	cfgPath := h.Config().ConfigPath
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	_ = json.Unmarshal(rawCfg, &doc)
	httpObj, _ := doc["http"].(map[string]any)
	httpObj["tailscale"] = map[string]any{
		"enabled":    false,
		"controlUrl": "${TS_HEADSCALE_URL}",
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	srv.cfgMu.Lock()
	srv.cfg.Tailscale = &config.TailscaleConfig{Enabled: false, ControlURL: "https://hs.example.com"}
	srv.cfgMu.Unlock()

	rKeep := httptest.NewRequest(http.MethodPost, "/api/tailscale", strings.NewReader(`{"controlUrl":"https://hs.example.com","hostname":"my-box"}`))
	rKeep.Host = "127.0.0.1:3789"
	rKeep.Header.Set("Authorization", "Bearer master-tok")
	wKeep := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(wKeep, rKeep)
	if wKeep.Code != http.StatusOK {
		t.Fatalf("POST /api/tailscale status = %d: %s", wKeep.Code, wKeep.Body.String())
	}
	afterDisk, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(afterDisk), "${TS_HEADSCALE_URL}") {
		t.Fatalf("POST /api/tailscale clobbered ${TS_HEADSCALE_URL} on disk:\n%s", string(afterDisk))
	}
}

func TestSyncPeerPullRoutesThroughHubApplyPortableBundle(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)

	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{
				Version: 1,
				Bots: []config.PortableBotConfig{
					{ID: "alpha", Name: "Alpha"},
					{ID: "beta", Name: "Beta"},
				},
			})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{"hostId": "peer-host", "files": []any{}})
		case "/api/sync/delta":
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": []any{}, "routineRuns": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/sync/peer/pull", strings.NewReader(`{"peerUrl":"`+peer.URL+`"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer master-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/peer/pull status = %d: %s", rec.Code, rec.Body.String())
	}

	if _, ok := h.GetBot("beta"); !ok {
		t.Fatal("expected POST /api/sync/peer/pull to start live lane for synced bot beta via Hub.ApplyPortableBundle")
	}
	if _, err := os.Stat(filepath.Join(h.Config().ProjectRoot, "workspaces", "beta")); err != nil {
		t.Fatalf("expected workspace created for synced bot beta: %v", err)
	}
}

func TestFetchGridThumbFallsBackOnUnsupportedNodeAction(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)

	framePayload := `{"jpegBase64":"aGVsbG8="}`

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))
	defer wsSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	hello, _ := json.Marshal(node.WSFrame{
		Type: node.FrameHello,
		Payload: mustMarshalChannelJSON(node.WSHelloPayload{
			ID:          "old-node",
			OS:          "linux",
			Permissions: []string{node.PermDesktop},
		}),
	})
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		t.Fatal(err)
	}
	_, _, _ = conn.Read(ctx)

	go func() {
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(raw, &f) != nil || f.Type != node.FrameRPCCall {
				continue
			}
			var cmd node.Command
			_ = json.Unmarshal(f.Payload, &cmd)
			var res node.Result
			if cmd.Action == "desktop_thumb" {
				res = node.Result{CallID: cmd.CallID, NodeID: "old-node", OK: false, Error: `unsupported action "desktop_thumb"`}
			} else if cmd.Action == "desktop_frame" {
				res = node.Result{CallID: cmd.CallID, NodeID: "old-node", OK: true, Output: framePayload}
			}
			resFrame, _ := json.Marshal(node.WSFrame{
				Type:    node.FrameRPCResult,
				Payload: mustMarshalChannelJSON(res),
			})
			_ = conn.Write(ctx, websocket.MessageText, resFrame)
		}
	}()

	rawBytes, _, stateStr, _, ferr := srv.fetchGridThumb(ctx, "", "node:old-node", 640, 60, "")
	if ferr != nil || stateStr != "live" || string(rawBytes) != "hello" {
		t.Fatalf("expected fallback to desktop_frame on unsupported action: bytes=%q state=%q err=%v", string(rawBytes), stateStr, ferr)
	}
}

func mustMarshalChannelJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
