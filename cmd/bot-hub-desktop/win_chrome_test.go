package main

import "testing"

func TestPackWinScreenCoords(t *testing.T) {
	cases := []struct {
		name string
		x, y int
	}{
		{name: "origin", x: 0, y: 0},
		{name: "hidpi_primary", x: 2560, y: 48},
		{name: "uhd_4k", x: 3840, y: 2160},
		{name: "negative_left_monitor", x: -1920, y: 120},
		{name: "negative_top_monitor", x: 400, y: -1080},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lp := packWinScreenCoords(tc.x, tc.y)
			gotX := int(int16(lp & 0xffff))
			gotY := int(int16((lp >> 16) & 0xffff))
			tbFailIf(t, gotX != tc.x || gotY != tc.y, "packWinScreenCoords(%d,%d) decoded to (%d,%d)", tc.x, tc.y, gotX, gotY)
		})
	}
}

func TestWinResizeEdgeHTCode(t *testing.T) {
	want := map[string]uintptr{
		"n":         winHTTop,
		"ne":        winHTTopRight,
		"e":         winHTRight,
		"se":        winHTBottomRight,
		"s":         winHTBottom,
		"sw":        winHTBottomLeft,
		"w":         winHTLeft,
		"nw":        winHTTopLeft,
		"nw-resize": winHTTopLeft,
		"SE-RESIZE": winHTBottomRight,
	}
	for edge, wantHT := range want {
		got, ok := winResizeEdgeHTCode(edge)
		tbFailIf(t, !ok || got != wantHT, "winResizeEdgeHTCode(%q) = (%d, %v), want (%d, true)", edge, got, ok, wantHT)
	}
	for _, bad := range []string{"", "center", "top", "caption"} {
		_, ok := winResizeEdgeHTCode(bad)
		tbFailIf(t, ok, "expected winResizeEdgeHTCode(%q) to fail", bad)
	}
}

func TestWinChromeControllerDragResizeAndSysMenu(t *testing.T) {
	type postedMsg struct {
		hwnd   uintptr
		msg    uint32
		wParam uintptr
		lParam uintptr
	}
	var (
		hwnd       uintptr = 0x1234
		maximized          = false
		fullscreen         = false
		cursorX            = 1820
		cursorY            = 28
		cursorOK           = true
		releaseOK          = false // Even if ReleaseCapture returns false, drag/resize must proceed.
		posted     []postedMsg
		sysMenus   []struct {
			hwnd      uintptr
			x, y      int
			maximized bool
		}
		releaseCount int
	)

	ctrl := newWinChromeController(winChromeOps{
		targetHWND:   func() uintptr { return hwnd },
		isMaximised:  func() bool { return maximized },
		isFullscreen: func() bool { return fullscreen },
		invokeUI:     func(fn func()) { fn() },
		releaseCapt: func() bool {
			releaseCount++
			return releaseOK
		},
		getCursorPos: func() (int, int, bool) { return cursorX, cursorY, cursorOK },
		postMessage: func(h uintptr, msg uint32, wParam, lParam uintptr) bool {
			posted = append(posted, postedMsg{hwnd: h, msg: msg, wParam: wParam, lParam: lParam})
			return true
		},
		showSysMenu: func(h uintptr, x, y int, max bool) bool {
			sysMenus = append(sysMenus, struct {
				hwnd      uintptr
				x, y      int
				maximized bool
			}{hwnd: h, x: x, y: y, maximized: max})
			return true
		},
	})

	// 1. Normal drag posts WM_NCLBUTTONDOWN(HTCAPTION, MAKELPARAM(cursorX, cursorY)) even if ReleaseCapture returns false.
	tbFailIf(t, !ctrl.startDrag(), "expected startDrag to succeed")
	tbFailIf(t, releaseCount != 1, "expected 1 ReleaseCapture call, got %d", releaseCount)
	tbFailIf(t, len(posted) != 1, "expected 1 posted message, got %d", len(posted))
	tbFailIf(t, posted[0].hwnd != hwnd || posted[0].msg != winMsgNCLButtonDown || posted[0].wParam != winHTCaption || posted[0].lParam != packWinScreenCoords(cursorX, cursorY),
		"unexpected drag message: %+v", posted[0])

	// 2. Maximized drag is still allowed (Windows un-maximizes smoothly using real cursor coords),
	//    while maximized edge resize is blocked.
	maximized = true
	cursorX, cursorY = -640, 20
	tbFailIf(t, !ctrl.startDrag(), "expected startDrag to succeed while maximized")
	tbFailIf(t, len(posted) != 2 || posted[1].lParam != packWinScreenCoords(-640, 20), "unexpected maximized drag message: %+v", posted)
	tbFailIf(t, ctrl.startResize("e"), "expected startResize to be blocked while maximized")
	tbFailIf(t, len(posted) != 2, "maximized resize must not post WM_NCLBUTTONDOWN")

	// 3. System menu while maximized forwards maximized=true and live cursor coords.
	tbFailIf(t, !ctrl.showSystemMenu(), "expected showSystemMenu to succeed while maximized")
	tbFailIf(t, len(sysMenus) != 1 || !sysMenus[0].maximized || sysMenus[0].x != -640 || sysMenus[0].y != 20, "unexpected sysMenu call: %+v", sysMenus)

	// 4. Normal 8-way resize posts the exact HT* edge code and packed cursor coords.
	maximized = false
	cursorX, cursorY = 1440, 900
	for _, edge := range winResizeEdges {
		before := len(posted)
		tbFailIf(t, !ctrl.startResize(edge), "expected startResize(%q) to succeed", edge)
		wantHT, _ := winResizeEdgeHTCode(edge)
		tbFailIf(t, len(posted) != before+1 || posted[before].wParam != wantHT || posted[before].lParam != packWinScreenCoords(1440, 900),
			"unexpected resize message for %q: %+v", edge, posted[before])
	}

	// 5. Fullscreen blocks drag, resize, and system menu.
	fullscreen = true
	before := len(posted)
	tbFailIf(t, ctrl.startDrag(), "expected startDrag blocked in fullscreen")
	tbFailIf(t, ctrl.startResize("se"), "expected startResize blocked in fullscreen")
	tbFailIf(t, ctrl.showSystemMenu(), "expected showSystemMenu blocked in fullscreen")
	tbFailIf(t, len(posted) != before || len(sysMenus) != 1, "fullscreen actions must not post messages")
}
