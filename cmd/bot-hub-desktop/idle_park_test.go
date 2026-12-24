package main

import (
	"sync"
	"testing"
	"time"
)

func TestWebviewParkControllerStartHiddenDefersNavigationUntilShow(t *testing.T) {
	var mu sync.Mutex
	var urls []string
	var trims int

	ctl := newWebviewParkController(true, 25*time.Millisecond, webviewParkOps{
		setURL:     func(u string) { mu.Lock(); urls = append(urls, u); mu.Unlock() },
		trimMemory: func() { mu.Lock(); trims++; mu.Unlock() },
	})
	defer ctl.Stop()

	if got := ctl.initialURL(); got != parkedBlankURL {
		t.Fatalf("initialURL when startHidden = %q, want %q", got, parkedBlankURL)
	}
	if !ctl.IsParked() {
		t.Fatal("expected controller to start parked when startHidden=true")
	}

	// Setting mode URL while still parked must not wake the hidden WebView.
	ctl.SetTargetURL("http://127.0.0.1:3789/")
	mu.Lock()
	if len(urls) != 0 {
		mu.Unlock()
		t.Fatalf("expected deferred navigation while parked, got %v", urls)
	}
	mu.Unlock()

	// Reopening the window immediately restores the recorded target URL.
	ctl.OnShow()
	if ctl.IsParked() {
		t.Fatal("expected controller unparked after OnShow")
	}
	mu.Lock()
	if len(urls) != 1 || urls[0] != "http://127.0.0.1:3789/" {
		mu.Unlock()
		t.Fatalf("expected restore URL on OnShow, got %v", urls)
	}
	mu.Unlock()
}

func TestWebviewParkControllerHideParksAfterGraceAndCancelsOnQuickReopen(t *testing.T) {
	var mu sync.Mutex
	var urls []string
	var jsCalls []string
	parkedCh := make(chan struct{}, 2)
	trimmedCh := make(chan struct{}, 2)

	ctl := newWebviewParkController(false, 40*time.Millisecond, webviewParkOps{
		setURL: func(u string) {
			mu.Lock()
			urls = append(urls, u)
			mu.Unlock()
			if u == parkedBlankURL {
				select {
				case parkedCh <- struct{}{}:
				default:
				}
			}
		},
		execJS: func(js string) {
			mu.Lock()
			jsCalls = append(jsCalls, js)
			mu.Unlock()
		},
		trimMemory: func() {
			select {
			case trimmedCh <- struct{}{}:
			default:
			}
		},
	})
	defer ctl.Stop()

	ctl.SetTargetURL("http://127.0.0.1:3789/#chat")

	// Hide then quickly reopen before grace expires: must NOT park.
	ctl.OnHide()
	ctl.OnShow()
	select {
	case <-parkedCh:
		t.Fatal("expected quick hide+show to cancel pending park")
	case <-time.After(80 * time.Millisecond):
	}
	if ctl.IsParked() {
		t.Fatal("expected quick hide+show to cancel pending park")
	}

	// Hide and let grace window elapse: must notify JS, park to about:blank, and trim memory.
	ctl.OnHide()
	select {
	case <-parkedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle park to about:blank")
	}
	select {
	case <-trimmedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for trimMemory after park")
	}
	if !ctl.IsParked() {
		t.Fatal("expected IsParked() == true after grace elapsed")
	}
	mu.Lock()
	if len(jsCalls) < 2 {
		mu.Unlock()
		t.Fatalf("expected shell-hidden JS notifications on hide, got %d", len(jsCalls))
	}
	mu.Unlock()

	// Show restores target URL.
	ctl.OnShow()
	mu.Lock()
	last := urls[len(urls)-1]
	mu.Unlock()
	if last != "http://127.0.0.1:3789/#chat" {
		t.Fatalf("expected restored target URL, got %q", last)
	}
}

func TestDesktopHideParkDelayParsing(t *testing.T) {
	if got := desktopHideParkDelay(func(string) string { return "" }); got != defaultDesktopHideParkDelay {
		t.Fatalf("default delay = %v, want %v", got, defaultDesktopHideParkDelay)
	}
	if got := desktopHideParkDelay(func(string) string { return "0" }); got != 0 {
		t.Fatalf("zero delay = %v, want 0", got)
	}
	if got := desktopHideParkDelay(func(string) string { return "30" }); got != 30*time.Second {
		t.Fatalf("30s delay = %v, want 30s", got)
	}
}
