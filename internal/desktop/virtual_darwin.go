//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework ApplicationServices -framework CoreGraphics
#include <stdlib.h>
#include "virtual_darwin.h"
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

var darwinVirtualDisplaySeq atomic.Uint64

type darwinVirtualBackend struct {
	mu        sync.Mutex
	handle    unsafe.Pointer
	displayID uint32
	width,
	height int
	borrowed map[string]BorrowedWindow
}

func newPlatformVirtualBackend() virtualBackend {
	return &darwinVirtualBackend{borrowed: make(map[string]BorrowedWindow)}
}
func wakeLinuxNativeDisplay() {}
func parseDarwinVirtualResolution(res string) (int, int) {
	if parts := strings.Split(strings.ToLower(strings.TrimSpace(res)), "x"); len(parts) == 2 {
		w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		if h, err2 := strconv.Atoi(strings.TrimSpace(parts[1])); err1 == nil && err2 == nil && w >= 640 && h >= 480 && w <= 7680 && h <= 4320 {
			return w, h
		}
	}
	return 1440, 900
}
func (b *darwinVirtualBackend) Probe() ProbeInfo {
	supported := C.bh_vdisplay_supported() != 0
	return ProbeInfo{HasNativeDisplay: true, DisplayServer: "quartz", VirtualSupported: supported, VirtualReady: supported, Installable: false}
}
func (b *darwinVirtualBackend) Start(_ context.Context, resolution string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.handle != nil && b.displayID != 0 {
		return nil
	}
	w, h := parseDarwinVirtualResolution(resolution)
	seq := darwinVirtualDisplaySeq.Add(1)
	name := fmt.Sprintf("Pebble Virtual %d", seq)
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	var did C.uint32_t
	var errPtr *C.char
	ptr := C.bh_vdisplay_create(cName, C.int(w), C.int(h), C.int(0), &did, &errPtr)
	if ptr == nil {
		msg := "failed to create macOS virtual display"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		return errors.New(msg)
	}
	b.handle = ptr
	b.displayID = uint32(did)
	b.width = w
	b.height = h
	return nil
}
func (b *darwinVirtualBackend) Freeze() error {
	return nil
}
func (b *darwinVirtualBackend) Resume() error {
	return nil
}
func (b *darwinVirtualBackend) Stop() error {
	_ = b.ReturnAllWindows(context.Background())
	b.mu.Lock()
	h := b.handle
	b.handle = nil
	b.displayID = 0
	b.borrowed = make(map[string]BorrowedWindow)
	b.mu.Unlock()
	if h != nil {
		C.bh_vdisplay_destroy(h)
	}
	return nil
}
func (b *darwinVirtualBackend) DisplayID() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.displayID
}
func (b *darwinVirtualBackend) Resize(_ context.Context, width, height int, scale float64) error {
	b.mu.Lock()
	h := b.handle
	b.mu.Unlock()
	if h == nil {
		return errors.New("macOS virtual display is not running")
	}
	hiDPI := 0
	if scale >= 1.5 {
		hiDPI = 1
	}
	var errPtr *C.char
	if C.bh_vdisplay_resize(h, C.int(width), C.int(height), C.int(hiDPI), &errPtr) == 0 {
		msg := "failed to resize macOS virtual display"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		return errors.New(msg)
	}
	b.mu.Lock()
	b.width = width
	b.height = height
	b.mu.Unlock()
	return nil
}
func (b *darwinVirtualBackend) Ephemeral() bool {
	return true
}
func (b *darwinVirtualBackend) Env() []string {
	b.mu.Lock()
	did := b.displayID
	b.mu.Unlock()
	if did == 0 {
		return nil
	}
	env := []string{fmt.Sprintf("%s=%d", EnvVirtualDisplayID, did)}
	var x, y, w, h C.double
	var pw, ph C.int
	if C.bh_vdisplay_bounds(C.uint32_t(did), &x, &y, &w, &h, &pw, &ph) != 0 {
		env = append(env, fmt.Sprintf("%s=%d,%d,%d,%d", EnvVirtualDisplayBounds, int(math.Round(float64(x))), int(math.Round(float64(y))), int(math.Round(float64(w))), int(math.Round(float64(h)))))
	}
	return env
}
func (b *darwinVirtualBackend) HasWindows(_ context.Context) (bool, error) {
	b.mu.Lock()
	did := b.displayID
	hasBorrowed := len(b.borrowed) > 0
	b.mu.Unlock()
	if hasBorrowed {
		return true, nil
	}
	if did == 0 {
		return false, nil
	}
	return C.bh_vdisplay_has_windows(C.uint32_t(did)) != 0, nil
}
func (b *darwinVirtualBackend) Install(_ context.Context) (*SetupResult, error) {
	if C.bh_vdisplay_supported() != 0 {
		return &SetupResult{OK: true, AlreadyReady: true, Output: "macOS CGVirtualDisplay is ready"}, nil
	}
	return &SetupResult{OK: false, Error: "macOS CGVirtualDisplay is unavailable on this host"}, nil
}
func (b *darwinVirtualBackend) BorrowWindow(_ context.Context, app string, windowID uint32) (*BorrowedWindow, error) {
	b.mu.Lock()
	did := b.displayID
	b.mu.Unlock()
	if did == 0 {
		return nil, errors.New("macOS virtual display is not running")
	}
	var cApp *C.char
	if trimmed := strings.TrimSpace(app); trimmed != "" {
		cApp = C.CString(trimmed)
		defer C.free(unsafe.Pointer(cApp))
	}
	var info C.BHBorrowedWindow
	var errPtr *C.char
	if ok := C.bh_window_borrow_to_display(cApp, C.uint32_t(windowID), C.uint32_t(did), &info, &errPtr); ok == 0 {
		msg := "failed to borrow window to virtual display"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		if strings.Contains(strings.ToLower(msg), "accessibility_denied") {
			return nil, fmt.Errorf("%w: %s", ErrAccessibilityDenied, msg)
		}
		return nil, errors.New(msg)
	}
	wid := uint32(info.window_id)
	pid := int(info.pid)
	id := fmt.Sprintf("w-%d", wid)
	if wid == 0 {
		id = fmt.Sprintf("pid-%d", pid)
	}
	rec := BorrowedWindow{ID: id, PID: pid, WindowID: wid, App: C.GoString(&info.app_name[0]), Title: C.GoString(&info.title[0]), DisplayID: did, OrigX: float64(info.orig_x), OrigY: float64(info.orig_y), OrigWidth: float64(info.orig_w), OrigHeight: float64(info.orig_h), X: float64(info.new_x), Y: float64(info.new_y), Width: float64(info.new_w), Height: float64(info.new_h)}
	b.mu.Lock()
	if b.borrowed == nil {
		b.borrowed = make(map[string]BorrowedWindow)
	}
	if prev, exists := b.borrowed[id]; exists {
		rec.OrigX = prev.OrigX
		rec.OrigY = prev.OrigY
		rec.OrigWidth = prev.OrigWidth
		rec.OrigHeight = prev.OrigHeight
	}
	b.borrowed[id] = rec
	b.mu.Unlock()
	cp := rec
	return &cp, nil
}
func (b *darwinVirtualBackend) ReturnWindow(_ context.Context, id string) error {
	key := strings.TrimSpace(id)
	if key == "" {
		return errors.New("window id is required")
	}
	b.mu.Lock()
	rec, ok := b.borrowed[key]
	if !ok && !strings.HasPrefix(key, "w-") {
		if rec, ok = b.borrowed["w-"+key]; ok {
			key = "w-" + key
		}
	}
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("borrowed window %q not found", id)
	}
	var errPtr *C.char
	if restored := C.bh_window_restore(C.int32_t(rec.PID), C.uint32_t(rec.WindowID), C.double(rec.OrigX), C.double(rec.OrigY), C.double(rec.OrigWidth), C.double(rec.OrigHeight), &errPtr); restored == 0 {
		msg := "failed to restore window"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		if strings.Contains(strings.ToLower(msg), "accessibility_denied") {
			return fmt.Errorf("%w: %s", ErrAccessibilityDenied, msg)
		}
		return errors.New(msg)
	}
	b.mu.Lock()
	delete(b.borrowed, key)
	b.mu.Unlock()
	return nil
}
func (b *darwinVirtualBackend) ReturnAllWindows(_ context.Context) error {
	b.mu.Lock()
	if len(b.borrowed) == 0 {
		b.mu.Unlock()
		return nil
	}
	list := make([]BorrowedWindow, 0, len(b.borrowed))
	for _, rec := range b.borrowed {
		list = append(list, rec)
	}
	b.borrowed = make(map[string]BorrowedWindow)
	b.mu.Unlock()
	var firstErr error
	for _, rec := range list {
		var errPtr *C.char
		if ok := C.bh_window_restore(C.int32_t(rec.PID), C.uint32_t(rec.WindowID), C.double(rec.OrigX), C.double(rec.OrigY), C.double(rec.OrigWidth), C.double(rec.OrigHeight), &errPtr); ok == 0 {
			msg := "failed to restore window"
			if errPtr != nil {
				msg = C.GoString(errPtr)
				C.free(unsafe.Pointer(errPtr))
			}
			if firstErr == nil {
				firstErr = errors.New(msg)
			}
		}
	}
	return firstErr
}
func (b *darwinVirtualBackend) BorrowedWindows() []BorrowedWindow {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BorrowedWindow, 0, len(b.borrowed))
	for _, rec := range b.borrowed {
		out = append(out, rec)
	}
	return out
}
