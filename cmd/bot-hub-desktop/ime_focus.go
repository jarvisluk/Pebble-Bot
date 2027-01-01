package main

import "sync/atomic"

const (
	winMsgSize                 uint32 = 0x0005 // WM_SIZE
	winMsgActivate             uint32 = 0x0006 // WM_ACTIVATE
	winMsgSetFocus             uint32 = 0x0007 // WM_SETFOCUS
	winMsgShowWindow           uint32 = 0x0018 // WM_SHOWWINDOW
	winMsgWindowPosChanged     uint32 = 0x0047 // WM_WINDOWPOSCHANGED
	winMsgExitSizeMove         uint32 = 0x0232 // WM_EXITSIZEMOVE
	winMsgDPIChanged           uint32 = 0x02E0 // WM_DPICHANGED
	winMsgDeferredWebviewFocus uint32 = 0x8000 + 0x501
	winMsgDeferredPositionSync uint32 = 0x8000 + 0x502

	winWAInactive    uintptr = 0
	winWAActive      uintptr = 1
	winWAClickActive uintptr = 2

	winSizeRestored  uintptr = 0
	winSizeMinimized uintptr = 1
	winSizeMaximized uintptr = 2

	winSWPNoSize       uint32 = 0x0001
	winSWPNoMove       uint32 = 0x0002
	winSWPFrameChanged uint32 = 0x0020
	winSWPShowWindow   uint32 = 0x0040
)

type winFocusOps struct {
	targetHWND      func() uintptr
	defWindowProc   func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr
	extendFrame     func(hwnd uintptr)
	postMessage     func(hwnd uintptr, msg uint32) bool
	windowPosFlags  func(lParam uintptr) (uint32, bool)
	notifyParentPos func(hwnd uintptr)
	isChild         func(parent, child uintptr) bool
	foregroundHWND  func() uintptr
	focusedHWND     func() uintptr
	isMinimized     func(hwnd uintptr) bool
	isVisible       func(hwnd uintptr) bool
	isEnabled       func(hwnd uintptr) bool
	focusWebview    func()
}

// winIMEFocusGuard keeps WebView2's TSF/IME text store synchronized with the
// host Win32 window on Windows:
//  1. Defers WebView2 MoveFocus(PROGRAMMATIC) out of synchronous WM_ACTIVATE /
//     WM_SETFOCUS handling so TSF does not hit TS_E_NOLAYOUT (wailsapp/wails#6595).
//  2. Triggers ICoreWebView2Controller::NotifyParentWindowPositionChanged()
//     after geometry, frame, DPI, visibility, activation, and drag/resize
//     transitions that Wails v3.1.0 does not cover (WM_SIZE, WM_WINDOWPOSCHANGED,
//     WM_DPICHANGED, WM_EXITSIZEMOVE, WM_SHOWWINDOW, WM_ACTIVATE), and always
//     flushes any pending position sync before MoveFocus.
//  3. Restores WebView2 focus on WM_EXITSIZEMOVE so Wails' WM_ENTERSIZEMOVE
//     SetFocus(hwnd) does not leave keyboard focus stranded on the host HWND
//     after dragging the custom titlebar or resizing.
type winIMEFocusGuard struct {
	pendingFocus   atomic.Bool
	pendingPosSync atomic.Bool
	posDirty       atomic.Bool
	syncingPos     atomic.Bool
	ops            winFocusOps
}

func newWinIMEFocusGuard(ops winFocusOps) *winIMEFocusGuard {
	return &winIMEFocusGuard{ops: ops}
}

func (g *winIMEFocusGuard) reset() {
	if g == nil {
		return
	}
	g.pendingFocus.Store(false)
	g.pendingPosSync.Store(false)
	g.posDirty.Store(false)
	g.syncingPos.Store(false)
}

func (g *winIMEFocusGuard) requestPositionSync() {
	if g == nil || g.ops.targetHWND == nil {
		return
	}
	if hwnd := g.ops.targetHWND(); hwnd != 0 {
		g.schedulePositionSync(hwnd)
	}
}

func (g *winIMEFocusGuard) requestDeferredFocus() {
	if g == nil || g.ops.targetHWND == nil {
		return
	}
	if hwnd := g.ops.targetHWND(); hwnd != 0 {
		g.scheduleDeferredFocus(hwnd)
	}
}

func shouldSyncWindowPosFlags(flags uint32) bool {
	moved := flags&winSWPNoMove == 0
	resized := flags&winSWPNoSize == 0
	frameChanged := flags&winSWPFrameChanged != 0
	shown := flags&winSWPShowWindow != 0
	return moved || resized || frameChanged || shown
}

func (g *winIMEFocusGuard) intercept(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	if g == nil || hwnd == 0 || g.ops.targetHWND == nil || hwnd != g.ops.targetHWND() {
		return 0, false
	}
	switch msg {
	case winMsgActivate:
		state := wParam & 0xffff
		minimized := (wParam>>16)&0xffff != 0
		if state == winWAInactive {
			g.pendingFocus.Store(false)
			return 0, false
		}
		if state != winWAActive && state != winWAClickActive {
			return 0, false
		}
		ret := g.ops.defWindowProc(hwnd, msg, wParam, lParam)
		if g.ops.extendFrame != nil {
			g.ops.extendFrame(hwnd)
		}
		if !minimized {
			g.schedulePositionSync(hwnd)
			g.scheduleDeferredFocus(hwnd)
		}
		return ret, true

	case winMsgSetFocus:
		prevFocus := wParam
		ret := g.ops.defWindowProc(hwnd, msg, wParam, lParam)
		if prevFocus == 0 || g.ops.isChild == nil || !g.ops.isChild(hwnd, prevFocus) {
			g.schedulePositionSync(hwnd)
			g.scheduleDeferredFocus(hwnd)
		}
		return ret, true

	case winMsgSize:
		if wParam != winSizeMinimized {
			g.schedulePositionSync(hwnd)
		}
		return 0, false

	case winMsgWindowPosChanged:
		shouldSync := true
		if lParam != 0 && g.ops.windowPosFlags != nil {
			if flags, ok := g.ops.windowPosFlags(lParam); ok {
				shouldSync = shouldSyncWindowPosFlags(flags)
			}
		}
		if shouldSync {
			g.schedulePositionSync(hwnd)
		}
		return 0, false

	case winMsgDPIChanged:
		g.schedulePositionSync(hwnd)
		return 0, false

	case winMsgShowWindow:
		if wParam != 0 {
			g.schedulePositionSync(hwnd)
		}
		return 0, false

	case winMsgExitSizeMove:
		g.schedulePositionSync(hwnd)
		g.scheduleDeferredFocus(hwnd)
		return 0, false

	case winMsgDeferredPositionSync:
		g.pendingPosSync.Store(false)
		if g.posDirty.Swap(false) {
			g.flushPositionSync(hwnd)
		}
		return 0, true

	case winMsgDeferredWebviewFocus:
		g.pendingFocus.Store(false)
		if g.shouldRestoreFocus(hwnd) {
			if g.posDirty.Swap(false) {
				g.flushPositionSync(hwnd)
			}
			if g.ops.focusWebview != nil {
				g.ops.focusWebview()
			}
		}
		return 0, true
	}
	return 0, false
}

func (g *winIMEFocusGuard) schedulePositionSync(hwnd uintptr) {
	if g.ops.postMessage == nil || g.ops.notifyParentPos == nil {
		return
	}
	g.posDirty.Store(true)
	if !g.pendingPosSync.CompareAndSwap(false, true) {
		return
	}
	if !g.ops.postMessage(hwnd, winMsgDeferredPositionSync) {
		g.pendingPosSync.Store(false)
	}
}

func (g *winIMEFocusGuard) scheduleDeferredFocus(hwnd uintptr) {
	if g.ops.postMessage == nil {
		return
	}
	if !g.pendingFocus.CompareAndSwap(false, true) {
		return
	}
	if !g.ops.postMessage(hwnd, winMsgDeferredWebviewFocus) {
		g.pendingFocus.Store(false)
	}
}

func (g *winIMEFocusGuard) flushPositionSync(hwnd uintptr) {
	if hwnd == 0 || g.ops.notifyParentPos == nil {
		return
	}
	if g.ops.isMinimized != nil && g.ops.isMinimized(hwnd) {
		return
	}
	if g.ops.isVisible != nil && !g.ops.isVisible(hwnd) {
		return
	}
	if !g.syncingPos.CompareAndSwap(false, true) {
		return
	}
	defer g.syncingPos.Store(false)
	g.ops.notifyParentPos(hwnd)
}

func (g *winIMEFocusGuard) shouldRestoreFocus(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if g.ops.foregroundHWND != nil && g.ops.foregroundHWND() != hwnd {
		return false
	}
	if g.ops.isMinimized != nil && g.ops.isMinimized(hwnd) {
		return false
	}
	if g.ops.isVisible != nil && !g.ops.isVisible(hwnd) {
		return false
	}
	if g.ops.isEnabled != nil && !g.ops.isEnabled(hwnd) {
		return false
	}
	if g.ops.focusedHWND != nil && g.ops.isChild != nil {
		if focused := g.ops.focusedHWND(); focused != 0 && g.ops.isChild(hwnd, focused) {
			return false
		}
	}
	return true
}
