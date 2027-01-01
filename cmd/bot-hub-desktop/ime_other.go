//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func (d *desktop) focusWindow(win *application.WebviewWindow) {
	if win != nil {
		win.Focus()
	}
}

func (d *desktop) winWndProcInterceptor() func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	return nil
}
