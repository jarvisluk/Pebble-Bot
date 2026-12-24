package main

import (
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultDesktopHideParkDelay = 15 * time.Second
	parkedBlankURL              = "about:blank"
	defaultDesktopSetupURL      = "/desktop-setup"
)

func desktopHideParkDelay(getenv func(string) string) time.Duration {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv("PEBBLE_DESKTOP_HIDE_PARK_SEC"))
	if raw == "" {
		return defaultDesktopHideParkDelay
	}
	sec, err := strconv.Atoi(raw)
	if err != nil {
		return defaultDesktopHideParkDelay
	}
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

type webviewParkOps struct {
	setURL     func(string)
	execJS     func(string)
	trimMemory func()
}

// webviewParkController reduces idle background memory for the Wails desktop
// shell (WebView2 on Windows, WebKitGTK on Linux, WKWebView on macOS) when the
// window is hidden to the system tray or launched with --start-hidden.
//
// While hidden past a short grace window, the WebView navigates to about:blank
// to release the React DOM, V8/JSC heap, decoded images, and GPU compositor
// surfaces while the embedded Go host daemon continues running untouched. On
// reopen, the target URL is restored immediately over loopback.
type webviewParkController struct {
	mu          sync.Mutex
	delay       time.Duration
	ops         webviewParkOps
	targetURL   string
	visible     bool
	parked      bool
	parkTimer   *time.Timer
	parkSeq     uint64
	parkEnabled bool
}

func newWebviewParkController(startHidden bool, delay time.Duration, ops webviewParkOps) *webviewParkController {
	if ops.trimMemory == nil {
		ops.trimMemory = func() {
			debug.FreeOSMemory()
			trimProcessTreeWorkingSet()
		}
	}
	return &webviewParkController{
		delay:       delay,
		ops:         ops,
		targetURL:   defaultDesktopSetupURL,
		visible:     !startHidden,
		parked:      startHidden && delay > 0,
		parkEnabled: delay > 0,
	}
}

func (c *webviewParkController) initialURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.parked {
		return parkedBlankURL
	}
	return c.targetURL
}

// SetTargetURL records the canonical UI URL (from OnModeURL / OnReset). When
// the window is currently parked in the tray, navigation is deferred until the
// user reopens the window so hidden startup incurs zero renderer overhead.
func (c *webviewParkController) SetTargetURL(u string) {
	u = strings.TrimSpace(u)
	if u == "" {
		u = defaultDesktopSetupURL
	}
	c.mu.Lock()
	c.targetURL = u
	parked := c.parked
	setURL := c.ops.setURL
	c.mu.Unlock()
	if !parked && setURL != nil {
		setURL(u)
	}
}

// OnHide is called when the desktop window is hidden to the tray or minimized.
func (c *webviewParkController) OnHide() {
	c.mu.Lock()
	c.visible = false
	alreadyParked := c.parked
	enabled := c.parkEnabled
	delay := c.delay
	execJS := c.ops.execJS
	trimMem := c.ops.trimMemory
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	c.parkSeq++
	seq := c.parkSeq
	if enabled && !alreadyParked {
		c.parkTimer = time.AfterFunc(delay, func() { c.parkIfStillHidden(seq) })
	}
	c.mu.Unlock()

	if !alreadyParked && execJS != nil {
		execJS("window.dispatchEvent(new Event('pebble:shell-hidden'));")
	}
	if alreadyParked && trimMem != nil {
		go trimMem()
	}
}

// OnShow is called when the desktop window is shown or restored from the tray.
func (c *webviewParkController) OnShow() {
	c.mu.Lock()
	c.visible = true
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	c.parkSeq++
	wasParked := c.parked
	c.parked = false
	target := c.targetURL
	setURL := c.ops.setURL
	c.mu.Unlock()

	if wasParked && setURL != nil {
		setURL(target)
	}
}

func (c *webviewParkController) parkIfStillHidden(seq uint64) {
	c.mu.Lock()
	if c.visible || c.parkSeq != seq || c.parked || !c.parkEnabled {
		c.mu.Unlock()
		return
	}
	c.parkTimer = nil
	c.parked = true
	setURL := c.ops.setURL
	trimMem := c.ops.trimMemory
	c.mu.Unlock()

	if setURL != nil {
		setURL(parkedBlankURL)
	}
	if trimMem != nil {
		go trimMem()
	}
}

func (c *webviewParkController) IsParked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parked
}

func (c *webviewParkController) Stop() {
	c.mu.Lock()
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	c.parkSeq++
	c.mu.Unlock()
}
