//go:build windows

package main

import (
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var (
	winUser32DLL   = windows.NewLazySystemDLL("user32.dll")
	procWinIsChild = winUser32DLL.NewProc("IsChild")
	procWinIsIcon  = winUser32DLL.NewProc("IsIconic")
)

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
		postDeferred: func(hwnd uintptr) bool {
			return w32.PostMessage(w32.HWND(hwnd), winMsgDeferredWebviewFocus, 0, 0)
		},
		isChild: winIsChildWindow,
		foregroundHWND: func() uintptr {
			return uintptr(w32.GetForegroundWindow())
		},
		focusedHWND: func() uintptr {
			return uintptr(w32.GetFocus())
		},
		isMinimized: winIsIconicWindow,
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
