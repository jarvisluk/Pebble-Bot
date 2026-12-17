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
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDesktopMeshBridgeVideoPLIAndInputCoordinator(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	enabled, allowView, allowCtrl := true, true, true
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled}, Desktop: config.DesktopConfig{AllowPeerView: &allowView, AllowPeerControl: &allowCtrl}}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge to attach automatically when Hub mesh is enabled")
	ctrl, deltaTrigger := &testFakeStreamCtrl{}, make(chan byte, 4)
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake/mesh"}); err != nil {
			return err
		}
		tbIf(onReady != nil, func() { onReady(ctrl) })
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
	var inputMu sync.Mutex
	var gotInput []desktop.UnifiedInput
	inputCh := make(chan desktop.UnifiedInput, 8)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080}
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
	viewerID := tbVal(mesh.GenerateIdentity())(t)
	viewerNode := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = viewerNode.Close() }()
	reasm, framesCh := mesh.NewDatagramReassembler(mesh.ReassemblerConfig{}), make(chan mesh.ReassembledFrame, 16)
	viewerNode.HandleDatagram(mesh.DatagramVideoNALU, func(_ mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
		if frame, rerr := reasm.PushDecoded(hdr, payload); rerr == nil && frame != nil {
			select {
			case framesCh <- *frame:
			default:
			}
		}
	})
	hostNode := h.MeshNode()
	_, hostPort := tbVal2(net.SplitHostPort(hostNode.LocalAddr().String()))(t)
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	h.RegisterDeviceMeshPeer("viewer", viewerNode.PeerID(), viewerNode.LocalAddr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tbMustf(t, viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 0, 0), "SendVideoPLI initial failed: %v")
	var gotConfig, gotIDR bool
	deadline := time.After(5 * time.Second)
	for !(gotConfig && gotIDR) {
		select {
		case fr := <-framesCh:
			hdr, _, derr := DecodeV2Frame(fr.Payload)
			tbFailIf(t, derr != nil, "DecodeV2Frame from QUIC datagram failed: %v", derr)
			tbIf(hdr.MsgType == V2MsgCodecConfig, func() { gotConfig = true })
			tbIf(hdr.MsgType == V2MsgVideoFrame && hdr.Flags&V2FlagKey != 0, func() { gotIDR = true })
		case <-deadline:
			t.Fatalf("timed out waiting for V2 config+IDR over QUIC datagram (config=%v idr=%v stats=%+v)", gotConfig, gotIDR, bridge.Stats())
		}
	}
	beforeKF := ctrl.keyframes.Load()
	tbMustf(t, viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 0, 1), "SendVideoPLI second failed: %v")
	kfDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(kfDeadline) && ctrl.keyframes.Load() == beforeKF {
		time.Sleep(15 * time.Millisecond)
	}
	tbLazyF(t, ctrl.keyframes.Load() <= beforeKF, "expected ForceKeyframe on second PLI, keyframes=%d (before=%d)", func() []any { return []any{ctrl.keyframes.Load(), beforeKF} })
	coordTarget := srv.normalizeCoordTarget("local")
	tbMustf(t, tbDrop1(srv.desktopCoord().ClaimControl(coordTarget, "other-owner", "Other Viewer", true)), "ClaimControl failed: %v")
	nx, ny := 0.5, 0.25
	envBytes := tbVal(json.Marshal(MeshDesktopInputEnvelope{ClientID: "mesh-viewer-1", Event: &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny}}))(t)
	tbMustf(t, viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 10, envBytes), "SendInputEvent while leased failed: %v")
	denyDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(denyDeadline) && bridge.Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	tbLazyF(t, bridge.Stats().InputEventsDenied == 0, "expected input datagram to be denied while another owner holds control lease, stats=%+v", func() []any { return []any{bridge.Stats()} })
	inputMu.Lock()
	if len(gotInput) != 0 {
		inputMu.Unlock()
		t.Fatalf("expected zero dispatched inputs while leased, got %+v", gotInput)
	}
	inputMu.Unlock()
	srv.desktopCoord().ReleaseControl(coordTarget, "other-owner")
	tbMustf(t, tbDrop1(srv.desktopCoord().ClaimControl(coordTarget, "mesh-viewer-1", "Mesh Viewer", false)), "ClaimControl viewer failed: %v")
	tbMustf(t, viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 11, envBytes), "SendInputEvent allowed failed: %v")
	select {
	case ev := <-inputCh:
		tbFailIf(t, ev.Kind != "mouse_move" || ev.X == nil || ev.Y == nil || *ev.X != 960 || *ev.Y != 270, "unexpected dispatched UnifiedInput: %+v", ev)
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for dispatched QUIC input event, stats=%+v", bridge.Stats())
	}
	bridge.Close()
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("expected 0 active streams after Close(), got %+v", st)
	}
}
func TestDesktopMeshBridgeDeniesInputWhenPeerControlDisabled(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, enabled, allowView, allowCtrl := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), true, true, false
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled}, Desktop: config.DesktopConfig{AllowPeerView: &allowView, AllowPeerControl: &allowCtrl}}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge to attach")
	viewerID := tbVal(mesh.GenerateIdentity())(t)
	viewerNode := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = viewerNode.Close() }()
	hostNode := h.MeshNode()
	_, hostPort := tbVal2(net.SplitHostPort(hostNode.LocalAddr().String()))(t)
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	h.RegisterDeviceMeshPeer("viewer", viewerNode.PeerID(), viewerNode.LocalAddr().String())
	nx, ny := 0.5, 0.5
	envBytes, _ := json.Marshal(MeshDesktopInputEnvelope{ClientID: "mesh-viewer-ro", Event: &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tbMustf(t, viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, 1, envBytes), "SendInputEvent failed: %v")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && bridge.Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	tbLazyF(t, bridge.Stats().InputEventsDenied == 0 || bridge.Stats().InputEventsHandled != 0, "expected input denied when AllowPeerControl=false, stats=%+v", func() []any { return []any{bridge.Stats()} })
}
func TestDesktopMeshBridgeUnregisteredSlotSingleDispatcherAndDisconnectCleanup(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	enabled, allowView, allowCtrl := true, true, true
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled}, Desktop: config.DesktopConfig{AllowPeerView: &allowView, AllowPeerControl: &allowCtrl}}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge to attach")
	ctrl, deltaTrigger := &testFakeStreamCtrl{}, make(chan byte, 16)
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalX: 0, LogicalY: 0, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2000, Preset: preset, Codec: codec, Backend: "fake/mesh"}); err != nil {
			return err
		}
		tbIf(onReady != nil, func() { onReady(ctrl) })
		if err := onChunk(makeTestH264IDRChunk(0xC1, 32)); err != nil {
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
	inputCh := make(chan desktop.UnifiedInput, 32)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
			select {
			case inputCh <- ev:
			default:
			}
			return nil
		},
	}
	viewerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	viewerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: viewerID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = viewerNode.Close() }()
	hostNode := h.MeshNode()
	_, hostPort, err := net.SplitHostPort(hostNode.LocalAddr().String())
	tbMust(t, err)
	viewerNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))
	h.RegisterDeviceMeshPeer("viewer", viewerNode.PeerID(), viewerNode.LocalAddr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := bridge.StartVideoStream(viewerNode.PeerID(), 7, "", ""); err == nil || !strings.Contains(err.Error(), ErrCodeUnsupportedSlot) {
		t.Fatalf("expected ErrCodeUnsupportedSlot for unregistered DisplaySlot=7, got %v", err)
	}
	tbMustf(t, viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 7, 1), "SendVideoPLI slot=7 failed: %v")
	nx, ny := 0.5, 0.5
	badSlotInput, _ := json.Marshal(MeshDesktopInputEnvelope{ClientID: "slot7-client", Event: &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny}})
	tbMustf(t, viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 7, 1, badSlotInput), "SendInputEvent slot=7 failed: %v")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && bridge.Stats().InputEventsDenied == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 || st.VideoFramesSent != 0 || st.InputEventsDenied == 0 || st.InputEventsHandled != 0 {
		t.Fatalf("unregistered DisplaySlot=7 leaked into physical desktop: stats=%+v", st)
	}
	for i := 0; i < 6; i++ {
		raw, _ := json.Marshal(MeshDesktopInputEnvelope{ClientID: fmt.Sprintf("distinct-client-%d", i), Event: &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny}})
		tbMustf(t, viewerNode.SendInputEvent(ctx, hostNode.PeerID(), 0, uint32(20+i), raw), "SendInputEvent client %d failed: %v", i)
	}
	waitInputDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitInputDeadline) && bridge.Stats().InputEventsHandled < 6 {
		time.Sleep(15 * time.Millisecond)
	}
	tbLazyF(t, bridge.Stats().InputEventsHandled < 6, "expected 6 handled input events, got %+v", func() []any { return []any{bridge.Stats()} })
	bridge.mu.Lock()
	sessCount := len(bridge.inputSess)
	bridge.mu.Unlock()
	tbFailIf(t, sessCount != 1, "expected 1 reused input dispatcher per (peer, displaySlot), got %d", sessCount)
	tbMustf(t, viewerNode.SendVideoPLI(ctx, hostNode.PeerID(), 0, 1), "SendVideoPLI slot=0 failed: %v")
	startDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(startDeadline) && bridge.Stats().ActiveVideoStreams == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	tbLazyF(t, bridge.Stats().ActiveVideoStreams != 1, "expected 1 active video stream after PLI, got %+v", func() []any { return []any{bridge.Stats()} })
	_ = viewerNode.Close()
	hostNode.DisconnectPeer(viewerNode.PeerID())
	go func() {
		for i := byte(1); i <= 10; i++ {
			select {
			case deltaTrigger <- i:
			case <-ctx.Done():
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}()
	abortDeadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(abortDeadline) && bridge.Stats().ActiveVideoStreams != 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("expected video stream goroutine to exit after peer disconnect, stats=%+v", st)
	}
	srv.v2ViewersMu.Lock()
	totalViewers := 0
	for _, n := range srv.v2Viewers {
		totalViewers += n
	}
	srv.v2ViewersMu.Unlock()
	tbFailIf(t, totalViewers != 0, "expected desktop v2 viewer slots released after disconnect, got %d", totalViewers)
	_ = srv.Shutdown(ctx)
	srv.attachDesktopMeshBridge(hostNode)
	tbFailNowIf(t, srv.DesktopMeshBridge() != nil, "expected attachDesktopMeshBridge after Shutdown to remain nil")
}
