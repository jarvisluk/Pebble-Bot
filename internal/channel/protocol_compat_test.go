package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealthzRemainsMinimalAndAuthEndpointsExposeProtocol(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "secret-tok"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	hReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	hReq.Host = "127.0.0.1:3789"
	hRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(hRec, hReq)
	tbFailIf(t, hRec.Code != http.StatusOK, "/healthz status = %d, want 200", hRec.Code)
	tbLazyF(t, strings.TrimSpace(hRec.Body.String()) != `{"ok":true}`, "/healthz body = %q, want {\"ok\":true}", func() []any { return []any{hRec.Body.String()} })
	if got := hRec.Header().Get(protocol.HeaderProtocol); got != "" {
		t.Fatalf("/healthz leaked %s=%q", protocol.HeaderProtocol, got)
	}
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(unauthRec, unauthReq)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "unauth /api/meta status = %d, want 401", unauthRec.Code)
	if got := unauthRec.Header().Get(protocol.HeaderProtocol); got != "" {
		t.Fatalf("unauth /api/meta leaked %s=%q", protocol.HeaderProtocol, got)
	}
	botsReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	botsReq.Host = "127.0.0.1:3789"
	botsReq.Header.Set("Authorization", "Bearer secret-tok")
	botsRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(botsRec, botsReq)
	tbLazyF(t, botsRec.Code != http.StatusOK, "/api/bots status = %d body=%s", func() []any { return []any{botsRec.Code, botsRec.Body.String()} })
	if got := botsRec.Header().Get(protocol.HeaderProtocol); got != "2" {
		t.Fatalf("/api/bots %s = %q, want 2", protocol.HeaderProtocol, got)
	}
	var botsResp struct {
		Server protocol.ServerInfo `json:"server"`
	}
	tbMust(t, json.Unmarshal(botsRec.Body.Bytes(), &botsResp))
	tbFailIf(t, botsResp.Server.ProtocolVersion != protocol.CurrentProtocol || !protocol.HasCapability(botsResp.Server.Capabilities, protocol.CapBotDesktopBinding), "unexpected server info in /api/bots: %+v", botsResp.Server)
	metaReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	metaReq.Host = "127.0.0.1:3789"
	metaReq.Header.Set("Authorization", "Bearer secret-tok")
	metaRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(metaRec, metaReq)
	tbLazyF(t, metaRec.Code != http.StatusOK, "/api/meta status = %d body=%s", func() []any { return []any{metaRec.Code, metaRec.Body.String()} })
	var metaInfo protocol.ServerInfo
	tbMust(t, json.Unmarshal(metaRec.Body.Bytes(), &metaInfo))
	tbFailIf(t, metaInfo.ProtocolVersion != protocol.CurrentProtocol || len(metaInfo.Capabilities) == 0, "unexpected /api/meta info: %+v", metaInfo)
}
func TestLegacyRemoteNodeFallbacksAndUpgradeProtection(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A", "harness": "opencode", "browserMode": "isolated"}]
	}`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			cmd, err := h.Nodes().Poll(ctx, node.PollRequest{ID: "legacy-linux", Name: "Legacy Linux", OS: "linux", Arch: "amd64", Permissions: []string{node.PermExec, node.PermDesktop}}, 2*time.Second)
			if err != nil || cmd == nil {
				continue
			}
			switch cmd.Action {
			case "desktop_status":
				raw, _ := json.Marshal(desktop.HostStatus{Platform: "linux", Supported: true, ScreenRecording: "granted", Accessibility: "denied"})
				_ = h.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "legacy-linux", OK: true, Output: string(raw)})
			case "exec":
				_ = h.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "legacy-linux", OK: true, Output: string(cmd.Args)})
			default:
				_ = h.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "legacy-linux", OK: false, Error: "unsupported action"})
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := h.Nodes().Get("legacy-linux"); ok && n.Connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	n, ok := h.Nodes().Get("legacy-linux")
	tbFailIf(t, !ok || n.ProtocolVersion != 1 || !n.IsOutdated(), "expected normalized legacy node protocol=1 outdated=true, got %+v (ok=%v)", n, ok)
	rec, req := httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/desktop/targets status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var targetsResp struct {
		Targets []struct {
			ID               string `json:"id"`
			VirtualSupported bool   `json:"virtualSupported"`
			ProtocolVersion  int    `json:"protocolVersion"`
			Outdated         bool   `json:"outdated"`
		} `json:"targets"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &targetsResp))
	var found bool
	for _, tr := range targetsResp.Targets {
		if tr.ID == "legacy-linux" {
			found = true
			tbFailIf(t, tr.VirtualSupported || tr.ProtocolVersion != 1 || !tr.Outdated, "unexpected legacy target entry: %+v", tr)
		}
	}
	tbLazyF(t, !found, "legacy-linux missing from targets: %+v", func() []any { return []any{targetsResp.Targets} })
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/desktop/target", strings.NewReader(`{"target":"legacy-linux:virtual:a"}`))
	s.handleDesktopTargetSet(rec, req)
	tbLazyF(t, rec.Code != http.StatusUnprocessableEntity, "PUT virtual target on legacy node = %d, want 422, body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbLazyF(t, !strings.Contains(rec.Body.String(), protocol.ErrCodeNodeUpgradeRequired), "expected %s in body=%s", func() []any { return []any{protocol.ErrCodeNodeUpgradeRequired, rec.Body.String()} })
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/permissions?target=legacy-linux", nil)
	s.handleDesktopPermissions(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET permissions fallback status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var permResp desktop.PermissionsResponse
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &permResp))
	tbFailIf(t, permResp.Platform != "linux" || len(permResp.Items) != 2 || permResp.Items[0].ID != "screen_recording" || permResp.Items[0].Status != "granted" || permResp.Items[1].ID != "accessibility" || permResp.Items[1].Status != "denied", "unexpected synthesized permissions: %+v", permResp)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/desktop/power", strings.NewReader(`{"target":"legacy-linux","action":"wake"}`))
	s.handleDesktopPower(rec, req)
	tbLazyF(t, rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), protocol.ErrCodeNodeUpgradeRequired), "POST power on legacy node = %d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/nodes/legacy-linux/call", strings.NewReader(`{"botId":"a","action":"exec","args":{"command":"echo ok"}}`))
	req.SetPathValue("id", "legacy-linux")
	s.handleNodeCall(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "node_exec on legacy node = %d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var execRes node.Result
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &execRes))
	tbFailIf(t, !execRes.OK || strings.Contains(execRes.Output, "browserProfileBotId"), "unexpected exec result on legacy node: %+v", execRes)
}
