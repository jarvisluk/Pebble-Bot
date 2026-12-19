package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopConnectStageJSONAndTraceID(t *testing.T) {
	t.Parallel()

	msg := V2ConnectStageMsg{
		Type:      "connect_stage",
		TraceID:   "ds_a1b2c3d4",
		Stage:     V2ConnectStageStallWarning,
		Detail:    "waiting for first frame",
		Transport: string(desktop.TransportLAN),
		Route:     "lan-direct",
		PeerAddr:  "192.168.1.10:3790",
		ElapsedMs: 2510,
		Attempt:   2,
		Warning:   "no video frame received within 2.5s",
		ErrorCode: ErrCodeStreamTimeout,
	}
	raw, err := json.Marshal(msg)
	tbMustf(t, err, "marshal V2ConnectStageMsg: %v")

	var decoded map[string]any
	tbMustf(t, json.Unmarshal(raw, &decoded), "unmarshal V2ConnectStageMsg map: %v")
	wantKeys := []string{
		"type", "traceId", "stage", "detail", "transport",
		"route", "peerAddr", "elapsedMs", "attempt", "warning", "errorCode",
	}
	for _, k := range wantKeys {
		if _, ok := decoded[k]; !ok {
			t.Fatalf("missing expected JSON key %q in %s", k, string(raw))
		}
	}
	var roundTrip V2ConnectStageMsg
	tbMustf(t, json.Unmarshal(raw, &roundTrip), "unmarshal V2ConnectStageMsg struct: %v")
	if roundTrip != msg {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", roundTrip, msg)
	}

	// Query param trace_id takes precedence over header.
	reqQuery := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws?trace_id=ds_11223344", nil)
	reqQuery.Header.Set(headerDesktopTraceID, "ds_99887766")
	if got := resolveDesktopTraceID(reqQuery); got != "ds_11223344" {
		t.Fatalf("resolveDesktopTraceID(query+header) = %q, want ds_11223344", got)
	}

	// Header fallback when query param absent.
	reqHdr := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws", nil)
	reqHdr.Header.Set(headerDesktopTraceID, "trace-from-hdr_01")
	if got := resolveDesktopTraceID(reqHdr); got != "trace-from-hdr_01" {
		t.Fatalf("resolveDesktopTraceID(header) = %q, want trace-from-hdr_01", got)
	}

	// Auto-generate ds_<8-hex> when neither is provided.
	reqEmpty := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws", nil)
	autoID := resolveDesktopTraceID(reqEmpty)
	if !regexp.MustCompile(`^ds_[0-9a-f]{8}$`).MatchString(autoID) {
		t.Fatalf("auto-generated traceId = %q, want ^ds_[0-9a-f]{8}$", autoID)
	}

	// IPv6 link-local with zone ID should classify as LAN, not WAN.
	reqIPv6Zone := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws", nil)
	reqIPv6Zone.RemoteAddr = "[fe80::1%en0]:54321"
	if cls := classifyDirectSocketTransport(reqIPv6Zone); cls != desktop.TransportLAN {
		t.Fatalf("classifyDirectSocketTransport(IPv6 link-local zone) = %q, want %q", cls, desktop.TransportLAN)
	}
	reqIPv4LAN := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws", nil)
	reqIPv4LAN.RemoteAddr = "192.168.1.42:54321"
	if cls := classifyDirectSocketTransport(reqIPv4LAN); cls != desktop.TransportLAN {
		t.Fatalf("classifyDirectSocketTransport(IPv4 LAN) = %q, want %q", cls, desktop.TransportLAN)
	}
}

func TestDesktopConnectDatagramSubErrorLoggedAndTornDown(t *testing.T) {
	t.Parallel()
	const tok = "dgram-sub-err-tok"
	hubHost, srvHost, _ := newDesktopMeshE2EServer(t, tok, true, nil)
	hubViewer, _, _ := newDesktopMeshE2EServer(t, tok, true, nil)
	viewerPeer := hubViewer.MeshNode().PeerID()
	hubHost.RegisterDeviceMeshPeer("viewer", viewerPeer, hubViewer.MeshNode().LocalAddr().String())

	wantErr := errors.New("synthetic capture start failure")
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		return wantErr
	})
	defer fakeHub.Close()
	srvHost.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	bridge := srvHost.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge on host")

	const traceID = "ds_cafe1234"
	const sessionID = "sess-err-1"
	err := bridge.StartVideoStream(viewerPeer, 0, "h264", "medium", MeshVideoStreamOptions{
		TransportClass: desktop.TransportLAN,
		SessionID:      sessionID,
		TraceID:        traceID,
	})
	tbMustf(t, err, "StartVideoStream: %v")

	deadline := time.Now().Add(3 * time.Second)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	var foundSubErr, foundStart bool
	for time.Now().Before(deadline) {
		entries := srvHost.diagLogs().Query(diaglog.QueryFilter{Category: "desktop", Limit: 50}).Entries
		for _, e := range entries {
			if e.Message == "desktop_mesh_dgram_start" && e.Fields["traceId"] == traceID && e.Fields["sessionId"] == sessionID {
				foundStart = true
			}
			if e.Message == "desktop_mesh_dgram_sub_err" &&
				e.Fields["traceId"] == traceID &&
				e.Fields["sessionId"] == sessionID &&
				e.Fields["peerId"] == viewerPeer.String() &&
				strings.Contains(e.Fields["err"], wantErr.Error()) {
				foundSubErr = true
			}
		}
		if foundSubErr && foundStart && bridge.Stats().ActiveVideoStreams == 0 {
			break
		}
		<-tick.C
	}
	if !foundStart {
		t.Fatalf("expected desktop_mesh_dgram_start diaglog entry with traceId=%s", traceID)
	}
	if !foundSubErr {
		t.Fatalf("expected desktop_mesh_dgram_sub_err diaglog entry with traceId=%s, sessionId=%s, peerId=%s", traceID, sessionID, viewerPeer.String())
	}
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("expected ActiveVideoStreams=0 after subscribeV2 error teardown, got %+v", st)
	}
}

func TestDesktopConnectDatagramFirstFrameWatchdogAndWSFallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const tok = "watchdog-fallback-tok"
	const traceID = "ds_deadbeef"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)

	// Force QUIC stream to fail so viewer falls back to datagram mode.
	hubB.MeshNode().HandleStream(mesh.StreamDesktopVideo, nil)

	// First subscription (datagram mode) stalls with 0 frames; second (WS fallback) succeeds immediately.
	var subAttempt atomic.Int32
	fakeHub := desktop.NewStreamHub(func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		n := subAttempt.Add(1)
		if n == 1 {
			<-sctx.Done()
			return sctx.Err()
		}
		if err := onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake/ws-fallback"}); err != nil {
			return err
		}
		if err := onChunk(makeTestH264IDRChunk(0x42, 64)); err != nil {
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

	// Use fast watchdog timers for deterministic testing under -race.
	srvA.v2LocalHooks = &desktopV2LocalHooks{
		dgramStallWarnTimeout:  120 * time.Millisecond,
		dgramFirstFrameTimeout: 350 * time.Millisecond,
	}

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/video/ws?target=host:hostB&codec=h264&trace_id=" + traceID
	hdr := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial peer video ws: %v")
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)

	seenStages := make(map[string]V2ConnectStageMsg)
	var gotReady, gotConfig, gotIDR bool
	for !(gotReady && gotConfig && gotIDR) {
		typ, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil, "read ws: %v (ready=%v cfg=%v idr=%v stages=%v)", rerr, gotReady, gotConfig, gotIDR, seenStages)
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
				if st.TraceID != traceID {
					t.Fatalf("connect_stage traceId = %q, want %q (stage=%s)", st.TraceID, traceID, st.Stage)
				}
				seenStages[st.Stage] = st
			case "video_ready":
				var ready V2VideoReadyMsg
				tbMustf(t, json.Unmarshal(data, &ready), "unmarshal video_ready: %v")
				gotReady = true
			}
			continue
		}
		vhdr, _ := tbVal2(DecodeV2Frame(data))(t, "DecodeV2Frame: %v")
		if vhdr.MsgType == V2MsgCodecConfig {
			gotConfig = true
		}
		if vhdr.MsgType == V2MsgVideoFrame && vhdr.Flags&V2FlagKey != 0 {
			gotIDR = true
		}
	}

	for _, wantStage := range []string{
		V2ConnectStageMeshResolving,
		V2ConnectStageMeshFallbackDatagram,
		V2ConnectStageStallWarning,
		V2ConnectStageMeshFallbackWS,
		V2ConnectStageFirstFrameProxied,
	} {
		st, ok := seenStages[wantStage]
		if !ok {
			t.Fatalf("expected connect_stage %q, saw stages: %+v", wantStage, seenStages)
		}
		if wantStage == V2ConnectStageStallWarning && strings.TrimSpace(st.Warning) == "" {
			t.Fatalf("expected non-empty warning on stall_warning stage: %+v", st)
		}
	}

	// Verify structured diaglog events on viewer hub are correlated by traceId.
	entries := srvA.diagLogs().Query(diaglog.QueryFilter{Category: "desktop", Limit: 100}).Entries
	seenEvents := make(map[string]bool)
	for _, e := range entries {
		if e.Fields["traceId"] == traceID {
			seenEvents[e.Message] = true
		}
	}
	for _, wantEv := range []string{
		"desktop_connect_start",
		"desktop_mesh_route_select",
		"desktop_mesh_fallback",
		"desktop_mesh_dgram_start",
		"desktop_mesh_first_frame_timeout",
	} {
		if !seenEvents[wantEv] {
			t.Fatalf("expected diaglog event %q with traceId=%s; saw events: %v", wantEv, traceID, seenEvents)
		}
	}
}
