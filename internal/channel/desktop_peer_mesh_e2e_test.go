package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newDesktopMeshE2EServer(t *testing.T, apiToken string, enableMesh bool, extraMut func(*config.HubConfig)) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	allowView, allowCtrl, meshFlag := true, true, enableMesh
	cfg.Mesh, cfg.HTTP, cfg.Desktop = &config.MeshConfig{Enabled: &meshFlag, ListenAddr: "127.0.0.1:0"}, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}, config.DesktopConfig{AllowPeerView: &allowView, AllowPeerControl: &allowCtrl}
	tbIf(cfg.Sync == nil, func() { cfg.Sync = &config.SyncConfig{} })
	tbIf(extraMut != nil, func() { extraMut(cfg) })
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)
	return h, srv, ts
}
func peerLoopbackMeshURL(t *testing.T, h *hub.Hub) string {
	t.Helper()
	mn := h.MeshNode()
	tbFailNowIf(t, mn == nil || mn.LocalAddr() == nil, "mesh node unavailable")
	_, port, err := net.SplitHostPort(mn.LocalAddr().String())
	tbLazyF(t, err != nil, "split mesh addr %q: %v", func() []any { return []any{mn.LocalAddr().String(), err} })
	return mesh.FormatPeerLink(mn.PeerID(), net.JoinHostPort("127.0.0.1", port))
}
func TestPeerDesktopV2VideoOverQUICDatagramE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const tok = "peer-mesh-video-tok"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)
	tbFailNowIf(t, srvB.DesktopMeshBridge() == nil, "expected srvB DesktopMeshBridge")
	ctrl, deltaTrigger := &testFakeStreamCtrl{}, make(chan byte, 4)
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalX: 0, LogicalY: 0, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake/mesh"}); err != nil {
			return err
		}
		tbIf(onReady != nil, func() { onReady(ctrl) })
		if err := onChunk(makeTestH264IDRChunk(0xC1, 32)); err != nil {
			return err
		}
		for {
			select {
			case <-sctx.Done():
				return sctx.Err()
			case tag := <-deltaTrigger:
				if err := onChunk(makeTestH264DeltaChunk(tag, 20)); err != nil {
					return err
				}
			}
		}
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
	}
	meshURLB := peerLoopbackMeshURL(t, hubB)
	hubA, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok}}
	})
	hubB.RegisterDeviceMeshPeer("hostA", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	tbFailNowIf(t, srvA.DesktopMeshBridge() == nil, "expected srvA DesktopMeshBridge")
	wsURL, hdr := "ws"+strings.TrimPrefix(tsA.URL, "http")+"/api/desktop/v2/video/ws?target=host:hostB&codec=h264", http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial peer video ws: %v")
	var gotReady, gotConfig, gotKeyframe bool
	var readyBackend string
	for !(gotReady && gotConfig && gotKeyframe) {
		msgType, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read peer video ws: %v (ready=%v cfg=%v key=%v)", rerr, gotReady, gotConfig, gotKeyframe)
		if msgType == websocket.MessageText {
			var envelope struct {
				Type    string `json:"type"`
				Backend string `json:"backend"`
			}
			tbIf(json.Unmarshal(data, &envelope) == nil && envelope.Type == "video_ready", func() { gotReady, readyBackend = true, envelope.Backend })
			continue
		}
		vhdr, _ := tbVal2(DecodeV2Frame(data))(t, "DecodeV2Frame failed: %v")
		tbIf(vhdr.MsgType == V2MsgCodecConfig, func() { gotConfig = true })
		tbIf(vhdr.MsgType == V2MsgVideoFrame && vhdr.Flags&V2FlagKey != 0, func() { gotKeyframe = true })
	}
	tbFailIf(t, readyBackend != "mesh/quic-stream", "expected backend mesh/quic-stream, got %q", readyBackend)
	time.Sleep(180 * time.Millisecond)
	beforeKF, beforePLI := ctrl.keyframes.Load(), srvB.DesktopMeshBridge().Stats().PLIReceived
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"keyframe"}`)), "write keyframe request: %v")
	kfDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(kfDeadline) && (ctrl.keyframes.Load() == beforeKF || srvB.DesktopMeshBridge().Stats().PLIReceived == beforePLI) {
		time.Sleep(15 * time.Millisecond)
	}
	if ctrl.keyframes.Load() <= beforeKF || srvB.DesktopMeshBridge().Stats().PLIReceived <= beforePLI {
		t.Fatalf("expected keyframe -> QUIC stream PLI -> ForceKeyframe, kf=%d/%d pli=%d/%d", ctrl.keyframes.Load(), beforeKF, srvB.DesktopMeshBridge().Stats().PLIReceived, beforePLI)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	stopDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(stopDeadline) && srvB.DesktopMeshBridge().Stats().ActiveVideoStreams != 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if st := srvB.DesktopMeshBridge().Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("expected ActiveVideoStreams=0 after viewer closed WS, got %+v", st)
	}
}
func TestPeerDesktopV2VideoOverQUICStream4KThroughputAndDatagramFallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const tok = "peer-mesh-4k-tok"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)
	const totalFrames = 90
	const idrBytes = 280 * 1024
	const deltaBytes = 64 * 1024
	ctrl := &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 3840, Height: 2160, LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, BitrateKbps: 35000, Preset: preset, Codec: codec, Backend: "sck/hevc"}); err != nil {
			return err
		}
		tbIf(onReady != nil, func() { onReady(ctrl) })
		// Keep producing frames until the consumer cancels so lossy StreamHub
		// drops under -race backpressure never starve the reader into a 20s timeout.
		for i := 0; sctx.Err() == nil; i++ {
			var chunk desktop.H264Chunk
			if i%30 == 0 {
				chunk = makeTestH264IDRChunk(byte(i+1), idrBytes)
			} else {
				chunk = makeTestH264DeltaChunk(byte(i+1), deltaBytes)
			}
			if err := onChunk(chunk); err != nil {
				return err
			}
			select {
			case <-sctx.Done():
				return sctx.Err()
			case <-time.After(3 * time.Millisecond):
			}
		}
		return sctx.Err()
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 3840, PixelHeight: 2160}
		},
	}
	meshURLB := peerLoopbackMeshURL(t, hubB)
	hubA, _, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok}}
	})
	hubB.RegisterDeviceMeshPeer("hostA", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	wsURL, hdr := "ws"+strings.TrimPrefix(tsA.URL, "http")+"/api/desktop/v2/video/ws?target=host:hostB&codec=h264&preset=auto", http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial 4k peer video ws: %v")
	conn.SetReadLimit(16 << 20)
	defer conn.CloseNow()
	var readyPreset, readyBackend string
	var videoFrames int
	var totalBytes int64
	t0 := time.Now()
	for videoFrames < totalFrames {
		msgType, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read 4k frame %d: %v", videoFrames, rerr)
		if msgType == websocket.MessageText {
			var env struct {
				Type    string `json:"type"`
				Preset  string `json:"preset"`
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &env) == nil && env.Type == "video_ready" {
				if readyPreset == "" {
					readyPreset, readyBackend = env.Preset, env.Backend
				}
			}
			continue
		}
		vhdr, payload, derr := DecodeV2Frame(data)
		tbFailIf(t, derr != nil, "DecodeV2Frame 4k: %v", derr)
		if vhdr.MsgType == V2MsgVideoFrame {
			videoFrames++
			totalBytes += int64(len(payload))
		}
	}
	elapsed := time.Since(t0)
	mbps := float64(totalBytes*8) / elapsed.Seconds() / 1_000_000.0
	t.Logf("4K stream E2E: %d frames (%d MB) in %v = %.1f Mbps (preset=%s backend=%s)", videoFrames, totalBytes>>20, elapsed, mbps, readyPreset, readyBackend)
	tbFailIf(t, readyBackend != "mesh/quic-stream", "expected mesh/quic-stream, got %q", readyBackend)
	wantLANPreset, _, _, _ := desktop.InitialAutoProfile(desktop.TransportLAN, 0)
	tbFailIf(t, readyPreset != wantLANPreset, "expected LAN auto preset=%s, got %q", wantLANPreset, readyPreset)
	// Allow headroom for -race overhead on busy CI runners while still catching stalled/broken streams.
	tbFailIf(t, mbps < 15.0, "expected >= 15 Mbps 4K LAN throughput, got %.1f Mbps", mbps)
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	hubB.MeshNode().HandleStream(mesh.StreamDesktopVideo, nil)
	connLegacy, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial legacy fallback ws: %v")
	defer connLegacy.CloseNow()
	var fallbackBackend string
	for fallbackBackend == "" {
		msgType, data, rerr := connLegacy.Read(ctx)
		tbFailIf(t, rerr != nil, "read legacy fallback ws: %v", rerr)
		if msgType == websocket.MessageText {
			var env struct {
				Type    string `json:"type"`
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &env) == nil && env.Type == "video_ready" {
				fallbackBackend = env.Backend
			}
		}
	}
	tbFailIf(t, fallbackBackend != "mesh/quic-datagram", "expected legacy fallback backend mesh/quic-datagram, got %q", fallbackBackend)
}
func TestPeerDesktopV2ControlOverQUICDatagramAndFocusLeaseE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const tok = "peer-mesh-ctrl-tok"
	wsBDir := t.TempDir()
	realWSB, err := filepath.EvalSymlinks(wsBDir)
	tbIf(err != nil, func() { realWSB = wsBDir })
	tbMust(t, os.WriteFile(filepath.Join(realWSB, "ssh-probe.txt"), []byte("ssh-call-ok"), 0o644))
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hostB", Name: "Host B", Permissions: []string{"files", "exec", "desktop", "agent"}, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-b", Name: "WS B", Path: realWSB}}}
	})
	var inputMu sync.Mutex
	var gotInput []desktop.UnifiedInput
	inputCh := make(chan desktop.UnifiedInput, 8)
	srvB.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080}
		},
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
			inputMu.Lock()
			gotInput = append(gotInput, ev)
			inputMu.Unlock()
			select {
			case inputCh <- ev:
			default:
			}
			return nil
		},
	}
	meshURLB := peerLoopbackMeshURL(t, hubB)
	hubA, _, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok}}
	})
	hubA.RegisterDeviceMeshPeer("hostB", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hostA", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	if _, perr := hubA.MeshNode().Ping(ctx, hubB.MeshNode().PeerID()); perr != nil {
		t.Fatalf("mesh ping failed: %v", perr)
	}
	_, callBody := doMeshTestAPI(t, tsA.URL, tok, http.MethodPost, "/api/nodes/hostB/call", `{"action":"exec","args":{"command":"cat ssh-probe.txt","cwd":"ws-b"}}`)
	var execRes struct {
		OK       bool   `json:"ok"`
		Output   string `json:"output"`
		ExitCode int    `json:"exitCode"`
	}
	if err := json.Unmarshal(callBody, &execRes); err != nil || !execRes.OK || execRes.Output != "ssh-call-ok" {
		t.Fatalf("expected /api/nodes/hostB/call exec via QUIC StreamSSH to succeed, got %s err=%v", string(callBody), err)
	}
	wsURL, hdr := "ws"+strings.TrimPrefix(tsA.URL, "http")+"/api/desktop/v2/control/ws?target=host:hostB&clientId=viewer-mesh-1", http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	tbFailIf(t, err != nil, "dial peer control ws: %v", err)
	defer conn.CloseNow()
	_, rawHello, err := conn.Read(ctx)
	tbFailIf(t, err != nil, "read peer control hello: %v", err)
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "hello" || !hello.InputEnabled {
		t.Fatalf("unexpected peer control hello: %s err=%v", string(rawHello), err)
	}
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":42,"clientId":"viewer-mesh-1","event":{"kind":"click","nx":0.5,"ny":0.25,"button":"left"}}`)), "write input event: %v")
	_, rawAck, err := conn.Read(ctx)
	tbFailIf(t, err != nil, "read input ack: %v", err)
	var ack V2InputAckMsg
	if err := json.Unmarshal(rawAck, &ack); err != nil || ack.ID != 42 || !ack.OK {
		t.Fatalf("unexpected input ack: %s err=%v", string(rawAck), err)
	}
	select {
	case ev := <-inputCh:
		tbFailIf(t, ev.Kind != "click" || ev.X == nil || *ev.X != 960 || ev.Y == nil || *ev.Y != 270, "unexpected QUIC input event on hostB: %+v", ev)
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for QUIC input delivery on hostB, stats=%+v", srvB.DesktopMeshBridge().Stats())
	}
	if st := srvB.DesktopMeshBridge().Stats(); st.InputEventsHandled == 0 {
		t.Fatalf("expected InputEventsHandled > 0, got %+v", st)
	}
	coordTargetB := srvB.normalizeCoordTarget("local")
	tbMustf(t, tbDrop1(srvB.desktopCoord().ClaimControl(coordTargetB, "ai-focus-owner", "AI Agent", true)), "ClaimControl on hostB failed: %v")
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":43,"clientId":"viewer-mesh-1","event":{"kind":"click","nx":0.1,"ny":0.1,"button":"left"}}`)), "write leased input event: %v")
	denyDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(denyDeadline) && srvB.DesktopMeshBridge().Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if st := srvB.DesktopMeshBridge().Stats(); st.InputEventsDenied == 0 {
		t.Fatalf("expected InputEventsDenied > 0 under hostB Focus Lease, got %+v", st)
	}
	inputMu.Lock()
	if len(gotInput) != 1 {
		inputMu.Unlock()
		t.Fatalf("expected only 1 dispatched input (second denied by hostB Focus Lease), got %d", len(gotInput))
	}
	inputMu.Unlock()
	srvB.desktopCoord().ReleaseControl(coordTargetB, "ai-focus-owner")
}
func TestPeerDesktopMeshFallbackWhenPeerHasNoMesh(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const tok = "peer-legacy-fallback-tok"
	hubB, srvB, tsB := newDesktopMeshE2EServer(t, tok, false, nil)
	tbFailNowIf(t, hubB.MeshNode() != nil, "expected mesh disabled on legacy peer hostB")
	ctrl := &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		_ = onMeta(desktop.H264Meta{Width: 800, Height: 600, LogicalWidth: 800, LogicalHeight: 600, FPS: 30, BitrateKbps: 1500, Preset: preset, Codec: codec, Backend: "fake/legacy-ws"})
		tbIf(onReady != nil, func() { onReady(ctrl) })
		_ = onChunk(makeTestH264IDRChunk(0xD1, 24))
		<-sctx.Done()
		return sctx.Err()
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
	_, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "legacyB", Label: "Legacy B", URL: tsB.URL, Token: tok}}
	})
	tbFailNowIf(t, srvA.DesktopMeshBridge() == nil, "expected srvA MeshBridge")
	wsURL, hdr := "ws"+strings.TrimPrefix(tsA.URL, "http")+"/api/desktop/v2/video/ws?target=host:legacyB&codec=h264", http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial legacy fallback video ws: %v")
	defer conn.CloseNow()
	var gotReady bool
	var readyBackend string
	var gotBinary bool
	for !(gotReady && gotBinary) {
		if mt, data := tbVal2(conn.Read(ctx))(t, "read fallback video ws: %v"); mt == websocket.MessageText {
			var env struct {
				Type    string `json:"type"`
				Backend string `json:"backend"`
			}
			tbIf(json.Unmarshal(data, &env) == nil && env.Type == "video_ready", func() { gotReady, readyBackend = true, env.Backend })
			continue
		}
		gotBinary = true
	}
	tbFailIf(t, readyBackend == "mesh/quic-datagram", "expected legacy WS splice backend rather than mesh/quic-datagram, got %q", readyBackend)
}
