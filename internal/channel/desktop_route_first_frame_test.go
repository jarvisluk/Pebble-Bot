package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
	"github.com/jarvisluk/pebble-kit/mesh"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEffectiveConnectRoute(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		clientTransport desktop.TransportClass
		peerRoute       string
		want            string
	}{
		// Cellular first hop: never downgrade to lan-direct or local; preserve relay.
		{name: "cellular + local", clientTransport: desktop.TransportCellular, peerRoute: "local", want: "cellular"},
		{name: "cellular + lan-direct", clientTransport: desktop.TransportCellular, peerRoute: "lan-direct", want: "cellular"},
		{name: "cellular + lan", clientTransport: desktop.TransportCellular, peerRoute: "lan", want: "cellular"},
		{name: "cellular + wan-direct", clientTransport: desktop.TransportCellular, peerRoute: "wan-direct", want: "cellular"},
		{name: "cellular + ws", clientTransport: desktop.TransportCellular, peerRoute: "ws", want: "cellular"},
		{name: "cellular + empty", clientTransport: desktop.TransportCellular, peerRoute: "", want: "cellular"},
		{name: "cellular + relay", clientTransport: desktop.TransportCellular, peerRoute: "relay", want: "relay"},

		// Tailcat first hop.
		{name: "tailcat + local", clientTransport: desktop.TransportTailcat, peerRoute: "local", want: "tailcat"},
		{name: "tailcat + lan-direct", clientTransport: desktop.TransportTailcat, peerRoute: "lan-direct", want: "tailcat"},
		{name: "tailcat + wan-direct", clientTransport: desktop.TransportTailcat, peerRoute: "wan-direct", want: "tailcat"},
		{name: "tailcat + ws", clientTransport: desktop.TransportTailcat, peerRoute: "ws", want: "tailcat"},
		{name: "tailcat + empty", clientTransport: desktop.TransportTailcat, peerRoute: "", want: "tailcat"},
		{name: "tailcat + relay", clientTransport: desktop.TransportTailcat, peerRoute: "relay", want: "relay"},

		// Tailscale first hop.
		{name: "tailscale + local", clientTransport: desktop.TransportTailscale, peerRoute: "local", want: "tailscale"},
		{name: "tailscale + lan-direct", clientTransport: desktop.TransportTailscale, peerRoute: "lan-direct", want: "tailscale"},
		{name: "tailscale + wan-direct", clientTransport: desktop.TransportTailscale, peerRoute: "wan-direct", want: "tailscale"},
		{name: "tailscale + empty", clientTransport: desktop.TransportTailscale, peerRoute: "", want: "tailscale"},
		{name: "tailscale + relay", clientTransport: desktop.TransportTailscale, peerRoute: "relay", want: "relay"},

		// WAN first hop.
		{name: "wan + local", clientTransport: desktop.TransportWAN, peerRoute: "local", want: "wan-direct"},
		{name: "wan + lan-direct", clientTransport: desktop.TransportWAN, peerRoute: "lan-direct", want: "wan-direct"},
		{name: "wan + wan-direct", clientTransport: desktop.TransportWAN, peerRoute: "wan-direct", want: "wan-direct"},
		{name: "wan + ws", clientTransport: desktop.TransportWAN, peerRoute: "ws", want: "wan-direct"},
		{name: "wan + empty", clientTransport: desktop.TransportWAN, peerRoute: "", want: "wan-direct"},
		{name: "wan + relay", clientTransport: desktop.TransportWAN, peerRoute: "relay", want: "relay"},

		// LAN first hop: preserve second-hop route.
		{name: "lan + local", clientTransport: desktop.TransportLAN, peerRoute: "local", want: "local"},
		{name: "lan + lan-direct", clientTransport: desktop.TransportLAN, peerRoute: "lan-direct", want: "lan-direct"},
		{name: "lan + wan-direct", clientTransport: desktop.TransportLAN, peerRoute: "wan-direct", want: "wan-direct"},
		{name: "lan + relay", clientTransport: desktop.TransportLAN, peerRoute: "relay", want: "relay"},
		{name: "lan + ws", clientTransport: desktop.TransportLAN, peerRoute: "ws", want: "ws"},
		{name: "lan + empty", clientTransport: desktop.TransportLAN, peerRoute: "", want: ""},

		// Unspecified first hop & normalization.
		{name: "empty + local", clientTransport: "", peerRoute: "local", want: "local"},
		{name: "empty + lan-direct", clientTransport: "", peerRoute: "lan-direct", want: "lan-direct"},
		{name: "empty + relay", clientTransport: "", peerRoute: " RELAY ", want: "relay"},
		{name: "mixed case transport", clientTransport: desktop.TransportClass(" Cellular "), peerRoute: "LAN-DIRECT", want: "cellular"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := effectiveConnectRoute(tc.clientTransport, tc.peerRoute); got != tc.want {
				t.Fatalf("effectiveConnectRoute(%q, %q) = %q, want %q", tc.clientTransport, tc.peerRoute, got, tc.want)
			}
		})
	}

	// Verify desktopConnectTrace.stageMsg automatically protects against leaking lan-direct/local.
	tr := newDesktopConnectTrace("ds_12345678", "host:mac-mini", desktop.TransportCellular)
	msg := tr.stageMsg(V2ConnectStageMeshDialing, connectStageOpts{Route: "lan-direct"})
	if msg.Route != "cellular" {
		t.Fatalf("stageMsg(cellular, lan-direct).Route = %q, want cellular", msg.Route)
	}
	relayMsg := tr.stageMsg(V2ConnectStageMeshDialing, connectStageOpts{Route: "relay"})
	if relayMsg.Route != "relay" {
		t.Fatalf("stageMsg(cellular, relay).Route = %q, want relay", relayMsg.Route)
	}
}

func TestCapMeshStreamPresetForViewport(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		preset         string
		transport      desktop.TransportClass
		isAuto         bool
		maxViewportDim int
		want           string
	}{
		{name: "cellular auto 1920 caps high to medium", preset: "high", transport: desktop.TransportCellular, isAuto: true, maxViewportDim: 1920, want: "medium"},
		{name: "cellular auto 1280 caps high to low", preset: "high", transport: desktop.TransportCellular, isAuto: true, maxViewportDim: 1280, want: "low"},
		{name: "cellular auto 640 caps high to preview", preset: "high", transport: desktop.TransportCellular, isAuto: true, maxViewportDim: 640, want: "preview"},
		{name: "cellular auto omitted viewport caps high to medium", preset: "high", transport: desktop.TransportCellular, isAuto: true, maxViewportDim: 0, want: "medium"},
		{name: "tailcat auto omitted viewport caps high to medium", preset: "high", transport: desktop.TransportTailcat, isAuto: true, maxViewportDim: 0, want: "medium"},
		{name: "wan auto 1920 caps high to medium", preset: "high", transport: desktop.TransportWAN, isAuto: true, maxViewportDim: 1920, want: "medium"},
		{name: "tailscale auto 1920 caps high to medium", preset: "high", transport: desktop.TransportTailscale, isAuto: true, maxViewportDim: 1920, want: "medium"},
		{name: "wan auto 2560 keeps high", preset: "high", transport: desktop.TransportWAN, isAuto: true, maxViewportDim: 2560, want: "high"},
		{name: "cellular explicit ultra respected", preset: "ultra", transport: desktop.TransportCellular, isAuto: false, maxViewportDim: 1920, want: "ultra"},
		{name: "lan auto unconstrained keeps ultra", preset: "ultra", transport: desktop.TransportLAN, isAuto: true, maxViewportDim: 0, want: "ultra"},
		{name: "lan auto 1920 keeps high", preset: "high", transport: desktop.TransportLAN, isAuto: true, maxViewportDim: 1920, want: "high"},
		{name: "already stepped down low not upgraded", preset: "low", transport: desktop.TransportCellular, isAuto: true, maxViewportDim: 1920, want: "low"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := capMeshStreamPresetForViewport(tc.preset, tc.transport, tc.isAuto, tc.maxViewportDim)
			if got != tc.want {
				t.Fatalf("capMeshStreamPresetForViewport(%q, %q, %v, %d) = %q, want %q",
					tc.preset, tc.transport, tc.isAuto, tc.maxViewportDim, got, tc.want)
			}
		})
	}
}

func TestFirstFrameProxiedMeshStreamOrderSkipsIdleAndPreservesRoute(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const tok = "stream-order-tok"
	const traceID = "ds_1122aabb"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)

	sendActiveCh := make(chan struct{})
	var subPresetMu sync.Mutex
	var subscribedPreset string
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		subPresetMu.Lock()
		subscribedPreset = preset
		subPresetMu.Unlock()
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, BitrateKbps: 8000, Preset: preset, Codec: codec, Backend: "fake/mesh-stream"}); err != nil {
			return err
		}
		idleChunk := makeTestH264IDRChunk(0x11, 64)
		idleChunk.IdleHeartbeat = true
		if err := onChunk(idleChunk); err != nil {
			return err
		}
		select {
		case <-sendActiveCh:
		case <-sctx.Done():
			return sctx.Err()
		}
		if err := onChunk(makeTestH264IDRChunk(0x22, 64)); err != nil {
			return err
		}
		<-sctx.Done()
		return sctx.Err()
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	meshURLB := peerLoopbackMeshURL(t, hubB)
	hubA, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok}}
	})
	hubB.RegisterDeviceMeshPeer("hostA", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/video/ws?target=host:hostB&codec=h264&preset=auto&net=cellular&maxW=1920&maxH=1080&trace_id=" + traceID
	hdr := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial peer stream ws: %v")
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)

	var (
		gotIdleFrame         bool
		gotActiveFrame       bool
		gotFirstFrameProxied bool
		activeFrameBeforeEvt bool
		activeReleased       bool
		readyMsg             V2VideoReadyMsg
		stages               []V2ConnectStageMsg
	)
	for !(gotActiveFrame && gotFirstFrameProxied) {
		typ, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read ws: %v (idle=%v active=%v proxied=%v stages=%+v)", rerr, gotIdleFrame, gotActiveFrame, gotFirstFrameProxied, stages)
		if typ == websocket.MessageText {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &probe) != nil {
				continue
			}
			switch probe.Type {
			case "connect_stage":
				var st V2ConnectStageMsg
				tbMustf(t, json.Unmarshal(data, &st), "unmarshal connect_stage: %v")
				stages = append(stages, st)
				if st.Route != "cellular" {
					t.Fatalf("connect_stage %q reported Route=%q under cellular first-hop, want cellular (full=%+v)", st.Stage, st.Route, st)
				}
				if st.Stage == V2ConnectStageFirstFrameProxied {
					if !gotActiveFrame {
						t.Fatalf("received first_frame_proxied BEFORE active binary video frame (gotIdle=%v stages=%+v)", gotIdleFrame, stages)
					}
					gotFirstFrameProxied = true
					activeFrameBeforeEvt = true
				}
			case "video_ready":
				tbMustf(t, json.Unmarshal(data, &readyMsg), "unmarshal video_ready: %v")
			}
			continue
		}
		isActive, isIdle, _ := classifyWireVideoFrame(data)
		if isIdle {
			gotIdleFrame = true
			if gotFirstFrameProxied {
				t.Fatalf("first_frame_proxied must not be emitted on idle heartbeat frame")
			}
			if !activeReleased {
				activeReleased = true
				close(sendActiveCh)
			}
		} else if isActive {
			if gotFirstFrameProxied {
				t.Fatalf("first_frame_proxied arrived before active binary frame")
			}
			gotActiveFrame = true
		}
	}

	if !gotIdleFrame {
		t.Fatal("expected idle heartbeat frame to be observed before active frame")
	}
	if !activeFrameBeforeEvt {
		t.Fatal("expected active binary video frame strictly before first_frame_proxied stage")
	}
	if readyMsg.Preset != "medium" {
		t.Fatalf("cellular 1920x1080 video_ready preset = %q, want medium (avoid 2560x1440 giant keyframe)", readyMsg.Preset)
	}
	subPresetMu.Lock()
	gotSubPreset := subscribedPreset
	subPresetMu.Unlock()
	if gotSubPreset != "medium" {
		t.Fatalf("host subscribed preset = %q, want medium", gotSubPreset)
	}

	// Verify backend diagnostic log keeps both effective route ("cellular") and raw second-hop peerRoute ("lan-direct").
	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	var foundDiag bool
	for time.Now().Before(deadline) && !foundDiag {
		entries := srvA.diagLogs().Query(diaglog.QueryFilter{Category: "desktop", Limit: 100}).Entries
		for _, e := range entries {
			if e.Message == "desktop_first_frame_proxied" && e.Fields["traceId"] == traceID {
				if e.Fields["route"] != "cellular" || e.Fields["peerRoute"] != "lan-direct" {
					t.Fatalf("desktop_first_frame_proxied diag fields = %+v, want route=cellular peerRoute=lan-direct", e.Fields)
				}
				foundDiag = true
				break
			}
		}
		if !foundDiag {
			<-tick.C
		}
	}
	if !foundDiag {
		t.Fatalf("expected desktop_first_frame_proxied diag log for traceId=%s", traceID)
	}
}

func TestFirstFrameProxiedDatagramOrderSkipsIdleAndPreservesRoute(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const tok = "dgram-order-tok"
	const traceID = "ds_3344ccdd"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)

	// Force QUIC stream unavailable so Hub A falls back to datagram mode.
	hubB.MeshNode().HandleStream(mesh.StreamDesktopVideo, nil)

	sendActiveCh := make(chan struct{})
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, BitrateKbps: 8000, Preset: preset, Codec: codec, Backend: "fake/mesh-dgram"}); err != nil {
			return err
		}
		idleChunk := makeTestH264IDRChunk(0x31, 64)
		idleChunk.IdleHeartbeat = true
		if err := onChunk(idleChunk); err != nil {
			return err
		}
		select {
		case <-sendActiveCh:
		case <-sctx.Done():
			return sctx.Err()
		}
		if err := onChunk(makeTestH264IDRChunk(0x32, 64)); err != nil {
			return err
		}
		<-sctx.Done()
		return sctx.Err()
	})
	defer fakeHub.Close()
	srvB.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	meshURLB := peerLoopbackMeshURL(t, hubB)
	hubA, srvA, tsA := newDesktopMeshE2EServer(t, tok, true, func(cfg *config.HubConfig) {
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "hostB", Label: "Host B", URL: meshURLB, Token: tok}}
	})
	hubB.RegisterDeviceMeshPeer("hostA", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/video/ws?target=host:hostB&codec=h264&preset=auto&net=cellular&maxW=1920&maxH=1080&trace_id=" + traceID
	hdr := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial peer dgram ws: %v")
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)

	var (
		gotIdleFrame         bool
		gotActiveFrame       bool
		gotFirstFrameProxied bool
		activeReleased       bool
		stages               []V2ConnectStageMsg
	)
	for !(gotActiveFrame && gotFirstFrameProxied) {
		typ, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read ws: %v (idle=%v active=%v proxied=%v stages=%+v)", rerr, gotIdleFrame, gotActiveFrame, gotFirstFrameProxied, stages)
		if typ == websocket.MessageText {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &probe) != nil {
				continue
			}
			if probe.Type == "connect_stage" {
				var st V2ConnectStageMsg
				tbMustf(t, json.Unmarshal(data, &st), "unmarshal connect_stage: %v")
				stages = append(stages, st)
				if st.Route != "cellular" {
					t.Fatalf("datagram connect_stage %q reported Route=%q under cellular first-hop, want cellular (full=%+v)", st.Stage, st.Route, st)
				}
				if st.Stage == V2ConnectStageFirstFrameProxied {
					if !gotActiveFrame {
						t.Fatalf("datagram received first_frame_proxied BEFORE active binary video frame (gotIdle=%v stages=%+v)", gotIdleFrame, stages)
					}
					gotFirstFrameProxied = true
				}
			}
			continue
		}
		isActive, isIdle, _ := classifyWireVideoFrame(data)
		if isIdle {
			gotIdleFrame = true
			if gotFirstFrameProxied {
				t.Fatalf("datagram first_frame_proxied must not fire on idle heartbeat frame")
			}
			if !activeReleased {
				activeReleased = true
				close(sendActiveCh)
			}
		} else if isActive {
			if gotFirstFrameProxied {
				t.Fatalf("datagram first_frame_proxied arrived before active binary frame")
			}
			gotActiveFrame = true
		}
	}

	if !gotIdleFrame {
		t.Fatal("expected datagram idle heartbeat frame before active frame")
	}

	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	var foundDiag bool
	for time.Now().Before(deadline) && !foundDiag {
		entries := srvA.diagLogs().Query(diaglog.QueryFilter{Category: "desktop", Limit: 100}).Entries
		for _, e := range entries {
			if e.Message == "desktop_first_frame_proxied" && e.Fields["traceId"] == traceID {
				if e.Fields["route"] != "cellular" || e.Fields["peerRoute"] != "lan-direct" {
					t.Fatalf("datagram desktop_first_frame_proxied diag fields = %+v, want route=cellular peerRoute=lan-direct", e.Fields)
				}
				foundDiag = true
				break
			}
		}
		if !foundDiag {
			<-tick.C
		}
	}
	if !foundDiag {
		t.Fatalf("expected datagram desktop_first_frame_proxied diag log for traceId=%s", traceID)
	}
}

func TestDesktopLocalTargetRouteRespectsClientTransport(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const tok = "local-route-tok"
	_, srv, ts := newDesktopMeshE2EServer(t, tok, true, nil)

	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if err := onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake/local"}); err != nil {
			return err
		}
		if err := onChunk(makeTestH264IDRChunk(0x55, 64)); err != nil {
			return err
		}
		<-sctx.Done()
		return sctx.Err()
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	cases := []struct {
		name      string
		query     string
		extraHdr  map[string]string
		wantRoute string
	}{
		{
			name:      "cellular query overrides local",
			query:     "target=local&codec=h264&net=cellular&trace_id=ds_55660001",
			wantRoute: "cellular",
		},
		{
			name:      "tailcat header overrides local",
			query:     "target=local&codec=h264&trace_id=ds_55660002",
			extraHdr:  map[string]string{desktopv2.HeaderClientTransportClass: string(desktop.TransportTailcat)},
			wantRoute: "tailcat",
		},
		{
			name:      "lan loopback keeps local",
			query:     "target=local&codec=h264&trace_id=ds_55660003",
			wantRoute: "local",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/video/ws?" + tc.query
			hdr := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{ts.URL}}
			for k, v := range tc.extraHdr {
				hdr.Set(k, v)
			}
			conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial local ws: %v")
			defer conn.CloseNow()
			conn.SetReadLimit(16 << 20)

			var seenCapture, seenFirstFrame bool
			for !(seenCapture && seenFirstFrame) {
				typ, data, rerr := conn.Read(ctx)
				tbFailIf(t, rerr != nil, "read local ws: %v", rerr)
				if typ != websocket.MessageText {
					continue
				}
				var st V2ConnectStageMsg
				if json.Unmarshal(data, &st) != nil || st.Type != "connect_stage" {
					continue
				}
				if st.Route != tc.wantRoute {
					t.Fatalf("local target stage %q route = %q, want %q", st.Stage, st.Route, tc.wantRoute)
				}
				if st.Stage == V2ConnectStageCaptureStarting {
					seenCapture = true
				}
				if st.Stage == V2ConnectStageFirstFrameProxied {
					seenFirstFrame = true
				}
			}
		})
	}
}
