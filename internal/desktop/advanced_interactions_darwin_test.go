//go:build darwin && cgo

package desktop

import (
	"context"
	"sync"
	"testing"
)

type recordedStylusOp struct {
	action                 int
	x, y                   float64
	button, clickCount     int
	pressure, tiltX, tiltY float64
	pointerType            int
}

func TestMacOSNativeInputRelativeMouseStylusAndGestures(t *testing.T) {
	trusted := true
	mice, _, keys, _ := withMockMacNativeOps(t, &trusted)

	var stylusMu sync.Mutex
	var stylusOps []recordedStylusOp
	macNativeOpsMu.Lock()
	macNativeOps.postMouseStylus = func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64, pressure, tiltX, tiltY float64, pointerType int) error {
		stylusMu.Lock()
		stylusOps = append(stylusOps, recordedStylusOp{
			action:      action,
			x:           x,
			y:           y,
			button:      button,
			clickCount:  clickCount,
			pressure:    pressure,
			tiltX:       tiltX,
			tiltY:       tiltY,
			pointerType: pointerType,
		})
		stylusMu.Unlock()
		return nil
	}
	macNativeOpsMu.Unlock()

	eng := NewEngine()
	eng.host = nil
	eng.displayMetricsFn = func(context.Context) DisplayMetrics {
		return DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: 1000, LogicalHeight: 500}
	}

	// 1. Move to center, then apply relative mouse deltas beyond screen bounds (no clamping).
	x0, y0 := 990.0, 490.0
	if err := eng.SendInput(context.Background(), UnifiedInput{Kind: "move", X: &x0, Y: &y0}); err != nil {
		t.Fatalf("initial move failed: %v", err)
	}
	if err := eng.SendInput(context.Background(), UnifiedInput{Kind: "move", Relative: true, DX: 50, DY: 30}); err != nil {
		t.Fatalf("relative move failed: %v", err)
	}
	if len(*mice) != 2 {
		t.Fatalf("expected 2 mouse ops, got %d", len(*mice))
	}
	relOp := (*mice)[1]
	if relOp.deltaX != 50 || relOp.deltaY != 30 || relOp.x != 1040 || relOp.y != 520 {
		t.Fatalf("expected unclamped relative move (1040, 520) delta=(50,30), got %+v", relOp)
	}

	// 2. Stylus pen & eraser pressure/tilt injection.
	px, py := 300.0, 200.0
	if err := eng.SendInput(context.Background(), UnifiedInput{
		Kind: "down", X: &px, Y: &py, Button: "left",
		PointerType: "pen", Pressure: 0.75, TiltX: 0.25, TiltY: -0.5,
	}); err != nil {
		t.Fatalf("stylus pen down failed: %v", err)
	}
	if err := eng.SendInput(context.Background(), UnifiedInput{
		Kind: "move", X: &px, Y: &py,
		PointerType: "eraser", Pressure: 0.4, TiltX: -0.1, TiltY: 0.2,
	}); err != nil {
		t.Fatalf("stylus eraser move failed: %v", err)
	}
	stylusMu.Lock()
	if len(stylusOps) != 2 {
		stylusMu.Unlock()
		t.Fatalf("expected 2 stylus ops, got %d", len(stylusOps))
	}
	if stylusOps[0].pointerType != macPointerPen || stylusOps[0].pressure != 0.75 || stylusOps[0].tiltX != 0.25 || stylusOps[0].tiltY != -0.5 {
		stylusMu.Unlock()
		t.Fatalf("unexpected pen op: %+v", stylusOps[0])
	}
	if stylusOps[1].pointerType != macPointerEraser || stylusOps[1].pressure != 0.4 {
		stylusMu.Unlock()
		t.Fatalf("unexpected eraser op: %+v", stylusOps[1])
	}
	stylusMu.Unlock()

	// 3. Native gestures map cleanly to keyboard shortcuts.
	gestures := []UnifiedInput{
		{Kind: "gesture", Gesture: "pinch", Scale: 1.25},
		{Kind: "gesture", Gesture: "pinch", Scale: 0.75},
		{Kind: "gesture", Gesture: "rotate", Rotation: 15},
		{Kind: "gesture", Gesture: "swipe_left"},
		{Kind: "gesture", Gesture: "swipe_right"},
		{Kind: "gesture", Gesture: "mission_control"},
		{Kind: "gesture", Gesture: "app_expose"},
	}
	for _, g := range gestures {
		if err := eng.SendInput(context.Background(), g); err != nil {
			t.Fatalf("gesture %q failed: %v", g.Gesture, err)
		}
	}
	// Each of the 7 gestures posts a keydown + keyup pair = 14 key events.
	if len(*keys) != 14 {
		t.Fatalf("expected 14 key events for 7 gestures, got %d (%+v)", len(*keys), *keys)
	}
	if err := eng.SendInput(context.Background(), UnifiedInput{Kind: "gesture", Gesture: "unknown_gesture"}); err == nil {
		t.Fatalf("expected error for unknown gesture")
	}

	// 4. Engine.ReleaseAll unconditionally clears all modifiers plus tracked held keys/buttons.
	var flagsCount int
	macNativeOpsMu.Lock()
	macNativeOps.postFlagsChanged = func(keyCode uint16, flags uint64) error {
		if flags == 0 {
			flagsCount++
		}
		return nil
	}
	macNativeOpsMu.Unlock()
	if err := eng.ReleaseAll(context.Background()); err != nil {
		t.Fatalf("ReleaseAll failed: %v", err)
	}
	if flagsCount != 8 {
		t.Fatalf("expected ReleaseAll to release all 8 modifier keycodes, got %d", flagsCount)
	}
}
