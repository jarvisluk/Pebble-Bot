package main

import "testing"

func TestWinIMEFocusGuardDefersFocusOnActivateAndSetFocus(t *testing.T) {
	const (
		hostHWND  uintptr = 0x1001
		childHWND uintptr = 0x2002
		otherHWND uintptr = 0x9999
	)

	var (
		defCalls     int
		extendCalls  int
		postCalls    int
		focusCalls   int
		fgHWND       = hostHWND
		focusedHWND  = hostHWND
		minimized    = false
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
		postDeferred: func(hwnd uintptr) bool {
			postCalls++
			return postShouldOK
		},
		isChild: func(parent, child uintptr) bool {
			return parent == hostHWND && children[child]
		},
		foregroundHWND: func() uintptr { return fgHWND },
		focusedHWND:    func() uintptr { return focusedHWND },
		isMinimized:    func(hwnd uintptr) bool { return minimized },
		isEnabled:      func(hwnd uintptr) bool { return enabled },
		focusWebview:   func() { focusCalls++ },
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

	// WA_ACTIVE must run DefWindowProc + ExtendFrame and coalesce deferred post (never sync Focus).
	ret, handled := guard.intercept(hostHWND, winMsgActivate, winWAActive, 0)
	if !handled || ret != 42 {
		t.Fatalf("WA_ACTIVE intercept = (%d, %v), want (42, true)", ret, handled)
	}
	if defCalls != 2 || extendCalls != 1 || postCalls != 1 || focusCalls != 0 {
		t.Fatalf("after WA_ACTIVE: def=%d extend=%d post=%d focus=%d, want 2/1/1/0", defCalls, extendCalls, postCalls, focusCalls)
	}

	// Processing the posted deferred message restores focus once activation is settled.
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred message to be handled")
	}
	if focusCalls != 1 {
		t.Fatalf("expected deferred focus call = 1, got %d", focusCalls)
	}

	// WA_CLICKACTIVE directly into WebView2 child HWND should skip redundant MoveFocus.
	focusedHWND = childHWND
	if _, handled := guard.intercept(hostHWND, winMsgActivate, winWAClickActive, 0); !handled {
		t.Fatal("expected WA_CLICKACTIVE to be handled")
	}
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred message to be handled")
	}
	if focusCalls != 1 {
		t.Fatalf("expected no redundant Focus when child HWND already focused, got %d", focusCalls)
	}

	// WM_SETFOCUS coming from a WebView2 child HWND (e.g. Tab-out or WM_ENTERSIZEMOVE) must NOT re-focus WebView.
	postCallsBefore := postCalls
	focusedHWND = hostHWND
	if _, handled := guard.intercept(hostHWND, winMsgSetFocus, childHWND, 0); !handled {
		t.Fatal("expected WM_SETFOCUS from child to be intercepted")
	}
	if postCalls != postCallsBefore {
		t.Fatalf("expected no deferred focus post when focus moved from child HWND, postCalls %d -> %d", postCallsBefore, postCalls)
	}

	// Minimized activation (HIWORD(wParam) != 0) must not schedule deferred focus.
	postCallsBefore = postCalls
	if _, handled := guard.intercept(hostHWND, winMsgActivate, winWAActive|(1<<16), 0); !handled {
		t.Fatal("expected minimized WA_ACTIVE to be intercepted")
	}
	// Note: defWindowProc above sends WM_SETFOCUS(otherHWND), so test with minimized=true during deferred flush.
	minimized = true
	if _, handled := guard.intercept(hostHWND, winMsgDeferredWebviewFocus, 0, 0); !handled {
		t.Fatal("expected deferred message to be handled")
	}
	if focusCalls != 1 {
		t.Fatalf("expected no Focus while minimized, got %d", focusCalls)
	}

	// Backgrounded window at deferred flush time must not steal foreground focus.
	minimized = false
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
