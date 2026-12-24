package main

import "sync/atomic"

const (
	winMsgActivate             uint32 = 0x0006
	winMsgSetFocus             uint32 = 0x0007
	winMsgDeferredWebviewFocus uint32 = 0x8000 + 0x501

	winWAInactive    uintptr = 0
	winWAActive      uintptr = 1
	winWAClickActive uintptr = 2
)

type winFocusOps struct {
	targetHWND     func() uintptr
	defWindowProc  func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr
	extendFrame    func(hwnd uintptr)
	postDeferred   func(hwnd uintptr) bool
	isChild        func(parent, child uintptr) bool
	foregroundHWND func() uintptr
	focusedHWND    func() uintptr
	isMinimized    func(hwnd uintptr) bool
	isEnabled      func(hwnd uintptr) bool
	focusWebview   func()
}

// winIMEFocusGuard defers WebView2 MoveFocus(PROGRAMMATIC) out of synchronous
// WM_ACTIVATE / WM_SETFOCUS handling on Windows. In Wails v3.1.0, calling
// MoveFocus synchronously while Win32 window activation is still in flight
// leaves WebView2's TSF/IME text store desynchronized (TS_E_NOLAYOUT), causing
// CJK IME candidate windows to detach from the text caret and appear at (0,0)
// instead of next to the input box (wailsapp/wails#6595).
type winIMEFocusGuard struct {
	pending atomic.Bool
	ops     winFocusOps
}

func newWinIMEFocusGuard(ops winFocusOps) *winIMEFocusGuard {
	return &winIMEFocusGuard{ops: ops}
}

func (g *winIMEFocusGuard) reset() {
	if g == nil {
		return
	}
	g.pending.Store(false)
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
			g.pending.Store(false)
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
			g.scheduleDeferred(hwnd)
		}
		return ret, true

	case winMsgSetFocus:
		prevFocus := wParam
		ret := g.ops.defWindowProc(hwnd, msg, wParam, lParam)
		if prevFocus == 0 || g.ops.isChild == nil || !g.ops.isChild(hwnd, prevFocus) {
			g.scheduleDeferred(hwnd)
		}
		return ret, true

	case winMsgDeferredWebviewFocus:
		g.pending.Store(false)
		if g.shouldRestoreFocus(hwnd) && g.ops.focusWebview != nil {
			g.ops.focusWebview()
		}
		return 0, true
	}
	return 0, false
}

func (g *winIMEFocusGuard) scheduleDeferred(hwnd uintptr) {
	if g.ops.postDeferred == nil {
		return
	}
	if !g.pending.CompareAndSwap(false, true) {
		return
	}
	if !g.ops.postDeferred(hwnd) {
		g.pending.Store(false)
	}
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
