package main

import (
	"slices"
	"testing"
)

func TestWinIMEFocusGuardDefersFocusOnActivateAndSetFocus(t *testing.T) {
	const (
		hostHWND  uintptr = 0x1001
		childHWND uintptr = 0x2002
		otherHWND uintptr = 0x9999
	)

	var (
		defCalls     int
		extendCalls  int
		focusPosts   int
		posPosts     int
		focusCalls   int
		posCalls     int
		order        []string
		fgHWND       = hostHWND
		focusedHWND  = hostHWND
		minimized    = false
		visible      = true
		enabled      = true
		children     = map[uintptr]bool{childHWND: true}
		postShouldOK = true
	)

	var guard *winIMEFocusGuard
	guard = newWinIMEFocusGuard(winFocusOps{
		targetHWND: func() uintptr { return hostHWND },
		defWindowProc: func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			defCalls++
			// Simulate Win32 DefWindowProc(WM_ACTIVATE) sending WM_SETFOCUS synchronously.
			if msg == winMsgActivate {
				_, _ = guard.intercept(hwnd, winMsgSetFocus, otherHWND, 0)
			}
			return 42
		},
		extendFrame: func(hwnd uintptr) { extendCalls++ },
		postMessage: func(hwnd uintptr, msg uint32) bool {
			if msg == winMsgDeferredWebviewFocus {
				focusPosts++
			} else if msg == winMsgDeferredPositionSync {
				posPosts++
			}
			return postShouldOK
		},
		notifyParentPos: func(hwnd uintptr) {
			posCalls++
			order = append(order, "pos")
		},
		isChild: func(parent, child uintptr) bool {
			return parent == hostHWND && children[child]
		},
		foregroundHWND: func() uintptr { return fgHWND },
		focusedHWND:    func() uintptr { return focusedHWND },
		isMinimized:    func(hwnd uintptr) bool { return minimized },
		isVisible:      func(hwnd uintptr) bool { return visible },
		isEnabled:      func(hwnd uintptr) bool { return enabled },
		focusWebview: func() {
			focusCalls++
			order = append(order, "focus")
		},
	})

	// Unrelated windows and messages must pass through untouched.
	if _, handled := guard.intercept(otherHWND, winMsgActivate, winWAActive, 0); handled {
		t.Fatal("expected unrelated HWND not to be intercepted")
	}
	if _, handled := guard.intercept(hostHWND, 0x0010, 0, 0); handled {
		t.Fatal("expected unrelated message not to be intercepted")
	}

	// WA_INACTIVE must pass through to Wails so focusHandoff resets cleanly.
	if _, handled := guard.intercept(hostHWND, winMsgActivate, winWAInactive, 0); handled {
		t.Fatal("expected WA_INACTIVE to pass through to Wails")
	}

	// WA_ACTIVE must run DefWindowProc + ExtendFrame and coalesce deferred posts (never sync Focus).
	ret, handled := guard.intercept(hostHWND, winMsgActivate, winWAActive, 0)
	if !handled || ret != 42 {
		t.Fatalf("WA_ACTIVE intercept = (%d, %v), want (42, true)", ret, handled)
	}
	if defCalls != 2 || extendCalls != 1 || focusPosts != 1 || posPosts != 1 || focusCalls != 0 || posCalls != 0 {
		t.Fatalf("after WA_ACTIVE: def=%d extend=%d focusPosts=%d posPosts=%d focus=%d pos=%d, want 2/1/1/1/0/0",
			defCalls, extendCalls, focusPosts, posPosts, focusCalls, posCalls)
	}

	// Even if deferred focus runs before deferred position sync, position sync MUST run first
	// and the trailing deferred position sync must not duplicate the notification.
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred focus message to be handled")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredPositionSync, 0, 0); !handled {
		t.Fatal("expected deferred position sync message to be handled")
	}
	if !slices.Equal(order, []string{"pos", "focus"}) {
		t.Fatalf("expected [pos focus] ordering without duplicate sync, got %v", order)
	}

	// WA_CLICKACTIVE directly into WebView2 child HWND skips redundant MoveFocus,
	// but STILL syncs parent window position for TSF/IME caret tracking.
	focusedHWND = childHWND
	posCallsBefore := posCalls
	if _, handled := guard.intercept(hostHWND, winMsgActivate, winWAClickActive, 0); !handled {
		t.Fatal("expected WA_CLICKACTIVE to be handled")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredPositionSync, 0, 0); !handled {
		t.Fatal("expected deferred position sync to be handled")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred focus to be handled")
	}
	if focusCalls != 1 {
		t.Fatalf("expected no redundant Focus when child HWND already focused, got %d", focusCalls)
	}
	if posCalls != posCallsBefore+1 {
		t.Fatalf("expected position sync on WA_CLICKACTIVE even when child focused: %d -> %d", posCallsBefore, posCalls)
	}

	// WM_SETFOCUS coming from a WebView2 child HWND (e.g. Tab-out or WM_ENTERSIZEMOVE) must NOT re-focus WebView.
	focusPostsBefore := focusPosts
	focusedHWND = hostHWND
	if _, handled := guard.intercept(hostHWND, winMsgSetFocus, childHWND, 0); !handled {
		t.Fatal("expected WM_SETFOCUS from child to be intercepted")
	}
	if focusPosts != focusPostsBefore {
		t.Fatalf("expected no deferred focus post when focus moved from child HWND, focusPosts %d -> %d", focusPostsBefore, focusPosts)
	}

	// Minimized activation must not trigger Focus or position sync while iconic.
	if _, handled := guard.intercept(hostHWND, winMsgActivate, winWAActive|(1<<16), 0); !handled {
		t.Fatal("expected minimized WA_ACTIVE to be intercepted")
	}
	minimized = true
	posCallsBefore = posCalls
	if _, handled := guard.intercept(hostHWND, winMsgDeferredPositionSync, 0, 0); !handled {
		t.Fatal("expected deferred position sync to be handled")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred focus to be handled")
	}
	if focusCalls != 1 || posCalls != posCallsBefore {
		t.Fatalf("expected no Focus or pos sync while minimized: focus=%d pos=%d (before %d)", focusCalls, posCalls, posCallsBefore)
	}

	// Hidden window must not trigger Focus or position sync.
	minimized = false
	visible = false
	posCallsBefore = posCalls
	guard.requestPositionSync()
	guard.requestDeferredFocus()
	_, _ = guard.intercept(hostHWND, winMsgDeferredPositionSync, 0, 0)
	_, _ = guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0)
	if focusCalls != 1 || posCalls != posCallsBefore {
		t.Fatalf("expected no Focus or pos sync while hidden: focus=%d pos=%d", focusCalls, posCalls)
	}

	// Backgrounded window at deferred flush time must not steal foreground focus.
	visible = true
	fgHWND = otherHWND
	if _, handled := guard.intercept(hostHWND, winMsgSetFocus, otherHWND, 0); !handled {
		t.Fatal("expected WM_SETFOCUS to be intercepted")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred message to be handled")
	}
	if focusCalls != 1 {
		t.Fatalf("expected no Focus when another window is foreground, got %d", focusCalls)
	}
}

func TestWinIMEFocusGuardPositionSyncAndExitSizeMoveRecovery(t *testing.T) {
	const (
		hostHWND  uintptr = 0x3003
		childHWND uintptr = 0x4004
	)

	var (
		posted       []uint32
		events       []string
		wpFlagsByPtr = map[uintptr]uint32{
			1: winSWPNoMove | winSWPNoSize,                      // pure z-order change -> skip
			2: winSWPNoMove | winSWPNoSize | winSWPFrameChanged, // frameless WM_NCCALCSIZE -> sync
			3: winSWPNoMove,                                     // resize only -> sync
			4: winSWPNoSize,                                     // move only -> sync
			5: winSWPNoMove | winSWPNoSize | winSWPShowWindow,   // show window -> sync
		}
		focusedHWND = hostHWND
	)

	var guard *winIMEFocusGuard
	guard = newWinIMEFocusGuard(winFocusOps{
		targetHWND: func() uintptr { return hostHWND },
		defWindowProc: func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			return 0
		},
		postMessage: func(hwnd uintptr, msg uint32) bool {
			posted = append(posted, msg)
			return true
		},
		windowPosFlags: func(lParam uintptr) (uint32, bool) {
			f, ok := wpFlagsByPtr[lParam]
			return f, ok
		},
		notifyParentPos: func(hwnd uintptr) {
			events = append(events, "pos")
			// Simulate nested re-entrant call while syncing; must be ignored.
			guard.flushPositionSync(hwnd)
		},
		isChild: func(parent, child uintptr) bool {
			return parent == hostHWND && child == childHWND
		},
		foregroundHWND: func() uintptr { return hostHWND },
		focusedHWND:    func() uintptr { return focusedHWND },
		isMinimized:    func(hwnd uintptr) bool { return false },
		isVisible:      func(hwnd uintptr) bool { return true },
		isEnabled:      func(hwnd uintptr) bool { return true },
		focusWebview: func() {
			events = append(events, "focus")
		},
	})

	flushPosted := func() {
		for len(posted) > 0 {
			msg := posted[0]
			posted = posted[1:]
			if _, handled := guard.intercept(hostHWND, msg, 0, 0); !handled {
				t.Fatalf("expected deferred msg 0x%x to be handled", msg)
			}
		}
	}

	// 1. WM_SIZE (restored/maximized) passes through to Wails and schedules coalesced position sync;
	// SIZE_MINIMIZED does not schedule sync.
	if _, handled := guard.intercept(hostHWND, winMsgSize, winSizeMinimized, 0); handled {
		t.Fatal("WM_SIZE must pass through to Wails")
	}
	if len(posted) != 0 {
		t.Fatalf("expected no sync on SIZE_MINIMIZED, got %v", posted)
	}
	if _, handled := guard.intercept(hostHWND, winMsgSize, winSizeMaximized, 0); handled {
		t.Fatal("WM_SIZE(MAXIMIZED) must pass through to Wails")
	}
	if _, handled := guard.intercept(hostHWND, winMsgSize, winSizeRestored, 0); handled {
		t.Fatal("WM_SIZE(RESTORED) must pass through to Wails")
	}
	if !slices.Equal(posted, []uint32{winMsgDeferredPositionSync}) {
		t.Fatalf("expected single coalesced pos sync for consecutive WM_SIZE, got %v", posted)
	}
	flushPosted()
	if !slices.Equal(events, []string{"pos"}) {
		t.Fatalf("expected single pos flush (re-entrancy guarded), got %v", events)
	}
	events = nil

	// 2. WM_WINDOWPOSCHANGED filters pure z-order no-ops, syncs frame/size/move/show changes, and passes through.
	if _, handled := guard.intercept(hostHWND, winMsgWindowPosChanged, 0, 1); handled {
		t.Fatal("WM_WINDOWPOSCHANGED must pass through to Wails")
	}
	if len(posted) != 0 {
		t.Fatalf("expected pure z-order WM_WINDOWPOSCHANGED not to sync, got %v", posted)
	}
	for _, ptr := range []uintptr{2, 3, 4, 5} {
		if _, handled := guard.intercept(hostHWND, winMsgWindowPosChanged, 0, ptr); handled {
			t.Fatalf("WM_WINDOWPOSCHANGED(ptr=%d) must pass through", ptr)
		}
		if !slices.Equal(posted, []uint32{winMsgDeferredPositionSync}) {
			t.Fatalf("expected pos sync for WM_WINDOWPOSCHANGED ptr=%d, got %v", ptr, posted)
		}
		flushPosted()
		if !slices.Equal(events, []string{"pos"}) {
			t.Fatalf("expected pos flush for ptr=%d, got %v", ptr, events)
		}
		events = nil
	}

	// 3. WM_DPICHANGED and WM_SHOWWINDOW(show) pass through and sync position; WM_SHOWWINDOW(hide) skips.
	if _, handled := guard.intercept(hostHWND, winMsgDPIChanged, 0, 0); handled {
		t.Fatal("WM_DPICHANGED must pass through to Wails")
	}
	flushPosted()
	if !slices.Equal(events, []string{"pos"}) {
		t.Fatalf("expected pos sync on WM_DPICHANGED, got %v", events)
	}
	events = nil

	if _, handled := guard.intercept(hostHWND, winMsgShowWindow, 0, 0); handled {
		t.Fatal("WM_SHOWWINDOW(hide) must pass through")
	}
	if len(posted) != 0 {
		t.Fatalf("expected no pos sync on WM_SHOWWINDOW(hide), got %v", posted)
	}
	if _, handled := guard.intercept(hostHWND, winMsgShowWindow, 1, 0); handled {
		t.Fatal("WM_SHOWWINDOW(show) must pass through")
	}
	flushPosted()
	if !slices.Equal(events, []string{"pos"}) {
		t.Fatalf("expected pos sync on WM_SHOWWINDOW(show), got %v", events)
	}
	events = nil

	// 4. Titlebar drag / resize recovery: Wails' WM_ENTERSIZEMOVE calls SetFocus(hwnd) from child HWND,
	// leaving focus on hostHWND. On WM_EXITSIZEMOVE, guard must pass through, sync position, and
	// restore WebView2 focus in [pos, focus] order.
	if _, handled := guard.intercept(hostHWND, winMsgSetFocus, childHWND, 0); !handled {
		t.Fatal("expected WM_SETFOCUS from child to be intercepted")
	}
	if len(posted) != 0 {
		t.Fatalf("expected no deferred focus during drag start, got %v", posted)
	}
	if _, handled := guard.intercept(hostHWND, winMsgExitSizeMove, 0, 0); handled {
		t.Fatal("WM_EXITSIZEMOVE must pass through to Wails")
	}
	flushPosted()
	if !slices.Equal(events, []string{"pos", "focus"}) {
		t.Fatalf("expected [pos focus] after WM_EXITSIZEMOVE, got %v", events)
	}
	events = nil

	// 5. reset() clears all pending state cleanly when a window is destroyed and recreated.
	guard.requestPositionSync()
	guard.requestDeferredFocus()
	guard.reset()
	posted = nil
	guard.requestPositionSync()
	if !slices.Equal(posted, []uint32{winMsgDeferredPositionSync}) {
		t.Fatalf("expected fresh pos sync post after reset, got %v", posted)
	}
}
