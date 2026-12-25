//go:build linux || darwin

package main

import (
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestFallbackSingleInstanceLockAndParkedWake(t *testing.T) {
	dir := t.TempDir()
	createdCh := make(chan string, 4)
	destroyedCh := make(chan struct{}, 4)

	d := newDesktop(dir)
	d.appReady = make(chan struct{})
	close(d.appReady)
	d.park = newWebviewParkController(false, 0, true, webviewParkOps{
		createWindow: func(u string) { createdCh <- u },
		destroyWindow: func() {
			destroyedCh <- struct{}{}
		},
		trimMemory: func() {},
	})
	d.park.postDestroyTrimWait = 0
	defer d.park.Stop()

	d.park.EnsureInitialWindow()
	select {
	case <-createdCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial window")
	}

	d.park.SetTargetURL("http://127.0.0.1:3789/#chat")
	d.park.OnHide()
	select {
	case <-destroyedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window destroy")
	}
	tbFailIf(t, !d.park.IsParked(), "expected window parked")

	primary, already, err := acquireFallbackSingleInstance(dir, []string{"pebble"}, false, d.handleSecondInstance)
	tbMustf(t, err, "acquire primary fallback guard: %v")
	tbFailIf(t, already || primary == nil, "expected primary guard acquired")
	defer primary.Close()

	// Hidden secondary launch must be blocked without popping up the parked window.
	secHidden, alreadyHidden, err := acquireFallbackSingleInstance(dir, []string{"pebble", "--start-hidden"}, true, nil)
	tbMustf(t, err, "hidden secondary guard error: %v")
	tbFailIf(t, !alreadyHidden || secHidden != nil, "expected hidden secondary to detect alreadyRunning")
	select {
	case u := <-createdCh:
		t.Fatalf("hidden secondary launch unexpectedly recreated window at %q", u)
	case <-time.After(150 * time.Millisecond):
	}
	tbFailIf(t, !d.park.IsParked(), "expected window still parked after hidden secondary launch")

	// Normal secondary launch must wake primary and recreate parked window at latest URL.
	sec, already2, err := acquireFallbackSingleInstance(dir, []string{"pebble"}, false, nil)
	tbMustf(t, err, "secondary guard error: %v")
	tbFailIf(t, !already2 || sec != nil, "expected secondary to detect alreadyRunning")

	select {
	case url := <-createdCh:
		tbFailIf(t, url != "http://127.0.0.1:3789/#chat", "expected woken window at latest URL, got %q", url)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fallback single-instance wake to recreate parked window")
	}
	tbFailIf(t, d.park.IsParked(), "expected window recreated after fallback wake")

	// After primary closes, a new primary can cleanly acquire the lock.
	primary.Close()
	nextPrimary, already3, err := acquireFallbackSingleInstance(dir, []string{"pebble"}, false, func(application.SecondInstanceData) {})
	tbMustf(t, err, "reacquire fallback guard: %v")
	tbFailIf(t, already3 || nextPrimary == nil, "expected lock re-acquisition after primary close")
	nextPrimary.Close()
}
