package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
)

func TestRemoteNodeDesktopV2VideoTunnelE2EAndFastInput(t *testing.T) {
	t.Parallel()
	const tok = "node-v2-e2e-tok"
	srv, _ := newTestServer(t, `{"http":{"apiToken":"`+tok+`"},"bots":[{"id":"a","name":"A"}]}`)

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	var (
		fakeCtrl = &testFakeStreamCtrl{}
		gotMu    sync.Mutex
		gotEvs   []desktop.UnifiedInput
		clickCh  = make(chan desktop.UnifiedInput, 8)
		hevcTrue = true
	)

	ag := node.NewAgent(node.AgentOptions{
		NodeID:      "mac-mini-test",
		Name:        "Mac Mini Test",
		BaseURL:     ts.URL,
		Token:       tok,
		Permissions: []string{node.PermDesktop},
		Enabled:     true,
		HTTPClient:  ts.Client(),
	})
	defer ag.Close()

	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78, 0x02, 0x27, 0xe5}
	pps := []byte{0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
	idrPayload := []byte{0x00, 0x00, 0x00, 0x05, 0x65, 0x88, 0x84, 0x00, 0x33}
	deltaPayload := []byte{0x00, 0x00, 0x00, 0x04, 0x41, 0x9a, 0x24, 0x6c}

	ag.SetDesktopTestHooks(&node.NodeDesktopTestHooks{
		HEVCOK: &hevcTrue,
		SubscribeV2: func(
			ctx context.Context,
			slot, preset, codec string,
			onMeta func(desktop.H264Meta) error,
			onReady func(desktop.StreamControl),
			onPacket func(desktop.VideoPacketV2) error,
		) error {
			codecWire := desktop.CodecWireH264
			if codec == "hevc" {
				codecWire = desktop.CodecWireHEVC
			}
			if err := onMeta(desktop.H264Meta{
				Codec:         codec,
				Preset:        preset,
				FPS:           30,
				Width:         1920,
				Height:        1080,
				LogicalWidth:  1920,
				LogicalHeight: 1080,
				Backend:       "darwin-sck-vt",
			}); err != nil {
				return err
			}
			onReady(fakeCtrl)
			if err := onPacket(desktop.VideoPacketV2{
				Kind:     desktop.PacketCodecConfig,
				MsgType:  desktop.V2MsgCodecConfig,
				Codec:    codecWire,
				Flags:    desktop.FlagConfigIncluded,
				Epoch:    1,
				Seq:      1,
				PTSUs:    1000,
				Width:    1920,
				Height:   1080,
				LogicalW: 1920,
				LogicalH: 1080,
				Config: &desktop.CodecConfigV2{
					Codec:       codec,
					CodecString: "avc1.640028",
					ParamSets:   [][]byte{sps, pps},
				},
			}); err != nil {
				return err
			}
			if err := onPacket(desktop.VideoPacketV2{
				Kind:     desktop.PacketVideoFrame,
				MsgType:  desktop.V2MsgVideoFrame,
				Codec:    codecWire,
				Flags:    desktop.FlagIDR,
				Epoch:    1,
				Seq:      2,
				PTSUs:    2000,
				Width:    1920,
				Height:   1080,
				LogicalW: 1920,
				LogicalH: 1080,
				Payload:  idrPayload,
			}); err != nil {
				return err
			}
			ticker := time.NewTicker(25 * time.Millisecond)
			defer ticker.Stop()
			var seq uint32 = 3
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
					seq++
					if err := onPacket(desktop.VideoPacketV2{
						Kind:     desktop.PacketVideoFrame,
						MsgType:  desktop.V2MsgVideoFrame,
						Codec:    codecWire,
						Flags:    0,
						Epoch:    1,
						Seq:      seq,
						PTSUs:    uint64(seq) * 33333,
						Width:    1920,
						Height:   1080,
						LogicalW: 1920,
						LogicalH: 1080,
						Payload:  deltaPayload,
					}); err != nil {
						return err
					}
				}
			}
		},
		SendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error {
			gotMu.Lock()
			gotEvs = append(gotEvs, ev)
			gotMu.Unlock()
			if ev.Kind == "click" {
				select {
				case clickCh <- ev:
				default:
				}
			}
			return nil
		},
	})

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := srv.nodes().Get("mac-mini-test"); ok && n.Connected && n.HasCapability(protocol.CapNodeDesktopV2Video) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	nInfo, ok := srv.nodes().Get("mac-mini-test")
	if !ok || !nInfo.Connected || !nInfo.HasCapability(protocol.CapNodeDesktopV2Video) {
		t.Fatalf("expected remote node connected with %s, got %+v", protocol.CapNodeDesktopV2Video, nInfo)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	videoURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/video/ws?target=node:mac-mini-test&codec=hevc&preset=auto&net=cellular&maxW=1920&maxH=1080"
	vConn, _, err := websocket.Dial(ctx, videoURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + tok}},
	})
	if err != nil {
		t.Fatalf("dial remote node video ws: %v", err)
	}
	defer vConn.CloseNow()

	ready, cfgHdr, _, idrHdr := readUntilConfigAndIDR(t, ctx, vConn)
	if ready.Codec != "hevc" {
		t.Fatalf("remote node video codec = %q, want hevc", ready.Codec)
	}
	if ready.Preset != "medium" {
		t.Fatalf("remote node cellular preset = %q, want medium", ready.Preset)
	}
	if ready.TransportClass != string(desktop.TransportCellular) {
		t.Fatalf("remote node transportClass = %q, want cellular", ready.TransportClass)
	}
	if !strings.HasPrefix(ready.Backend, "node/") {
		t.Fatalf("remote node backend = %q, want node/ prefix", ready.Backend)
	}
	if cfgHdr.Codec != V2CodecHEVC || idrHdr.Codec != V2CodecHEVC {
		t.Fatalf("expected HEVC wire frames, got cfg=%d idr=%d", cfgHdr.Codec, idrHdr.Codec)
	}

	if err := vConn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","ts":998877}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	gotPong := false
	pongDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(pongDeadline) {
		typ, data, rerr := vConn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read pong: %v", rerr)
		}
		if typ == websocket.MessageText {
			var p V2PongMsg
			if json.Unmarshal(data, &p) == nil && p.Type == "pong" && p.TS == 998877 {
				gotPong = true
				break
			}
		}
	}
	if !gotPong {
		t.Fatalf("did not receive pong from remote node video tunnel")
	}

	ctrlURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=node:mac-mini-test"
	cConn, _, err := websocket.Dial(ctx, ctrlURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + tok}},
	})
	if err != nil {
		t.Fatalf("dial remote node control ws: %v", err)
	}
	defer cConn.CloseNow()

	_, helloRaw, err := cConn.Read(ctx)
	if err != nil {
		t.Fatalf("read control hello: %v", err)
	}
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(helloRaw, &hello); err != nil || hello.Type != "hello" {
		t.Fatalf("unexpected control hello: %s (%v)", string(helloRaw), err)
	}

	for i := 0; i < 5; i++ {
		nx := 0.1 * float64(i+1)
		ny := 0.2
		req, _ := json.Marshal(V2ControlClientMsg{
			Type:  "input",
			ID:    uint64(i + 1),
			Event: &V2InputEvent{Kind: "move", NX: &nx, NY: &ny},
		})
		if err := cConn.Write(ctx, websocket.MessageText, req); err != nil {
			t.Fatalf("write move: %v", err)
		}
	}
	nx, ny := 0.5, 0.5
	clickReq, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    100,
		Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1},
	})
	if err := cConn.Write(ctx, websocket.MessageText, clickReq); err != nil {
		t.Fatalf("write click: %v", err)
	}

	select {
	case ev := <-clickCh:
		if ev.Kind != "click" {
			t.Fatalf("unexpected fast input kind: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for fast click input on remote node")
	}
}

func TestRemoteNodeVideoTunnelRejectsCrossNodeTokenHijack(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{
		"http": {
			"apiToken": "admin-tok",
			"deviceTokens": [
				{"id": "tok-a", "token": "secret-a", "nodeId": "node-a", "scopes": ["node"]},
				{"id": "tok-b", "token": "secret-b", "nodeId": "node-b", "scopes": ["node"]}
			]
		},
		"bots": [{"id": "a", "name": "A"}]
	}`)

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	agA := node.NewAgent(node.AgentOptions{
		NodeID:      "node-a",
		Name:        "Node A",
		BaseURL:     ts.URL,
		Token:       "secret-a",
		Permissions: []string{node.PermDesktop},
		Enabled:     true,
		HTTPClient:  ts.Client(),
	})
	defer agA.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := srv.nodes().Get("node-a"); ok && n.Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	streamID, _, cleanup := srv.registerNodeVideoRendezvous("node-a")
	defer cleanup()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/nodes/desktop/v2/video/ws?streamId="+streamID+"&nodeId=node-a", nil)
	req.Header.Set("Authorization", "Bearer secret-b")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("hijack request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-node token status = %d, want 403", resp.StatusCode)
	}
}

func TestDesktopV2ControlAsyncEditableProbeDoesNotBlockInput(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-async-tok"},"bots":[{"id":"a","name":"A"}]}`)

	var secondInputAt atomic.Int64
	var clickInputAt atomic.Int64
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(ctx context.Context, slot string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080}
		},
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error {
			if ev.Kind == "click" {
				clickInputAt.Store(time.Now().UnixNano())
			} else if ev.Kind == "key" {
				secondInputAt.Store(time.Now().UnixNano())
			}
			return nil
		},
		focusedEditable: func(ctx context.Context, slot string) (bool, bool) {
			time.Sleep(120 * time.Millisecond)
			return true, true
		},
	}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-async-tok"}},
	})
	if err != nil {
		t.Fatalf("dial control ws: %v", err)
	}
	defer conn.CloseNow()

	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read hello: %v", err)
	}

	nx, ny := 0.5, 0.5
	clickReq, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    1,
		Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1},
	})
	keyReq, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    2,
		Event: &V2InputEvent{Kind: "key", Key: "a", Code: "KeyA"},
	})
	if err := conn.Write(ctx, websocket.MessageText, clickReq); err != nil {
		t.Fatalf("write click: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, keyReq); err != nil {
		t.Fatalf("write key: %v", err)
	}

	gotAck1 := false
	gotAck2 := false
	for !gotAck1 || !gotAck2 {
		_, raw, rerr := conn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read acks: %v", rerr)
		}
		var ack V2InputAckMsg
		if json.Unmarshal(raw, &ack) == nil && ack.Type == "input_ack" {
			if ack.ID == 1 && ack.OK {
				gotAck1 = true
			}
			if ack.ID == 2 && ack.OK {
				gotAck2 = true
			}
		}
	}
	delta := time.Duration(secondInputAt.Load() - clickInputAt.Load())
	if delta > 80*time.Millisecond {
		t.Fatalf("second input blocked by editable probe: delta=%v, want <80ms", delta)
	}
}
