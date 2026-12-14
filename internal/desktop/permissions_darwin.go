//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework CoreFoundation -framework IOKit
#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreFoundation/CoreFoundation.h>
#import <IOKit/hidsystem/IOHIDLib.h>

static int bhScreenRecordingGranted(void) {
	return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static int bhRequestScreenRecording(void) {
	return CGRequestScreenCaptureAccess() ? 1 : 0;
}

static int bhAccessibilityGranted(void) {
	return AXIsProcessTrusted() ? 1 : 0;
}

static int bhRequestAccessibility(void) {
	const void *keys[] = { kAXTrustedCheckOptionPrompt };
	const void *vals[] = { kCFBooleanTrue };
	CFDictionaryRef opts = CFDictionaryCreate(
		kCFAllocatorDefault,
		keys,
		vals,
		1,
		&kCFTypeDictionaryKeyCallBacks,
		&kCFTypeDictionaryValueCallBacks
	);
	Boolean ok = AXIsProcessTrustedWithOptions(opts);
	if (opts != NULL) {
		CFRelease(opts);
	}
	return ok ? 1 : 0;
}

// Returns: 1 = granted, 0 = denied, -1 = not_determined/unknown
static int bhInputMonitoringStatus(void) {
	IOHIDAccessType t = IOHIDCheckAccess(kIOHIDRequestTypeListenEvent);
	if (t == kIOHIDAccessTypeGranted) return 1;
	if (t == kIOHIDAccessTypeDenied) return 0;
	return -1;
}

static int bhRequestInputMonitoring(void) {
	return IOHIDRequestAccess(kIOHIDRequestTypeListenEvent) ? 1 : 0;
}

// Returns: 0 = noErr (granted), -1743 = errAEEventNotPermitted (denied), -1744 = errAEEventWouldRequireUserConsent (not_determined), other = error
static int bhAutomationSystemEventsStatus(int askIfNeeded) {
	const char *bundleId = "com.apple.systemevents";
	AEAddressDesc target;
	OSStatus err = AECreateDesc(typeApplicationBundleID, bundleId, strlen(bundleId), &target);
	if (err != noErr) {
		return (int)err;
	}
	OSStatus st = AEDeterminePermissionToAutomateTarget(&target, typeWildCard, typeWildCard, askIfNeeded ? true : false);
	AEDisposeDesc(&target);
	return (int)st;
}
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	macPrivacyRoot          = "x-apple.systempreferences:com.apple.preference.security?Privacy"
	macPrivacyScreenCapture = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
	macPrivacyAccessibility = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	macPrivacyListenEvent   = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
	macPrivacyAutomation    = "x-apple.systempreferences:com.apple.preference.security?Privacy_Automation"
	macPrivacyAllFiles      = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"

	defaultMacAppBundleID = "local.pebble.desktop"
	macPermProbeCacheTTL  = 450 * time.Millisecond
)

type macPermProbePayload struct {
	ScreenRecording bool `json:"screenRecording"`
	Accessibility   bool `json:"accessibility"`
	Automation      int  `json:"automation"`
}

type macAppBundleInfo struct {
	BundlePath   string
	BundleID     string
	Translocated bool
}

var (
	reCFBundleIDPlist = regexp.MustCompile(`(?s)<key>\s*CFBundleIdentifier\s*</key>\s*<string>\s*([A-Za-z0-9._-]+)\s*</string>`)
	reSafeBundleID    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

	macPermProbeCache struct {
		mu      sync.Mutex
		checked time.Time
		payload macPermProbePayload
		valid   bool
	}

	macPermPromptState struct {
		mu     sync.Mutex
		counts map[string]int
	}
)

func invalidatePermissionProbeCache() {
	macPermProbeCache.mu.Lock()
	macPermProbeCache.checked = time.Time{}
	macPermProbeCache.valid = false
	macPermProbeCache.mu.Unlock()
}

func recordSessionPrompt(id string) int {
	macPermPromptState.mu.Lock()
	defer macPermPromptState.mu.Unlock()
	if macPermPromptState.counts == nil {
		macPermPromptState.counts = make(map[string]int)
	}
	macPermPromptState.counts[id]++
	return macPermPromptState.counts[id]
}

func clearSessionPrompt(id string) {
	macPermPromptState.mu.Lock()
	defer macPermPromptState.mu.Unlock()
	if macPermPromptState.counts == nil {
		return
	}
	if id == "all" {
		clear(macPermPromptState.counts)
		return
	}
	delete(macPermPromptState.counts, id)
}

func sessionPromptCount(id string) int {
	macPermPromptState.mu.Lock()
	defer macPermPromptState.mu.Unlock()
	if macPermPromptState.counts == nil {
		return 0
	}
	return macPermPromptState.counts[id]
}

func parseBundleIDFromInfoPlist(raw []byte) string {
	m := reCFBundleIDPlist.FindSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	id := strings.TrimSpace(string(m[1]))
	if !reSafeBundleID.MatchString(id) {
		return ""
	}
	return id
}

func isTranslocatedOrReadOnlyVolumePath(p string) bool {
	if p == "" {
		return false
	}
	clean := filepath.Clean(p)
	return strings.HasPrefix(clean, "/Volumes/") || strings.Contains(clean, "/AppTranslocation/")
}

func detectMacAppBundleInfoFromPath(exePath string) macAppBundleInfo {
	if strings.TrimSpace(exePath) == "" {
		return macAppBundleInfo{}
	}
	clean := filepath.Clean(exePath)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		clean = filepath.Clean(resolved)
	}
	cur := clean
	for {
		if strings.HasSuffix(strings.ToLower(cur), ".app") {
			plistPath := filepath.Join(cur, "Contents", "Info.plist")
			var bundleID string
			if raw, err := os.ReadFile(plistPath); err == nil {
				bundleID = parseBundleIDFromInfoPlist(raw)
			}
			if bundleID == "" {
				bundleID = defaultMacAppBundleID
			}
			translocated := isTranslocatedOrReadOnlyVolumePath(cur) || isTranslocatedOrReadOnlyVolumePath(exePath)
			return macAppBundleInfo{
				BundlePath:   cur,
				BundleID:     bundleID,
				Translocated: translocated,
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "." || parent == "/" {
			break
		}
		cur = parent
	}
	return macAppBundleInfo{
		Translocated: isTranslocatedOrReadOnlyVolumePath(exePath),
	}
}

func detectCurrentMacAppBundleInfo() macAppBundleInfo {
	exe, err := os.Executable()
	if err != nil {
		return macAppBundleInfo{}
	}
	return detectMacAppBundleInfoFromPath(exe)
}

func checkAutomationSystemEventsCode(ctx context.Context) int {
	code := int(C.bhAutomationSystemEventsStatus(0))
	if code != -600 {
		return code
	}
	if ctx == nil {
		ctx = context.Background()
	}
	wctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	_ = exec.CommandContext(wctx, "/usr/bin/open", "-g", "-j", "-b", "com.apple.systemevents").Run()
	cancel()
	for i := 0; i < 4; i++ {
		time.Sleep(35 * time.Millisecond)
		code = int(C.bhAutomationSystemEventsStatus(0))
		if code != -600 {
			break
		}
	}
	return code
}

func runPlatformPermissionProbe(out io.Writer) int {
	payload := macPermProbePayload{
		ScreenRecording: C.bhScreenRecordingGranted() == 1,
		Accessibility:   C.bhAccessibilityGranted() == 1,
		Automation:      checkAutomationSystemEventsCode(context.Background()),
	}
	if err := json.NewEncoder(out).Encode(payload); err != nil {
		return 1
	}
	return 0
}

func parsePermissionProbeOutput(raw []byte) (macPermProbePayload, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return macPermProbePayload{}, false
	}
	if idx := bytes.LastIndexByte(trimmed, '{'); idx > 0 {
		trimmed = trimmed[idx:]
	}
	var payload macPermProbePayload
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return macPermProbePayload{}, false
	}
	return payload, true
}

func isGoTestBinary(exe string) bool {
	if flag.Lookup("test.v") != nil {
		return true
	}
	base := strings.ToLower(filepath.Base(exe))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

func cachedFreshScreenRecordingGranted() bool {
	macPermProbeCache.mu.Lock()
	defer macPermProbeCache.mu.Unlock()
	return macPermProbeCache.valid && macPermProbeCache.payload.ScreenRecording
}

// probeFreshMacPermissions spawns a short-lived child process (`pebble __perm-probe`)
// to read live TCC status without the long-lived daemon's per-process SkyLight/CoreGraphics
// denial cache (notably CGPreflightScreenCaptureAccess).
func probeFreshMacPermissions(ctx context.Context) (macPermProbePayload, bool) {
	if os.Getenv("PEBBLE_PERM_PROBE_CHILD") == "1" {
		return macPermProbePayload{}, false
	}
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" || isGoTestBinary(exe) {
		return macPermProbePayload{}, false
	}
	macPermProbeCache.mu.Lock()
	if macPermProbeCache.valid && time.Since(macPermProbeCache.checked) < macPermProbeCacheTTL {
		p := macPermProbeCache.payload
		macPermProbeCache.mu.Unlock()
		return p, true
	}
	macPermProbeCache.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(pctx, exe, "__perm-probe")
	cmd.Env = append(os.Environ(), "PEBBLE_PERM_PROBE_CHILD=1")
	out, err := cmd.Output()
	if err != nil {
		return macPermProbePayload{}, false
	}
	payload, ok := parsePermissionProbeOutput(out)
	if !ok {
		return macPermProbePayload{}, false
	}

	macPermProbeCache.mu.Lock()
	macPermProbeCache.payload = payload
	macPermProbeCache.checked = time.Now()
	macPermProbeCache.valid = true
	macPermProbeCache.mu.Unlock()
	return payload, true
}

func checkFullDiskAccessStatus() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "not_determined"
	}
	for _, rel := range []string{
		filepath.Join("Library", "Application Support", "com.apple.TCC", "TCC.db"),
		filepath.Join("Library", "Mail"),
	} {
		p := filepath.Join(home, rel)
		info, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		if info.IsDir() {
			if _, rerr := os.ReadDir(p); rerr == nil {
				return "granted"
			}
			return "denied"
		}
		f, oerr := os.Open(p)
		if oerr == nil {
			_ = f.Close()
			return "granted"
		}
		return "denied"
	}
	return "not_determined"
}

func mapAutomationStatus(code int) string {
	switch code {
	case 0:
		return "granted"
	case -1743:
		return "denied"
	case -1744:
		return "not_determined"
	default:
		return "not_determined"
	}
}

func nativeScreenRecordingGranted() (granted bool, supported bool) {
	if C.bhScreenRecordingGranted() == 1 {
		return true, true
	}
	if cachedFreshScreenRecordingGranted() {
		return true, true
	}
	return false, true
}

func platformPermissions(ctx context.Context) []PermissionItem {
	resp := platformPermissionsResponse(ctx)
	if resp == nil {
		return nil
	}
	return resp.Items
}

func platformPermissionsResponse(ctx context.Context) *PermissionsResponse {
	inProcSR := C.bhScreenRecordingGranted() == 1
	inProcAX := C.bhAccessibilityGranted() == 1
	autoCode := checkAutomationSystemEventsCode(ctx)

	liveSR := inProcSR
	liveAX := inProcAX
	srNeedsRestart := false
	axNeedsRestart := false

	if !inProcSR || !inProcAX {
		if probe, ok := probeFreshMacPermissions(ctx); ok {
			if !inProcSR && probe.ScreenRecording {
				liveSR = true
				srNeedsRestart = true
			}
			if !inProcAX && probe.Accessibility {
				liveAX = true
				axNeedsRestart = true
			}
			if autoCode != 0 && probe.Automation == 0 {
				autoCode = 0
			}
		}
	}

	sr := "not_determined"
	if liveSR {
		sr = "granted"
	} else if sessionPromptCount("screen_recording") > 0 {
		sr = "denied"
	}

	ax := "not_determined"
	if liveAX {
		ax = "granted"
	} else if sessionPromptCount("accessibility") > 0 {
		ax = "denied"
	}

	auto := mapAutomationStatus(autoCode)
	fda := checkFullDiskAccessStatus()
	bundle := detectCurrentMacAppBundleInfo()

	items := []PermissionItem{
		{
			ID:              "screen_recording",
			Name:            "Screen Recording",
			Description:     "Capture this device's desktop screen for live remote desktop preview.",
			Status:          sr,
			CanPrompt:       !liveSR,
			CanOpenSettings: true,
			NeedsRestart:    srNeedsRestart,
		},
		{
			ID:              "accessibility",
			Name:            "Accessibility",
			Description:     "Control mouse, scroll, keyboard shortcuts, and desktop windows remotely.",
			Status:          ax,
			CanPrompt:       !liveAX,
			CanOpenSettings: true,
			NeedsRestart:    axNeedsRestart,
		},
		{
			ID:              "automation",
			Name:            "Automation (System Events)",
			Description:     "Focus applications, list desktop windows, and run AppleScript automation.",
			Status:          auto,
			CanPrompt:       auto != "granted",
			CanOpenSettings: true,
		},
		{
			ID:              "full_disk_access",
			Name:            "Full Disk Access",
			Description:     "Optional; access protected system directories or sandboxed app data.",
			Status:          fda,
			CanPrompt:       false,
			CanOpenSettings: true,
		},
	}

	return &PermissionsResponse{
		Platform:     runtime.GOOS,
		Items:        items,
		NeedsRestart: srNeedsRestart || axNeedsRestart,
		Translocated: bundle.Translocated,
		BundlePath:   bundle.BundlePath,
	}
}

func openMacSystemSettings(uri string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/open", uri).Run()
}

func tccServiceForPermissionID(id string) string {
	switch id {
	case "screen_recording":
		return "ScreenCapture"
	case "accessibility":
		return "Accessibility"
	case "automation":
		return "AppleEvents"
	case "input_monitoring":
		return "ListenEvent"
	default:
		return ""
	}
}

func resetMacTCCService(ctx context.Context, id string) bool {
	bundle := detectCurrentMacAppBundleInfo()
	bundleID := bundle.BundleID
	if bundleID == "" {
		bundleID = defaultMacAppBundleID
	}
	if !reSafeBundleID.MatchString(bundleID) {
		return false
	}
	var services []string
	if id == "all" {
		services = []string{"ScreenCapture", "Accessibility", "AppleEvents"}
	} else if svc := tccServiceForPermissionID(id); svc != "" {
		services = []string{svc}
	}
	if len(services) == 0 {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	didReset := false
	for _, svc := range services {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := exec.CommandContext(rctx, "/usr/bin/tccutil", "reset", svc, bundleID).Run()
		cancel()
		if err == nil {
			didReset = true
		}
	}
	clearSessionPrompt(id)
	invalidateAccessibilityCache()
	invalidatePermissionProbeCache()
	return didReset
}

func triggerAutomationSystemEventsPrompt(ctx context.Context) error {
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "/usr/bin/osascript", "-e", `tell application "System Events" to get name of first application process`)
	return cmd.Run()
}

func triggerAutomationTimed(wait time.Duration) (timedOut bool, err error) {
	errCh := make(chan error, 1)
	go func() {
		errCh <- triggerAutomationSystemEventsPrompt(context.Background())
	}()
	select {
	case err := <-errCh:
		return false, err
	case <-time.After(wait):
		return true, nil
	}
}

func privacyURIForPermissionID(id string) (string, error) {
	switch id {
	case "all":
		return macPrivacyRoot, nil
	case "screen_recording":
		return macPrivacyScreenCapture, nil
	case "accessibility":
		return macPrivacyAccessibility, nil
	case "input_monitoring":
		return macPrivacyListenEvent, nil
	case "automation":
		return macPrivacyAutomation, nil
	case "full_disk_access":
		return macPrivacyAllFiles, nil
	default:
		return "", fmt.Errorf("unknown permission id %q", id)
	}
}

func firstPendingRemotePermissionID(items []PermissionItem) string {
	for _, want := range []string{"screen_recording", "accessibility", "automation"} {
		for _, it := range items {
			if it.ID == want && it.Status != "granted" {
				return want
			}
		}
	}
	return ""
}

func requestPlatformPermission(ctx context.Context, opts PermissionRequestOptions) (*PermissionRequestResult, error) {
	id := strings.ToLower(strings.TrimSpace(opts.ID))
	uri, err := privacyURIForPermissionID(id)
	if err != nil {
		return nil, err
	}

	didReset := false
	if opts.Reset {
		didReset = resetMacTCCService(ctx, id)
	}

	targetID := id
	if id == "all" && !opts.OpenSettings {
		snap := platformPermissionsResponse(ctx)
		if next := firstPendingRemotePermissionID(snap.Items); next != "" {
			targetID = next
			if nextURI, uerr := privacyURIForPermissionID(next); uerr == nil {
				uri = nextURI
			}
		} else {
			return &PermissionRequestResult{
				OK:           true,
				Reset:        didReset,
				NeedsRestart: snap.NeedsRestart,
				Items:        snap.Items,
			}, nil
		}
	}

	prompted := false
	opened := false
	if !opts.OpenSettings {
		switch targetID {
		case "screen_recording":
			attempt := recordSessionPrompt("screen_recording")
			granted := C.bhRequestScreenRecording()
			prompted = true
			if granted == 0 && (attempt >= 2 || opts.Reset) {
				if err := openMacSystemSettings(uri); err != nil {
					return nil, err
				}
				opened = true
			}
		case "accessibility":
			attempt := recordSessionPrompt("accessibility")
			granted := C.bhRequestAccessibility()
			prompted = true
			if granted == 0 && (attempt >= 2 || opts.Reset) {
				if err := openMacSystemSettings(uri); err != nil {
					return nil, err
				}
				opened = true
			}
		case "input_monitoring":
			if C.bhInputMonitoringStatus() == 0 {
				if err := openMacSystemSettings(uri); err != nil {
					return nil, err
				}
				opened = true
			} else {
				granted := C.bhRequestInputMonitoring()
				prompted = true
				if granted == 0 && C.bhInputMonitoringStatus() == 0 {
					if err := openMacSystemSettings(uri); err != nil {
						return nil, err
					}
					opened = true
				}
			}
		case "automation":
			recordSessionPrompt("automation")
			st := checkAutomationSystemEventsCode(ctx)
			if st == -1743 && !opts.Reset {
				if err := openMacSystemSettings(uri); err != nil {
					return nil, err
				}
				opened = true
			} else {
				timedOut, err := triggerAutomationTimed(600 * time.Millisecond)
				if !timedOut && err != nil {
					if openErr := openMacSystemSettings(uri); openErr != nil {
						return nil, openErr
					}
					opened = true
				} else {
					prompted = true
				}
			}
		case "full_disk_access":
			if err := openMacSystemSettings(uri); err != nil {
				return nil, err
			}
			opened = true
		}
	} else {
		recordSessionPrompt(targetID)
		if err := openMacSystemSettings(uri); err != nil {
			return nil, err
		}
		opened = true
	}

	invalidatePermissionProbeCache()
	resp := platformPermissionsResponse(ctx)
	var cur PermissionItem
	for _, it := range resp.Items {
		if strings.EqualFold(it.ID, targetID) {
			cur = it
			break
		}
	}
	return &PermissionRequestResult{
		OK:             true,
		Prompted:       prompted,
		OpenedSettings: opened,
		Reset:          didReset,
		NeedsRestart:   resp.NeedsRestart,
		Item:           cur,
		Items:          resp.Items,
	}, nil
}
