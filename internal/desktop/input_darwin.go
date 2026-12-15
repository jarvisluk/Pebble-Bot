//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework CoreFoundation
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
	postMouse        func(action int, x, y float64, button, clickCount int, flags uint64) error
	postScroll       func(dx, dy int32, flags uint64) error
	postKey          func(keyCode uint16, keyDown bool, flags uint64) error
	postFlagsChanged func(keyCode uint16, flags uint64) error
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
	postMouse: func(action int, x, y float64, button, clickCount int, flags uint64) error {
		if C.bh_input_mouse(C.int(action), C.double(x), C.double(y), C.int(button), C.int(clickCount), C.uint64_t(flags)) != 0 {
			return fmt.Errorf("CGEvent mouse injection failed (action=%d)", action)
		}
		return nil
	},
	postScroll: func(dx, dy int32, flags uint64) error {
		if C.bh_input_scroll(C.int32_t(dx), C.int32_t(dy), C.uint64_t(flags)) != 0 {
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
	mu          sync.Mutex
	heldButtons uint8
	heldMods    keyModifiers
	lastX,
	lastY float64
	hasLastPos bool
}

var globalMacInputState macInputState

func resetMacInputState() {
	globalMacInputState.mu.Lock()
	globalMacInputState.heldButtons = 0
	globalMacInputState.heldMods = keyModifiers{}
	globalMacInputState.lastX = 0
	globalMacInputState.lastY = 0
	globalMacInputState.hasLastPos = false
	globalMacInputState.mu.Unlock()
}
func macButtonCode(btn string) (int, uint8) {
	switch strings.ToLower(strings.TrimSpace(btn)) {
	case "right":
		return macBtnRight, 1 << 1
	case "middle", "center":
		return macBtnMiddle, 1 << 2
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
	return macBtnLeft, false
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
func injectMacOSNativeInput(ctx context.Context, ev UnifiedInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !isAccessibilityTrusted() {
		return ErrAccessibilityDenied
	}
	ops := getMacNativeOps()
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	if ev.App != "" && kind != "move" {
		_ = focusFallbackWindow(ctx, nil, ev.App, ev.WindowID)
	}
	evMods := keyModifiers{Shift: ev.Shift, Ctrl: ev.Ctrl, Alt: ev.Alt, Meta: ev.Meta}
	switch kind {
	case "move", "down", "up", "click", "double_click", "dblclick", "right_click", "rightclick":
		globalMacInputState.mu.Lock()
		x, y := globalMacInputState.lastX, globalMacInputState.lastY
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
		mods := mergeModifiers(evMods, globalMacInputState.heldMods)
		flags := macModifierFlags(mods)
		switch kind {
		case "move":
			dragBtn, dragging := macActiveDragButton(globalMacInputState.heldButtons)
			globalMacInputState.mu.Unlock()
			if dragging {
				return ops.postMouse(macMouseDrag, x, y, dragBtn, 0, flags)
			}
			return ops.postMouse(macMouseMove, x, y, macBtnLeft, 0, flags)
		case "down":
			btnCode, bit := macButtonCode(ev.Button)
			globalMacInputState.heldButtons |= bit
			globalMacInputState.mu.Unlock()
			clicks := ev.ClickCount
			if clicks < 1 {
				clicks = 1
			}
			return ops.postMouse(macMouseDown, x, y, btnCode, clicks, flags)
		case "up":
			btnCode, bit := macButtonCode(ev.Button)
			globalMacInputState.heldButtons &^= bit
			globalMacInputState.mu.Unlock()
			clicks := ev.ClickCount
			if clicks < 1 {
				clicks = 1
			}
			return ops.postMouse(macMouseUp, x, y, btnCode, clicks, flags)
		case "click", "double_click", "dblclick", "right_click", "rightclick":
			globalMacInputState.mu.Unlock()
			btnStr := ev.Button
			clicks := ev.ClickCount
			if kind == "right_click" || kind == "rightclick" {
				if btnStr = "right"; clicks < 1 {
					clicks = 1
				}
			} else if kind == "double_click" || kind == "dblclick" {
				if clicks < 2 {
					clicks = 2
				}
			} else if clicks < 1 {
				clicks = 1
			}
			btnCode, _ := macButtonCode(btnStr)
			for i := 1; i <= clicks; i++ {
				if err := ops.postMouse(macMouseDown, x, y, btnCode, i, flags); err != nil {
					return err
				}
				if err := ops.postMouse(macMouseUp, x, y, btnCode, i, flags); err != nil {
					return err
				}
			}
			return nil
		}
	case "wheel", "scroll":
		globalMacInputState.mu.Lock()
		mods := mergeModifiers(evMods, globalMacInputState.heldMods)
		needMove := false
		var moveX, moveY float64
		if ev.X != nil && ev.Y != nil && (!globalMacInputState.hasLastPos || *ev.X != globalMacInputState.lastX || *ev.Y != globalMacInputState.lastY) {
			moveX, moveY = *ev.X, *ev.Y
			globalMacInputState.lastX = moveX
			globalMacInputState.lastY = moveY
			globalMacInputState.hasLastPos = true
			needMove = true
		}
		globalMacInputState.mu.Unlock()
		flags := macModifierFlags(mods)
		if needMove {
			_ = ops.postMouse(macMouseMove, moveX, moveY, macBtnLeft, 0, flags)
		}
		dx, dy := macScrollPixelDeltas(ev)
		if dx == 0 && dy == 0 {
			return nil
		}
		return ops.postScroll(dx, dy, flags)
	case "type", "text":
		if ev.Text == "" {
			return nil
		}
		return injectMacOSNativeText(ops, ev.Text)
	case "key", "keydown", "keyup":
		return injectMacOSNativeKey(ops, kind, ev)
	default:
		return fmt.Errorf("unsupported input kind %q", ev.Kind)
	}
	return nil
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
	if modName := canonicalModifierKey(ev.Key, ev.Code); modName != "" && !strings.Contains(ev.Key, "+") {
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
			flags := macModifierFlags(mergeModifiers(globalMacInputState.heldMods, keyModifiers{Shift: ev.Shift, Ctrl: ev.Ctrl, Alt: ev.Alt, Meta: ev.Meta}))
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
	evMods := keyModifiers{Shift: ev.Shift || comboMods.Shift, Ctrl: ev.Ctrl || comboMods.Ctrl, Alt: ev.Alt || comboMods.Alt, Meta: ev.Meta || comboMods.Meta}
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
