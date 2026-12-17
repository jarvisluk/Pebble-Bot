//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices -framework CoreGraphics -framework CoreFoundation
#include "input_darwin.h"
*/
import "C"
import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

const (
	macMouseMove              = int(C.BH_MOUSE_MOVE)
	macMouseDown              = int(C.BH_MOUSE_DOWN)
	macMouseUp                = int(C.BH_MOUSE_UP)
	macMouseDrag              = int(C.BH_MOUSE_DRAG)
	macBtnLeft                = int(C.BH_BTN_LEFT)
	macBtnRight               = int(C.BH_BTN_RIGHT)
	macBtnMiddle              = int(C.BH_BTN_MIDDLE)
	macBtnBack                = int(C.BH_BTN_BACK)
	macBtnForward             = int(C.BH_BTN_FORWARD)
	macScrollUnitPixel        = int(C.BH_SCROLL_UNIT_PIXEL)
	macScrollUnitLine         = int(C.BH_SCROLL_UNIT_LINE)
	macPointerMouse           = int(C.BH_POINTER_MOUSE)
	macPointerTouch           = int(C.BH_POINTER_TOUCH)
	macPointerPen             = int(C.BH_POINTER_PEN)
	macPointerEraser          = int(C.BH_POINTER_ERASER)
	macFlagShift       uint64 = 1 << 17
	macFlagControl     uint64 = 1 << 18
	macFlagOption      uint64 = 1 << 19
	macFlagCommand     uint64 = 1 << 20
	macUnicodeChunkMax        = 20
	axTrustedCacheTTL         = time.Second
)

type macNativeInputOps struct {
	axTrusted        func() bool
	focusedEditable  func() (bool, bool)
	postMouse        func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64) error
	postMouseStylus  func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64, pressure, tiltX, tiltY float64, pointerType int) error
	postScroll       func(dx, dy int32, unit int, flags uint64) error
	postKey          func(keyCode uint16, keyDown bool, flags uint64) error
	postFlagsChanged func(keyCode uint16, flags uint64) error
	postMediaKey     func(mediaKeyType int, keyDown bool, flags uint64) error
	postUnicode      func(units []uint16) error
}

var defaultMacNativeOps = macNativeInputOps{
	axTrusted: func() bool {
		return C.bh_input_accessibility_trusted() == 1
	},
	focusedEditable: func() (bool, bool) {
		res := int(C.bh_input_focused_editable())
		if res < 0 {
			return false, false
		}
		return res == 1, true
	},
	postMouse: func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64) error {
		if C.bh_input_mouse(C.int(action), C.double(x), C.double(y), C.int(button), C.int(clickCount), C.int64_t(eventNumber), C.int64_t(deltaX), C.int64_t(deltaY), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent mouse injection failed (action=%d)", action)
		}
		return nil
	},
	postMouseStylus: func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64, pressure, tiltX, tiltY float64, pointerType int) error {
		if C.bh_input_mouse_stylus(C.int(action), C.double(x), C.double(y), C.int(button), C.int(clickCount), C.int64_t(eventNumber), C.int64_t(deltaX), C.int64_t(deltaY), C.uint64_t(flags), C.double(pressure), C.double(tiltX), C.double(tiltY), C.int(pointerType)) != 0 {
			return fmt.Errorf("CGEvent stylus injection failed (action=%d)", action)
		}
		return nil
	},
	postScroll: func(dx, dy int32, unit int, flags uint64) error {
		if C.bh_input_scroll(C.int32_t(dx), C.int32_t(dy), C.int(unit), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent scroll injection failed")
		}
		return nil
	},
	postKey: func(keyCode uint16, keyDown bool, flags uint64) error {
		kd := 0
		if keyDown {
			kd = 1
		}
		if C.bh_input_key(C.uint16_t(keyCode), C.int(kd), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent keyboard injection failed (keyCode=0x%x)", keyCode)
		}
		return nil
	},
	postFlagsChanged: func(keyCode uint16, flags uint64) error {
		if C.bh_input_flags_changed(C.uint16_t(keyCode), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent flags-changed injection failed (keyCode=0x%x)", keyCode)
		}
		return nil
	},
	postMediaKey: func(mediaKeyType int, keyDown bool, flags uint64) error {
		kd := 0
		if keyDown {
			kd = 1
		}
		if C.bh_input_media_key(C.int(mediaKeyType), C.int(kd), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent media key injection failed (type=%d)", mediaKeyType)
		}
		return nil
	},
	postUnicode: func(units []uint16) error {
		if len(units) == 0 {
			return nil
		}
		if C.bh_input_unicode((*C.uint16_t)(&units[0]), C.int(len(units))) != 0 {
			return fmt.Errorf("CGEvent unicode injection failed")
		}
		return nil
	},
}
var (
	macNativeOpsMu sync.RWMutex
	macNativeOps   = defaultMacNativeOps
)

func getMacNativeOps() macNativeInputOps {
	macNativeOpsMu.RLock()
	ops := macNativeOps
	macNativeOpsMu.RUnlock()
	return ops
}

var axTrustCache struct {
	mu      sync.Mutex
	checked time.Time
	trusted bool
}

func invalidateAccessibilityCache() {
	axTrustCache.mu.Lock()
	axTrustCache.checked = time.Time{}
	axTrustCache.trusted = false
	axTrustCache.mu.Unlock()
}
func focusedElementEditableNative(ctx context.Context) (bool, bool) {
	if ctx != nil && ctx.Err() != nil {
		return false, false
	}
	if !isAccessibilityTrusted() {
		return false, false
	}
	ops := getMacNativeOps()
	if ops.focusedEditable == nil {
		return false, false
	}
	return ops.focusedEditable()
}
func isAccessibilityTrusted() bool {
	axTrustCache.mu.Lock()
	if !axTrustCache.checked.IsZero() && time.Since(axTrustCache.checked) < axTrustedCacheTTL {
		v := axTrustCache.trusted
		axTrustCache.mu.Unlock()
		return v
	}
	axTrustCache.mu.Unlock()
	ops := getMacNativeOps()
	trusted := false
	if ops.axTrusted != nil {
		trusted = ops.axTrusted()
	}
	axTrustCache.mu.Lock()
	axTrustCache.trusted = trusted
	axTrustCache.checked = time.Now()
	axTrustCache.mu.Unlock()
	return trusted
}

type macInputState struct {
	mu             sync.Mutex
	heldButtons    uint8
	heldMods       keyModifiers
	heldKeys       map[uint16]bool
	dragEventNum   int64
	dragClickCount int
	lastX,
	lastY float64
	hasLastPos bool
}

var globalMacInputState macInputState

func resetMacInputState() {
	globalMacInputState.mu.Lock()
	globalMacInputState.heldButtons = 0
	globalMacInputState.heldMods = keyModifiers{}
	globalMacInputState.heldKeys = nil
	globalMacInputState.dragEventNum = 0
	globalMacInputState.dragClickCount = 0
	globalMacInputState.lastX = 0
	globalMacInputState.lastY = 0
	globalMacInputState.hasLastPos = false
	globalMacInputState.mu.Unlock()
}
func macButtonCode(btn string) (int, uint8) {
	switch normalizeMouseButton(btn) {
	case "right":
		return macBtnRight, 1 << 1
	case "middle":
		return macBtnMiddle, 1 << 2
	case "back":
		return macBtnBack, 1 << 3
	case "forward":
		return macBtnForward, 1 << 4
	default:
		return macBtnLeft, 1 << 0
	}
}
func macActiveDragButton(held uint8) (int, bool) {
	if held&(1<<0) != 0 {
		return macBtnLeft, true
	}
	if held&(1<<1) != 0 {
		return macBtnRight, true
	}
	if held&(1<<2) != 0 {
		return macBtnMiddle, true
	}
	if held&(1<<3) != 0 {
		return macBtnBack, true
	}
	if held&(1<<4) != 0 {
		return macBtnForward, true
	}
	return macBtnLeft, false
}
func macScrollDeltasAndUnit(ev UnifiedInput) (dx, dy int32, unit int) {
	if strings.EqualFold(strings.TrimSpace(ev.ScrollUnit), "line") {
		dx = int32(math.Round(-ev.DX))
		dy = int32(math.Round(-ev.DY))
		if dx == 0 && ev.DeltaX != 0 {
			dx = int32(math.Round(ev.DeltaX))
		}
		if dy == 0 && ev.DeltaY != 0 {
			dy = int32(math.Round(ev.DeltaY))
		}
		return dx, dy, macScrollUnitLine
	}
	dx, dy = macScrollPixelDeltas(ev)
	return dx, dy, macScrollUnitPixel
}
func macModifierFlags(m keyModifiers) uint64 {
	var flags uint64
	if m.Shift {
		flags |= macFlagShift
	}
	if m.Ctrl {
		flags |= macFlagControl
	}
	if m.Alt {
		flags |= macFlagOption
	}
	if m.Meta {
		flags |= macFlagCommand
	}
	return flags
}
func mergeModifiers(a, b keyModifiers) keyModifiers {
	return keyModifiers{Shift: a.Shift || b.Shift, Ctrl: a.Ctrl || b.Ctrl, Alt: a.Alt || b.Alt, Meta: a.Meta || b.Meta}
}
func macScrollPixelDeltas(ev UnifiedInput) (dx, dy int32) {
	dx = int32(math.Round(-ev.DX))
	if dy = int32(math.Round(-ev.DY)); dx == 0 && ev.DeltaX != 0 {
		dx = int32(math.Round(ev.DeltaX * 24))
	}
	if dy == 0 && ev.DeltaY != 0 {
		dy = int32(math.Round(ev.DeltaY * 24))
	}
	return dx, dy
}
func splitUTF16Chunks(text string, maxUnits int) [][]uint16 {
	if text == "" {
		return nil
	}
	if maxUnits <= 0 {
		maxUnits = macUnicodeChunkMax
	}
	units := utf16.Encode([]rune(text))
	var chunks [][]uint16
	for off := 0; off < len(units); {
		end := off + maxUnits
		if end >= len(units) {
			end = len(units)
		} else if end > off+1 {
			if last := units[end-1]; last >= 0xD800 && last <= 0xDBFF {
				end--
			}
		}
		chunks = append(chunks, units[off:end])
		off = end
	}
	return chunks
}
func macPointerTypeCode(raw string) int {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pen", "stylus":
		return macPointerPen
	case "eraser":
		return macPointerEraser
	case "touch":
		return macPointerTouch
	default:
		return macPointerMouse
	}
}
func postMacMouseEvent(ops macNativeInputOps, ev UnifiedInput, action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64) error {
	pt := macPointerTypeCode(ev.PointerType)
	if (pt == macPointerPen || pt == macPointerEraser) && ops.postMouseStylus != nil {
		return ops.postMouseStylus(action, x, y, button, clickCount, eventNumber, deltaX, deltaY, flags, ev.Pressure, ev.TiltX, ev.TiltY, pt)
	}
	return ops.postMouse(action, x, y, button, clickCount, eventNumber, deltaX, deltaY, flags)
}
func injectMacOSNativeGesture(ops macNativeInputOps, ev UnifiedInput) error {
	postCombo := func(keyCode uint16, flags uint64) error {
		if err := ops.postKey(keyCode, true, flags); err != nil {
			return err
		}
		return ops.postKey(keyCode, false, flags)
	}
	switch strings.ToLower(strings.TrimSpace(ev.Gesture)) {
	case "pinch":
		if ev.Scale > 1.0 {
			return postCombo(0x18, macFlagCommand) // Cmd + '=' / '+' (zoom in)
		}
		if ev.Scale > 0 && ev.Scale < 1.0 {
			return postCombo(0x1B, macFlagCommand) // Cmd + '-' (zoom out)
		}
		return nil
	case "rotate":
		if ev.Rotation > 0 {
			return postCombo(0x0F, macFlagCommand) // Cmd + R (rotate clockwise)
		}
		if ev.Rotation < 0 {
			return postCombo(0x25, macFlagCommand) // Cmd + L (rotate counter-clockwise)
		}
		return nil
	case "swipe_left":
		return postCombo(0x21, macFlagCommand) // Cmd + '[' (back)
	case "swipe_right":
		return postCombo(0x1E, macFlagCommand) // Cmd + ']' (forward)
	case "mission_control":
		return postCombo(0x7E, macFlagControl) // Ctrl + UpArrow
	case "app_expose":
		return postCombo(0x7D, macFlagControl) // Ctrl + DownArrow
	default:
		return fmt.Errorf("unsupported gesture %q", ev.Gesture)
	}
}
func injectMacOSNativeInput(ctx context.Context, ev UnifiedInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !isAccessibilityTrusted() {
		return ErrAccessibilityDenied
	}
	ops := getMacNativeOps()
	kind := normalizeInputKind(ev.Kind)
	if ev.App != "" && kind != "move" && kind != "blur" && kind != "release_all" {
		_ = focusFallbackWindow(ctx, nil, ev.App, ev.WindowID)
	}
	evMods := effectiveInputModifiers(ev)
	switch kind {
	case "blur":
		return releaseMacOSHeldInputs(ops, false)
	case "release_all":
		return releaseMacOSHeldInputs(ops, true)
	case "move", "down", "up", "click", "double_click", "triple_click", "right_click", "middle_click":
		globalMacInputState.mu.Lock()
		prevX, prevY, hadPrev := globalMacInputState.lastX, globalMacInputState.lastY, globalMacInputState.hasLastPos
		x, y := prevX, prevY
		var deltaX, deltaY int64
		if kind == "move" && ev.Relative {
			rx, ry := ev.DX, ev.DY
			if rx == 0 && ev.DeltaX != 0 {
				rx = ev.DeltaX
			}
			if ry == 0 && ev.DeltaY != 0 {
				ry = ev.DeltaY
			}
			x = prevX + rx
			y = prevY + ry
			globalMacInputState.lastX = x
			globalMacInputState.lastY = y
			globalMacInputState.hasLastPos = true
			deltaX = int64(math.Round(rx))
			deltaY = int64(math.Round(ry))
		} else {
			if ev.X != nil {
				x = *ev.X
				globalMacInputState.lastX = x
				globalMacInputState.hasLastPos = true
			}
			if ev.Y != nil {
				y = *ev.Y
				globalMacInputState.lastY = y
				globalMacInputState.hasLastPos = true
			}
			if hadPrev {
				deltaX = int64(math.Round(x - prevX))
				deltaY = int64(math.Round(y - prevY))
			}
		}
		mods := mergeModifiers(evMods, globalMacInputState.heldMods)
		flags := macModifierFlags(mods)
		switch kind {
		case "move":
			var missingDown, missingUp uint8
			if ev.ButtonsSet || ev.Buttons != 0 {
				wantHeld := ev.Buttons & 0x1F
				curHeld := globalMacInputState.heldButtons
				if wantHeld != curHeld {
					missingDown = wantHeld &^ curHeld
					missingUp = curHeld &^ wantHeld
					globalMacInputState.heldButtons = wantHeld
					if missingDown != 0 {
						globalMacInputState.dragEventNum++
						if globalMacInputState.dragClickCount < 1 {
							globalMacInputState.dragClickCount = 1
						}
					}
					if wantHeld == 0 {
						globalMacInputState.dragClickCount = 0
					}
				}
			}
			dragBtn, dragging := macActiveDragButton(globalMacInputState.heldButtons)
			evNum := globalMacInputState.dragEventNum
			dragClicks := globalMacInputState.dragClickCount
			globalMacInputState.mu.Unlock()
			if missingUp != 0 || missingDown != 0 {
				btnBits := [5]struct {
					bit  uint8
					code int
				}{
					{1 << 0, macBtnLeft},
					{1 << 1, macBtnRight},
					{1 << 2, macBtnMiddle},
					{1 << 3, macBtnBack},
					{1 << 4, macBtnForward},
				}
				for _, b := range btnBits {
					if missingUp&b.bit != 0 {
						if err := postMacMouseEvent(ops, ev, macMouseUp, x, y, b.code, 1, evNum, 0, 0, flags); err != nil {
							return err
						}
					}
				}
				for _, b := range btnBits {
					if missingDown&b.bit != 0 {
						if err := postMacMouseEvent(ops, ev, macMouseDown, x, y, b.code, 1, evNum, 0, 0, flags); err != nil {
							return err
						}
					}
				}
			}
			if dragging {
				return postMacMouseEvent(ops, ev, macMouseDrag, x, y, dragBtn, dragClicks, evNum, deltaX, deltaY, flags)
			}
			return postMacMouseEvent(ops, ev, macMouseMove, x, y, macBtnLeft, 0, 0, deltaX, deltaY, flags)
		case "down":
			btnCode, bit := macButtonCode(ev.Button)
			clicks := ev.ClickCount
			if clicks < 1 {
				clicks = 1
			}
			globalMacInputState.heldButtons |= bit
			globalMacInputState.dragEventNum++
			evNum := globalMacInputState.dragEventNum
			globalMacInputState.dragClickCount = clicks
			globalMacInputState.mu.Unlock()
			return postMacMouseEvent(ops, ev, macMouseDown, x, y, btnCode, clicks, evNum, 0, 0, flags)
		case "up":
			btnCode, bit := macButtonCode(ev.Button)
			wasHeld := globalMacInputState.heldButtons&bit != 0
			evNum := globalMacInputState.dragEventNum
			dragClicks := globalMacInputState.dragClickCount
			globalMacInputState.heldButtons &^= bit
			if globalMacInputState.heldButtons == 0 {
				globalMacInputState.dragClickCount = 0
			}
			globalMacInputState.mu.Unlock()
			clicks := ev.ClickCount
			if clicks < 1 {
				if dragClicks > 0 {
					clicks = dragClicks
				} else {
					clicks = 1
				}
			}
			if wasHeld && hadPrev && (math.Abs(x-prevX) > 0.5 || math.Abs(y-prevY) > 0.5) {
				if err := postMacMouseEvent(ops, ev, macMouseDrag, x, y, btnCode, dragClicks, evNum, deltaX, deltaY, flags); err != nil {
					return err
				}
			}
			return postMacMouseEvent(ops, ev, macMouseUp, x, y, btnCode, clicks, evNum, 0, 0, flags)
		case "click", "double_click", "triple_click", "right_click", "middle_click":
			globalMacInputState.dragEventNum++
			evNum := globalMacInputState.dragEventNum
			globalMacInputState.mu.Unlock()
			btnStr := ev.Button
			clicks := ev.ClickCount
			switch kind {
			case "right_click":
				btnStr = "right"
				if clicks < 1 {
					clicks = 1
				}
			case "middle_click":
				btnStr = "middle"
				if clicks < 1 {
					clicks = 1
				}
			case "double_click":
				if clicks < 2 {
					clicks = 2
				}
			case "triple_click":
				if clicks < 3 {
					clicks = 3
				}
			default:
				if clicks < 1 {
					clicks = 1
				}
			}
			btnCode, _ := macButtonCode(btnStr)
			for i := 1; i <= clicks; i++ {
				if err := ops.postMouse(macMouseDown, x, y, btnCode, i, evNum, 0, 0, flags); err != nil {
					return err
				}
				if err := ops.postMouse(macMouseUp, x, y, btnCode, i, evNum, 0, 0, flags); err != nil {
					return err
				}
			}
			return nil
		}
	case "drag":
		globalMacInputState.mu.Lock()
		sx, sy := globalMacInputState.lastX, globalMacInputState.lastY
		if ev.FromX != nil {
			sx = *ev.FromX
		}
		if ev.FromY != nil {
			sy = *ev.FromY
		}
		ex, ey := sx, sy
		if ev.ToX != nil {
			ex = *ev.ToX
		} else if ev.X != nil {
			ex = *ev.X
		}
		if ev.ToY != nil {
			ey = *ev.ToY
		} else if ev.Y != nil {
			ey = *ev.Y
		}
		globalMacInputState.lastX = ex
		globalMacInputState.lastY = ey
		globalMacInputState.hasLastPos = true
		globalMacInputState.dragEventNum++
		evNum := globalMacInputState.dragEventNum
		mods := mergeModifiers(evMods, globalMacInputState.heldMods)
		globalMacInputState.mu.Unlock()
		flags := macModifierFlags(mods)
		btnCode, _ := macButtonCode(ev.Button)
		if err := ops.postMouse(macMouseDown, sx, sy, btnCode, 1, evNum, 0, 0, flags); err != nil {
			return err
		}
		dist := math.Hypot(ex-sx, ey-sy)
		steps := 1
		if dist > 4 {
			steps = 4
		}
		prevSX, prevSY := sx, sy
		for i := 1; i <= steps; i++ {
			t := float64(i) / float64(steps)
			cx, cy := sx+(ex-sx)*t, sy+(ey-sy)*t
			dx, dy := int64(math.Round(cx-prevSX)), int64(math.Round(cy-prevSY))
			prevSX, prevSY = cx, cy
			if err := ops.postMouse(macMouseDrag, cx, cy, btnCode, 1, evNum, dx, dy, flags); err != nil {
				return err
			}
		}
		return ops.postMouse(macMouseUp, ex, ey, btnCode, 1, evNum, 0, 0, flags)
	case "wheel", "scroll":
		globalMacInputState.mu.Lock()
		mods := mergeModifiers(evMods, globalMacInputState.heldMods)
		dragBtn, dragging := macActiveDragButton(globalMacInputState.heldButtons)
		evNum := globalMacInputState.dragEventNum
		dragClicks := globalMacInputState.dragClickCount
		needMove := false
		var moveX, moveY float64
		var deltaX, deltaY int64
		if ev.X != nil && ev.Y != nil && (!globalMacInputState.hasLastPos || *ev.X != globalMacInputState.lastX || *ev.Y != globalMacInputState.lastY) {
			if globalMacInputState.hasLastPos {
				deltaX = int64(math.Round(*ev.X - globalMacInputState.lastX))
				deltaY = int64(math.Round(*ev.Y - globalMacInputState.lastY))
			}
			moveX, moveY = *ev.X, *ev.Y
			globalMacInputState.lastX = moveX
			globalMacInputState.lastY = moveY
			globalMacInputState.hasLastPos = true
			needMove = true
		}
		globalMacInputState.mu.Unlock()
		flags := macModifierFlags(mods)
		if needMove {
			if dragging {
				_ = ops.postMouse(macMouseDrag, moveX, moveY, dragBtn, dragClicks, evNum, deltaX, deltaY, flags)
			} else {
				_ = ops.postMouse(macMouseMove, moveX, moveY, macBtnLeft, 0, 0, deltaX, deltaY, flags)
			}
		}
		dx, dy, unit := macScrollDeltasAndUnit(ev)
		if dx == 0 && dy == 0 {
			return nil
		}
		return ops.postScroll(dx, dy, unit, flags)
	case "type", "text":
		if ev.Text == "" {
			return nil
		}
		return injectMacOSNativeText(ops, ev.Text)
	case "key", "keydown", "keyup", "shortcut":
		return injectMacOSNativeKey(ops, kind, ev)
	case "gesture":
		return injectMacOSNativeGesture(ops, ev)
	default:
		return fmt.Errorf("unsupported input kind %q", ev.Kind)
	}
	return nil
}
func releaseMacOSHeldInputs(ops macNativeInputOps, panicAll bool) error {
	globalMacInputState.mu.Lock()
	heldBtns := globalMacInputState.heldButtons
	heldMods := globalMacInputState.heldMods
	heldKeys := globalMacInputState.heldKeys
	x, y := globalMacInputState.lastX, globalMacInputState.lastY
	evNum := globalMacInputState.dragEventNum
	globalMacInputState.heldButtons = 0
	globalMacInputState.heldMods = keyModifiers{}
	globalMacInputState.heldKeys = nil
	globalMacInputState.dragClickCount = 0
	globalMacInputState.mu.Unlock()

	var firstErr error
	btnList := []struct {
		bit  uint8
		code int
	}{
		{1 << 0, macBtnLeft},
		{1 << 1, macBtnRight},
		{1 << 2, macBtnMiddle},
		{1 << 3, macBtnBack},
		{1 << 4, macBtnForward},
	}
	for _, b := range btnList {
		if heldBtns&b.bit != 0 {
			if err := ops.postMouse(macMouseUp, x, y, b.code, 1, evNum, 0, 0, 0); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	for kc := range heldKeys {
		if err := ops.postKey(kc, false, 0); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	postModUp := func(kc uint16) {
		var err error
		if ops.postFlagsChanged != nil {
			err = ops.postFlagsChanged(kc, 0)
		} else {
			err = ops.postKey(kc, false, 0)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if panicAll {
		for _, kc := range []uint16{0x38, 0x3C, 0x3B, 0x3E, 0x3A, 0x3D, 0x37, 0x36} {
			postModUp(kc)
		}
		return firstErr
	}
	if heldMods.Shift {
		postModUp(0x38)
	}
	if heldMods.Ctrl {
		postModUp(0x3B)
	}
	if heldMods.Alt {
		postModUp(0x3A)
	}
	if heldMods.Meta {
		postModUp(0x37)
	}
	return firstErr
}
func injectMacOSNativeText(ops macNativeInputOps, text string) error {
	postSpecial := func(keyCode uint16) error {
		if err := ops.postKey(keyCode, true, 0); err != nil {
			return err
		}
		return ops.postKey(keyCode, false, 0)
	}
	var seg strings.Builder
	flushSeg := func() error {
		if seg.Len() == 0 {
			return nil
		}
		s := seg.String()
		seg.Reset()
		for _, chunk := range splitUTF16Chunks(s, macUnicodeChunkMax) {
			if err := ops.postUnicode(chunk); err != nil {
				return err
			}
		}
		return nil
	}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case '\r':
			if err := flushSeg(); err != nil {
				return err
			}
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
			if err := postSpecial(0x24); err != nil {
				return err
			}
		case '\n':
			if err := flushSeg(); err != nil {
				return err
			}
			if err := postSpecial(0x24); err != nil {
				return err
			}
		case '\t':
			if err := flushSeg(); err != nil {
				return err
			}
			if err := postSpecial(0x30); err != nil {
				return err
			}
		default:
			seg.WriteRune(r)
		}
	}
	return flushSeg()
}
func injectMacOSNativeKey(ops macNativeInputOps, kind string, ev UnifiedInput) error {
	baseEvMods := effectiveInputModifiers(ev)
	if mediaType, isMedia := macOSMediaKeyType(ev.Key, ev.Code); isMedia && ops.postMediaKey != nil {
		globalMacInputState.mu.Lock()
		flags := macModifierFlags(mergeModifiers(baseEvMods, globalMacInputState.heldMods))
		globalMacInputState.mu.Unlock()
		switch kind {
		case "keydown":
			return ops.postMediaKey(mediaType, true, flags)
		case "keyup":
			return ops.postMediaKey(mediaType, false, flags)
		default:
			if err := ops.postMediaKey(mediaType, true, flags); err != nil {
				return err
			}
			return ops.postMediaKey(mediaType, false, flags)
		}
	}
	if modName := canonicalModifierKey(ev.Key, ev.Code); modName != "" && !strings.Contains(ev.Key, "+") && len(ev.Modifiers) == 0 {
		kc, ok := macOSKeyCode(ev.Key, ev.Code)
		if !ok {
			kc, ok = macOSKeyCode(modName, "")
		}
		if !ok {
			return fmt.Errorf("unsupported modifier key %q", ev.Key)
		}
		postMod := func(keyDown bool, flags uint64) error {
			if ops.postFlagsChanged != nil {
				return ops.postFlagsChanged(uint16(kc), flags)
			}
			return ops.postKey(uint16(kc), keyDown, flags)
		}
		globalMacInputState.mu.Lock()
		switch kind {
		case "keydown":
			setModField(&globalMacInputState.heldMods, modName, true)
			flags := macModifierFlags(mergeModifiers(globalMacInputState.heldMods, baseEvMods))
			globalMacInputState.mu.Unlock()
			return postMod(true, flags)
		case "keyup":
			setModField(&globalMacInputState.heldMods, modName, false)
			flags := macModifierFlags(globalMacInputState.heldMods)
			globalMacInputState.mu.Unlock()
			return postMod(false, flags)
		default:
			held := globalMacInputState.heldMods
			downMods := held
			setModField(&downMods, modName, true)
			downFlags := macModifierFlags(downMods)
			upFlags := macModifierFlags(held)
			globalMacInputState.mu.Unlock()
			if err := postMod(true, downFlags); err != nil {
				return err
			}
			return postMod(false, upFlags)
		}
	}
	combo := ev.Key
	if combo == "" {
		combo = ev.Code
	}
	_, keyName, comboMods := parseKeyCombo(combo)
	if keyName == "" && strings.TrimSpace(combo) == "+" {
		keyName = "+"
	}
	evMods := mergeModifiers(baseEvMods, comboMods)
	code, shiftedChar, ok := macOSKeyCodeDetailed(keyName, ev.Code)
	if !ok {
		if len([]rune(keyName)) == 1 && !evMods.any() {
			if kind == "keyup" {
				return nil
			}
			for _, chunk := range splitUTF16Chunks(keyName, macUnicodeChunkMax) {
				if err := ops.postUnicode(chunk); err != nil {
					return err
				}
			}
			return nil
		}
		return fmt.Errorf("unsupported key %q", combo)
	}
	if shiftedChar {
		evMods.Shift = true
	}
	globalMacInputState.mu.Lock()
	combinedMods := mergeModifiers(evMods, globalMacInputState.heldMods)
	if kind == "keydown" {
		if globalMacInputState.heldKeys == nil {
			globalMacInputState.heldKeys = make(map[uint16]bool)
		}
		globalMacInputState.heldKeys[uint16(code)] = true
	} else if kind == "keyup" {
		delete(globalMacInputState.heldKeys, uint16(code))
	}
	globalMacInputState.mu.Unlock()
	flags := macModifierFlags(combinedMods)
	switch kind {
	case "keydown":
		return ops.postKey(uint16(code), true, flags)
	case "keyup":
		return ops.postKey(uint16(code), false, flags)
	default:
		if err := ops.postKey(uint16(code), true, flags); err != nil {
			return err
		}
		return ops.postKey(uint16(code), false, flags)
	}
}
func setModField(m *keyModifiers, modName string, val bool) {
	switch modName {
	case "Shift":
		m.Shift = val
	case "Control":
		m.Ctrl = val
	case "Alt":
		m.Alt = val
	case "Meta":
		m.Meta = val
	}
}

func macActionName(action int) string {
	switch action {
	case macMouseDown:
		return "down"
	case macMouseUp:
		return "up"
	case macMouseDrag:
		return "drag"
	default:
		return "move"
	}
}

func init() {
	simulateMacMouseSequenceHook = func(ctx context.Context, events []UnifiedInput) ([]SimulatedMouseEvent, error) {
		var recorded []SimulatedMouseEvent
		var recMu sync.Mutex
		macNativeOpsMu.Lock()
		orig := macNativeOps
		macNativeOps = macNativeInputOps{
			axTrusted: func() bool { return true },
			postMouse: func(action int, x, y float64, button, clickCount int, eventNumber, _, _ int64, _ uint64) error {
				recMu.Lock()
				recorded = append(recorded, SimulatedMouseEvent{
					Action:      macActionName(action),
					X:           x,
					Y:           y,
					Button:      button,
					ClickCount:  clickCount,
					EventNumber: eventNumber,
				})
				recMu.Unlock()
				return nil
			},
			postScroll: func(_, _ int32, _ int, _ uint64) error { return nil },
			postKey:    func(_ uint16, _ bool, _ uint64) error { return nil },
		}
		macNativeOpsMu.Unlock()
		invalidateAccessibilityCache()
		resetMacInputState()
		defer func() {
			macNativeOpsMu.Lock()
			macNativeOps = orig
			macNativeOpsMu.Unlock()
			invalidateAccessibilityCache()
			resetMacInputState()
		}()
		for _, ev := range events {
			if err := injectMacOSNativeInput(ctx, ev); err != nil {
				return recorded, err
			}
		}
		return recorded, nil
	}
}
