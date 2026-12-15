package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDebugLogsHTTPRoundTripAndNodeForwarding(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "test-secret-token"})
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	client, authHeader := ts.Client(), "Bearer test-secret-token"
	unauthReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs", nil)
	unauthResp := tbVal(client.Do(unauthReq))(t, "unauth GET failed: %v")
	unauthResp.Body.Close()
	tbFailIf(t, unauthResp.StatusCode != http.StatusUnauthorized, "unauth status = %d, want 401", unauthResp.StatusCode)
	postBody := `{"source":"ios","sourceId":"iphone-air-1","sourceName":"iPhone Air","entries":[{"level":"warn","category":"desktop","message":"target_state offline received","fields":{"target":"node:mbp","token":"should-hide"}}]}`
	postReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/debug/logs", strings.NewReader(postBody))
	postReq.Header.Set("Authorization", authHeader)
	postReq.Header.Set("Content-Type", "application/json")
	postResp := tbVal(client.Do(postReq))(t, "POST /api/debug/logs failed: %v")
	postResp.Body.Close()
	tbFailIf(t, postResp.StatusCode != http.StatusOK, "POST status = %d, want 200", postResp.StatusCode)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/nodes/ws"
	wsConn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{authHeader}}}))(t, "node ws dial failed: %v")
	defer wsConn.CloseNow()
	helloRaw, _ := json.Marshal(node.WSFrame{Type: node.FrameHello, Payload: mustDiagJSON(t, node.WSHelloPayload{ID: "mbp-test", Name: "Luks-MacBook-Pro", OS: "darwin", Permissions: []string{node.PermDesktop}, ProtocolVersion: protocol.CurrentProtocol, Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeDesktopV2Video}})})
	tbMustf(t, wsConn.Write(ctx, websocket.MessageText, helloRaw), "write hello failed: %v")
	tbMustf(t, tbDrop2(wsConn.Read(ctx)), "read hello_ack failed: %v")
	diagRaw, _ := json.Marshal(node.WSFrame{Type: node.FrameDiagLog, Payload: mustDiagJSON(t, node.DiagLogPayload{Entries: []diaglog.Entry{{Level: "error", Category: "desktop", Message: "video tunnel capture interrupted", Fields: map[string]string{"codec": "hevc"}}}})})
	tbMustf(t, wsConn.Write(ctx, websocket.MessageText, diagRaw), "write diag_log failed: %v")
	deadline := time.Now().Add(2 * time.Second)
	var got struct {
		Entries []diaglog.Entry         `json:"entries"`
		Sources []diaglog.SourceSummary `json:"sources"`
	}
	for time.Now().Before(deadline) {
		getReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs?limit=50", nil)
		getReq.Header.Set("Authorization", authHeader)
		getResp := tbVal(client.Do(getReq))(t, "GET /api/debug/logs failed: %v")
		_ = json.NewDecoder(getResp.Body).Decode(&got)
		getResp.Body.Close()
		foundNode, foundIOS := false, false
		for _, e := range got.Entries {
			zzSet(e.Source == "node" && e.SourceID == "mbp-test" && strings.Contains(e.Message, "capture interrupted"), &foundNode, true)
			zzSet(e.Source == "ios" && e.SourceID == "iphone-air-1" && e.Fields["token"] == "[redacted]", &foundIOS, true)
		}
		if foundNode && foundIOS {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	var hasIOS, hasNode bool
	for _, e := range got.Entries {
		zzSet(e.Source == "ios" && e.Fields["token"] == "[redacted]", &hasIOS, true)
		zzSet(e.Source == "node" && e.SourceID == "mbp-test" && e.SourceName == "Luks-MacBook-Pro" && strings.Contains(e.Message, "capture interrupted"), &hasNode, true)
	}
	if !hasIOS || !hasNode {
		t.Fatalf("missing expected logs (hasIOS=%v hasNode=%v): %+v", hasIOS, hasNode, got.Entries)
	}
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/debug/logs", nil)
	delReq.Header.Set("Authorization", authHeader)
	delResp := tbVal(client.Do(delReq))(t, "DELETE /api/debug/logs failed: %v")
	delResp.Body.Close()
	tbFailIf(t, delResp.StatusCode != http.StatusOK, "DELETE status = %d, want 200", delResp.StatusCode)
	getAfter, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs", nil)
	getAfter.Header.Set("Authorization", authHeader)
	respAfter, _ := client.Do(getAfter)
	var emptyRes struct {
		Entries []diaglog.Entry `json:"entries"`
	}
	_ = json.NewDecoder(respAfter.Body).Decode(&emptyRes)
	respAfter.Body.Close()
	if len(emptyRes.Entries) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(emptyRes.Entries))
	}
}
func TestStillJPEGV2ToleratesTransientErrorsBeforeOffline(t *testing.T) {
	t.Parallel()
	srv, sampleJPEG := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0}), makeValidTestJPEG(t)
	var callCount atomic.Int32
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		pw := newPriorityWSWriter(conn, 2*time.Second)
		srv.serveStillJPEGV2Loop(ctx, cancel, conn, "node:mbp", "medium", 1280, 720, "node/v2-jpeg", desktop.TransportLAN, V2FlagRemoteFallback, func(v any) error { return pw.writeJSON(ctx, v) }, func(sctx context.Context, p []byte) (time.Duration, error) { return pw.writeBinary(sctx, p) }, func(_ context.Context, _, _ int, _ string) (v2RemoteFrame, error) {
			n := callCount.Add(1)
			switch n {
			case 1:
				return v2RemoteFrame{JPEG: sampleJPEG, Hash: "h1", State: "live", ImageWidth: 16, ImageHeight: 16, LogicalWidth: 16, LogicalHeight: 16}, nil
			case 2, 3:
				return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline, Transient: true}, errors.New("rpc timeout")
			default:
				return v2RemoteFrame{JPEG: sampleJPEG, Hash: "h2", State: "live", ImageWidth: 16, ImageHeight: 16, LogicalWidth: 16, LogicalHeight: 16}, nil
			}
		})
	}))
	defer wsSrv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http"), nil)
	tbFailIf(t, err != nil, "dial failed: %v", err)
	defer conn.CloseNow()
	binaryCount := 0
	for binaryCount < 2 {
		mt, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read failed after %d binary frames: %v", binaryCount, rerr)
		if mt == websocket.MessageText {
			tbFailIf(t, bytes.Contains(data, []byte(`"target_offline"`)), "unexpected target_offline on transient fetch blip: %s", string(data))
		} else if mt == websocket.MessageBinary {
			binaryCount++
		}
	}
}
func mustDiagJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b := tbVal(json.Marshal(v))(t, "marshal failed: %v")
	return b
}
func makeValidTestJPEG(t *testing.T) []byte {
	t.Helper()
	return []byte{0xff, 0xd8, 0xff, 0xd9}
}
