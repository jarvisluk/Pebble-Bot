package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
	"bot-hub/internal/tunnel"
)

func testDesktopPlatformForGOOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "linux":
		return "linux"
	case "windows":
		return "windows"
	default:
		return runtime.GOOS
	}
}

func testOtherOSUserAgent() string {
	if runtime.GOOS == "darwin" {
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36"
	}
	return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36"
}

func testSameOSBrowserUserAgent() string {
	switch runtime.GOOS {
	case "darwin":
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36"
	case "windows":
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36"
	default:
		return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36"
	}
}

func TestIsSameMachineInteractiveClientClassification(t *testing.T) {
	newReq := func(remoteAddr string, headers map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
		r.RemoteAddr = remoteAddr
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		return r
	}

	if !isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client": "web",
		"User-Agent":      testSameOSBrowserUserAgent(),
	})) {
		t.Fatalf("expected loopback same-OS browser to be classified as same-machine interactive client")
	}

	if !isSameMachineInteractiveClient(newReq("[::1]:54321", map[string]string{
		"X-Pebble-Client":      "apple",
		headerClientPlatform:   testDesktopPlatformForGOOS(),
		"User-Agent":           "Pebble/1.0",
	})) {
		t.Fatalf("expected loopback matching desktop platform client to be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client": "android",
	})) {
		t.Fatalf("android client over adb reverse must not be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client":    "apple",
		headerClientPlatform: "ios",
	})) {
		t.Fatalf("ios client over loopback must not be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client": "web",
		"User-Agent":      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148",
	})) {
		t.Fatalf("mobile browser over loopback must not be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client": "web",
		"User-Agent":      testOtherOSUserAgent(),
	})) {
		t.Fatalf("cross-OS browser (e.g. ssh -L) must not be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"User-Agent": "Go-http-client/1.1",
	})) {
		t.Fatalf("CLI / Go HTTP client must not be classified as interactive desktop client")
	}

	if isSameMachineInteractiveClient(newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client": "web",
		"User-Agent":      testSameOSBrowserUserAgent(),
		"X-Forwarded-For": "203.0.113.10",
	})) {
		t.Fatalf("reverse-proxied browser request must not be classified as same-machine")
	}

	if isSameMachineInteractiveClient(newReq("203.0.113.10:54321", map[string]string{
		"X-Pebble-Client": "web",
		"User-Agent":      testSameOSBrowserUserAgent(),
	})) {
		t.Fatalf("remote public IP browser must not be classified as same-machine")
	}

	tsReq := newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client":    "apple",
		headerClientPlatform: testDesktopPlatformForGOOS(),
	})
	tsReq = tsReq.WithContext(context.WithValue(tsReq.Context(), viaTailscaleKey, true))
	if isSameMachineInteractiveClient(tsReq) {
		t.Fatalf("tailscale tunneled request must not be classified as same-machine direct IP")
	}

	meshReq := newReq("127.0.0.1:54321", map[string]string{
		"X-Pebble-Client":    "apple",
		headerClientPlatform: testDesktopPlatformForGOOS(),
	})
	meshReq = meshReq.WithContext(tunnel.WithPeerMeta(meshReq.Context(), tunnel.PeerMeta{Scheme: "mesh"}))
	if isSameMachineInteractiveClient(meshReq) {
		t.Fatalf("mesh tunneled request must not be classified as same-machine direct IP")
	}
}

func TestSelfControlGuardAcrossDesktopEndpoints(t *testing.T) {
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-static-tok"},"desktop":{"mode":"native"},"bots":[{"id":"a","name":"A"}]}`)
	selfHostID := srv.selfHostID()
	var inputCalls int
	srv.v2LocalHooks = &desktopV2LocalHooks{
		sendInput: func(context.Context, string, desktop.UnifiedInput) error {
			inputCalls++
			return nil
		},
		frame: func(context.Context, string, int, int) (*desktop.FrameResult, error) {
			return &desktop.FrameResult{
				JPEGBase64:    "dGVzdA==",
				ImageWidth:    640,
				ImageHeight:   360,
				LogicalWidth:  640,
				LogicalHeight: 360,
			}, nil
		},
	}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	sameHostHeaders := http.Header{
		"Authorization":      []string{"Bearer v2-static-tok"},
		"X-Pebble-Client":    []string{"web"},
		headerClientPlatform: []string{testDesktopPlatformForGOOS()},
		"User-Agent":         []string{testSameOSBrowserUserAgent()},
	}

	doJSON := func(method, path, body string, hdr http.Header) (*http.Response, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("new request %s: %v", path, err)
		}
		for k, vs := range hdr {
			for _, v := range vs {
				req.Header.Add(k, v)
			}
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	resp, meta := doJSON(http.MethodGet, "/api/meta", "", sameHostHeaders)
	if resp.StatusCode != http.StatusOK || meta["clientSameHost"] != true {
		t.Fatalf("/api/meta same-host = %d %+v, want 200 clientSameHost=true", resp.StatusCode, meta)
	}

	resp, targetsResp := doJSON(http.MethodGet, "/api/desktop/targets", "", sameHostHeaders)
	if resp.StatusCode != http.StatusOK || targetsResp["clientSameHost"] != true {
		t.Fatalf("/api/desktop/targets same-host = %d %+v", resp.StatusCode, targetsResp)
	}
	rawTargets, _ := targetsResp["targets"].([]any)
	foundLocalSelf := false
	for _, item := range rawTargets {
		m, _ := item.(map[string]any)
		if m["id"] == "local" && m["selfControl"] == true {
			foundLocalSelf = true
		}
	}
	if !foundLocalSelf {
		t.Fatalf("expected local target to carry selfControl=true: %+v", targetsResp["targets"])
	}

	resp, inputErr := doJSON(http.MethodPost, "/api/desktop/input", `{"target":"local","kind":"click","x":10,"y":10}`, sameHostHeaders)
	if resp.StatusCode != http.StatusForbidden || inputErr["code"] != ErrCodeSelfControlBlocked {
		t.Fatalf("POST /api/desktop/input same-host = %d %+v, want 403 %s", resp.StatusCode, inputErr, ErrCodeSelfControlBlocked)
	}

	resp, focusErr := doJSON(http.MethodPost, "/api/desktop/focus", `{"target":"host:`+selfHostID+`","app":"Finder"}`, sameHostHeaders)
	if resp.StatusCode != http.StatusForbidden || focusErr["code"] != ErrCodeSelfControlBlocked {
		t.Fatalf("POST /api/desktop/focus same-host = %d %+v, want 403 %s", resp.StatusCode, focusErr, ErrCodeSelfControlBlocked)
	}

	resp, claimErr := doJSON(http.MethodPost, "/api/desktop/control/claim", `{"target":"local","clientId":"self-cli","clientName":"MacBook"}`, sameHostHeaders)
	if resp.StatusCode != http.StatusForbidden || claimErr["code"] != ErrCodeSelfControlBlocked {
		t.Fatalf("POST /api/desktop/control/claim same-host = %d %+v, want 403 %s", resp.StatusCode, claimErr, ErrCodeSelfControlBlocked)
	}

	resp, _ = doJSON(http.MethodGet, "/api/desktop/frame?target=local", "", sameHostHeaders)
	if resp.StatusCode == http.StatusForbidden {
		t.Fatalf("GET /api/desktop/frame same-host should allow direct view-only fetch, got 403")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ctrlWSURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	cconn, _, err := websocket.Dial(ctx, ctrlWSURL, &websocket.DialOptions{HTTPHeader: sameHostHeaders})
	if err != nil {
		t.Fatalf("dial v2 control ws: %v", err)
	}
	defer cconn.CloseNow()
	_, rawHello, err := cconn.Read(ctx)
	if err != nil {
		t.Fatalf("read v2 control hello: %v", err)
	}
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.InputEnabled || !hello.SelfControl {
		t.Fatalf("v2 control hello = %s, want inputEnabled=false selfControl=true", string(rawHello))
	}
	if err := cconn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":7,"event":{"kind":"move","nx":0.5,"ny":0.5}}`)); err != nil {
		t.Fatalf("write blocked input: %v", err)
	}
	_, rawAck, err := cconn.Read(ctx)
	if err != nil {
		t.Fatalf("read blocked input ack: %v", err)
	}
	var ack V2InputAckMsg
	if err := json.Unmarshal(rawAck, &ack); err != nil || ack.OK || ack.Code != ErrCodeSelfControlBlocked {
		t.Fatalf("v2 control input_ack = %s, want ok=false code=%s", string(rawAck), ErrCodeSelfControlBlocked)
	}
	if err := cconn.Write(ctx, websocket.MessageText, []byte(`{"type":"clipboard_set","id":8,"text":"nope"}`)); err != nil {
		t.Fatalf("write blocked clipboard_set: %v", err)
	}
	_, rawClip, err := cconn.Read(ctx)
	if err != nil {
		t.Fatalf("read blocked clipboard ack: %v", err)
	}
	var clipAck V2ClipboardDataMsg
	if err := json.Unmarshal(rawClip, &clipAck); err != nil || clipAck.OK || clipAck.Code != ErrCodeSelfControlBlocked {
		t.Fatalf("v2 control clipboard_data = %s, want ok=false code=%s", string(rawClip), ErrCodeSelfControlBlocked)
	}

	remoteNodeReq := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	remoteNodeReq.RemoteAddr = "198.51.100.20:44321"
	remoteNodeReq.Header.Set(headerClientHostID, "peer-macbook")
	remoteNodeReq.Header.Set(headerClientNodeID, "node-macbook")
	if !srv.isSelfControlTarget(remoteNodeReq, "host:peer-macbook") {
		t.Fatalf("expected host:peer-macbook to be detected as selfControl via X-Pebble-Client-Host-Id")
	}
	if !srv.isSelfControlTarget(remoteNodeReq, "node-macbook") {
		t.Fatalf("expected node-macbook to be detected as selfControl via X-Pebble-Client-Node-Id")
	}
	if srv.isSelfControlTarget(remoteNodeReq, "host:peer-macbook:virtual:1") {
		t.Fatalf("virtual slot on same host must not be flagged as selfControl")
	}
	if srv.isSelfControlTarget(remoteNodeReq, "node:node-macbook:virtual:1") {
		t.Fatalf("virtual slot on same node must not be flagged as selfControl")
	}
	if srv.isSelfControlTarget(remoteNodeReq, "local") {
		t.Fatalf("remote client viewing hub local desktop must not be flagged as selfControl")
	}

	loopbackOtherHostHeaders := http.Header{
		"Authorization":      []string{"Bearer v2-static-tok"},
		"X-Pebble-Client":    []string{"apple"},
		headerClientPlatform: []string{testDesktopPlatformForGOOS()},
		headerClientHostID:   []string{"other-macbook-host"},
		headerClientNodeID:   []string{"node-other-macbook"},
		"User-Agent":         []string{"Pebble/1.0"},
	}
	resp, otherMeta := doJSON(http.MethodGet, "/api/meta", "", loopbackOtherHostHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/meta other-host = %d %+v, want 200", resp.StatusCode, otherMeta)
	}
	if val, ok := otherMeta["clientSameHost"].(bool); !ok || val {
		t.Fatalf("/api/meta other-host must explicitly return clientSameHost=false, got %#v", otherMeta["clientSameHost"])
	}
	resp, otherTargets := doJSON(http.MethodGet, "/api/desktop/targets", "", loopbackOtherHostHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/desktop/targets other-host = %d %+v, want 200", resp.StatusCode, otherTargets)
	}
	if val, ok := otherTargets["clientSameHost"].(bool); !ok || val {
		t.Fatalf("/api/desktop/targets other-host must explicitly return clientSameHost=false, got %#v", otherTargets["clientSameHost"])
	}
	rawOtherTargets, _ := otherTargets["targets"].([]any)
	foundLocalExplicitFalse := false
	for _, item := range rawOtherTargets {
		m, _ := item.(map[string]any)
		if m["id"] == "local" {
			if sc, ok := m["selfControl"].(bool); ok && !sc {
				foundLocalExplicitFalse = true
			}
		}
	}
	if !foundLocalExplicitFalse {
		t.Fatalf("expected local target to carry explicit selfControl=false for remote host: %+v", otherTargets["targets"])
	}
	rawOtherMachines, _ := otherTargets["machines"].([]any)
	if len(rawOtherMachines) == 0 {
		t.Fatalf("expected at least 1 machine in /api/desktop/targets")
	}
	if m0, _ := rawOtherMachines[0].(map[string]any); m0 != nil {
		if sc, ok := m0["selfControl"].(bool); !ok || sc {
			t.Fatalf("expected local machine to carry explicit selfControl=false for remote host, got %#v", m0["selfControl"])
		}
	}

	if inputCalls != 0 {
		t.Fatalf("expected 0 injected input calls on blocked selfControl paths, got %d", inputCalls)
	}
}
