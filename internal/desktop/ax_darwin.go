//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework ApplicationServices -framework CoreGraphics
#include <stdlib.h>
#include "ax_darwin.h"
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

func consumeCError(errPtr *C.char, fallback string) error {
	msg := fallback
	if errPtr != nil {
		msg = C.GoString(errPtr)
		C.free(unsafe.Pointer(errPtr))
	}
	if strings.Contains(strings.ToLower(msg), "accessibility_denied") {
		return fmt.Errorf("%w: %s", ErrAccessibilityDenied, msg)
	}
	return errors.New(msg)
}
func platformAXListApps(_ context.Context) ([]AXAppInfo, error) {
	var errPtr *C.char
	raw := C.bh_ax_list_apps_json(&errPtr)
	if raw == nil {
		return nil, consumeCError(errPtr, "failed to list macOS applications")
	}
	defer C.free(unsafe.Pointer(raw))
	var out []AXAppInfo
	if err := json.Unmarshal([]byte(C.GoString(raw)), &out); err != nil {
		return nil, err
	}
	return out, nil
}
func platformAXListWindows(_ context.Context, app string) ([]AXWindowInfo, error) {
	var cApp *C.char
	if trimmed := strings.TrimSpace(app); trimmed != "" {
		cApp = C.CString(trimmed)
		defer C.free(unsafe.Pointer(cApp))
	}
	var errPtr *C.char
	raw := C.bh_ax_list_windows_json(cApp, &errPtr)
	if raw == nil {
		return nil, consumeCError(errPtr, "failed to list macOS windows")
	}
	defer C.free(unsafe.Pointer(raw))
	var out []AXWindowInfo
	if err := json.Unmarshal([]byte(C.GoString(raw)), &out); err != nil {
		return nil, err
	}
	return out, nil
}
func platformAXSnapshotTree(_ context.Context, opts AXSnapshotOptions) (*AXNode, string, int, uint32, error) {
	var cApp *C.char
	if trimmed := strings.TrimSpace(opts.App); trimmed != "" {
		cApp = C.CString(trimmed)
		defer C.free(unsafe.Pointer(cApp))
	}
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 250
	}
	// Walk slightly more raw nodes than emitted limit so container nodes don't truncate interactive leaves.
	walkLimit := maxNodes * 4
	if walkLimit < 600 {
		walkLimit = 600
	}
	if walkLimit > 4000 {
		walkLimit = 4000
	}
	var errPtr *C.char
	raw := C.bh_ax_snapshot_json(cApp, C.int32_t(opts.PID), C.uint32_t(opts.WindowID), C.int(opts.MaxDepth), C.int(walkLimit), &errPtr)
	if raw == nil {
		return nil, "", 0, 0, consumeCError(errPtr, "failed to snapshot macOS accessibility tree")
	}
	defer C.free(unsafe.Pointer(raw))
	var env struct {
		App      string  `json:"app"`
		PID      int     `json:"pid"`
		WindowID uint32  `json:"windowId"`
		Root     *AXNode `json:"root"`
	}
	if err := json.Unmarshal([]byte(C.GoString(raw)), &env); err != nil {
		return nil, "", 0, 0, err
	}
	return env.Root, env.App, env.PID, env.WindowID, nil
}
func toCPath(path []int) (*C.int32_t, C.int, func()) {
	if len(path) == 0 {
		return nil, 0, func() {}
	}
	buf := make([]C.int32_t, len(path))
	for i, v := range path {
		buf[i] = C.int32_t(v)
	}
	return &buf[0], C.int(len(buf)), func() { _ = buf }
}
func platformAXPerformAction(_ context.Context, pid int, path []int, action string) error {
	cPath, cLen, keep := toCPath(path)
	defer keep()
	cAct := C.CString(action)
	defer C.free(unsafe.Pointer(cAct))
	var errPtr *C.char
	if C.bh_ax_perform_action(C.int32_t(pid), cPath, cLen, cAct, &errPtr) == 0 {
		return consumeCError(errPtr, "AX action failed")
	}
	return nil
}
func platformAXSetValue(_ context.Context, pid int, path []int, value string) error {
	cPath, cLen, keep := toCPath(path)
	defer keep()
	cVal := C.CString(value)
	defer C.free(unsafe.Pointer(cVal))
	var errPtr *C.char
	if C.bh_ax_set_value(C.int32_t(pid), cPath, cLen, cVal, &errPtr) == 0 {
		return consumeCError(errPtr, "AX set-value failed")
	}
	return nil
}
func platformAXFocusElement(_ context.Context, pid int, path []int) error {
	cPath, cLen, keep := toCPath(path)
	defer keep()
	var errPtr *C.char
	if C.bh_ax_focus_element(C.int32_t(pid), cPath, cLen, &errPtr) == 0 {
		return consumeCError(errPtr, "AX focus failed")
	}
	return nil
}
func platformAXClickPoint(_ context.Context, x, y float64, clickCount int) error {
	var errPtr *C.char
	if C.bh_ax_click_point(C.double(x), C.double(y), C.int(clickCount), &errPtr) == 0 {
		return consumeCError(errPtr, "CGEvent click failed")
	}
	return nil
}
func platformAXTypeText(_ context.Context, text string) error {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	var errPtr *C.char
	if C.bh_ax_type_text(cText, &errPtr) == 0 {
		return consumeCError(errPtr, "CGEvent type failed")
	}
	return nil
}
func platformAXPressKey(_ context.Context, combo string) error {
	kc, flags, ok := parseDarwinAXKeyCombo(combo)
	if !ok {
		return fmt.Errorf("unsupported key combo %q", combo)
	}
	var errPtr *C.char
	if C.bh_ax_press_key(C.uint16_t(kc), C.uint64_t(flags), &errPtr) == 0 {
		return consumeCError(errPtr, "CGEvent press key failed")
	}
	return nil
}
func platformAXScrollPoint(_ context.Context, x, y float64, dx, dy int) error {
	var errPtr *C.char
	if C.bh_ax_scroll_point(C.double(x), C.double(y), C.int32_t(dx), C.int32_t(dy), &errPtr) == 0 {
		return consumeCError(errPtr, "CGEvent scroll failed")
	}
	return nil
}
func platformAXLaunchApp(ctx context.Context, app string, cdpPort int) error {
	args := []string{"-a", app}
	if cdpPort > 0 {
		args = append(args, "--args", fmt.Sprintf("--remote-debugging-port=%d", cdpPort))
	}
	cmd := exec.CommandContext(ctx, "open", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("launch %s: %s", app, msg)
		}
		return fmt.Errorf("launch %s: %w", app, err)
	}
	return nil
}
func platformAXCloseApp(_ context.Context, app string) error {
	cApp := C.CString(app)
	defer C.free(unsafe.Pointer(cApp))
	var errPtr *C.char
	if C.bh_ax_close_app(cApp, &errPtr) == 0 {
		return consumeCError(errPtr, "failed to close application")
	}
	return nil
}
func platformAXScreenshot(ctx context.Context, app string, windowID uint32, outPath string) (*AXScreenshotResult, error) {
	if granted, supported := screenRecordingGrantedFn(); supported && !granted {
		return nil, fmt.Errorf("%w: macOS Screen Recording permission is required", ErrScreenRecordingDenied)
	}
	wid := windowID
	resolvedApp := strings.TrimSpace(app)
	if wid == 0 && resolvedApp != "" {
		if wins, err := platformAXListWindows(ctx, resolvedApp); err == nil && len(wins) > 0 {
			wid = wins[0].WindowID
			resolvedApp = wins[0].App
		}
	}
	target := strings.TrimSpace(outPath)
	if target == "" {
		target = filepath.Join(os.TempDir(), fmt.Sprintf("pebble-gui-%d.png", os.Getpid()))
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		abs = target
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}
	args := []string{"-x", "-o"}
	if wid > 0 {
		args = append(args, "-l", strconv.FormatUint(uint64(wid), 10))
	}
	args = append(args, abs)
	scCtx, scCancel := context.WithTimeout(ctx, 2*time.Second)
	defer scCancel()
	cmd := exec.CommandContext(scCtx, "/usr/sbin/screencapture", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return nil, fmt.Errorf("screencapture failed: %s", msg)
		}
		return nil, fmt.Errorf("screencapture failed: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	return &AXScreenshotResult{Path: abs, Bytes: int(info.Size()), WindowID: wid, App: resolvedApp}, nil
}

const (
	cgEventFlagShift   uint64 = 0x00020000
	cgEventFlagControl uint64 = 0x00040000
	cgEventFlagOption  uint64 = 0x00080000
	cgEventFlagCommand uint64 = 0x00100000
)

var darwinKeyCodeMap = map[string]uint16{"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07, "c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10, "t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18, "9": 0x19, "7": 0x1A, "-": 0x1B, "8": 0x1C, "0": 0x1D, "]": 0x1E, "o": 0x1F, "u": 0x20, "[": 0x21, "i": 0x22, "p": 0x23, "enter": 0x24, "return": 0x24, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28, ";": 0x29, "\\": 0x2A, ",": 0x2B, "/": 0x2C, "n": 0x2D, "m": 0x2E, ".": 0x2F, "tab": 0x30, "space": 0x31, "spacebar": 0x31, "`": 0x32, "backspace": 0x33, "escape": 0x35, "esc": 0x35, "delete": 0x75, "del": 0x75, "home": 0x73, "end": 0x77, "pageup": 0x74, "pagedown": 0x79, "left": 0x7B, "arrowleft": 0x7B, "right": 0x7C, "arrowright": 0x7C, "down": 0x7D, "arrowdown": 0x7D, "up": 0x7E, "arrowup": 0x7E, "f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61, "f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D, "f11": 0x67, "f12": 0x6F}

func parseDarwinAXKeyCombo(combo string) (uint16, uint64, bool) {
	parts := strings.Split(combo, "+")
	var flags uint64
	main := ""
	for _, raw := range parts {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		switch p {
		case "shift":
			flags |= cgEventFlagShift
		case "ctrl", "control":
			flags |= cgEventFlagControl
		case "alt", "opt", "option":
			flags |= cgEventFlagOption
		case "cmd", "command", "meta", "super":
			flags |= cgEventFlagCommand
		default:
			main = p
		}
	}
	if main == "" {
		return 0, 0, false
	}
	kc, ok := darwinKeyCodeMap[main]
	return kc, flags, ok
}
