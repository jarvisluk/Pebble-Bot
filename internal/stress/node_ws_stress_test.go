package stress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockWSNode struct {
	nodeID, wsURL, token string
	cancel               context.CancelFunc
	done                 chan struct{}
	calls                atomic.Int64
}

func startMockWSNode(t testing.TB, parentCtx context.Context, wsURL, token, nodeID string) (*mockWSNode, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(parentCtx)
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
	if err != nil {
		cancel()
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	helloPayload, _ := json.Marshal(node.WSHelloPayload{ID: nodeID, Name: "Mock " + nodeID, OS: "darwin", Arch: "arm64", Hostname: nodeID + ".local", Permissions: []string{node.PermExec, node.PermFiles}, ProtocolVersion: protocol.CurrentProtocol, Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeExecEnv}, Version: "stress-1.0"})
	helloFrame, _ := json.Marshal(node.WSFrame{Type: node.FrameHello, Payload: helloPayload})
	wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
	err = conn.Write(wctx, websocket.MessageText, helloFrame)
	wcancel()
	if err != nil {
		_ = conn.CloseNow()
		cancel()
		return nil, err
	}
	rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
	_, ackBytes, err := conn.Read(rctx)
	rcancel()
	if err != nil {
		_ = conn.CloseNow()
		cancel()
		return nil, err
	}
	var ackFrame node.WSFrame
	var ack node.WSHelloAckPayload
	if json.Unmarshal(ackBytes, &ackFrame) != nil || ackFrame.Type != node.FrameHelloAck || json.Unmarshal(ackFrame.Payload, &ack) != nil || !ack.OK {
		_ = conn.CloseNow()
		cancel()
		return nil, fmt.Errorf("hello_ack rejected: %s", string(ackBytes))
	}
	m := &mockWSNode{nodeID: nodeID, wsURL: wsURL, token: token, cancel: cancel, done: make(chan struct{})}
	var writeMu sync.Mutex
	writeFrame := func(frameType string, payload any) error {
		p, _ := json.Marshal(payload)
		raw, _ := json.Marshal(node.WSFrame{Type: frameType, Payload: p})
		writeMu.Lock()
		defer writeMu.Unlock()
		fwCtx, fwCancel := context.WithTimeout(ctx, 3*time.Second)
		defer fwCancel()
		return conn.Write(fwCtx, websocket.MessageText, raw)
	}
	go func() {
		defer close(m.done)
		defer conn.CloseNow()
		var handlerWG sync.WaitGroup
		defer handlerWG.Wait()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(data, &f) != nil {
				continue
			}
			switch f.Type {
			case node.FramePing:
				var p node.WSPingPayload
				_ = json.Unmarshal(f.Payload, &p)
				_ = writeFrame(node.FramePong, p)
			case node.FrameRPCCall:
				var cmd node.Command
				if json.Unmarshal(f.Payload, &cmd) != nil {
					continue
				}
				m.calls.Add(1)
				handlerWG.Add(1)
				go func(c node.Command) {
					defer handlerWG.Done()
					_ = writeFrame(node.FrameRPCResult, node.Result{CallID: c.CallID, NodeID: nodeID, OK: true, Output: "ok:" + nodeID + ":" + c.CallID})
				}(cmd)
			}
		}
	}()
	return m, nil
}
func (m *mockWSNode) Close() {
	if m == nil {
		return
	}
	m.cancel()
	<-m.done
}
func TestNodeRegistryWSRPCAuthAndFuzzStress(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	heavy := isHeavy()
	const adminToken, plainDevTok, hashDevTok, revokedTok = "stress-node-admin-token", "stress-dev-plain-token", "stress-dev-hash-token", "stress-dev-revoked-token"
	nodeCount, rpcWorkers, rpcIters, churnIters, fuzzBursts := 4, 12, 50, 8, 25
	tbIf(heavy, func() { nodeCount, rpcWorkers, rpcIters, churnIters, fuzzBursts = 8, 24, 120, 20, 60 })
	baseGoroutines, memBefore, tmp := goroutineBaseline(), readMemSnap(), t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	wsBot := filepath.Join(tmp, "workspaces", "node-bot")
	if err := os.MkdirAll(wsBot, 0o755); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	hSum := sha256.Sum256([]byte(hashDevTok))
	hashSpec, reg := "sha256:"+hex.EncodeToString(hSum[:]), harness.NewRegistry()
	reg.Register(&stressMockHarness{kind: "stress-mock"})
	httpCfg := config.HTTPConfig{Host: "127.0.0.1", APIToken: adminToken, DeviceTokens: []config.DeviceTokenConfig{{ID: "dt-plain", Name: "Plain Node", NodeID: "dev-plain-node", Token: plainDevTok, Scopes: []string{"node"}}, {ID: "dt-hash", Name: "Hash Node", NodeID: "dev-hash-node", TokenHash: hashSpec, Scopes: []string{"node:agent"}}, {ID: "dt-revoked", Name: "Revoked", NodeID: "dev-revoked-node", Token: revokedTok, Scopes: []string{"node"}, Revoked: true}}}
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "state", "hub.db"), MessagesDir: filepath.Join(tmp, "state", "messages"), HTTP: httpCfg, Bots: []config.BotConfig{{ID: "node-bot", Name: "Node Bot", Workspace: wsBot, Harness: "stress-mock"}}}
	h := hub.New(cfg, store, msgStore, reg)
	h.Nodes().SetDisconnectGracePeriod(0)
	iso := startIsolatedHTTPServer(t, h, httpCfg)
	wsURL := "ws" + strings.TrimPrefix(iso.BaseURL, "http") + "/api/nodes/ws"
	httpClient, httpTr := newIsolatedHTTPClient(5*time.Second, rpcWorkers*2)
	var fuzzChecked atomic.Int64
	{
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, resp, err := websocket.Dial(ctx, wsURL, nil)
		cancel()
		fuzzChecked.Add(1)
		tbFailIf(t, err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized), "unauth WS dial: err=%v resp=%v, want 401", err, resp)
	}
	{
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + revokedTok}}})
		cancel()
		fuzzChecked.Add(1)
		tbFailIf(t, err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized), "revoked device token WS dial: err=%v resp=%v, want 401", err, resp)
	}
	for _, path := range []string{"/api/bots", "/api/settings"} {
		req, _ := http.NewRequest(http.MethodGet, iso.BaseURL+path, nil)
		req.Header.Set("Authorization", "Bearer "+plainDevTok)
		resp, err := httpClient.Do(req)
		tbFailIf(t, err != nil, "scoped GET %s: %v", path, err)
		_ = resp.Body.Close()
		fuzzChecked.Add(1)
		tbFailIf(t, resp.StatusCode != http.StatusUnauthorized, "node-scoped token GET %s status=%d, want 401", path, resp.StatusCode)
	}
	{
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + plainDevTok}}})
		if err != nil {
			cancel()
			t.Fatalf("dial with valid plainDevTok failed: %v", err)
		}
		badHello, _ := json.Marshal(node.WSFrame{Type: node.FrameHello, Payload: json.RawMessage(`{"id":"dev-hash-node","permissions":["exec"]}`)})
		_ = conn.Write(ctx, websocket.MessageText, badHello)
		_, data, rerr := conn.Read(ctx)
		_ = conn.CloseNow()
		cancel()
		fuzzChecked.Add(1)
		if rerr == nil {
			var f node.WSFrame
			var ack node.WSHelloAckPayload
			tbFailIf(t, json.Unmarshal(data, &f) == nil && json.Unmarshal(f.Payload, &ack) == nil && ack.OK, "spoofed nodeId was accepted for device token!")
		}
	}
	rootCtx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	steadyIDs, churnIDs := make([]string, 0, nodeCount/2+2), make([]string, 0, nodeCount/2)
	var activeNodesMu sync.Mutex
	activeNodes := make(map[string]*mockWSNode)
	for _, spec := range []struct{ id, tok string }{{"dev-plain-node", plainDevTok}, {"dev-hash-node", hashDevTok}} {
		n, err := startMockWSNode(t, rootCtx, wsURL, spec.tok, spec.id)
		tbLazyF(t, err != nil, "start device-bound WS node %s: %v", func() []any { return []any{spec.id, err} })
		activeNodes[spec.id], steadyIDs = n, append(steadyIDs, spec.id)
	}
	for i := range nodeCount {
		id := fmt.Sprintf("ws-node-%02d", i+1)
		n, err := startMockWSNode(t, rootCtx, wsURL, adminToken, id)
		tbFailIf(t, err != nil, "start WS node %s: %v", id, err)
		if activeNodes[id] = n; i < nodeCount/2 {
			steadyIDs = append(steadyIDs, id)
		} else {
			churnIDs = append(churnIDs, id)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		allOK := true
		for id := range activeNodes {
			if info, ok := h.Nodes().Get(id); !ok || !info.Connected || info.Transport != "ws" {
				allOK = false
				break
			}
		}
		if allOK {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	var rpcDirectLat, rpcHTTPLat = newLatencyRecorder(rpcWorkers * rpcIters), newLatencyRecorder(rpcWorkers * rpcIters)
	var rpcDirectOK, rpcHTTPOK, rpcSteadyErrs, rpcChurnOK, rpcChurnFailFst, rpcChurnTimeout, churnReconnects, fuzzRejects atomic.Int64
	start := time.Now()
	var wg sync.WaitGroup
	for w := range rpcWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range rpcIters {
				nid := steadyIDs[(worker+i)%len(steadyIDs)]
				if i%3 == 0 {
					t0 := time.Now()
					body, _ := json.Marshal(map[string]any{"action": "exec", "args": map[string]string{"command": fmt.Sprintf("echo %d-%d", worker, i)}, "timeoutSec": 5})
					req, _ := http.NewRequest(http.MethodPost, iso.BaseURL+"/api/nodes/"+nid+"/call", bytes.NewReader(body))
					req.Header.Set("Authorization", "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					resp, err := httpClient.Do(req)
					dur := time.Since(t0)
					if err != nil {
						rpcSteadyErrs.Add(1)
						continue
					}
					raw, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					var res node.Result
					if resp.StatusCode == http.StatusOK && json.Unmarshal(raw, &res) == nil && res.OK && strings.HasPrefix(res.Output, "ok:"+nid+":") {
						rpcHTTPOK.Add(1)
						rpcHTTPLat.Record(dur)
					} else {
						rpcSteadyErrs.Add(1)
					}
					continue
				}
				t0 := time.Now()
				res, resolved, err := h.Nodes().Call(rootCtx, nid, "exec", map[string]string{"command": "ping"}, 5*time.Second)
				if dur := time.Since(t0); err != nil || resolved != nid || res == nil || !res.OK || !strings.HasPrefix(res.Output, "ok:"+nid+":") {
					rpcSteadyErrs.Add(1)
				} else {
					rpcDirectOK.Add(1)
					rpcDirectLat.Record(dur)
				}
			}
		}(w)
	}
	churnDone := make(chan struct{})
	var churnLoadWG sync.WaitGroup
	for _, cid := range churnIDs {
		churnLoadWG.Add(1)
		go func(nid string) {
			defer churnLoadWG.Done()
			for {
				select {
				case <-churnDone:
					return
				default:
				}
				if res, _, err := h.Nodes().Call(rootCtx, nid, "exec", map[string]string{"command": "churn"}, 3*time.Second); err == nil && res != nil && res.OK {
					rpcChurnOK.Add(1)
				} else if err != nil && strings.Contains(err.Error(), "timed out") {
					rpcChurnTimeout.Add(1)
				} else {
					rpcChurnFailFst.Add(1)
				}
				time.Sleep(2 * time.Millisecond)
			}
		}(cid)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(churnDone)
		for i := range churnIters {
			nid := churnIDs[i%len(churnIDs)]
			activeNodesMu.Lock()
			old := activeNodes[nid]
			delete(activeNodes, nid)
			activeNodesMu.Unlock()
			tbIf(old != nil, func() { old.Close() })
			time.Sleep(8 * time.Millisecond)
			if reconn, err := startMockWSNode(t, rootCtx, wsURL, adminToken, nid); err == nil {
				activeNodesMu.Lock()
				activeNodes[nid] = reconn
				activeNodesMu.Unlock()
				churnReconnects.Add(1)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		badFirstFrames := [][]byte{[]byte(`not-json-at-all`), []byte(`{"type":"rpc_result","payload":{}}`), []byte(`{"type":"hello","payload":"not-an-object"}`), []byte(`{"type":"hello","payload":{"id":"../escape","permissions":["exec"]}}`), []byte(`{"type":"hello","payload":{"id":"","permissions":["exec"]}}`), []byte(`{"type":"hello","payload":{"id":"bad id with spaces","permissions":["exec"]}}`)}
		for i := range fuzzBursts {
			fctx, fcancel := context.WithTimeout(rootCtx, 3*time.Second)
			conn, _, err := websocket.Dial(fctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + adminToken}}})
			if err == nil {
				payload := badFirstFrames[i%len(badFirstFrames)]
				_ = conn.Write(fctx, websocket.MessageText, payload)
				_, _, _ = conn.Read(fctx)
				_ = conn.CloseNow()
				fuzzRejects.Add(1)
				fuzzChecked.Add(1)
			}
			fcancel()
			if i%3 == 0 {
				badRes := []byte(`{"callId":"nonexistent","nodeId":"ws-node-01","ok":true}`)
				req, _ := http.NewRequest(http.MethodPost, iso.BaseURL+"/api/nodes/result", bytes.NewReader(badRes))
				req.Header.Set("Authorization", "Bearer "+plainDevTok)
				req.Header.Set("Content-Type", "application/json")
				if resp, err := httpClient.Do(req); err == nil {
					_ = resp.Body.Close()
					tbIf(resp.StatusCode == http.StatusForbidden, func() { fuzzRejects.Add(1) })
					fuzzChecked.Add(1)
				}
			}
			if i%5 == 0 {
				req, _ := http.NewRequest(http.MethodPost, iso.BaseURL+"/api/nodes/poll", strings.NewReader("{bad-json"))
				req.Header.Set("Authorization", "Bearer "+adminToken)
				if resp, err := httpClient.Do(req); err == nil {
					_ = resp.Body.Close()
					tbIf(resp.StatusCode == http.StatusBadRequest, func() { fuzzRejects.Add(1) })
					fuzzChecked.Add(1)
				}
			}
		}
		octx, ocancel := context.WithTimeout(rootCtx, 5*time.Second)
		if conn, _, err := websocket.Dial(octx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + adminToken}}}); err == nil {
			oversized := bytes.Repeat([]byte("A"), (16<<20)+4096)
			_ = conn.Write(octx, websocket.MessageBinary, oversized)
			_, _, rerr := conn.Read(octx)
			_ = conn.CloseNow()
			tbIf(rerr != nil, func() { fuzzRejects.Add(1) })
			fuzzChecked.Add(1)
		}
		ocancel()
	}()
	wg.Wait()
	churnLoadWG.Wait()
	elapsed := time.Since(start)
	cancelRoot()
	activeNodesMu.Lock()
	for id, n := range activeNodes {
		n.Close()
		delete(activeNodes, id)
	}
	activeNodesMu.Unlock()
	httpTr.CloseIdleConnections()
	shutdownDur, shutdownErr := iso.Shutdown(5 * time.Second)
	h.Close()
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	memAfter, totalRPC := readMemSnap(), rpcDirectOK.Load()+rpcHTTPOK.Load()+rpcChurnOK.Load()
	rpcPerSec := float64(totalRPC) / elapsed.Seconds()
	t.Logf("[Node WS RPC + Auth/Fuzz Stress] heavy=%v nodes=%d elapsed=%s totalRPC=%d (%.0f calls/s)", heavy, nodeCount+2, elapsed.Round(time.Millisecond), totalRPC, rpcPerSec)
	t.Logf("  Direct Registry.Call: %s", rpcDirectLat.Summary())
	t.Logf("  HTTP /nodes/{id}/call: %s", rpcHTTPLat.Summary())
	t.Logf("  SteadyErrs=%d | Churn: reconnects=%d ok=%d fastFail=%d timeouts=%d | Fuzz: checked=%d rejected=%d", rpcSteadyErrs.Load(), churnReconnects.Load(), rpcChurnOK.Load(), rpcChurnFailFst.Load(), rpcChurnTimeout.Load(), fuzzChecked.Load(), fuzzRejects.Load())
	t.Logf("  Teardown: httpShutdown=%s (err=%v) | goroutines: base=%d final=%d delta=%+d | heap=%s->%s (totalAlloc +%s)", shutdownDur.Round(time.Millisecond), shutdownErr, baseGoroutines, finalGoroutines, goroutineDelta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))
	tbLazyErrF(t, rpcSteadyErrs.Load() > 0, "steady WS node RPC errors = %d, want 0", func() []any { return []any{rpcSteadyErrs.Load()} })
	tbLazyErrF(t, rpcChurnTimeout.Load() > 0, "churned WS node RPC timed out %d times (expected immediate fail-fast on disconnect)", func() []any { return []any{rpcChurnTimeout.Load()} })
	tbErrIf(t, shutdownErr != nil, "HTTPServer.Shutdown error: %v", shutdownErr)
	tbErrIf(t, goroutineDelta > 10, "goroutine leak suspected after WS node teardown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
}
