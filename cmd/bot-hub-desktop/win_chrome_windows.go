//go:build windows

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

const (
	winMFByCommand uintptr = 0x00000000
	winMFEnabled   uintptr = 0x00000000
	winMFGrayed    uintptr = 0x00000001
)

var procWinEnableMenuItem = winUser32DLL.NewProc("EnableMenuItem")

func setWinSysMenuItemEnabled(menu w32.HMENU, cmd uintptr, enabled bool) {
	flags := winMFByCommand | winMFGrayed
	if enabled {
		flags = winMFByCommand | winMFEnabled
	}
	_, _, _ = procWinEnableMenuItem.Call(uintptr(menu), cmd, flags)
}

func showWinCaptionSystemMenu(hwnd uintptr, x, y int, maximized bool) bool {
	menu := w32.GetSystemMenu(w32.HWND(hwnd), false)
	if menu == 0 {
		return false
	}
	setWinSysMenuItemEnabled(menu, w32.SC_RESTORE, maximized)
	setWinSysMenuItemEnabled(menu, w32.SC_MOVE, !maximized)
	setWinSysMenuItemEnabled(menu, w32.SC_SIZE, !maximized)
	setWinSysMenuItemEnabled(menu, w32.SC_MAXIMIZE, !maximized)

	w32.SetForegroundWindow(w32.HWND(hwnd))
	command := w32.TrackPopupMenuCommand(
		menu,
		w32.TPM_LEFTALIGN|w32.TPM_TOPALIGN|w32.TPM_RIGHTBUTTON,
		int32(x),
		int32(y),
		w32.HWND(hwnd),
		nil,
	)
	w32.PostMessage(w32.HWND(hwnd), w32.WM_NULL, 0, 0)
	if command != 0 {
		w32.SendMessage(w32.HWND(hwnd), w32.WM_SYSCOMMAND, command, 0)
	}
	return true
}

func (d *desktop) newPlatformWinChrome() *winChromeController {
	return newWinChromeController(winChromeOps{
		targetHWND: func() uintptr {
			win := d.currentWindow()
			if win == nil {
				return 0
			}
			return uintptr(win.NativeWindow())
		},
		isMaximised: func() bool {
			win := d.currentWindow()
			return win != nil && win.IsMaximised()
		},
		isFullscreen: func() bool {
			win := d.currentWindow()
			return win != nil && win.IsFullscreen()
		},
		invokeUI: func(fn func()) {
			application.InvokeAsync(fn)
		},
		releaseCapt:  w32.ReleaseCapture,
		getCursorPos: w32.GetCursorPos,
		postMessage: func(hwnd uintptr, msg uint32, wParam, lParam uintptr) bool {
			return w32.PostMessage(w32.HWND(hwnd), msg, wParam, lParam)
		},
		showSysMenu: showWinCaptionSystemMenu,
	})
}
