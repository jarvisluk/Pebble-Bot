package main

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebviewParkControllerStartHiddenCreatesNoWindowUntilOpen(t *testing.T) {
	var mu sync.Mutex
	var createdURLs []string
	var navURLs []string
	trimCh := make(chan struct{}, 2)

	ctl := newWebviewParkController(true, 40*time.Millisecond, true, webviewParkOps{
		createWindow: func(u string) {
			mu.Lock()
			createdURLs = append(createdURLs, u)
			mu.Unlock()
		},
		setURL: func(u string) {
			mu.Lock()
			navURLs = append(navURLs, u)
			mu.Unlock()
		},
		trimMemory: func() {
			select {
			case trimCh <- struct{}{}:
			default:
			}
		},
	})
	ctl.postDestroyTrimWait = 0
	defer ctl.Stop()

	ctl.EnsureInitialWindow()

	if ctl.HasWindow() {
		t.Fatal("expected no window created on --start-hidden launch")
	}
	if !ctl.IsParked() {
		t.Fatal("expected IsParked()==true when --start-hidden")
	}
	select {
	case <-trimCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial trimMemory on --start-hidden launch")
	}

	// Setting mode URL while no window exists must not create or navigate a window.
	ctl.SetTargetURL("http://127.0.0.1:3789/")
	mu.Lock()
	if len(createdURLs) != 0 || len(navURLs) != 0 {
		mu.Unlock()
		t.Fatalf("expected zero window/nav ops while hidden, created=%v nav=%v", createdURLs, navURLs)
	}
	mu.Unlock()

	// Clicking tray "Open Pebble" lazily creates the window directly at the latest target URL.
	ctl.OpenOrShow()
	if !ctl.HasWindow() || ctl.IsParked() {
		t.Fatal("expected window created after OpenOrShow")
	}
	mu.Lock()
	if len(createdURLs) != 1 || createdURLs[0] != "http://127.0.0.1:3789/" {
		mu.Unlock()
		t.Fatalf("expected lazy window created at latest URL, got %v", createdURLs)
	}
	mu.Unlock()
}

func TestWebviewParkControllerHideDestroysAfterGraceAndCancelsOnQuickReopen(t *testing.T) {
	var mu sync.Mutex
	var createdURLs []string
	var showCount int
	var jsCalls []string
	destroyedCh := make(chan struct{}, 4)
	trimmedCh := make(chan struct{}, 4)

	ctl := newWebviewParkController(false, 80*time.Millisecond, true, webviewParkOps{
		createWindow: func(u string) {
			mu.Lock()
			createdURLs = append(createdURLs, u)
			mu.Unlock()
		},
		showWindow: func() {
			mu.Lock()
			showCount++
			mu.Unlock()
		},
		execJS: func(js string) {
			mu.Lock()
			jsCalls = append(jsCalls, js)
			mu.Unlock()
		},
		destroyWindow: func() {
			select {
			case destroyedCh <- struct{}{}:
			default:
			}
		},
		trimMemory: func() {
			select {
			case trimmedCh <- struct{}{}:
			default:
			}
		},
	})
	ctl.postDestroyTrimWait = 0
	defer ctl.Stop()

	ctl.EnsureInitialWindow()
	ctl.SetTargetURL("http://127.0.0.1:3789/#chat")

	// Hide then quickly reopen before grace expires: must reuse existing window and NOT destroy.
	ctl.OnHide()
	// Duplicate hide signal (e.g. WindowClosing followed by WindowHide) must be deduplicated.
	ctl.OnHide()
	ctl.OpenOrShow()
	select {
	case <-destroyedCh:
		t.Fatal("expected quick hide+reopen to cancel pending destroy")
	case <-time.After(160 * time.Millisecond):
	}
	if !ctl.HasWindow() {
		t.Fatal("expected window still alive after quick reopen")
	}
	mu.Lock()
	if showCount != 1 {
		mu.Unlock()
		t.Fatalf("expected showWindow called once for quick reopen, got %d", showCount)
	}
	if len(jsCalls) != 1 {
		mu.Unlock()
		t.Fatalf("expected duplicate hide signals to emit shell-hidden once, got %d", len(jsCalls))
	}
	mu.Unlock()

	// Hide and let grace window elapse: must notify JS, destroy window, and trim memory.
	ctl.OnHide()
	select {
	case <-destroyedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window destroy after grace")
	}
	select {
	case <-trimmedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for trimMemory after destroy")
	}
	if ctl.HasWindow() || !ctl.IsParked() {
		t.Fatal("expected HasWindow()==false and IsParked()==true after destroy")
	}

	// Reopening from tray recreates the window at the latest target URL.
	ctl.OpenOrShow()
	if !ctl.HasWindow() {
		t.Fatal("expected window recreated on OpenOrShow")
	}
	mu.Lock()
	if len(createdURLs) != 2 || createdURLs[1] != "http://127.0.0.1:3789/#chat" {
		mu.Unlock()
		t.Fatalf("expected second createWindow with latest target URL, got %v", createdURLs)
	}
	mu.Unlock()
}

func TestWebviewParkControllerZeroDelayImmediateDestroyAndMultiRoundCycles(t *testing.T) {
	var creates atomic.Int32
	var destroys atomic.Int32
	destroyedCh := make(chan struct{}, 16)

	var ctl *webviewParkController
	ctl = newWebviewParkController(false, 0, true, webviewParkOps{
		createWindow: func(string) {
			creates.Add(1)
			// Simulate synchronous OS WindowShow callback inside createWindow: must not deadlock.
			ctl.OnShow()
		},
		destroyWindow: func() {
			destroys.Add(1)
			// Simulate synchronous OS WindowHide callback inside destroyWindow: must not deadlock.
			ctl.OnHide()
			destroyedCh <- struct{}{}
		},
		trimMemory: func() {},
	})
	ctl.postDestroyTrimWait = 0
	defer ctl.Stop()

	ctl.EnsureInitialWindow()
	const rounds = 5
	for i := 0; i < rounds; i++ {
		ctl.SetTargetURL(fmt.Sprintf("http://127.0.0.1:3789/#round-%d", i))
		ctl.OnHide()
		select {
		case <-destroyedCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("round %d: timed out waiting for immediate destroy", i)
		}
		if ctl.HasWindow() {
			t.Fatalf("round %d: expected window destroyed", i)
		}
		ctl.OpenOrShow()
		if !ctl.HasWindow() {
			t.Fatalf("round %d: expected window recreated", i)
		}
	}
	if got := creates.Load(); got != rounds+1 {
		t.Fatalf("createWindow count = %d, want %d", got, rounds+1)
	}
	if got := destroys.Load(); got != rounds {
		t.Fatalf("destroyWindow count = %d, want %d", got, rounds)
	}
}

func TestWebviewParkControllerConcurrentRaceSafety(t *testing.T) {
	var inFlight atomic.Int32
	var overlapDetected atomic.Bool

	ctl := newWebviewParkController(true, 5*time.Millisecond, true, webviewParkOps{
		createWindow: func(string) {
			if inFlight.Add(1) > 1 {
				overlapDetected.Store(true)
			}
			runtime.Gosched()
			inFlight.Add(-1)
		},
		showWindow: func() {
			if inFlight.Add(1) > 1 {
				overlapDetected.Store(true)
			}
			runtime.Gosched()
			inFlight.Add(-1)
		},
		destroyWindow: func() {
			if inFlight.Add(1) > 1 {
				overlapDetected.Store(true)
			}
			runtime.Gosched()
			inFlight.Add(-1)
		},
		setURL:     func(string) {},
		execJS:     func(string) {},
		trimMemory: func() {},
	})
	ctl.postDestroyTrimWait = 0
	defer ctl.Stop()

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				switch (id + i) % 4 {
				case 0:
					ctl.OpenOrShow()
				case 1:
					ctl.OnHide()
				case 2:
					ctl.SetTargetURL(fmt.Sprintf("http://127.0.0.1:3789/#%d-%d", id, i))
				case 3:
					ctl.OnShow()
				}
			}
		}(g)
	}
	wg.Wait()
	if overlapDetected.Load() {
		t.Fatal("detected concurrent overlap between window create/show/destroy operations")
	}
}

func TestDesktopHideParkPolicyParsing(t *testing.T) {
	cases := []struct {
		raw         string
		wantDelay   time.Duration
		wantEnabled bool
	}{
		{"", defaultDesktopHideParkDelay, true},
		{"0", 0, true},
		{"3", 3 * time.Second, true},
		{"30", 30 * time.Second, true},
		{"-1", 0, false},
		{"off", 0, false},
		{"false", 0, false},
		{"disabled", 0, false},
		{"invalid", defaultDesktopHideParkDelay, true},
	}
	for _, tc := range cases {
		delay, enabled := desktopHideParkPolicy(func(string) string { return tc.raw })
		if delay != tc.wantDelay || enabled != tc.wantEnabled {
			t.Fatalf("desktopHideParkPolicy(%q) = (%v, %v), want (%v, %v)", tc.raw, delay, enabled, tc.wantDelay, tc.wantEnabled)
		}
	}
}
