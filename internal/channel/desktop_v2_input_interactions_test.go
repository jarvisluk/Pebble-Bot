package channel

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/desktop"
)

func TestInputDispatcherPreservesDragMovesAndOrder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	downStarted := make(chan struct{}, 1)
	releaseDown := make(chan struct{})
	allDone := make(chan struct{}, 1)

	var mu sync.Mutex
	var got []desktop.UnifiedInput

	disp := newInputDispatcher(ctx, func(_ context.Context, ev desktop.UnifiedInput) error {
		if ev.Kind == "down" {
			select {
			case downStarted <- struct{}{}:
			default:
			}
			<-releaseDown
		}
		mu.Lock()
		got = append(got, ev)
		done := ev.Kind == "up"
		mu.Unlock()
		if done {
			select {
			case allDone <- struct{}{}:
			default:
			}
		}
		return nil
	}, nil)
	defer disp.Close()

	x1, y1 := 100.0, 100.0
	x2, y2 := 150.0, 160.0
	x3, y3 := 260.0, 280.0

	// Stale pre-click hover move should be superseded by down's coordinates.
	hx, hy := 10.0, 10.0
	if !disp.Enqueue(1, desktop.UnifiedInput{Kind: "move", X: &hx, Y: &hy}) {
		t.Fatal("enqueue hover move failed")
	}
	if !disp.Enqueue(2, desktop.UnifiedInput{Kind: "down", X: &x1, Y: &y1, Button: "left"}) {
		t.Fatal("enqueue down failed")
	}

	select {
	case <-downStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for down to start")
	}

	// While down is in-flight, enqueue two drag moves and mouse up back-to-back.
	if !disp.Enqueue(3, desktop.UnifiedInput{Kind: "move", X: &x2, Y: &y2}) {
		t.Fatal("enqueue drag move 1 failed")
	}
	if !disp.Enqueue(4, desktop.UnifiedInput{Kind: "move", X: &x3, Y: &y3}) {
		t.Fatal("enqueue drag move 2 failed")
	}
	if !disp.Enqueue(5, desktop.UnifiedInput{Kind: "up", X: &x3, Y: &y3, Button: "left"}) {
		t.Fatal("enqueue up failed")
	}

	close(releaseDown)

	select {
	case <-allDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for up to complete")
	}

	mu.Lock()
	defer mu.Unlock()

	// Find down, drag move, and up in causal order.
	downIdx, dragIdx, upIdx := -1, -1, -1
	for i, ev := range got {
		switch ev.Kind {
		case "down":
			downIdx = i
		case "move":
			if ev.X != nil && *ev.X == x3 && ev.Y != nil && *ev.Y == y3 {
				dragIdx = i
			}
		case "up":
			upIdx = i
		}
	}
	if downIdx < 0 || dragIdx < 0 || upIdx < 0 {
		t.Fatalf("expected down, final drag move (%v,%v), and up; got %+v", x3, y3, got)
	}
	if !(downIdx < dragIdx && dragIdx < upIdx) {
		t.Fatalf("expected strict drag ordering down(%d) < move(%d) < up(%d); got %+v", downIdx, dragIdx, upIdx, got)
	}
}

func TestInputDispatcherFlushesMoveBeforeScrollAndBlurReleasesAll(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	blurAck := make(chan uint64, 1)
	var mu sync.Mutex
	var got []desktop.UnifiedInput

	disp := newInputDispatcher(ctx, func(_ context.Context, ev desktop.UnifiedInput) error {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
		return nil
	}, func(id uint64, _ bool, _ error) {
		if id == 99 {
			select {
			case blurAck <- id:
			default:
			}
		}
	})
	defer disp.Close()

	mx, my := 320.0, 240.0
	disp.Enqueue(1, desktop.UnifiedInput{Kind: "move", X: &mx, Y: &my})
	disp.Enqueue(2, desktop.UnifiedInput{Kind: "scroll", DeltaX: 0, DeltaY: -3, ScrollUnit: "line"})
	disp.Enqueue(3, desktop.UnifiedInput{Kind: "mouse_down", X: &mx, Y: &my, Button: "left"})
	disp.Enqueue(4, desktop.UnifiedInput{Kind: "key_down", Key: "Meta", Code: "MetaLeft"})
	disp.Enqueue(5, desktop.UnifiedInput{Kind: "key_down", Key: "a", Code: "KeyA"})
	disp.Enqueue(99, desktop.UnifiedInput{Kind: "blur"})

	select {
	case <-blurAck:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for blur ack")
	}

	mu.Lock()
	defer mu.Unlock()

	moveIdx, scrollIdx := -1, -1
	var releasedMouse, releasedMeta, releasedA bool
	for i, ev := range got {
		if ev.Kind == "move" && moveIdx < 0 {
			moveIdx = i
		}
		if ev.Kind == "scroll" && scrollIdx < 0 {
			scrollIdx = i
		}
		if ev.Kind == "up" && ev.Button == "left" {
			releasedMouse = true
		}
		if ev.Kind == "keyup" && (ev.Code == "Meta" || ev.Code == "MetaLeft" || ev.Key == "Meta") {
			releasedMeta = true
		}
		if ev.Kind == "keyup" && ev.Code == "KeyA" {
			releasedA = true
		}
	}
	if moveIdx < 0 || scrollIdx < 0 || moveIdx > scrollIdx {
		t.Fatalf("expected move(%d) before scroll(%d); got %+v", moveIdx, scrollIdx, got)
	}
	if !releasedMouse || !releasedMeta || !releasedA {
		t.Fatalf("expected blur to release mouse=%v meta=%v keyA=%v; got %+v", releasedMouse, releasedMeta, releasedA, got)
	}
}

func TestV2InputEventExtendedFieldsAndConversion(t *testing.T) {
	t.Parallel()
	metrics := V2DisplayMetrics{LogicalX: 100, LogicalY: 50, LogicalWidth: 1000, LogicalHeight: 500}

	raw := `{"kind":"drag","fromNX":0.1,"fromNY":0.2,"toNX":0.6,"toNY":0.8,"button":"left"}`
	var dragEv V2InputEvent
	if err := json.Unmarshal([]byte(raw), &dragEv); err != nil {
		t.Fatalf("unmarshal drag: %v", err)
	}
	u := v2EventToUnified(dragEv, metrics)
	if u.FromX == nil || u.FromY == nil || u.ToX == nil || u.ToY == nil {
		t.Fatalf("expected resolved drag endpoints, got %+v", u)
	}
	if *u.FromX != 200 || *u.FromY != 150 || *u.ToX != 700 || *u.ToY != 450 {
		t.Fatalf("unexpected drag endpoints: from=(%v,%v) to=(%v,%v)", *u.FromX, *u.FromY, *u.ToX, *u.ToY)
	}

	// Without display metrics, normalized endpoints are preserved for engine resolution.
	uNoMetrics := v2EventToUnified(dragEv, V2DisplayMetrics{})
	if uNoMetrics.FromNX == nil || *uNoMetrics.FromNX != 0.1 || uNoMetrics.ToNY == nil || *uNoMetrics.ToNY != 0.8 {
		t.Fatalf("expected preserved normalized drag endpoints without metrics, got %+v", uNoMetrics)
	}

	scrollRaw := `{"kind":"scroll","deltaX":2,"deltaY":-4,"scrollUnit":"line","modifiers":["ctrl"]}`
	var scrollEv V2InputEvent
	if err := json.Unmarshal([]byte(scrollRaw), &scrollEv); err != nil {
		t.Fatalf("unmarshal scroll: %v", err)
	}
	su := v2InputEventToUnified(scrollEv, metrics)
	if su.DeltaX != 2 || su.DeltaY != -4 || su.ScrollUnit != "line" || len(su.Modifiers) != 1 || su.Modifiers[0] != "ctrl" {
		t.Fatalf("unexpected unified scroll: %+v", su)
	}

	// Continuous trackpad pixel scroll with fractional deltas, directionInverted, phase & momentumPhase
	// (including 0-delta lifecycle boundary frames) must survive V2 -> Unified -> V2 peer mesh conversion
	// and force JSON fallback (not binary HID).
	boolTrue, boolFalse := true, false
	for _, tc := range []struct {
		raw               string
		dx, dy            float64
		unit              string
		phase             string
		momentumPhase     string
		directionInverted *bool
	}{
		{
			raw:               `{"kind":"wheel","nx":0.5,"ny":0.5,"dx":-4.25,"dy":12.75,"scrollUnit":"pixel","phase":"changed","momentumPhase":"began","directionInverted":true}`,
			dx:                -4.25,
			dy:                12.75,
			unit:              "pixel",
			phase:             "changed",
			momentumPhase:     "began",
			directionInverted: &boolTrue,
		},
		{
			raw:               `{"kind":"wheel","nx":0.5,"ny":0.5,"dx":0,"dy":0,"scrollUnit":"pixel","phase":"may_begin","directionInverted":false}`,
			dx:                0,
			dy:                0,
			unit:              "pixel",
			phase:             "may_begin",
			momentumPhase:     "",
			directionInverted: &boolFalse,
		},
		{
			raw:               `{"kind":"wheel","nx":0.5,"ny":0.5,"dx":0,"dy":0,"scrollUnit":"pixel","phase":"ended","momentumPhase":"none"}`,
			dx:                0,
			dy:                0,
			unit:              "pixel",
			phase:             "ended",
			momentumPhase:     "none",
			directionInverted: nil,
		},
	} {
		var ev V2InputEvent
		if err := json.Unmarshal([]byte(tc.raw), &ev); err != nil {
			t.Fatalf("unmarshal trackpad scroll (%s): %v", tc.raw, err)
		}
		uScroll := v2EventToUnified(ev, metrics)
		if uScroll.DX != tc.dx || uScroll.DY != tc.dy || uScroll.ScrollUnit != tc.unit || uScroll.Phase != tc.phase || uScroll.MomentumPhase != tc.momentumPhase {
			t.Fatalf("unexpected unified trackpad scroll: %+v", uScroll)
		}
		if (uScroll.DirectionInverted == nil) != (tc.directionInverted == nil) ||
			(uScroll.DirectionInverted != nil && *uScroll.DirectionInverted != *tc.directionInverted) {
			t.Fatalf("unexpected unified directionInverted: got=%v want=%v", uScroll.DirectionInverted, tc.directionInverted)
		}
		uRemote := v2EventToRemoteUnified(ev, metrics)
		if (uRemote.DirectionInverted == nil) != (tc.directionInverted == nil) ||
			(uRemote.DirectionInverted != nil && *uRemote.DirectionInverted != *tc.directionInverted) {
			t.Fatalf("v2EventToRemoteUnified dropped directionInverted: got=%v want=%v", uRemote.DirectionInverted, tc.directionInverted)
		}
		back := unifiedToV2InputEvent(uScroll)
		if back == nil || back.ScrollUnit != tc.unit || back.Phase != tc.phase || back.MomentumPhase != tc.momentumPhase ||
			(back.DirectionInverted == nil) != (tc.directionInverted == nil) ||
			(back.DirectionInverted != nil && *back.DirectionInverted != *tc.directionInverted) {
			t.Fatalf("unifiedToV2InputEvent dropped scroll phase/directionInverted fields: %+v", back)
		}
		var binBuf [128]byte
		if _, ok := EncodeMeshHIDBinaryTo(binBuf[:], "c1", uScroll); ok {
			t.Fatalf("scroll with phase/momentumPhase/directionInverted (%+v) must fall back to JSON instead of binary HID", uScroll)
		}
	}

	// Remote Space / Mission Control gesture actions must survive V2 -> Unified -> V2 round-trip.
	for _, g := range []string{"space_left", "space_right", "mission_control", "app_expose"} {
		var ev V2InputEvent
		if err := json.Unmarshal([]byte(`{"kind":"gesture","gesture":"`+g+`"}`), &ev); err != nil {
			t.Fatalf("unmarshal gesture %s: %v", g, err)
		}
		u := v2EventToRemoteUnified(ev, metrics)
		if u.Kind != "gesture" || u.Gesture != g {
			t.Fatalf("unexpected remote unified gesture %s: %+v", g, u)
		}
		back := unifiedToV2InputEvent(u)
		if back == nil || back.Kind != "gesture" || back.Gesture != g {
			t.Fatalf("unifiedToV2InputEvent dropped gesture %s: %+v", g, back)
		}
	}

	if !shouldProbeEditableForEvent(desktop.UnifiedInput{Kind: "mouse_up", Button: "left"}) {
		t.Fatal("expected mouse_up left to probe editable")
	}
	if !shouldProbeEditableForEvent(desktop.UnifiedInput{Kind: "triple_click"}) {
		t.Fatal("expected triple_click to probe editable")
	}
	if shouldProbeEditableForEvent(desktop.UnifiedInput{Kind: "mouse_up", Button: "right"}) {
		t.Fatal("expected mouse_up right NOT to probe editable")
	}

	// Pinch gesture phase must survive V2 -> Unified -> V2 peer mesh conversion and force JSON fallback (not binary HID).
	for _, phase := range []string{"began", "changed", "ended", "cancelled"} {
		pinchRaw := `{"kind":"gesture","gesture":"pinch","scale":1.25,"phase":"` + phase + `","nx":0.4,"ny":0.6}`
		var pinchEv V2InputEvent
		if err := json.Unmarshal([]byte(pinchRaw), &pinchEv); err != nil {
			t.Fatalf("unmarshal pinch (%s): %v", phase, err)
		}
		pu := v2EventToUnified(pinchEv, metrics)
		if pu.Kind != "gesture" || pu.Gesture != "pinch" || pu.Phase != phase || pu.Scale != 1.25 {
			t.Fatalf("unexpected unified pinch (%s): %+v", phase, pu)
		}
		if pu.X == nil || pu.Y == nil || *pu.X != 500 || *pu.Y != 350 {
			t.Fatalf("expected resolved pinch anchor (500,350), got (%v,%v)", pu.X, pu.Y)
		}
		back := unifiedToV2InputEvent(pu)
		if back == nil || back.Phase != phase || back.Gesture != "pinch" || back.Scale != 1.25 {
			t.Fatalf("unifiedToV2InputEvent dropped pinch fields (%s): %+v", phase, back)
		}
		var binBuf [128]byte
		if _, ok := EncodeMeshHIDBinaryTo(binBuf[:], "c1", pu); ok {
			t.Fatalf("pinch gesture (%s) must not encode as binary HID", phase)
		}
	}
}
