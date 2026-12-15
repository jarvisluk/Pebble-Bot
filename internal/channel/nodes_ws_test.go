package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNodeWSAuthAndDeviceTokens(t *testing.T) {
	devSecret, hashBytes := "device-plain-secret", sha256.Sum256([]byte("device-hashed-secret"))
	hashHex := "sha256:" + hex.EncodeToString(hashBytes[:])
	srv, h := newTestServer(
		t,
		`{
		"http": {
			"host": "127.0.0.1",
			"port": 0,
			"apiToken": "admin-secret",
			"deviceTokens": [
				{"id": "dev-plain", "name": "Studio", "token": "`+devSecret+`", "scopes": ["node"]},
				{"id": "dev-hash", "name": "Laptop", "tokenHash": "`+hashHex+`", "scopes": ["node:agent"]},
				{"id": "dev-revoked", "name": "Old", "token": "revoked-secret", "revoked": true}
			]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/nodes/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	tbFailIf(t, err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized), "expected 401 for unauthenticated WS dial, err=%v resp=%v", err, resp)
	_, resp, err = websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer revoked-secret"}}})
	tbFailIf(t, err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized), "expected 401 for revoked device token, err=%v resp=%v", err, resp)
	botsReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/bots", nil)
	botsReq.Header.Set("Authorization", "Bearer "+devSecret)
	botsResp := tbVal(http.DefaultClient.Do(botsReq))(t)
	_ = botsResp.Body.Close()
	tbFailIf(t, botsResp.StatusCode != http.StatusUnauthorized, "expected 401 for node-scoped token on /api/bots, got %d", botsResp.StatusCode)
	fake, hreg := &stubHTTPTestHarness{}, harness.NewRegistry()
	hreg.Register(fake)
	_ = hreg
	agent := node.NewAgent(node.AgentOptions{
		NodeID: "laptop-1", Name: "Laptop 1", BaseURL: ts.URL, Token: "device-hashed-secret", Permissions: []string{node.PermExec, node.PermAgent}, Enabled: true,
		ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo {
			return []node.NodeHarnessInfo{{Kind: "opencode", Installed: true, AuthStatus: "ready"}}
		},
	})
	defer agent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("laptop-1"); ok && info.Connected && info.Transport == "ws" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	info, ok := h.Nodes().Get("laptop-1")
	tbFailIf(t, !ok || !info.Connected || info.Transport != "ws", "expected laptop-1 connected via ws, got %+v (ok=%v)", info, ok)
	setReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/settings", nil)
	setReq.Header.Set("Authorization", "Bearer device-hashed-secret")
	setResp := tbVal(http.DefaultClient.Do(setReq))(t)
	_ = setResp.Body.Close()
	tbFailIf(t, setResp.StatusCode != http.StatusUnauthorized, "expected 401 for node:agent token on /api/settings, got %d", setResp.StatusCode)
	_ = config.DeviceTokenConfig{}
}
