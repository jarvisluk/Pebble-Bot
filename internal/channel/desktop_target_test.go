package channel

import (
	"bot-hub/internal/hub"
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

func TestDesktopTargetHTTP(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"desktopHarness": "opencode",
		"desktopModel": "anthropic/claude-haiku-4-5",
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = h.Nodes().Poll(ctx, node.PollRequest{ID: "macbook", Name: "MacBook Pro", OS: "darwin", Arch: "arm64", Permissions: []string{node.PermDesktop}}, 2*time.Second)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var connected bool
		for _, n := range h.Nodes().List() {
			if n.ID == "macbook" && n.Connected {
				connected = true
				break
			}
		}
		if connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec, req := httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/desktop/targets status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var targetsResp struct {
		ActiveTarget hub.ActiveDesktopTarget `json:"activeTarget"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &targetsResp))
	wantSelfTarget := "host:" + s.selfHostID()
	tbFailIf(t, targetsResp.ActiveTarget.Target != wantSelfTarget || targetsResp.ActiveTarget.Temporary, "expected initial self target %s, got %+v", wantSelfTarget, targetsResp.ActiveTarget)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/desktop/target", strings.NewReader(`{"target":"macbook","ttlMinutes":15}`))
	s.handleDesktopTargetSet(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PUT /api/desktop/target status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var setResp struct {
		ActiveTarget hub.ActiveDesktopTarget `json:"activeTarget"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &setResp))
	tbFailIf(t, setResp.ActiveTarget.Target != "macbook" || !setResp.ActiveTarget.Temporary, "expected temporary macbook target, got %+v", setResp.ActiveTarget)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/desktop/target", strings.NewReader(`{"target":"local"}`))
	s.handleDesktopTargetSet(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PUT /api/desktop/target local status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &setResp))
	tbFailIf(t, setResp.ActiveTarget.Target != wantSelfTarget || setResp.ActiveTarget.Temporary, "expected canonical self target %s, got %+v", wantSelfTarget, setResp.ActiveTarget)
}
func TestBotBindingHTTPAndNodeExecForwarding(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"desktopHarness": "opencode",
		"desktopModel": "anthropic/claude-haiku-4-5",
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	rec, req := httptest.NewRecorder(), httptest.NewRequest(http.MethodPatch, "/api/bots/a", strings.NewReader(`{"desktopTarget":"linux-box","browserMode":"isolated"}`))
	req.SetPathValue("id", "a")
	s.handleUpdateBot(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PATCH /api/bots/a status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var botResp struct {
		DesktopTarget string `json:"desktopTarget"`
		BrowserMode   string `json:"browserMode"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &botResp))
	tbFailIf(t, botResp.DesktopTarget != "linux-box" || botResp.BrowserMode != "isolated", "unexpected updated bot fields: %+v", botResp)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/desktop/task", strings.NewReader(`{"botId":"a","goal":"check"}`))
	s.handleDesktopTask(rec, req)
	tbLazyF(t, rec.Code != http.StatusServiceUnavailable, "expected 503 for offline bound node, got status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gotCmdCh := make(chan node.Command, 1)
	go func() {
		if cmd, err := h.Nodes().Poll(ctx, node.PollRequest{ID: "linux-box", Name: "Linux Box", OS: "linux", Arch: "amd64", Permissions: []string{node.PermExec, node.PermDesktop}, ProtocolVersion: protocol.CurrentProtocol, Capabilities: []string{protocol.CapNodeExecEnv, protocol.CapNodeBrowserProfile, protocol.CapNodeVirtualSlots}}, 2*time.Second); err == nil && cmd != nil {
			gotCmdCh <- *cmd
			_ = h.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "linux-box", OK: true, Output: "done"})
		}
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var connected bool
		for _, n := range h.Nodes().List() {
			if n.ID == "linux-box" && n.Connected {
				connected = true
				break
			}
		}
		if connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"virtualSupported":true`), "expected virtualSupported=true for linux node, body=%s", func() []any { return []any{rec.Body.String()} })
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/nodes/_default/call", strings.NewReader(`{"botId":"a","action":"exec","args":{"command":"agent-browser get url"}}`))
	req.SetPathValue("id", "_default")
	s.handleNodeCall(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "handleNodeCall status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	select {
	case cmd := <-gotCmdCh:
		var args struct {
			Env                 map[string]string `json:"env"`
			BrowserProfileBotID string            `json:"browserProfileBotId"`
		}
		tbMust(t, json.Unmarshal(cmd.Args, &args))
		tbFailIf(t, args.Env["AGENT_BROWSER_SESSION"] != "bot-a" || args.BrowserProfileBotID != "a", "unexpected forwarded exec args: %+v", args)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for node exec command")
	}
}
