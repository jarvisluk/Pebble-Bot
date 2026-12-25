package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopMeshBridgeReceiverPLIThrottling(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	enabled, allowView := true, true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Desktop:     config.DesktopConfig{AllowPeerView: &allowView},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge to attach")

	// Control clock deterministically.
	var clockMu sync.Mutex
	now := time.Unix(1700000000, 0)
	bridge.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	peerA := tbVal(mesh.GenerateIdentity())(t).PeerID
	peerB := tbVal(mesh.GenerateIdentity())(t).PeerID

	// First PLI on (peerA, slot 0) is allowed.
	if !bridge.shouldSendPLI(peerA, 0) {
		t.Fatal("expected first PLI for peerA slot 0 to be allowed")
	}
	// Burst PLIs within 250ms on same (peerA, slot 0) must be throttled.
	clockMu.Lock()
	now = now.Add(50 * time.Millisecond)
	clockMu.Unlock()
	if bridge.shouldSendPLI(peerA, 0) {
		t.Fatal("expected PLI within 250ms to be throttled")
	}
	clockMu.Lock()
	now = now.Add(199 * time.Millisecond) // 249ms total
	clockMu.Unlock()
	if bridge.shouldSendPLI(peerA, 0) {
		t.Fatal("expected PLI at 249ms to still be throttled")
	}

	// Independent slot (peerA, slot 1) and independent peer (peerB, slot 0) are NOT throttled.
	if !bridge.shouldSendPLI(peerA, 1) {
		t.Fatal("expected PLI on independent display slot to be allowed")
	}
	if !bridge.shouldSendPLI(peerB, 0) {
		t.Fatal("expected PLI on independent peer to be allowed")
	}

	// Once >= 250ms elapses, (peerA, slot 0) is allowed again.
	clockMu.Lock()
	now = now.Add(2 * time.Millisecond) // 251ms total
	clockMu.Unlock()
	if !bridge.shouldSendPLI(peerA, 0) {
		t.Fatal("expected PLI after 250ms interval to be allowed")
	}
}

func TestDesktopMeshBridgeQoSFeedbackEndpoint(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	enabled, allowView := true, true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Desktop:     config.DesktopConfig{AllowPeerView: &allowView},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge to attach")

	ctrl := &testFakeStreamCtrl{}
	var subscribeCount atomic.Int32
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		subscribeCount.Add(1)
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, BitrateKbps: 6000, Preset: preset, Codec: codec, Backend: "fake/qos"}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(makeTestH264IDRChunk(0xD1, 64)); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	viewerID := tbVal(mesh.GenerateIdentity())(t)
	viewerNode := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = viewerNode.Close() }()

	hostNode := h.MeshNode()
	_, hostPort := tbVal2(net.SplitHostPort(hostNode.LocalAddr().String()))(t)
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	h.RegisterDeviceMeshPeer("viewer", viewerNode.PeerID(), viewerNode.LocalAddr().String())

	// Establish connection by pinging host.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = viewerNode.Ping(ctx, hostNode.PeerID())
	tbMust(t, err)

	// Start a cellular video stream session on displaySlot 0.
	tbMust(t, bridge.StartVideoStream(viewerNode.PeerID(), 0, "h264", "", MeshVideoStreamOptions{
		MaxW:           1920,
		MaxH:           1080,
		TransportClass: desktop.TransportCellular,
		SessionID:      "sess-qos-1",
	}))
	defer bridge.StopVideoStreamSession(viewerNode.PeerID(), 0, "sess-qos-1")

	// Wait for stream control to attach and receive initial bitrate.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (subscribeCount.Load() == 0 || ctrl.bitrate.Load() == 0) {
		time.Sleep(10 * time.Millisecond)
	}
	if subscribeCount.Load() == 0 {
		t.Fatal("timed out waiting for fake stream hub subscription")
	}
	initialBitrate := ctrl.bitrate.Load()

	// Send congested qos_feedback via POST /api/peer/desktop/mesh/qos.
	sendQoS := func(req peerDesktopMeshQoSReq) peerDesktopMeshQoSResp {
		body, merr := json.Marshal(req)
		tbMust(t, merr)
		httpReq := httptest.NewRequest(http.MethodPost, "/api/peer/desktop/mesh/qos", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		srv.handlePeerDesktopMeshQoS(rec, httpReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("qos endpoint status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp peerDesktopMeshQoSResp
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return resp
	}

	// Wrong session ID should be ignored cleanly (ok=false).
	badResp := sendQoS(peerDesktopMeshQoSReq{
		PeerID:        viewerNode.PeerID().String(),
		DisplaySlot:   0,
		SessionID:     "wrong-session",
		RTTMs:         600,
		DecodedFPS:    12,
		DroppedFrames: 10,
		QueueDepth:    6,
	})
	if badResp.OK {
		t.Fatalf("expected ok=false for mismatched sessionId, got %+v", badResp)
	}

	// Real session ID with high RTT + frame drops should trigger ABR backoff.
	resp := sendQoS(peerDesktopMeshQoSReq{
		PeerID:        viewerNode.PeerID().String(),
		DisplaySlot:   0,
		SessionID:     "sess-qos-1",
		RTTMs:         620,
		DecodedFPS:    12,
		DroppedFrames: 10,
		QueueDepth:    6,
	})
	if !resp.OK {
		t.Fatalf("expected ok=true for active session, got %+v", resp)
	}
	if !resp.Changed {
		t.Fatalf("expected QoS controller to react to severe congestion, got %+v", resp)
	}
	if initialBitrate > 0 && resp.BitrateKbps >= int(initialBitrate) {
		t.Fatalf("expected bitrate backoff below %d kbps, got %d kbps", initialBitrate, resp.BitrateKbps)
	}
	floorKbps, _, _ := desktop.PresetBitrateBounds(resp.Preset)
	wantApplied := max(resp.BitrateKbps, floorKbps)
	if got := ctrl.bitrate.Load(); int(got) != wantApplied {
		t.Fatalf("expected StreamControl.SetBitrate(%d) (qos=%d floor=%d), got %d", wantApplied, resp.BitrateKbps, floorKbps, got)
	}
}
