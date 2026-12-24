package main

import (
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultDesktopHideParkDelay = 15 * time.Second
	defaultDesktopSetupURL      = "/desktop-setup"
	defaultPostDestroyTrimDelay = 2 * time.Second
	shellHiddenEventJS          = "window.dispatchEvent(new Event('pebble:shell-hidden'));"
)

// desktopHideParkPolicy parses PEBBLE_DESKTOP_HIDE_PARK_SEC.
//   - empty / invalid: default 15s grace window, enabled
//   - "0": 0s grace window (immediate destroy on hide), enabled
//   - positive integer N: N seconds grace window, enabled
//   - negative integer or "off"/"false"/"disabled"/"none": disabled
func desktopHideParkPolicy(getenv func(string) string) (time.Duration, bool) {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv("PEBBLE_DESKTOP_HIDE_PARK_SEC"))
	if raw == "" {
		return defaultDesktopHideParkDelay, true
	}
	switch strings.ToLower(raw) {
	case "off", "false", "disabled", "disable", "none":
		return 0, false
	}
	sec, err := strconv.Atoi(raw)
	if err != nil {
		return defaultDesktopHideParkDelay, true
	}
	if sec < 0 {
		return 0, false
	}
	if sec == 0 {
		return 0, true
	}
	return time.Duration(sec) * time.Second, true
}

type webviewParkOps struct {
	createWindow  func(url string)
	showWindow    func()
	setURL        func(url string)
	execJS        func(js string)
	destroyWindow func()
	trimMemory    func()
}

// webviewParkController manages lazy creation and full destruction of the Wails
// WebView window (WebView2 on Windows, WebKitGTK on Linux, WKWebView on macOS)
// so background tray residence and --start-hidden launch keep zero WebView
// child processes alive while the embedded Go host daemon keeps running.
//
// Lock order: opMu -> mu (never mu -> opMu). Callbacks that invoke Wails
// InvokeSync (createWindow, showWindow, destroyWindow) run under opMu with mu
// unlocked so OS window lifecycle hooks (OnShow / OnHide) never deadlock.
type webviewParkController struct {
	opMu                sync.Mutex
	mu                  sync.Mutex
	delay               time.Duration
	postDestroyTrimWait time.Duration
	ops                 webviewParkOps
	targetURL           string
	startHidden         bool
	windowCreated       bool
	visible             bool
	parkTimer           *time.Timer
	followUpTrimTimer   *time.Timer
	parkSeq             uint64
	parkEnabled         bool
	stopped             bool
}

func defaultTrimDesktopMemory() {
	runtime.GC()
	debug.FreeOSMemory()
	trimProcessTreeWorkingSet()
}

func newWebviewParkController(startHidden bool, delay time.Duration, enabled bool, ops webviewParkOps) *webviewParkController {
	if ops.trimMemory == nil {
		ops.trimMemory = defaultTrimDesktopMemory
	}
	return &webviewParkController{
		delay:               delay,
		postDestroyTrimWait: defaultPostDestroyTrimDelay,
		ops:                 ops,
		targetURL:           defaultDesktopSetupURL,
		startHidden:         startHidden,
		windowCreated:       false,
		visible:             !startHidden,
		parkEnabled:         enabled,
	}
}

// EnsureInitialWindow creates the initial WebView window on normal startup, or
// skips window creation completely when launched with --start-hidden.
func (c *webviewParkController) EnsureInitialWindow() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	startHidden := c.startHidden
	trimFn := c.ops.trimMemory
	c.mu.Unlock()

	if startHidden {
		if trimFn != nil {
			go trimFn()
		}
		return
	}
	c.OpenOrShow()
}

// SetTargetURL records the canonical UI URL (from OnModeURL / OnReset). When
// no WebView window currently exists, navigation is deferred until OpenOrShow
// creates the window directly at the latest URL.
func (c *webviewParkController) SetTargetURL(u string) {
	u = strings.TrimSpace(u)
	if u == "" {
		u = defaultDesktopSetupURL
	}
	c.mu.Lock()
	c.targetURL = u
	created := c.windowCreated && !c.stopped
	setURL := c.ops.setURL
	c.mu.Unlock()
	if created && setURL != nil {
		setURL(u)
	}
}

func (c *webviewParkController) TargetURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.targetURL
}

// OnHide is called when the desktop window is closed/hidden to the system tray.
// It notifies the frontend to drop transient state and schedules full WebView
// destruction after the configured grace period.
func (c *webviewParkController) OnHide() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	wasVisible := c.visible
	c.visible = false
	created := c.windowCreated
	enabled := c.parkEnabled
	delay := c.delay
	execJS := c.ops.execJS
	trimMem := c.ops.trimMemory

	// Deduplicate back-to-back hide signals (e.g. WindowClosing calling Hide()
	// which also emits WindowHide) while a destroy timer is already armed.
	if created && !wasVisible && (c.parkTimer != nil || !enabled) {
		c.mu.Unlock()
		return
	}
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	c.parkSeq++
	seq := c.parkSeq
	if created && enabled {
		c.parkTimer = time.AfterFunc(delay, func() { c.destroyIfStillHidden(seq) })
	}
	c.mu.Unlock()

	if created && execJS != nil {
		execJS(shellHiddenEventJS)
	}
	if !created && trimMem != nil {
		go trimMem()
	}
}

// NotifySoftHidden informs a minimized window's frontend to pause background
// animations/streams without destroying the taskbar window.
func (c *webviewParkController) NotifySoftHidden() {
	c.mu.Lock()
	created := c.windowCreated && !c.stopped
	execJS := c.ops.execJS
	c.mu.Unlock()
	if created && execJS != nil {
		execJS(shellHiddenEventJS)
	}
}

// OnShow is called by OS window-shown / unminimized events on an existing
// window to cancel any pending idle destruction.
func (c *webviewParkController) OnShow() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.visible = true
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	if c.followUpTrimTimer != nil {
		c.followUpTrimTimer.Stop()
		c.followUpTrimTimer = nil
	}
	c.parkSeq++
	c.mu.Unlock()
}

// OpenOrShow reveals the desktop UI: if the WebView window was never created
// (--start-hidden) or was destroyed while parked in the tray, it creates a
// fresh window at the latest target URL; otherwise it shows/focuses the live
// window and cancels any pending destroy timer.
func (c *webviewParkController) OpenOrShow() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.visible = true
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	if c.followUpTrimTimer != nil {
		c.followUpTrimTimer.Stop()
		c.followUpTrimTimer = nil
	}
	c.parkSeq++
	c.mu.Unlock()

	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	if !c.windowCreated {
		c.windowCreated = true
		target := c.targetURL
		createFn := c.ops.createWindow
		c.mu.Unlock()
		if createFn != nil {
			createFn(target)
		}
		return
	}
	showFn := c.ops.showWindow
	c.mu.Unlock()
	if showFn != nil {
		showFn()
	}
}

func (c *webviewParkController) destroyIfStillHidden(seq uint64) {
	c.opMu.Lock()
	c.mu.Lock()
	if c.stopped || c.visible || c.parkSeq != seq || !c.windowCreated || !c.parkEnabled {
		c.mu.Unlock()
		c.opMu.Unlock()
		return
	}
	c.parkTimer = nil
	c.windowCreated = false
	destroyFn := c.ops.destroyWindow
	trimFn := c.ops.trimMemory
	followUpWait := c.postDestroyTrimWait
	c.mu.Unlock()

	if destroyFn != nil {
		destroyFn()
	}
	c.opMu.Unlock()

	if trimFn != nil {
		go trimFn()
		if followUpWait > 0 {
			c.mu.Lock()
			if !c.stopped && !c.visible && !c.windowCreated && c.parkSeq == seq {
				if c.followUpTrimTimer != nil {
					c.followUpTrimTimer.Stop()
				}
				c.followUpTrimTimer = time.AfterFunc(followUpWait, func() {
					c.mu.Lock()
					stillParked := !c.stopped && !c.visible && !c.windowCreated && c.parkSeq == seq
					c.followUpTrimTimer = nil
					c.mu.Unlock()
					if stillParked {
						trimFn()
					}
				})
			}
			c.mu.Unlock()
		}
	}
}

func (c *webviewParkController) HasWindow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.windowCreated
}

func (c *webviewParkController) IsParked() bool {
	return !c.HasWindow()
}

func (c *webviewParkController) Stop() {
	c.mu.Lock()
	c.stopped = true
	if c.parkTimer != nil {
		c.parkTimer.Stop()
		c.parkTimer = nil
	}
	if c.followUpTrimTimer != nil {
		c.followUpTrimTimer.Stop()
		c.followUpTrimTimer = nil
	}
	c.parkSeq++
	c.mu.Unlock()
}
