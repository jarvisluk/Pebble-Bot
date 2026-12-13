package channel

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
)

func newDesktopMeshE2EServer(t *testing.T, apiToken string, enableMesh bool, extraMut func(*config.HubConfig)) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "opencode"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		t.Fatal(err)
	}
	allowView := true
	allowCtrl := true
	meshFlag := enableMesh
	cfg.Mesh = &config.MeshConfig{
		Enabled:    &meshFlag,
		ListenAddr: "127.0.0.1:0",
	}
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: apiToken,
	}
	cfg.Desktop = config.DesktopConfig{
		AllowPeerView:    &allowView,
		AllowPeerControl: &allowCtrl,
	}
	if cfg.Sync == nil {
		cfg.Sync = &config.SyncConfig{}
	}
	if extraMut != nil {
		extraMut(cfg)
	}

	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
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
	if mn == nil || mn.LocalAddr() == nil {
		t.Fatal("mesh node unavailable")
	}
	_, port, err := net.SplitHostPort(mn.LocalAddr().String())
	if err != nil {
		t.Fatalf("split mesh addr %q: %v", mn.LocalAddr().String(), err)
	}
	return mesh.FormatPeerLink(mn.PeerID(), net.JoinHostPort("127.0.0.1", port))
}

func TestPeerDesktopV2VideoOverQUICDatagramE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const tok = "peer-mesh-video-tok"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)
	if srvB.DesktopMeshBridge() == nil {
		t.Fatal("expected srvB DesktopMeshBridge")
	}

	ctrl := &testFakeStreamCtrl{}
	deltaTrigger := make(chan byte, 4)
	fakeHub := desktop.NewStreamHub(func(
		sctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		if err := onMeta(desktop.H264Meta{
			Width: 1280, Height: 720,
			LogicalX: 0, LogicalY: 0, LogicalWidth: 1280, LogicalHeight: 720,
			FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake/mesh",
		}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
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
			return desktop.DisplayMetrics{
				LogicalWidth:  1280,
				LogicalHeight: 720,
				PixelWidth:    1280,
				PixelHeight:   720,
			}
		},
	}

	meshURLB := peerLoopbackMeshURL(t, hubB)
	_, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{
			{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok},
		}
	})
	if srvA.DesktopMeshBridge() == nil {
		t.Fatal("expected srvA DesktopMeshBridge")
	}

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/video/ws?target=host:hostB&codec=h264"
	hdr := http.Header{
		"Authorization": []string{"Bearer " + tok},
		"Origin":        []string{tsA.URL},
	}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("dial peer video ws: %v", err)
	}

	var (
		gotReady     bool
		gotConfig    bool
		gotKeyframe  bool
		readyBackend string
	)
	for !(gotReady && gotConfig && gotKeyframe) {
		msgType, data, rerr := conn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read peer video ws: %v (ready=%v cfg=%v key=%v)", rerr, gotReady, gotConfig, gotKeyframe)
		}
		if msgType == websocket.MessageText {
			var envelope struct {
				Type    string `json:"type"`
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &envelope) == nil && envelope.Type == "video_ready" {
				gotReady = true
				readyBackend = envelope.Backend
			}
			continue
		}
		vhdr, _, derr := DecodeV2Frame(data)
		if derr != nil {
			t.Fatalf("DecodeV2Frame failed: %v", derr)
		}
		if vhdr.MsgType == V2MsgCodecConfig {
			gotConfig = true
		}
		if vhdr.MsgType == V2MsgVideoFrame && vhdr.Flags&V2FlagKey != 0 {
			gotKeyframe = true
		}
	}
	if readyBackend != "mesh/quic-datagram" {
		t.Fatalf("expected backend mesh/quic-datagram, got %q", readyBackend)
	}

	time.Sleep(180 * time.Millisecond)
	beforeKF := ctrl.keyframes.Load()
	beforePLI := srvB.DesktopMeshBridge().Stats().PLIReceived
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"keyframe"}`)); err != nil {
		t.Fatalf("write keyframe request: %v", err)
	}
	kfDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(kfDeadline) && (ctrl.keyframes.Load() == beforeKF || srvB.DesktopMeshBridge().Stats().PLIReceived == beforePLI) {
		time.Sleep(15 * time.Millisecond)
	}
	if ctrl.keyframes.Load() <= beforeKF || srvB.DesktopMeshBridge().Stats().PLIReceived <= beforePLI {
		t.Fatalf("expected keyframe -> QUIC PLI -> ForceKeyframe, kf=%d/%d pli=%d/%d",
			ctrl.keyframes.Load(), beforeKF, srvB.DesktopMeshBridge().Stats().PLIReceived, beforePLI)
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

func TestPeerDesktopV2ControlOverQUICDatagramAndFocusLeaseE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const tok = "peer-mesh-ctrl-tok"
	wsBDir := t.TempDir()
	realWSB, err := filepath.EvalSymlinks(wsBDir)
	if err != nil {
		realWSB = wsBDir
	}
	if err := os.WriteFile(filepath.Join(realWSB, "ssh-probe.txt"), []byte("ssh-call-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:          "hostB",
			Name:        "Host B",
			Permissions: []string{"files", "exec", "desktop", "agent"},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-b", Name: "WS B", Path: realWSB},
			},
		}
	})

	var (
		inputMu  sync.Mutex
		gotInput []desktop.UnifiedInput
	)
	inputCh := make(chan desktop.UnifiedInput, 8)
	srvB.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{
				LogicalWidth:  1920,
				LogicalHeight: 1080,
				PixelWidth:    1920,
				PixelHeight:   1080,
			}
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
		cfg.Sync.Peers = []config.SyncPeerConfig{
			{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok},
		}
	})
	hubA.RegisterDeviceMeshPeer("hostB", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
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

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/control/ws?target=host:hostB&clientId=viewer-mesh-1"
	hdr := http.Header{
		"Authorization": []string{"Bearer " + tok},
		"Origin":        []string{tsA.URL},
	}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("dial peer control ws: %v", err)
	}
	defer conn.CloseNow()

	_, rawHello, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read peer control hello: %v", err)
	}
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "hello" || !hello.InputEnabled {
		t.Fatalf("unexpected peer control hello: %s err=%v", string(rawHello), err)
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":42,"clientId":"viewer-mesh-1","event":{"kind":"click","nx":0.5,"ny":0.25,"button":"left"}}`)); err != nil {
		t.Fatalf("write input event: %v", err)
	}

	_, rawAck, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read input ack: %v", err)
	}
	var ack V2InputAckMsg
	if err := json.Unmarshal(rawAck, &ack); err != nil || ack.ID != 42 || !ack.OK {
		t.Fatalf("unexpected input ack: %s err=%v", string(rawAck), err)
	}

	select {
	case ev := <-inputCh:
		if ev.Kind != "click" || ev.X == nil || *ev.X != 960 || ev.Y == nil || *ev.Y != 270 {
			t.Fatalf("unexpected QUIC input event on hostB: %+v", ev)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for QUIC input delivery on hostB, stats=%+v", srvB.DesktopMeshBridge().Stats())
	}
	if st := srvB.DesktopMeshBridge().Stats(); st.InputEventsHandled == 0 {
		t.Fatalf("expected InputEventsHandled > 0, got %+v", st)
	}

	coordTargetB := srvB.normalizeCoordTarget("local")
	if _, err := srvB.desktopCoord().ClaimControl(coordTargetB, "ai-focus-owner", "AI Agent", true); err != nil {
		t.Fatalf("ClaimControl on hostB failed: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":43,"clientId":"viewer-mesh-1","event":{"kind":"click","nx":0.1,"ny":0.1,"button":"left"}}`)); err != nil {
		t.Fatalf("write leased input event: %v", err)
	}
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
	if hubB.MeshNode() != nil {
		t.Fatal("expected mesh disabled on legacy peer hostB")
	}

	ctrl := &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(
		sctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		_ = onMeta(desktop.H264Meta{
			Width: 800, Height: 600,
			LogicalWidth: 800, LogicalHeight: 600,
			FPS: 30, BitrateKbps: 1500, Preset: preset, Codec: codec, Backend: "fake/legacy-ws",
		})
		if onReady != nil {
			onReady(ctrl)
		}
		_ = onChunk(makeTestH264IDRChunk(0xD1, 24))
		<-sctx.Done()
		return sctx.Err()
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	_, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{
			{ID: "legacyB", Label: "Legacy B", URL: tsB.URL, Token: tok},
		}
	})
	if srvA.DesktopMeshBridge() == nil {
		t.Fatal("expected srvA MeshBridge")
	}

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/video/ws?target=host:legacyB&codec=h264"
	hdr := http.Header{
		"Authorization": []string{"Bearer " + tok},
		"Origin":        []string{tsA.URL},
	}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("dial legacy fallback video ws: %v", err)
	}
	defer conn.CloseNow()

	var gotReady bool
	var readyBackend string
	var gotBinary bool
	for !(gotReady && gotBinary) {
		mt, data, rerr := conn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read fallback video ws: %v", rerr)
		}
		if mt == websocket.MessageText {
			var env struct {
				Type    string `json:"type"`
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &env) == nil && env.Type == "video_ready" {
				gotReady = true
				readyBackend = env.Backend
			}
			continue
		}
		gotBinary = true
	}
	if readyBackend == "mesh/quic-datagram" {
		t.Fatalf("expected legacy WS splice backend rather than mesh/quic-datagram, got %q", readyBackend)
	}
}
