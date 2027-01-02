package main

import "strings"

const (
	winMsgNCLButtonDown uint32 = 0x00A1

	winHTCaption     uintptr = 2
	winHTLeft        uintptr = 10
	winHTRight       uintptr = 11
	winHTTop         uintptr = 12
	winHTTopLeft     uintptr = 13
	winHTTopRight    uintptr = 14
	winHTBottom      uintptr = 15
	winHTBottomLeft  uintptr = 16
	winHTBottomRight uintptr = 17
)

var winResizeEdges = []string{"n", "ne", "e", "se", "s", "sw", "w", "nw"}

func winResizeEdgeHTCode(edge string) (uintptr, bool) {
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(edge)), "-resize") {
	case "n":
		return winHTTop, true
	case "ne":
		return winHTTopRight, true
	case "e":
		return winHTRight, true
	case "se":
		return winHTBottomRight, true
	case "s":
		return winHTBottom, true
	case "sw":
		return winHTBottomLeft, true
	case "w":
		return winHTLeft, true
	case "nw":
		return winHTTopLeft, true
	default:
		return 0, false
	}
}

// packWinScreenCoords packs signed physical screen coordinates (including
// negative coordinates on secondary monitors left/above the primary monitor)
// into a Win32 MAKELPARAM value.
func packWinScreenCoords(x, y int) uintptr {
	return uintptr(uint16(int16(x))) | (uintptr(uint16(int16(y))) << 16)
}

type winChromeOps struct {
	targetHWND    func() uintptr
	isMaximised   func() bool
	isFullscreen  func() bool
	invokeUI      func(func())
	releaseCapt   func() bool
	getCursorPos  func() (int, int, bool)
	postMessage   func(hwnd uintptr, msg uint32, wParam, lParam uintptr) bool
	showSysMenu   func(hwnd uintptr, x, y int, maximized bool) bool
}

// winChromeController drives frameless Windows window dragging, 8-way edge
// resizing, and titlebar system-menu popups directly via Win32 non-client
// messages on the UI thread using live physical screen cursor coordinates.
// Keeping it independent of WebView2 NonClientRegionSupport avoids HiDPI
// (125%/150%/200%) coordinate shrinkage under COREWEBVIEW2_BOUNDS_MODE_USE_RAW_PIXELS.
type winChromeController struct {
	ops winChromeOps
}

func newWinChromeController(ops winChromeOps) *winChromeController {
	return &winChromeController{ops: ops}
}

func (c *winChromeController) runOnUI(fn func()) {
	if c == nil || fn == nil {
		return
	}
	if c.ops.invokeUI != nil {
		c.ops.invokeUI(fn)
		return
	}
	fn()
}

func (c *winChromeController) startDrag() bool {
	if c == nil || c.ops.targetHWND == nil || c.ops.postMessage == nil {
		return false
	}
	if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
		return false
	}
	hwnd := c.ops.targetHWND()
	if hwnd == 0 {
		return false
	}
	c.runOnUI(func() {
		if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
			return
		}
		liveHWND := c.ops.targetHWND()
		if liveHWND == 0 {
			return
		}
		// ReleaseCapture is best-effort: WebView2 lives in a child process so
		// the host UI thread may not own capture; never abort dragging if it
		// returns false.
		if c.ops.releaseCapt != nil {
			_ = c.ops.releaseCapt()
		}
		var lParam uintptr
		if c.ops.getCursorPos != nil {
			if x, y, ok := c.ops.getCursorPos(); ok {
				lParam = packWinScreenCoords(x, y)
			}
		}
		c.ops.postMessage(liveHWND, winMsgNCLButtonDown, winHTCaption, lParam)
	})
	return true
}

func (c *winChromeController) startResize(edge string) bool {
	if c == nil || c.ops.targetHWND == nil || c.ops.postMessage == nil {
		return false
	}
	htCode, ok := winResizeEdgeHTCode(edge)
	if !ok {
		return false
	}
	if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
		return false
	}
	if c.ops.isMaximised != nil && c.ops.isMaximised() {
		return false
	}
	hwnd := c.ops.targetHWND()
	if hwnd == 0 {
		return false
	}
	c.runOnUI(func() {
		if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
			return
		}
		if c.ops.isMaximised != nil && c.ops.isMaximised() {
			return
		}
		liveHWND := c.ops.targetHWND()
		if liveHWND == 0 {
			return
		}
		if c.ops.releaseCapt != nil {
			_ = c.ops.releaseCapt()
		}
		var lParam uintptr
		if c.ops.getCursorPos != nil {
			if x, y, ok := c.ops.getCursorPos(); ok {
				lParam = packWinScreenCoords(x, y)
			}
		}
		c.ops.postMessage(liveHWND, winMsgNCLButtonDown, htCode, lParam)
	})
	return true
}

func (c *winChromeController) showSystemMenu() bool {
	if c == nil || c.ops.targetHWND == nil || c.ops.showSysMenu == nil || c.ops.getCursorPos == nil {
		return false
	}
	if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
		return false
	}
	if c.ops.targetHWND() == 0 {
		return false
	}
	c.runOnUI(func() {
		if c.ops.isFullscreen != nil && c.ops.isFullscreen() {
			return
		}
		liveHWND := c.ops.targetHWND()
		if liveHWND == 0 {
			return
		}
		x, y, ok := c.ops.getCursorPos()
		if !ok {
			return
		}
		maximized := c.ops.isMaximised != nil && c.ops.isMaximised()
		c.ops.showSysMenu(liveHWND, x, y, maximized)
	})
	return true
}
