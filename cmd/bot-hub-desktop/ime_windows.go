//go:build windows

package main

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var (
	winUser32DLL         = windows.NewLazySystemDLL("user32.dll")
	procWinIsChild       = winUser32DLL.NewProc("IsChild")
	procWinIsIcon        = winUser32DLL.NewProc("IsIconic")
	winNtdllDLL          = windows.NewLazySystemDLL("ntdll.dll")
	procWinRtlMoveMemory = winNtdllDLL.NewProc("RtlMoveMemory")
)

// win32WindowPos matches the Win32 WINDOWPOS ABI layout (Wails v3.1.0's
// w32.WINDOWPOS omits the leading hwnd field).
type win32WindowPos struct {
	hwnd            uintptr
	hwndInsertAfter uintptr
	x               int32
	y               int32
	cx              int32
	cy              int32
	flags           uint32
}

func winWindowPosFlags(lParam uintptr) (uint32, bool) {
	if lParam == 0 || procWinRtlMoveMemory.Find() != nil {
		return 0, false
	}
	var wp win32WindowPos
	_, _, _ = procWinRtlMoveMemory.Call(uintptr(unsafe.Pointer(&wp)), lParam, unsafe.Sizeof(wp))
	return wp.flags, true
}

func winIsChildWindow(parent, child uintptr) bool {
	if parent == 0 || child == 0 {
		return false
	}
	r, _, _ := procWinIsChild.Call(parent, child)
	return r != 0
}

func winIsIconicWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procWinIsIcon.Call(hwnd)
	return r != 0
}

// winNotifyWebView2PositionChanged dispatches a spec-compliant WM_MOVE carrying
// the window's current client-origin screen coordinates through Wails' WndProc,
// which invokes ICoreWebView2Controller::NotifyParentWindowPositionChanged().
func winNotifyWebView2PositionChanged(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	x, y := w32.ClientToScreen(w32.HWND(hwnd), 0, 0)
	lParam := uintptr(uint32(uint16(int16(x))) | (uint32(uint16(int16(y))) << 16))
	w32.SendMessage(w32.HWND(hwnd), w32.WM_MOVE, 0, lParam)
}

func (d *desktop) focusWindow(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd != 0 && d.imeGuard != nil {
		w32.SetForegroundWindow(w32.HWND(hwnd))
		d.imeGuard.requestPositionSync()
		d.imeGuard.requestDeferredFocus()
		return
	}
	win.Focus()
}

func (d *desktop) winWndProcInterceptor() func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	guard := newWinIMEFocusGuard(winFocusOps{
		targetHWND: func() uintptr {
			win := d.currentWindow()
			if win == nil {
				return 0
			}
			return uintptr(win.NativeWindow())
		},
		defWindowProc: func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			return w32.DefWindowProc(w32.HWND(hwnd), msg, wParam, lParam)
		},
		extendFrame: func(hwnd uintptr) {
			_ = w32.ExtendFrameIntoClientArea(hwnd, true)
		},
		postMessage: func(hwnd uintptr, msg uint32) bool {
			return w32.PostMessage(w32.HWND(hwnd), msg, 0, 0)
		},
		windowPosFlags:  winWindowPosFlags,
		notifyParentPos: winNotifyWebView2PositionChanged,
		isChild:         winIsChildWindow,
		foregroundHWND: func() uintptr {
			return uintptr(w32.GetForegroundWindow())
		},
		focusedHWND: func() uintptr {
			return uintptr(w32.GetFocus())
		},
		isMinimized: winIsIconicWindow,
		isVisible: func(hwnd uintptr) bool {
			return w32.IsWindowVisible(w32.HWND(hwnd))
		},
		isEnabled: func(hwnd uintptr) bool {
			return w32.IsWindowEnabled(w32.HWND(hwnd))
		},
		focusWebview: func() {
			if win := d.currentWindow(); win != nil {
				win.Focus()
			}
		},
	})
	d.imeGuard = guard
	return guard.intercept
}
