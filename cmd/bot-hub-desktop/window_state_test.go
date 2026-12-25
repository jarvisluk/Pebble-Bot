package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestDesktopWindowStateDefaultWhenMissing(t *testing.T) {
	dir := t.TempDir()
	store := newDesktopWindowStateStore(dir)
	opts := desktopWindowOptions(true)
	screens := []*application.Screen{
		{ID: "primary", IsPrimary: true, WorkArea: application.Rect{X: 0, Y: 0, Width: 1920, Height: 1040}},
	}
	restoreMax := store.ApplyToOptions(&opts, screens)
	if restoreMax {
		t.Fatal("expected restoreMaximised=false when no saved state exists")
	}
	if opts.Width != desktopWindowDefaultWidth || opts.Height != desktopWindowDefaultHeight {
		t.Fatalf("expected default size %dx%d, got %dx%d", desktopWindowDefaultWidth, desktopWindowDefaultHeight, opts.Width, opts.Height)
	}
	if opts.InitialPosition != application.WindowCentered {
		t.Fatalf("expected WindowCentered when no saved state exists, got %v", opts.InitialPosition)
	}
}

func TestDesktopWindowStatePersistsAcrossParkCyclesAndRestart(t *testing.T) {
	dir := t.TempDir()
	store := newDesktopWindowStateStore(dir)
	store.saveWait = 0
	defer store.Stop()

	primary := &application.Screen{
		ID:        "disp-1",
		IsPrimary: true,
		WorkArea:  application.Rect{X: 0, Y: 40, Width: 1920, Height: 1040},
	}

	// Simulate user resizing & moving window, then closing to tray (flushNow=true).
	changed := store.Capture(windowGeometrySnapshot{
		X:        240,
		Y:        150,
		Width:    1420,
		Height:   880,
		ScreenID: "disp-1",
	}, true)
	if !changed {
		t.Fatal("expected Capture to record normal geometry")
	}

	// Same-process tray park -> destroy -> reopen restores exact geometry relative to WorkArea.
	opts := desktopWindowOptions(false)
	restoreMax := store.ApplyToOptions(&opts, []*application.Screen{primary})
	if restoreMax {
		t.Fatal("expected restoreMaximised=false")
	}
	if opts.Width != 1420 || opts.Height != 880 {
		t.Fatalf("expected 1420x880, got %dx%d", opts.Width, opts.Height)
	}
	if opts.InitialPosition != application.WindowXY || opts.Screen != primary {
		t.Fatalf("expected WindowXY on primary screen, got pos=%v screen=%v", opts.InitialPosition, opts.Screen)
	}
	if opts.X != 240 || opts.Y != 110 { // Y relative to WorkArea.Y=40
		t.Fatalf("expected WorkArea-relative (240, 110), got (%d, %d)", opts.X, opts.Y)
	}

	// Simulated full app restart: fresh store reading window-state.json from disk.
	restarted := newDesktopWindowStateStore(dir)
	defer restarted.Stop()
	opts2 := desktopWindowOptions(true)
	if restarted.ApplyToOptions(&opts2, []*application.Screen{primary}) {
		t.Fatal("expected restoreMaximised=false after restart")
	}
	if opts2.Width != 1420 || opts2.Height != 880 || opts2.X != 240 || opts2.Y != 110 {
		t.Fatalf("restart did not restore exact bounds: %dx%d @ (%d,%d)", opts2.Width, opts2.Height, opts2.X, opts2.Y)
	}
}

func TestDesktopWindowStatePreservesNormalBoundsWhenMaximisedAndIgnoresMinimisedFullscreen(t *testing.T) {
	dir := t.TempDir()
	store := newDesktopWindowStateStore(dir)
	store.saveWait = 0
	defer store.Stop()

	primary := &application.Screen{
		ID:        "primary",
		IsPrimary: true,
		WorkArea:  application.Rect{X: 0, Y: 0, Width: 2560, Height: 1400},
	}

	// 1. User positions normal window.
	store.Capture(windowGeometrySnapshot{X: 160, Y: 90, Width: 1280, Height: 820, ScreenID: "primary"}, true)
	// 2. User maximises window (OS reports full work area).
	store.Capture(windowGeometrySnapshot{X: 0, Y: 0, Width: 2560, Height: 1400, Maximised: true, ScreenID: "primary"}, true)
	// 3. Minimised iconic Windows bounds (-32000,-32000) and Fullscreen must be ignored.
	store.Capture(windowGeometrySnapshot{X: -32000, Y: -32000, Width: 160, Height: 28, Minimised: true}, true)
	store.Capture(windowGeometrySnapshot{X: 0, Y: 0, Width: 2560, Height: 1440, Fullscreen: true}, true)

	reloaded := newDesktopWindowStateStore(dir)
	defer reloaded.Stop()
	opts := desktopWindowOptions(true)
	restoreMax := reloaded.ApplyToOptions(&opts, []*application.Screen{primary})
	if !restoreMax {
		t.Fatal("expected restoreMaximised=true")
	}
	if opts.StartState != application.WindowStateNormal {
		t.Fatalf("expected StartState=WindowStateNormal (maximised applied after Show), got %v", opts.StartState)
	}
	if opts.Width != 1280 || opts.Height != 820 || opts.X != 160 || opts.Y != 90 {
		t.Fatalf("expected preserved normal bounds 1280x820 @ (160,90), got %dx%d @ (%d,%d)", opts.Width, opts.Height, opts.X, opts.Y)
	}
}

func TestDesktopWindowStateMultiMonitorAndUnpluggedFallback(t *testing.T) {
	dir := t.TempDir()
	store := newDesktopWindowStateStore(dir)
	store.saveWait = 0
	defer store.Stop()

	primary := &application.Screen{
		ID:        "disp-main",
		IsPrimary: true,
		WorkArea:  application.Rect{X: 0, Y: 0, Width: 1600, Height: 900},
	}
	secondary := &application.Screen{
		ID:        "disp-ext",
		IsPrimary: false,
		WorkArea:  application.Rect{X: 1600, Y: 0, Width: 2560, Height: 1400},
	}

	// Saved on secondary monitor.
	store.Capture(windowGeometrySnapshot{X: 1850, Y: 120, Width: 1800, Height: 1050, ScreenID: "disp-ext"}, true)

	// Reopen while secondary monitor is connected: stays on secondary with WorkArea-relative coords.
	optsConnected := desktopWindowOptions(true)
	store.ApplyToOptions(&optsConnected, []*application.Screen{primary, secondary})
	if optsConnected.Screen != secondary {
		t.Fatalf("expected secondary screen, got %v", optsConnected.Screen)
	}
	if optsConnected.InitialPosition != application.WindowXY || optsConnected.X != 250 || optsConnected.Y != 120 {
		t.Fatalf("expected secondary-relative (250,120), got pos=%v (%d,%d)", optsConnected.InitialPosition, optsConnected.X, optsConnected.Y)
	}
	if optsConnected.Width != 1800 || optsConnected.Height != 1050 {
		t.Fatalf("expected 1800x1050, got %dx%d", optsConnected.Width, optsConnected.Height)
	}

	// Reopen after secondary monitor is unplugged: falls back to primary, centered, clamped to 1600x900.
	optsUnplugged := desktopWindowOptions(true)
	store.ApplyToOptions(&optsUnplugged, []*application.Screen{primary})
	if optsUnplugged.Screen != primary {
		t.Fatalf("expected fallback to primary screen, got %v", optsUnplugged.Screen)
	}
	if optsUnplugged.InitialPosition != application.WindowCentered {
		t.Fatalf("expected WindowCentered after unplug, got %v", optsUnplugged.InitialPosition)
	}
	if optsUnplugged.Width != 1600 || optsUnplugged.Height != 900 {
		t.Fatalf("expected clamped 1600x900 on primary, got %dx%d", optsUnplugged.Width, optsUnplugged.Height)
	}

	// Partially off-edge window on primary monitor clamps inside WorkArea.
	store.Capture(windowGeometrySnapshot{X: 1200, Y: 500, Width: 1000, Height: 700, ScreenID: "disp-main"}, true)
	optsEdge := desktopWindowOptions(true)
	store.ApplyToOptions(&optsEdge, []*application.Screen{primary})
	if optsEdge.InitialPosition != application.WindowXY || optsEdge.X != 600 || optsEdge.Y != 200 {
		t.Fatalf("expected edge-clamped (600,200), got pos=%v (%d,%d)", optsEdge.InitialPosition, optsEdge.X, optsEdge.Y)
	}
}

func TestDesktopWindowStateCorruptFileFallsBackCleanly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, desktopWindowStateFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newDesktopWindowStateStore(dir)
	defer store.Stop()
	opts := desktopWindowOptions(false)
	store.ApplyToOptions(&opts, nil)
	if opts.Width != desktopWindowDefaultWidth || opts.Height != desktopWindowDefaultHeight {
		t.Fatalf("expected defaults on corrupt state file, got %dx%d", opts.Width, opts.Height)
	}
}

func TestDesktopWindowStateConcurrentRaceSafety(t *testing.T) {
	dir := t.TempDir()
	store := newDesktopWindowStateStore(dir)
	store.saveWait = 10 * time.Millisecond
	defer store.Stop()

	primary := &application.Screen{
		ID:        "primary",
		IsPrimary: true,
		WorkArea:  application.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				switch (id + i) % 3 {
				case 0:
					store.Capture(windowGeometrySnapshot{
						X: 100 + i*2, Y: 80 + i, Width: 1000 + i*4, Height: 700 + i*2, ScreenID: "primary",
					}, i%5 == 0)
				case 1:
					opts := desktopWindowOptions(true)
					store.ApplyToOptions(&opts, []*application.Screen{primary})
				case 2:
					store.Flush()
				}
			}
		}(g)
	}
	wg.Wait()
	store.Flush()
	if _, ok := store.State(); !ok {
		t.Fatal("expected saved state after concurrent captures")
	}
}
