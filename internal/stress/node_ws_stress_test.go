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
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type mockWSNode struct {
	nodeID string
	wsURL  string
	token  string
	cancel context.CancelFunc
	done   chan struct{}
	calls  atomic.Int64
}

func startMockWSNode(t testing.TB, parentCtx context.Context, wsURL, token, nodeID string) (*mockWSNode, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(parentCtx)
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		cancel()
		return nil, err
	}
	conn.SetReadLimit(16 << 20)

	helloPayload, _ := json.Marshal(node.WSHelloPayload{
		ID:              nodeID,
		Name:            "Mock " + nodeID,
		OS:              "darwin",
		Arch:            "arm64",
		Hostname:        nodeID + ".local",
		Permissions:     []string{node.PermExec, node.PermFiles},
		ProtocolVersion: protocol.CurrentProtocol,
		Capabilities:    []string{protocol.CapNodeWS, protocol.CapNodeExecEnv},
		Version:         "stress-1.0",
	})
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

	m := &mockWSNode{
		nodeID: nodeID,
		wsURL:  wsURL,
		token:  token,
		cancel: cancel,
		done:   make(chan struct{}),
	}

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
					_ = writeFrame(node.FrameRPCResult, node.Result{
						CallID: c.CallID,
						NodeID: nodeID,
						OK:     true,
						Output: "ok:" + nodeID + ":" + c.CallID,
					})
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
	heavy := isHeavy()
	const (
		adminToken  = "stress-node-admin-token"
		plainDevTok = "stress-dev-plain-token"
		hashDevTok  = "stress-dev-hash-token"
		revokedTok  = "stress-dev-revoked-token"
	)
	nodeCount := 4
	rpcWorkers := 12
	rpcIters := 50
	churnIters := 8
	fuzzBursts := 25
	if heavy {
		nodeCount = 8
		rpcWorkers = 24
		rpcIters = 120
		churnIters = 20
		fuzzBursts = 60
	}

	baseGoroutines := goroutineBaseline()
	memBefore := readMemSnap()

	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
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
	hashSpec := "sha256:" + hex.EncodeToString(hSum[:])

	reg := harness.NewRegistry()
	reg.Register(&stressMockHarness{kind: "stress-mock"})
	httpCfg := config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: adminToken,
		DeviceTokens: []config.DeviceTokenConfig{
			{ID: "dt-plain", Name: "Plain Node", NodeID: "dev-plain-node", Token: plainDevTok, Scopes: []string{"node"}},
			{ID: "dt-hash", Name: "Hash Node", NodeID: "dev-hash-node", TokenHash: hashSpec, Scopes: []string{"node:agent"}},
			{ID: "dt-revoked", Name: "Revoked", NodeID: "dev-revoked-node", Token: revokedTok, Scopes: []string{"node"}, Revoked: true},
		},
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        httpCfg,
		Bots: []config.BotConfig{
			{ID: "node-bot", Name: "Node Bot", Workspace: wsBot, Harness: "stress-mock"},
		},
	}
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
		if err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized) {
			t.Fatalf("unauth WS dial: err=%v resp=%v, want 401", err, resp)
		}
	}
	{
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + revokedTok}},
		})
		cancel()
		fuzzChecked.Add(1)
		if err == nil || (resp != nil && resp.StatusCode != http.StatusUnauthorized) {
			t.Fatalf("revoked device token WS dial: err=%v resp=%v, want 401", err, resp)
		}
	}
	for _, path := range []string{"/api/bots", "/api/settings"} {
		req, _ := http.NewRequest(http.MethodGet, iso.BaseURL+path, nil)
		req.Header.Set("Authorization", "Bearer "+plainDevTok)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("scoped GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		fuzzChecked.Add(1)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("node-scoped token GET %s status=%d, want 401", path, resp.StatusCode)
		}
	}
	{
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + plainDevTok}},
		})
		if err != nil {
			cancel()
			t.Fatalf("dial with valid plainDevTok failed: %v", err)
		}
		badHello, _ := json.Marshal(node.WSFrame{
			Type:    node.FrameHello,
			Payload: json.RawMessage(`{"id":"dev-hash-node","permissions":["exec"]}`),
		})
		_ = conn.Write(ctx, websocket.MessageText, badHello)
		_, data, rerr := conn.Read(ctx)
		_ = conn.CloseNow()
		cancel()
		fuzzChecked.Add(1)
		if rerr == nil {
			var f node.WSFrame
			var ack node.WSHelloAckPayload
			if json.Unmarshal(data, &f) == nil && json.Unmarshal(f.Payload, &ack) == nil && ack.OK {
				t.Fatalf("spoofed nodeId was accepted for device token!")
			}
		}
	}

	rootCtx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()

	steadyIDs := make([]string, 0, nodeCount/2+2)
	churnIDs := make([]string, 0, nodeCount/2)
	var activeNodesMu sync.Mutex
	activeNodes := make(map[string]*mockWSNode)

	for _, spec := range []struct{ id, tok string }{
		{"dev-plain-node", plainDevTok},
		{"dev-hash-node", hashDevTok},
	} {
		n, err := startMockWSNode(t, rootCtx, wsURL, spec.tok, spec.id)
		if err != nil {
			t.Fatalf("start device-bound WS node %s: %v", spec.id, err)
		}
		activeNodes[spec.id] = n
		steadyIDs = append(steadyIDs, spec.id)
	}

	for i := range nodeCount {
		id := fmt.Sprintf("ws-node-%02d", i+1)
		n, err := startMockWSNode(t, rootCtx, wsURL, adminToken, id)
		if err != nil {
			t.Fatalf("start WS node %s: %v", id, err)
		}
		activeNodes[id] = n
		if i < nodeCount/2 {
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

	var (
		rpcDirectLat    = newLatencyRecorder(rpcWorkers * rpcIters)
		rpcHTTPLat      = newLatencyRecorder(rpcWorkers * rpcIters)
		rpcDirectOK     atomic.Int64
		rpcHTTPOK       atomic.Int64
		rpcSteadyErrs   atomic.Int64
		rpcChurnOK      atomic.Int64
		rpcChurnFailFst atomic.Int64
		rpcChurnTimeout atomic.Int64
		churnReconnects atomic.Int64
		fuzzRejects     atomic.Int64
	)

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
					body, _ := json.Marshal(map[string]any{
						"action":     "exec",
						"args":       map[string]string{"command": fmt.Sprintf("echo %d-%d", worker, i)},
						"timeoutSec": 5,
					})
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
				dur := time.Since(t0)
				if err != nil || resolved != nid || res == nil || !res.OK || !strings.HasPrefix(res.Output, "ok:"+nid+":") {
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
				res, _, err := h.Nodes().Call(rootCtx, nid, "exec", map[string]string{"command": "churn"}, 3*time.Second)
				if err == nil && res != nil && res.OK {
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
			if old != nil {
				old.Close()
			}
			time.Sleep(8 * time.Millisecond)
			reconn, err := startMockWSNode(t, rootCtx, wsURL, adminToken, nid)
			if err == nil {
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
		badFirstFrames := [][]byte{
			[]byte(`not-json-at-all`),
			[]byte(`{"type":"rpc_result","payload":{}}`),
			[]byte(`{"type":"hello","payload":"not-an-object"}`),
			[]byte(`{"type":"hello","payload":{"id":"../escape","permissions":["exec"]}}`),
			[]byte(`{"type":"hello","payload":{"id":"","permissions":["exec"]}}`),
			[]byte(`{"type":"hello","payload":{"id":"bad id with spaces","permissions":["exec"]}}`),
		}
		for i := range fuzzBursts {
			fctx, fcancel := context.WithTimeout(rootCtx, 3*time.Second)
			conn, _, err := websocket.Dial(fctx, wsURL, &websocket.DialOptions{
				HTTPHeader: http.Header{"Authorization": []string{"Bearer " + adminToken}},
			})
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
				resp, err := httpClient.Do(req)
				if err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusForbidden {
						fuzzRejects.Add(1)
					}
					fuzzChecked.Add(1)
				}
			}
			if i%5 == 0 {
				req, _ := http.NewRequest(http.MethodPost, iso.BaseURL+"/api/nodes/poll", strings.NewReader("{bad-json"))
				req.Header.Set("Authorization", "Bearer "+adminToken)
				resp, err := httpClient.Do(req)
				if err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusBadRequest {
						fuzzRejects.Add(1)
					}
					fuzzChecked.Add(1)
				}
			}
		}

		octx, ocancel := context.WithTimeout(rootCtx, 5*time.Second)
		conn, _, err := websocket.Dial(octx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + adminToken}},
		})
		if err == nil {
			oversized := bytes.Repeat([]byte("A"), (16<<20)+4096)
			_ = conn.Write(octx, websocket.MessageBinary, oversized)
			_, _, rerr := conn.Read(octx)
			_ = conn.CloseNow()
			if rerr != nil {
				fuzzRejects.Add(1)
			}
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
	memAfter := readMemSnap()

	totalRPC := rpcDirectOK.Load() + rpcHTTPOK.Load() + rpcChurnOK.Load()
	rpcPerSec := float64(totalRPC) / elapsed.Seconds()

	t.Logf("[Node WS RPC + Auth/Fuzz Stress] heavy=%v nodes=%d elapsed=%s totalRPC=%d (%.0f calls/s)",
		heavy, nodeCount+2, elapsed.Round(time.Millisecond), totalRPC, rpcPerSec)
	t.Logf("  Direct Registry.Call: %s", rpcDirectLat.Summary())
	t.Logf("  HTTP /nodes/{id}/call: %s", rpcHTTPLat.Summary())
	t.Logf("  SteadyErrs=%d | Churn: reconnects=%d ok=%d fastFail=%d timeouts=%d | Fuzz: checked=%d rejected=%d",
		rpcSteadyErrs.Load(), churnReconnects.Load(), rpcChurnOK.Load(), rpcChurnFailFst.Load(), rpcChurnTimeout.Load(),
		fuzzChecked.Load(), fuzzRejects.Load())
	t.Logf("  Teardown: httpShutdown=%s (err=%v) | goroutines: base=%d final=%d delta=%+d | heap=%s->%s (totalAlloc +%s)",
		shutdownDur.Round(time.Millisecond), shutdownErr,
		baseGoroutines, finalGoroutines, goroutineDelta,
		formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))

	if rpcSteadyErrs.Load() > 0 {
		t.Errorf("steady WS node RPC errors = %d, want 0", rpcSteadyErrs.Load())
	}
	if rpcChurnTimeout.Load() > 0 {
		t.Errorf("churned WS node RPC timed out %d times (expected immediate fail-fast on disconnect)", rpcChurnTimeout.Load())
	}
	if shutdownErr != nil {
		t.Errorf("HTTPServer.Shutdown error: %v", shutdownErr)
	}
	if goroutineDelta > 10 {
		t.Errorf("goroutine leak suspected after WS node teardown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
	}
}
