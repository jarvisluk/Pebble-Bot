package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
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
		srv.serveStillJPEGV2Loop(ctx, cancel, conn, "node:mbp", "medium", 1280, 720, "node/v2-jpeg", desktop.TransportLAN, V2FlagRemoteFallback, func(v any) error { return pw.WriteJSON(ctx, v) }, func(sctx context.Context, p []byte) (time.Duration, error) { return pw.WriteBinary(sctx, p) }, func(_ context.Context, _, _ int, _ string) (v2RemoteFrame, error) {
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

func TestDebugLogsMeshScopeFanOutAndMerge(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()
	enabled := true
	cfgA := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}
	cfgB := &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}

	stA, err := state.NewStore(cfgA.StateFile)
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer func() { _ = stA.Close() }()
	hubA := hub.New(cfgA, stA, nil, harness.NewRegistry())
	defer hubA.Close()
	tbFailIf(t, hubA.StartMesh() != nil, "StartMesh A failed")

	stB, err := state.NewStore(cfgB.StateFile)
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer func() { _ = stB.Close() }()
	hubB := hub.New(cfgB, stB, nil, harness.NewRegistry())
	defer hubB.Close()
	tbFailIf(t, hubB.StartMesh() != nil, "StartMesh B failed")

	// Also spin up a 3rd bare mesh node C with no StreamDiagLog handler to verify graceful degradation.
	idC, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity C: %v", err)
	nodeC, err := mesh.NewNode(mesh.NodeConfig{Identity: idC, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode C: %v", err)
	defer func() { _ = nodeC.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peerB := hubB.MeshNode().PeerID()
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	_, err = hubA.MeshNode().DialAddr(ctx, hubB.MeshNode().LocalAddr().String(), &peerB)
	tbFailIf(t, err != nil, "DialAddr A->B: %v", err)
	_, err = hubA.MeshNode().DialAddr(ctx, nodeC.LocalAddr().String(), &idC.PeerID)
	tbFailIf(t, err != nil, "DialAddr A->C: %v", err)

	// Clear host-environment startup diagnostics (e.g. Linux TUN ipv6_direct_warning)
	// before seeding synthetic test entries.
	hubA.DiagLogs().Clear()
	hubB.DiagLogs().Clear()

	hubA.DiagLogs().Append(diaglog.Entry{TS: 1000, Level: "info", Source: "hub", SourceID: "hub-a", SourceName: "HubA", Category: "mesh", Message: "a-first"})
	hubB.DiagLogs().Append(diaglog.Entry{TS: 1500, Level: "warn", Source: "hub", SourceID: "hub-b", SourceName: "HubB", Category: "mesh", Message: "b-middle"})
	hubA.DiagLogs().Append(diaglog.Entry{TS: 2000, Level: "error", Source: "hub", SourceID: "hub-a", SourceName: "HubA", Category: "crash", Message: "a-last"})

	srv := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "mesh-tok"})
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs?scope=mesh&limit=50", nil)
	req.Header.Set("Authorization", "Bearer mesh-tok")
	resp, err := ts.Client().Do(req)
	tbFailIf(t, err != nil, "GET scope=mesh failed: %v", err)
	defer resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "status = %d, want 200", resp.StatusCode)

	var body struct {
		Entries      []diaglog.Entry         `json:"entries"`
		Sources      []diaglog.SourceSummary `json:"sources"`
		Scope        string                  `json:"scope"`
		PeersQueried int                     `json:"peersQueried"`
		PeerErrors   map[string]string       `json:"peerErrors"`
	}
	tbFailIf(t, json.NewDecoder(resp.Body).Decode(&body) != nil, "decode response failed")
	tbFailIf(t, body.Scope != "mesh", "scope = %q, want mesh", body.Scope)
	tbFailIf(t, body.PeersQueried != 2, "peersQueried = %d, want 2", body.PeersQueried)
	tbFailIf(t, len(body.PeerErrors) != 1 || body.PeerErrors[idC.PeerID.String()] == "", "expected 1 peerError for nodeC, got %+v", body.PeerErrors)
	tbFailIf(t, len(body.Entries) != 3, "got %d entries, want 3: %+v", len(body.Entries), body.Entries)
	if body.Entries[0].Message != "a-first" || body.Entries[1].Message != "b-middle" || body.Entries[2].Message != "a-last" {
		t.Fatalf("entries not sorted by TS: %+v", body.Entries)
	}
	if body.Entries[1].Fields["peer"] == "" {
		t.Fatalf("expected peer entry tagged with fields[peer], got %+v", body.Entries[1].Fields)
	}
	tbFailIf(t, len(body.Sources) < 2, "expected merged sources >= 2, got %+v", body.Sources)

	// Verify limit truncation keeps newest entries in ascending order + sinceTs filter works.
	reqLim, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs?scope=mesh&sinceTs=1500&limit=1", nil)
	reqLim.Header.Set("Authorization", "Bearer mesh-tok")
	respLim, err := ts.Client().Do(reqLim)
	tbFailIf(t, err != nil, "GET scope=mesh limit=1 failed: %v", err)
	defer respLim.Body.Close()
	var bodyLim struct {
		Entries []diaglog.Entry `json:"entries"`
	}
	tbFailIf(t, json.NewDecoder(respLim.Body).Decode(&bodyLim) != nil, "decode limit response failed")
	if len(bodyLim.Entries) != 1 || bodyLim.Entries[0].Message != "a-last" {
		t.Fatalf("expected newest entry a-last, got %+v", bodyLim.Entries)
	}
}

func TestHTTPPanicRecoveryLogsCrashDiag(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0})
	handler := srv.recoverPanic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/abort" {
			panic(http.ErrAbortHandler)
		}
		panic("boom-nil-deref")
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/crash-test", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	res := srv.diagLogs().Query(diaglog.QueryFilter{Category: "crash", Level: "error", Limit: 10})
	if len(res.Entries) != 1 {
		t.Fatalf("expected 1 crash diag entry, got %d: %+v", len(res.Entries), res.Entries)
	}
	e := res.Entries[0]
	if e.Level != "error" || e.Category != "crash" {
		t.Fatalf("unexpected level/category: %+v", e)
	}
	if !strings.Contains(e.Message, "boom-nil-deref") || e.Fields["panic"] != "boom-nil-deref" || e.Fields["stack"] == "" {
		t.Fatalf("unexpected crash entry details: %+v", e)
	}

	// Verify http.ErrAbortHandler is re-panicked and not logged as crash.
	var rePanicked any
	func() {
		defer func() { rePanicked = recover() }()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()
	if rePanicked != http.ErrAbortHandler {
		t.Fatalf("expected http.ErrAbortHandler re-panic, got %v", rePanicked)
	}
	if after := srv.diagLogs().Query(diaglog.QueryFilter{Category: "crash", Limit: 10}); len(after.Entries) != 1 {
		t.Fatalf("ErrAbortHandler should not log crash, got %d entries", len(after.Entries))
	}
}

func TestDebugLogsMeshScopeDedupeAndClear(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()
	enabled := true
	cfgA := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}
	cfgB := &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}

	stA, err := state.NewStore(cfgA.StateFile)
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer func() { _ = stA.Close() }()
	hubA := hub.New(cfgA, stA, nil, harness.NewRegistry())
	defer hubA.Close()
	tbFailIf(t, hubA.StartMesh() != nil, "StartMesh A failed")

	stB, err := state.NewStore(cfgB.StateFile)
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer func() { _ = stB.Close() }()
	hubB := hub.New(cfgB, stB, nil, harness.NewRegistry())
	defer hubB.Close()
	tbFailIf(t, hubB.StartMesh() != nil, "StartMesh B failed")

	idC, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity C: %v", err)
	nodeC, err := mesh.NewNode(mesh.NodeConfig{Identity: idC, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode C: %v", err)
	defer func() { _ = nodeC.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peerB := hubB.MeshNode().PeerID()
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	_, err = hubA.MeshNode().DialAddr(ctx, hubB.MeshNode().LocalAddr().String(), &peerB)
	tbFailIf(t, err != nil, "DialAddr A->B: %v", err)
	_, err = hubA.MeshNode().DialAddr(ctx, nodeC.LocalAddr().String(), &idC.PeerID)
	tbFailIf(t, err != nil, "DialAddr A->C: %v", err)

	// Clear host-environment startup diagnostics (e.g. Linux TUN ipv6_direct_warning)
	// before seeding synthetic test entries.
	hubA.DiagLogs().Clear()
	hubB.DiagLogs().Clear()

	// Identical failover-uploaded entry present on both hubs must be deduplicated.
	dupEntry := diaglog.Entry{TS: 1500, Level: "warn", Source: "ios", SourceID: "iphone-1", SourceName: "iPhone", Category: "desktop", Message: "failover re-uploaded event"}
	hubA.DiagLogs().Append(diaglog.Entry{TS: 1000, Level: "info", Source: "hub", SourceID: "hub-a", SourceName: "HubA", Category: "mesh", Message: "a-only"})
	hubA.DiagLogs().Append(dupEntry)
	hubB.DiagLogs().Append(dupEntry)
	hubB.DiagLogs().Append(diaglog.Entry{TS: 2000, Level: "error", Source: "hub", SourceID: "hub-b", SourceName: "HubB", Category: "turn", Message: "b-only"})

	srv := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "mesh-tok"})
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	getReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/logs?scope=mesh&limit=50", nil)
	getReq.Header.Set("Authorization", "Bearer mesh-tok")
	getResp, err := ts.Client().Do(getReq)
	tbFailIf(t, err != nil, "GET scope=mesh failed: %v", err)
	defer getResp.Body.Close()
	tbFailIf(t, getResp.StatusCode != http.StatusOK, "GET status = %d, want 200", getResp.StatusCode)

	var getBody struct {
		Entries []diaglog.Entry `json:"entries"`
	}
	tbFailIf(t, json.NewDecoder(getResp.Body).Decode(&getBody) != nil, "decode GET failed")
	tbFailIf(t, len(getBody.Entries) != 3, "expected 3 deduplicated entries, got %d: %+v", len(getBody.Entries), getBody.Entries)
	if getBody.Entries[0].Message != "a-only" || getBody.Entries[1].Message != "failover re-uploaded event" || getBody.Entries[2].Message != "b-only" {
		t.Fatalf("unexpected deduplicated order/content: %+v", getBody.Entries)
	}

	// DELETE /api/debug/logs?scope=mesh clears both local and remote mesh peers.
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/debug/logs?scope=mesh", nil)
	delReq.Header.Set("Authorization", "Bearer mesh-tok")
	delResp, err := ts.Client().Do(delReq)
	tbFailIf(t, err != nil, "DELETE scope=mesh failed: %v", err)
	defer delResp.Body.Close()
	tbFailIf(t, delResp.StatusCode != http.StatusOK, "DELETE status = %d, want 200", delResp.StatusCode)

	var delBody struct {
		OK           bool              `json:"ok"`
		Scope        string            `json:"scope"`
		PeersCleared int               `json:"peersCleared"`
		PeerErrors   map[string]string `json:"peerErrors"`
	}
	tbFailIf(t, json.NewDecoder(delResp.Body).Decode(&delBody) != nil, "decode DELETE failed")
	tbFailIf(t, !delBody.OK || delBody.Scope != "mesh", "unexpected delete body: %+v", delBody)
	tbFailIf(t, delBody.PeersCleared != 1, "peersCleared = %d, want 1 (peerErrors=%+v)", delBody.PeersCleared, delBody.PeerErrors)
	tbFailIf(t, len(delBody.PeerErrors) != 1 || delBody.PeerErrors[idC.PeerID.String()] == "", "expected 1 peerError for nodeC, got %+v", delBody.PeerErrors)

	if aAfter := hubA.DiagLogs().Query(diaglog.QueryFilter{Limit: 10}); len(aAfter.Entries) != 0 {
		t.Fatalf("expected 0 entries on hubA after mesh clear, got %d", len(aAfter.Entries))
	}
	if bAfter := hubB.DiagLogs().Query(diaglog.QueryFilter{Limit: 10}); len(bAfter.Entries) != 0 {
		t.Fatalf("expected 0 entries on hubB after mesh clear, got %d", len(bAfter.Entries))
	}
}

func TestRecordSlowAPI_LogsSlowNonStreamingOnly(t *testing.T) {
	t.Parallel()
	s := &HTTPServer{}
	slowHandler := s.recordSlowAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(520 * time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	}))

	rec := httptest.NewRecorder()
	rec2 := httptest.NewRecorder()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		slowHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/bots", nil))
	}()
	go func() {
		defer wg.Done()
		slowHandler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/events", nil))
	}()
	wg.Wait()
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d, want 201", rec.Code)
	}

	res := s.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Level: "warn"})
	if len(res.Entries) != 1 {
		t.Fatalf("got %d perf entries, want 1: %+v", len(res.Entries), res.Entries)
	}
	e := res.Entries[0]
	if e.Fields["path"] != "/api/bots" || e.Fields["status"] != "201" || e.Fields["method"] != "GET" {
		t.Fatalf("unexpected perf fields: %+v", e.Fields)
	}
}
