package channel

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
)

func TestDesktopMeshBridgeVideoPLIAndInputCoordinator(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	allowView := true
	allowCtrl := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Desktop: config.DesktopConfig{
			AllowPeerView:    &allowView,
			AllowPeerControl: &allowCtrl,
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	bridge := srv.DesktopMeshBridge()
	if bridge == nil {
		t.Fatal("expected DesktopMeshBridge to attach automatically when Hub mesh is enabled")
	}

	ctrl := &testFakeStreamCtrl{}
	deltaTrigger := make(chan byte, 4)
	fakeHub := desktop.NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		if err := onMeta(desktop.H264Meta{
			Width: 1920, Height: 1080,
			LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080,
			FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake/mesh",
		}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(makeTestH264IDRChunk(0xB1, 32)); err != nil {
			return err
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case tag := <-deltaTrigger:
				if err := onChunk(makeTestH264DeltaChunk(tag, 24)); err != nil {
					return err
				}
			}
		}
	})
	defer fakeHub.Close()

	var (
		inputMu  sync.Mutex
		gotInput []desktop.UnifiedInput
	)
	inputCh := make(chan desktop.UnifiedInput, 8)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{
				LogicalX:      0,
				LogicalY:      0,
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

	viewerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	viewerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = viewerNode.Close() }()

	reasm := mesh.NewDatagramReassembler(mesh.ReassemblerConfig{})
	framesCh := make(chan mesh.ReassembledFrame, 16)
	viewerNode.HandleDatagram(mesh.DatagramVideoNALU, func(_ mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
		frame, rerr := reasm.PushDecoded(hdr, payload)
		if rerr == nil && frame != nil {
			select {
			case framesCh <- *frame:
			default:
			}
		}
	})

	hostNode := h.MeshNode()
	_, hostPort, err := net.SplitHostPort(hostNode.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	hostNode.AddPeer(viewerNode.PeerID(), viewerNode.LocalAddr().String())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Viewer sends PLI -> host starts streaming Desktop v2 frames over DatagramVideoNALU.
	if err := viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 0, 0); err != nil {
		t.Fatalf("SendVideoPLI initial failed: %v", err)
	}

	var gotConfig, gotIDR bool
	deadline := time.After(5 * time.Second)
	for !(gotConfig && gotIDR) {
		select {
		case fr := <-framesCh:
			hdr, _, derr := DecodeV2Frame(fr.Payload)
			if derr != nil {
				t.Fatalf("DecodeV2Frame from QUIC datagram failed: %v", derr)
			}
			if hdr.MsgType == V2MsgCodecConfig {
				gotConfig = true
			}
			if hdr.MsgType == V2MsgVideoFrame && hdr.Flags&V2FlagKey != 0 {
				gotIDR = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for V2 config+IDR over QUIC datagram (config=%v idr=%v stats=%+v)", gotConfig, gotIDR, bridge.Stats())
		}
	}

	// 2. Subsequent PLI triggers ForceKeyframe on active stream controller.
	beforeKF := ctrl.keyframes.Load()
	if err := viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 0, 1); err != nil {
		t.Fatalf("SendVideoPLI second failed: %v", err)
	}
	kfDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(kfDeadline) && ctrl.keyframes.Load() == beforeKF {
		time.Sleep(15 * time.Millisecond)
	}
	if ctrl.keyframes.Load() <= beforeKF {
		t.Fatalf("expected ForceKeyframe on second PLI, keyframes=%d (before=%d)", ctrl.keyframes.Load(), beforeKF)
	}

	// 3. Input datagrams enforce Coordinator lease and peer control toggle.
	coordTarget := srv.normalizeCoordTarget("local")
	if _, err := srv.desktopCoord().ClaimControl(coordTarget, "other-owner", "Other Viewer", true); err != nil {
		t.Fatalf("ClaimControl failed: %v", err)
	}

	nx := 0.5
	ny := 0.25
	envBytes, err := json.Marshal(MeshDesktopInputEnvelope{
		ClientID: "mesh-viewer-1",
		Event: &V2InputEvent{
			Kind: "mouse_move",
			NX:   &nx,
			NY:   &ny,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 10, envBytes); err != nil {
		t.Fatalf("SendInputEvent while leased failed: %v", err)
	}
	denyDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(denyDeadline) && bridge.Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if bridge.Stats().InputEventsDenied == 0 {
		t.Fatalf("expected input datagram to be denied while another owner holds control lease, stats=%+v", bridge.Stats())
	}
	inputMu.Lock()
	if len(gotInput) != 0 {
		inputMu.Unlock()
		t.Fatalf("expected zero dispatched inputs while leased, got %+v", gotInput)
	}
	inputMu.Unlock()

	// Release lease and claim for our viewer -> input should dispatch to localSendInputV2.
	srv.desktopCoord().ReleaseControl(coordTarget, "other-owner")
	if _, err := srv.desktopCoord().ClaimControl(coordTarget, "mesh-viewer-1", "Mesh Viewer", false); err != nil {
		t.Fatalf("ClaimControl viewer failed: %v", err)
	}
	if err := viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 11, envBytes); err != nil {
		t.Fatalf("SendInputEvent allowed failed: %v", err)
	}
	select {
	case ev := <-inputCh:
		if ev.Kind != "mouse_move" || ev.X == nil || ev.Y == nil || *ev.X != 960 || *ev.Y != 270 {
			t.Fatalf("unexpected dispatched UnifiedInput: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for dispatched QUIC input event, stats=%+v", bridge.Stats())
	}

	// Clean shutdown detaches bridge and stops streams.
	bridge.Close()
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("expected 0 active streams after Close(), got %+v", st)
	}
}

func TestDesktopMeshBridgeDeniesInputWhenPeerControlDisabled(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	allowView := true
	allowCtrl := false
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Desktop: config.DesktopConfig{
			AllowPeerView:    &allowView,
			AllowPeerControl: &allowCtrl,
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	if bridge == nil {
		t.Fatal("expected DesktopMeshBridge to attach")
	}

	viewerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	viewerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = viewerNode.Close() }()

	hostNode := h.MeshNode()
	_, hostPort, err := net.SplitHostPort(hostNode.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	hostNode.AddPeer(viewerNode.PeerID(), viewerNode.LocalAddr().String())

	nx, ny := 0.5, 0.5
	envBytes, _ := json.Marshal(MeshDesktopInputEnvelope{
		ClientID: "mesh-viewer-ro",
		Event:    &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 1, envBytes); err != nil {
		t.Fatalf("SendInputEvent failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && bridge.Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if bridge.Stats().InputEventsDenied == 0 || bridge.Stats().InputEventsHandled != 0 {
		t.Fatalf("expected input denied when AllowPeerControl=false, stats=%+v", bridge.Stats())
	}
}
