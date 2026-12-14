//go:build windows

package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	winMonitorInfoPrimary = 0x00000001
	winSWRestore          = 9
	winSWShowMaximized    = 3
	winSWPNoZOrder        = 0x0004
	winSWPNoActivate      = 0x0010
	winProcessQueryLim    = 0x1000
	winDisplayDevActive   = 0x00000001
	winCCHDeviceName      = 32
)

var (
	winUser32                   = syscall.NewLazyDLL("user32.dll")
	winKernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procEnumDisplayMonitors     = winUser32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW         = winUser32.NewProc("GetMonitorInfoW")
	procEnumDisplayDevicesW     = winUser32.NewProc("EnumDisplayDevicesW")
	procEnumWindows             = winUser32.NewProc("EnumWindows")
	procIsWindowVisible         = winUser32.NewProc("IsWindowVisible")
	procGetWindowTextLengthW    = winUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW          = winUser32.NewProc("GetWindowTextW")
	procGetWindowThreadProcID   = winUser32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect           = winUser32.NewProc("GetWindowRect")
	procGetWindowPlacement      = winUser32.NewProc("GetWindowPlacement")
	procShowWindow              = winUser32.NewProc("ShowWindow")
	procSetWindowPos            = winUser32.NewProc("SetWindowPos")
	procIsWindow                = winUser32.NewProc("IsWindow")
	procOpenProcess             = winKernel32.NewProc("OpenProcess")
	procCloseHandle             = winKernel32.NewProc("CloseHandle")
	procQueryFullProcessImageW  = winKernel32.NewProc("QueryFullProcessImageNameW")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winPoint struct {
	X int32
	Y int32
}

type winMonitorInfoEx struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [winCCHDeviceName]uint16
}

type winDisplayDeviceW struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

type winWindowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    winPoint
	PtMaxPosition    winPoint
	RcNormalPosition winRect
}

type winMonitor struct {
	Handle    uintptr
	Device    string
	Adapter   string
	Primary   bool
	X         int
	Y         int
	Width     int
	Height    int
	IsVirtual bool
}

type winBorrowedRecord struct {
	BorrowedWindow
	hwnd        uintptr
	origShowCmd uint32
}

var windowsVirtualDisplaySeq atomic.Uint32

type windowsVirtualBackend struct {
	mu           sync.Mutex
	displayID    uint32
	deviceName   string
	bounds       winRect
	pluggedByCmd bool
	vddCmd       string
	vddHandle    string
	borrowed     map[string]winBorrowedRecord
}

func newPlatformVirtualBackend() virtualBackend {
	return &windowsVirtualBackend{
		borrowed: make(map[string]winBorrowedRecord),
	}
}

func wakeLinuxNativeDisplay() {}

func isKnownVirtualDisplayAdapter(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, needle := range []string{
		"virtual display",
		"iddsampledriver",
		"parsec virtual",
		"mtt virtual",
		"indirect display",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func detectWindowsVDDController() string {
	if envCmd := strings.TrimSpace(os.Getenv("PEBBLE_WINDOWS_VDD_CMD")); envCmd != "" {
		if p, err := exec.LookPath(envCmd); err == nil {
			return p
		}
		if _, err := os.Stat(envCmd); err == nil {
			return envCmd
		}
	}
	for _, cand := range []string{"vddctl.exe", "parsec-vdd-cli.exe", "VirtualDisplayDriverControl.exe"} {
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
	}
	return ""
}

func enumWindowsDisplayAdapters() map[string]string {
	adapters := make(map[string]string)
	for i := uint32(0); i < 64; i++ {
		var dev winDisplayDeviceW
		dev.Cb = uint32(unsafe.Sizeof(dev))
		r, _, _ := procEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dev)), 0)
		if r == 0 {
			break
		}
		if dev.StateFlags&winDisplayDevActive == 0 {
			continue
		}
		name := syscall.UTF16ToString(dev.DeviceName[:])
		desc := syscall.UTF16ToString(dev.DeviceString[:])
		if name != "" {
			adapters[strings.ToUpper(name)] = desc
		}
	}
	return adapters
}

func enumWindowsMonitors() []winMonitor {
	adapters := enumWindowsDisplayAdapters()
	var list []winMonitor
	cb := syscall.NewCallback(func(hMonitor, hdcMonitor, lprcMonitor, dwData uintptr) uintptr {
		var mi winMonitorInfoEx
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			dev := syscall.UTF16ToString(mi.SzDevice[:])
			adapter := adapters[strings.ToUpper(dev)]
			w := int(mi.RcMonitor.Right - mi.RcMonitor.Left)
			h := int(mi.RcMonitor.Bottom - mi.RcMonitor.Top)
			if w > 0 && h > 0 {
				list = append(list, winMonitor{
					Handle:    hMonitor,
					Device:    dev,
					Adapter:   adapter,
					Primary:   mi.DwFlags&winMonitorInfoPrimary != 0,
					X:         int(mi.RcMonitor.Left),
					Y:         int(mi.RcMonitor.Top),
					Width:     w,
					Height:    h,
					IsVirtual: isKnownVirtualDisplayAdapter(adapter),
				})
			}
		}
		return 1
	})
	_, _, _ = procEnumDisplayMonitors.Call(0, 0, cb, 0)
	return list
}

func (b *windowsVirtualBackend) Probe() ProbeInfo {
	vddCmd := detectWindowsVDDController()
	monitors := enumWindowsMonitors()
	hasVirtualMonitor := false
	for _, m := range monitors {
		if !m.Primary && m.IsVirtual {
			hasVirtualMonitor = true
			break
		}
	}
	ready := vddCmd != "" || hasVirtualMonitor
	info := ProbeInfo{
		HasNativeDisplay: true,
		DisplayServer:    "win32",
		VirtualSupported: true,
		VirtualReady:     ready,
		Installable:      false,
	}
	if !ready {
		info.MissingDeps = []string{"IddCx Virtual Display Driver"}
		info.InstallCommand = "winget install --id VirtualDrivers.Virtual-Display-Driver"
	}
	return info
}

func (b *windowsVirtualBackend) Ephemeral() bool {
	return true
}

func (b *windowsVirtualBackend) Start(ctx context.Context, resolution string) error {
	b.mu.Lock()
	if b.displayID != 0 {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	before := enumWindowsMonitors()
	beforeSet := make(map[string]bool, len(before))
	for _, m := range before {
		beforeSet[strings.ToUpper(m.Device)] = true
	}

	vddCmd := detectWindowsVDDController()
	var chosen *winMonitor
	plugged := false
	vddHandle := ""

	if vddCmd != "" {
		w, h := parseWindowsVirtualResolution(resolution)
		cmd := exec.CommandContext(ctx, vddCmd, "add", fmt.Sprintf("%dx%d", w, h))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed to plug Windows virtual display via %s: %w (%s)", filepath.Base(vddCmd), err, strings.TrimSpace(string(out)))
		}
		plugged = true
		vddHandle = strings.TrimSpace(string(out))

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			after := enumWindowsMonitors()
			for i := range after {
				m := after[i]
				if !m.Primary && !beforeSet[strings.ToUpper(m.Device)] {
					cp := m
					chosen = &cp
					break
				}
			}
			if chosen != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if chosen == nil {
			_ = unplugWindowsVDD(vddCmd, vddHandle)
			return errors.New("Windows virtual display driver plugged a display, but no new monitor appeared")
		}
	} else {
		for i := range before {
			m := before[i]
			if !m.Primary && m.IsVirtual {
				cp := m
				chosen = &cp
				break
			}
		}
		if chosen == nil {
			return errors.New("Windows virtual display is not ready: install an IddCx Virtual Display Driver or set PEBBLE_WINDOWS_VDD_CMD")
		}
	}

	did := windowsVirtualDisplaySeq.Add(1)
	b.mu.Lock()
	b.displayID = did
	b.deviceName = chosen.Device
	b.bounds = winRect{
		Left:   int32(chosen.X),
		Top:    int32(chosen.Y),
		Right:  int32(chosen.X + chosen.Width),
		Bottom: int32(chosen.Y + chosen.Height),
	}
	b.pluggedByCmd = plugged
	b.vddCmd = vddCmd
	b.vddHandle = vddHandle
	b.mu.Unlock()
	return nil
}

func unplugWindowsVDD(vddCmd, handle string) error {
	if vddCmd == "" {
		return nil
	}
	args := []string{"remove"}
	if handle != "" {
		args = append(args, handle)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, vddCmd, args...).Run()
}

func (b *windowsVirtualBackend) Freeze() error { return nil }
func (b *windowsVirtualBackend) Resume() error { return nil }

func (b *windowsVirtualBackend) Stop() error {
	_ = b.ReturnAllWindows(context.Background())

	b.mu.Lock()
	plugged := b.pluggedByCmd
	vddCmd := b.vddCmd
	vddHandle := b.vddHandle
	b.displayID = 0
	b.deviceName = ""
	b.bounds = winRect{}
	b.pluggedByCmd = false
	b.vddCmd = ""
	b.vddHandle = ""
	b.borrowed = make(map[string]winBorrowedRecord)
	b.mu.Unlock()

	if plugged && vddCmd != "" {
		_ = unplugWindowsVDD(vddCmd, vddHandle)
	}
	return nil
}

func (b *windowsVirtualBackend) DisplayID() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.displayID
}

func (b *windowsVirtualBackend) Env() []string {
	b.mu.Lock()
	did := b.displayID
	r := b.bounds
	b.mu.Unlock()
	if did == 0 {
		return nil
	}
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	env := []string{
		fmt.Sprintf("%s=%d", EnvVirtualDisplayID, did),
	}
	if w > 0 && h > 0 {
		env = append(env, fmt.Sprintf("%s=%d,%d,%d,%d", EnvVirtualDisplayBounds, int(r.Left), int(r.Top), w, h))
	}
	return env
}

func (b *windowsVirtualBackend) HasWindows(_ context.Context) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.borrowed) > 0, nil
}

func (b *windowsVirtualBackend) Install(_ context.Context) (*SetupResult, error) {
	p := b.Probe()
	if p.VirtualReady {
		return &SetupResult{
			OK:           true,
			AlreadyReady: true,
			Output:       "Windows virtual display is ready",
		}, nil
	}
	return &SetupResult{
		OK:             false,
		MissingDeps:    p.MissingDeps,
		InstallCommand: p.InstallCommand,
		Error:          "Windows virtual display requires installing an IddCx Virtual Display Driver",
	}, nil
}

func winGetWindowTitle(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func winGetProcessName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, _, _ := procOpenProcess.Call(winProcessQueryLim, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	sz := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if r == 0 {
		return ""
	}
	full := syscall.UTF16ToString(buf[:sz])
	return strings.TrimSuffix(filepath.Base(full), filepath.Ext(full))
}

func findWindowsTargetWindow(app string, windowID uint32) (hwnd uintptr, pid uint32, resolvedApp, title string, err error) {
	if windowID > 0 {
		cand := uintptr(windowID)
		if valid, _, _ := procIsWindow.Call(cand); valid != 0 {
			var p uint32
			procGetWindowThreadProcID.Call(cand, uintptr(unsafe.Pointer(&p)))
			return cand, p, winGetProcessName(p), winGetWindowTitle(cand), nil
		}
		return 0, 0, "", "", fmt.Errorf("window %d not found", windowID)
	}

	needle := strings.ToLower(strings.TrimSpace(app))
	if needle == "" {
		return 0, 0, "", "", errors.New("app or windowId is required")
	}
	needleNoExe := strings.TrimSuffix(needle, ".exe")

	var exactHWND, partialHWND uintptr
	var exactPID, partialPID uint32
	var exactApp, partialApp string
	var exactTitle, partialTitle string

	cb := syscall.NewCallback(func(h, lparam uintptr) uintptr {
		if vis, _, _ := procIsWindowVisible.Call(h); vis == 0 {
			return 1
		}
		var rc winRect
		if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc))); ok == 0 {
			return 1
		}
		if rc.Right-rc.Left < 50 || rc.Bottom-rc.Top < 50 {
			return 1
		}
		var p uint32
		procGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&p)))
		pName := winGetProcessName(p)
		wTitle := winGetWindowTitle(h)
		lowProc := strings.ToLower(pName)
		lowTitle := strings.ToLower(wTitle)

		if lowProc == needle || lowProc == needleNoExe {
			exactHWND, exactPID, exactApp, exactTitle = h, p, pName, wTitle
			return 0
		}
		if partialHWND == 0 && (strings.Contains(lowProc, needleNoExe) || strings.Contains(lowTitle, needle)) {
			partialHWND, partialPID, partialApp, partialTitle = h, p, pName, wTitle
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)

	if exactHWND != 0 {
		return exactHWND, exactPID, exactApp, exactTitle, nil
	}
	if partialHWND != 0 {
		return partialHWND, partialPID, partialApp, partialTitle, nil
	}
	return 0, 0, "", "", fmt.Errorf("no movable window found for %s", app)
}

func (b *windowsVirtualBackend) BorrowWindow(_ context.Context, app string, windowID uint32) (*BorrowedWindow, error) {
	b.mu.Lock()
	did := b.displayID
	dBounds := b.bounds
	b.mu.Unlock()
	if did == 0 || dBounds.Right <= dBounds.Left || dBounds.Bottom <= dBounds.Top {
		return nil, errors.New("Windows virtual display is not running")
	}

	hwnd, pid, resolvedApp, title, err := findWindowsTargetWindow(app, windowID)
	if err != nil {
		return nil, err
	}

	var placement winWindowPlacement
	placement.Length = uint32(unsafe.Sizeof(placement))
	_, _, _ = procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&placement)))

	var origRect winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&origRect))); ok == 0 {
		return nil, errors.New("failed to read window bounds via GetWindowRect")
	}

	if placement.ShowCmd == winSWShowMaximized {
		_, _, _ = procShowWindow.Call(hwnd, winSWRestore)
	}

	origW := float64(origRect.Right - origRect.Left)
	origH := float64(origRect.Bottom - origRect.Top)
	dW := float64(dBounds.Right - dBounds.Left)
	dH := float64(dBounds.Bottom - dBounds.Top)

	margin := 24.0
	maxW := math.Max(200.0, dW-margin*2.0)
	maxH := math.Max(200.0, dH-margin*2.0)
	targetW := math.Min(origW, maxW)
	targetH := math.Min(origH, maxH)
	targetX := float64(dBounds.Left) + math.Floor((dW-targetW)/2.0)
	targetY := float64(dBounds.Top) + math.Floor((dH-targetH)/2.0)

	r, _, callErr := procSetWindowPos.Call(
		hwnd,
		0,
		uintptr(int32(targetX)),
		uintptr(int32(targetY)),
		uintptr(int32(targetW)),
		uintptr(int32(targetH)),
		winSWPNoZOrder|winSWPNoActivate,
	)
	if r == 0 {
		return nil, fmt.Errorf("SetWindowPos failed: %w", callErr)
	}

	wid := uint32(hwnd)
	id := fmt.Sprintf("w-%d", wid)
	bw := BorrowedWindow{
		ID:         id,
		PID:        int(pid),
		WindowID:   wid,
		App:        resolvedApp,
		Title:      title,
		DisplayID:  did,
		OrigX:      float64(origRect.Left),
		OrigY:      float64(origRect.Top),
		OrigWidth:  origW,
		OrigHeight: origH,
		X:          targetX,
		Y:          targetY,
		Width:      targetW,
		Height:     targetH,
	}

	b.mu.Lock()
	if b.borrowed == nil {
		b.borrowed = make(map[string]winBorrowedRecord)
	}
	rec := winBorrowedRecord{
		BorrowedWindow: bw,
		hwnd:           hwnd,
		origShowCmd:    placement.ShowCmd,
	}
	if prev, exists := b.borrowed[id]; exists {
		rec.OrigX = prev.OrigX
		rec.OrigY = prev.OrigY
		rec.OrigWidth = prev.OrigWidth
		rec.OrigHeight = prev.OrigHeight
		rec.origShowCmd = prev.origShowCmd
		bw = rec.BorrowedWindow
	}
	b.borrowed[id] = rec
	b.mu.Unlock()

	cp := bw
	return &cp, nil
}

func restoreWinBorrowedRecord(rec winBorrowedRecord) error {
	if valid, _, _ := procIsWindow.Call(rec.hwnd); valid == 0 {
		return nil
	}
	r, _, callErr := procSetWindowPos.Call(
		rec.hwnd,
		0,
		uintptr(int32(rec.OrigX)),
		uintptr(int32(rec.OrigY)),
		uintptr(int32(rec.OrigWidth)),
		uintptr(int32(rec.OrigHeight)),
		winSWPNoZOrder|winSWPNoActivate,
	)
	if r == 0 {
		return fmt.Errorf("failed to restore window position: %w", callErr)
	}
	if rec.origShowCmd == winSWShowMaximized {
		_, _, _ = procShowWindow.Call(rec.hwnd, winSWShowMaximized)
	}
	return nil
}

func (b *windowsVirtualBackend) ReturnWindow(_ context.Context, id string) error {
	key := strings.TrimSpace(id)
	if key == "" {
		return errors.New("window id is required")
	}

	b.mu.Lock()
	rec, ok := b.borrowed[key]
	if !ok && !strings.HasPrefix(key, "w-") {
		rec, ok = b.borrowed["w-"+key]
		if ok {
			key = "w-" + key
		}
	}
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("borrowed window %q not found", id)
	}

	if err := restoreWinBorrowedRecord(rec); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.borrowed, key)
	b.mu.Unlock()
	return nil
}

func (b *windowsVirtualBackend) ReturnAllWindows(_ context.Context) error {
	b.mu.Lock()
	if len(b.borrowed) == 0 {
		b.mu.Unlock()
		return nil
	}
	list := make([]winBorrowedRecord, 0, len(b.borrowed))
	for _, rec := range b.borrowed {
		list = append(list, rec)
	}
	b.borrowed = make(map[string]winBorrowedRecord)
	b.mu.Unlock()

	var firstErr error
	for _, rec := range list {
		if err := restoreWinBorrowedRecord(rec); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (b *windowsVirtualBackend) BorrowedWindows() []BorrowedWindow {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BorrowedWindow, 0, len(b.borrowed))
	for _, rec := range b.borrowed {
		out = append(out, rec.BorrowedWindow)
	}
	return out
}

func parseWindowsVirtualResolution(res string) (int, int) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(res)), "x")
	if len(parts) == 2 {
		w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		h, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 == nil && err2 == nil && w >= 640 && h >= 480 && w <= 7680 && h <= 4320 {
			return w, h
		}
	}
	return 1440, 900
}
