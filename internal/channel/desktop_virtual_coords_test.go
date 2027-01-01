package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestV2EventToRemoteUnifiedPreservesNormalizedCoords(t *testing.T) {
	t.Parallel()
	stale1080p := V2DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080}

	nx, ny := 0.5, 0.25
	x, y := 960.0, 270.0
	u := v2EventToRemoteUnified(V2InputEvent{Kind: "move", NX: &nx, NY: &ny, X: &x, Y: &y}, stale1080p)
	if u.X != nil || u.Y != nil {
		t.Fatalf("expected remote UnifiedInput to leave X/Y nil when NX/NY present, got X=%v Y=%v", u.X, u.Y)
	}
	if u.NX == nil || u.NY == nil || *u.NX != 0.5 || *u.NY != 0.25 {
		t.Fatalf("expected NX=0.5 NY=0.25 preserved, got NX=%v NY=%v", u.NX, u.NY)
	}

	// Binary HID fastpath must encode normalized flag rather than pre-projected pixels.
	var buf [MeshHIDBinaryMaxFrameLen]byte
	n, ok := EncodeMeshHIDBinaryTo(buf[:], "viewer-1", u)
	if !ok {
		t.Fatalf("expected normalized move to encode as compact binary HID frame")
	}
	_, dec, decOK := DecodeMeshHIDBinary(buf[:n])
	if !decOK || dec.X != nil || dec.Y != nil || dec.NX == nil || dec.NY == nil {
		t.Fatalf("expected binary HID decode to preserve normalized coords, got %+v", dec)
	}
	if math.Abs(*dec.NX-0.5) > 1e-5 || math.Abs(*dec.NY-0.25) > 1e-5 {
		t.Fatalf("decoded normalized coords = (%v,%v), want (0.5,0.25)", *dec.NX, *dec.NY)
	}

	// Drag endpoints with normalized coords must also stay normalized.
	fnx, fny, tnx, tny := 0.1, 0.2, 0.9, 0.8
	drag := v2EventToRemoteUnified(V2InputEvent{
		Kind:   "drag",
		FromNX: &fnx, FromNY: &fny,
		ToNX: &tnx, ToNY: &tny,
		Button: "left",
	}, stale1080p)
	if drag.FromX != nil || drag.ToX != nil || drag.FromNX == nil || drag.ToNX == nil {
		t.Fatalf("expected drag to preserve FromNX/ToNX, got %+v", drag)
	}

	// Legacy absolute-only events without NX/NY still pass through resolved X/Y.
	lx, ly := 400.0, 300.0
	legacy := v2EventToRemoteUnified(V2InputEvent{Kind: "click", X: &lx, Y: &ly, Button: "left"}, stale1080p)
	if legacy.X == nil || legacy.Y == nil || *legacy.X != 400 || *legacy.Y != 300 {
		t.Fatalf("expected legacy X/Y preserved, got %+v", legacy)
	}
}

func TestPeerDesktopV2VirtualScreenMouseCoordsHoverAndClickE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const tok = "peer-virtual-coords-tok"
	hubB, srvB, _ := newDesktopMeshE2EServer(t, tok, true, nil)

	var metricsMu sync.RWMutex
	curW, curH := 1440.0, 900.0
	getMetrics := func() desktop.DisplayMetrics {
		metricsMu.RLock()
		w, h := curW, curH
		metricsMu.RUnlock()
		return desktop.DisplayMetrics{
			LogicalX:      0,
			LogicalY:      0,
			LogicalWidth:  w,
			LogicalHeight: h,
			PixelWidth:    int(w),
			PixelHeight:   int(h),
		}
	}

	inputCh := make(chan desktop.UnifiedInput, 16)
	srvB.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return getMetrics()
		},
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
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

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/api/desktop/v2/control/ws?target=host:hostB&clientId=viewer-virt-1"
	hdr := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{tsA.URL}}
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
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "hello" {
		t.Fatalf("unexpected hello: %s err=%v", string(rawHello), err)
	}
	if hello.DisplayMetrics.LogicalWidth != 1440 || hello.DisplayMetrics.LogicalHeight != 900 {
		t.Fatalf("hello displayMetrics = %vx%v, want 1440x900", hello.DisplayMetrics.LogicalWidth, hello.DisplayMetrics.LogicalHeight)
	}

	waitEvent := func(wantKind string, wantX, wantY float64) {
		t.Helper()
		deadline := time.After(4 * time.Second)
		for {
			select {
			case ev := <-inputCh:
				if ev.Kind != wantKind {
					continue
				}
				if ev.X == nil || ev.Y == nil {
					t.Fatalf("event %q missing resolved X/Y: %+v", wantKind, ev)
				}
				if math.Abs(*ev.X-wantX) > 1.0 || math.Abs(*ev.Y-wantY) > 1.0 {
					t.Fatalf("event %q landed at (%v,%v), want (%v,%v)", wantKind, *ev.X, *ev.Y, wantX, wantY)
				}
				return
			case <-deadline:
				t.Fatalf("timed out waiting for %q at (%v,%v)", wantKind, wantX, wantY)
			}
		}
	}

	// 1. Hover move (Tier 1 QUIC Binary HID Datagram) at center of 1440x900 virtual display.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":1,"clientId":"viewer-virt-1","event":{"kind":"move","nx":0.5,"ny":0.5,"x":960,"y":540}}`)); err != nil {
		t.Fatalf("write hover move: %v", err)
	}
	waitEvent("move", 720, 450)

	// 2. Click (Tier 1 reliable peer control WS) at same normalized center must agree with hover!
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":2,"clientId":"viewer-virt-1","event":{"kind":"click","nx":0.5,"ny":0.5,"x":960,"y":540,"button":"left"}}`)); err != nil {
		t.Fatalf("write click: %v", err)
	}
	waitEvent("click", 720, 450)

	// 3. Mid-session virtual display geometry change (1440x900 -> 1280x800):
	//    next hover datagram must immediately project against live 1280x800 without reconnecting.
	metricsMu.Lock()
	curW, curH = 1280, 800
	metricsMu.Unlock()

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"mouse_move","clientId":"viewer-virt-1","nx":0.25,"ny":0.75}`)); err != nil {
		t.Fatalf("write flat mouse_move after resize: %v", err)
	}
	waitEvent("move", 320, 600)
}
