package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type HostStatus struct {
	Platform        string   `json:"platform"`
	Supported       bool     `json:"supported"`
	Backend         string   `json:"backend"`
	ScreenRecording string   `json:"screenRecording,omitempty"`
	Accessibility   string   `json:"accessibility,omitempty"`
	LogicalX        float64  `json:"logicalX"`
	LogicalY        float64  `json:"logicalY"`
	LogicalWidth    float64  `json:"logicalWidth"`
	LogicalHeight   float64  `json:"logicalHeight"`
	Virtual         bool     `json:"virtual,omitempty"`
	PowerState      string   `json:"powerState,omitempty"`
	KeepAwake       bool     `json:"keepAwake,omitempty"`
	Installable     bool     `json:"installable,omitempty"`
	MissingDeps     []string `json:"missingDeps,omitempty"`
	InstallCommand  string   `json:"installCommand,omitempty"`
	DisplayServer   string   `json:"displayServer,omitempty"`
}
type WindowInfo struct {
	ID      string  `json:"id"`
	App     string  `json:"app"`
	Title   string  `json:"title"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Focused bool    `json:"focused"`
}
type FrameResult struct {
	JPEGBase64    string  `json:"jpegBase64"`
	ImageWidth    int     `json:"imageWidth"`
	ImageHeight   int     `json:"imageHeight"`
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	Backend       string  `json:"backend"`
	Timestamp     int64   `json:"timestamp"`
}
type DisplayMetrics struct {
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	PixelWidth    int     `json:"pixelWidth"`
	PixelHeight   int     `json:"pixelHeight"`
}
type UnifiedInput struct {
	Kind       string   `json:"kind"`
	X          *float64 `json:"x,omitempty"`
	Y          *float64 `json:"y,omitempty"`
	NX         *float64 `json:"nx,omitempty"`
	NY         *float64 `json:"ny,omitempty"`
	FromX      *float64 `json:"fromX,omitempty"`
	FromY      *float64 `json:"fromY,omitempty"`
	FromNX     *float64 `json:"fromNX,omitempty"`
	FromNY     *float64 `json:"fromNY,omitempty"`
	ToX        *float64 `json:"toX,omitempty"`
	ToY        *float64 `json:"toY,omitempty"`
	ToNX       *float64 `json:"toNX,omitempty"`
	ToNY       *float64 `json:"toNY,omitempty"`
	Button     string   `json:"button,omitempty"`
	ClickCount int      `json:"clickCount,omitempty"`
	DX         float64  `json:"dx,omitempty"`
	DY         float64  `json:"dy,omitempty"`
	DeltaX     float64  `json:"deltaX,omitempty"`
	DeltaY     float64  `json:"deltaY,omitempty"`
	ScrollUnit string   `json:"scrollUnit,omitempty"`
	Key        string   `json:"key,omitempty"`
	Code       string   `json:"code,omitempty"`
	Modifiers  []string `json:"modifiers,omitempty"`
	Shift      bool     `json:"shift,omitempty"`
	Ctrl       bool     `json:"ctrl,omitempty"`
	Alt        bool     `json:"alt,omitempty"`
	Meta       bool     `json:"meta,omitempty"`
	Text       string   `json:"text,omitempty"`
	WindowID   string   `json:"windowId,omitempty"`
	App        string   `json:"app,omitempty"`
}

var ErrScreenRecordingDenied = errors.New("macOS Screen Recording permission is denied; allow Pebble in System Settings -> Privacy & Security -> Screen & System Audio Recording and retry")
var ErrAccessibilityDenied = errors.New("macOS Accessibility permission is required to inject input")
var ErrInputDisabled = errors.New("remote input is temporarily disabled on this host")
var ErrCaptureStalled = errors.New("host screen capture stopped responding")
var ErrCaptureInterrupted = errors.New("host screen capture was interrupted")
var screenRecordingGrantedFn = nativeScreenRecordingGranted

func IsAccessibilityDeniedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrAccessibilityDenied) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "accessibility_denied") || (strings.Contains(msg, "accessibility") && (strings.Contains(msg, "denied") || strings.Contains(msg, "required")))
}
func IsInputDisabledError(err error) bool  { return err != nil && errors.Is(err, ErrInputDisabled) }
func IsCaptureStalledError(err error) bool { return err != nil && errors.Is(err, ErrCaptureStalled) }
func IsCaptureInterruptedError(err error) bool {
	return err != nil && errors.Is(err, ErrCaptureInterrupted)
}
func IsScreenRecordingDeniedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrScreenRecordingDenied) {
		return true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "screen_recording_denied") || strings.Contains(msg, "declined tccs") || strings.Contains(msg, "user declined") || strings.Contains(msg, "屏幕录制权限") || // i18n:allow-cjk
		strings.Contains(msg, "screen recording permission") {
		return true
	}
	return strings.Contains(msg, "screen recording") && (strings.Contains(msg, "denied") || strings.Contains(msg, "declined"))
}

const ffmpegProbeCacheTTL, statusFastCacheTTL = 30 * time.Second, 2 * time.Second

var ffmpegProbeMu sync.Mutex
var ffmpegProbeExpires time.Time
var ffmpegProbeAvail bool

func cachedHasFFmpeg() bool {
	now := time.Now()
	ffmpegProbeMu.Lock()
	if now.Before(ffmpegProbeExpires) {
		avail := ffmpegProbeAvail
		ffmpegProbeMu.Unlock()
		return avail
	}
	ffmpegProbeMu.Unlock()
	_, err := exec.LookPath("ffmpeg")
	avail := err == nil
	ffmpegProbeMu.Lock()
	ffmpegProbeAvail = avail
	ffmpegProbeExpires = time.Now().Add(ffmpegProbeCacheTTL)
	ffmpegProbeMu.Unlock()
	return avail
}
func cloneHostStatus(in *HostStatus) *HostStatus {
	if in == nil {
		return nil
	}
	cp := *in
	if in.MissingDeps != nil {
		cp.MissingDeps = append([]string(nil), in.MissingDeps...)
	}
	return &cp
}

type Engine struct {
	host                *botHostClient
	vm                  *virtualManager
	wakeMu              sync.Mutex
	lastWake            time.Time
	permMu              sync.Mutex
	srDenied            bool
	srChecked           time.Time
	statusMu            sync.Mutex
	cachedStatus        *HostStatus
	statusCachedAt      time.Time
	statusCacheKey      string
	streamMu            sync.Mutex
	streamLease         func()
	streamLeaseCount    int
	hubMu               sync.Mutex
	streamHub           *StreamHub
	streamInputDisabled atomic.Bool
	displayMetricsFn    func(context.Context) DisplayMetrics
}

func NewEngine() *Engine                            { return NewEngineWithConfig(VirtualConfig{}) }
func NewEngineWithConfig(cfg VirtualConfig) *Engine { return NewEngineWithBackend(cfg, nil) }
func NewEngineWithBackend(cfg VirtualConfig, backend virtualBackend) *Engine {
	vm, host := newVirtualManager(cfg, backend), newBotHostClient()
	host.envFn = vm.Env
	return &Engine{host: host, vm: vm}
}
func (e *Engine) VirtualSupported() bool {
	if e == nil || e.vm == nil {
		return false
	}
	return e.vm.backend.Probe().VirtualSupported
}
func (e *Engine) VirtualStatus() VirtualStatus {
	if e == nil || e.vm == nil {
		return VirtualStatus{}
	}
	return e.vm.Status()
}
func (e *Engine) invalidateStatusCache() {
	if e == nil {
		return
	}
	e.statusMu.Lock()
	e.cachedStatus, e.statusCachedAt, e.statusCacheKey = nil, time.Time{}, ""
	e.statusMu.Unlock()
}
func (e *Engine) recordScreenRecording(state string) {
	if state == "" {
		return
	}
	denied := strings.EqualFold(state, "denied")
	e.permMu.Lock()
	changed := e.srChecked.IsZero() || e.srDenied != denied
	e.srDenied, e.srChecked = denied, time.Now()
	e.permMu.Unlock()
	if changed {
		e.invalidateStatusCache()
	}
}
func (e *Engine) isScreenRecordingDenied(ctx context.Context) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	e.permMu.Lock()
	if !e.srChecked.IsZero() && time.Since(e.srChecked) < 2*time.Second {
		denied := e.srDenied
		e.permMu.Unlock()
		return denied
	}
	e.permMu.Unlock()
	if e.host != nil && e.host.Available() {
		var hs struct {
			ScreenRecording string `json:"screenRecording"`
		}
		if err := e.host.Request(ctx, "host.status", map[string]any{}, &hs); err == nil && hs.ScreenRecording != "" {
			e.recordScreenRecording(hs.ScreenRecording)
			return strings.EqualFold(hs.ScreenRecording, "denied")
		}
	}
	if granted, supported := screenRecordingGrantedFn(); supported {
		if granted {
			e.recordScreenRecording("granted")
			return false
		}
		e.recordScreenRecording("denied")
		return true
	}
	return false
}
func (e *Engine) wakeMacDisplay(wait bool) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	now := time.Now()
	e.wakeMu.Lock()
	shouldRun := wait || e.lastWake.IsZero() || now.Sub(e.lastWake) > 3500*time.Millisecond
	if shouldRun {
		e.lastWake = now
	}
	e.wakeMu.Unlock()
	if !shouldRun {
		return false
	}
	cmd := exec.Command("/usr/bin/caffeinate", "-u", "-t", "5")
	if err := cmd.Start(); err != nil {
		return false
	}
	go func() { _ = cmd.Wait() }()
	if wait {
		deadline := time.Now().Add(450 * time.Millisecond)
		for macDisplayIsAsleep() && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
	}
	return true
}
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.invalidateStatusCache()
	e.hubMu.Lock()
	sh := e.streamHub
	e.streamHub = nil
	e.hubMu.Unlock()
	if sh != nil {
		sh.Close()
	}
	e.releaseStreamLease()
	if e.host != nil {
		e.host.Close()
	}
	if e.vm != nil {
		e.vm.Close()
	}
}
func (e *Engine) SetHasTakeover(fn func() bool) {
	if e != nil && e.vm != nil {
		e.vm.SetHasTakeover(fn)
	}
}
func (e *Engine) AcquireTaskLease() func() {
	if e != nil && e.vm != nil {
		return e.vm.AcquireLease()
	}
	return func() {}
}
func (e *Engine) PrepareForTask(ctx context.Context) error { return e.prepareActive(ctx) }
func (e *Engine) Env() []string {
	if e != nil && e.vm != nil {
		return e.vm.Env()
	}
	return nil
}
func (e *Engine) VirtualDisplayID() uint32 {
	if e == nil || e.vm == nil {
		return 0
	}
	if wb, ok := e.vm.backend.(windowBorrower); ok {
		return wb.DisplayID()
	}
	return 0
}
func (e *Engine) BorrowWindow(ctx context.Context, app, windowID string) (*BorrowedWindow, error) {
	if e == nil || e.vm == nil {
		return nil, errors.New("desktop engine unavailable")
	}
	wb, ok := e.vm.backend.(windowBorrower)
	if !ok {
		return nil, ErrWindowBorrowUnsupported
	}
	if err := e.prepareActive(ctx); err != nil {
		return nil, err
	}
	return wb.BorrowWindow(ctx, app, parseWindowIDUint32(windowID))
}
func (e *Engine) ReturnWindow(ctx context.Context, id string) error {
	if e == nil || e.vm == nil {
		return errors.New("desktop engine unavailable")
	}
	wb, ok := e.vm.backend.(windowBorrower)
	if !ok {
		return ErrWindowBorrowUnsupported
	}
	if err := wb.ReturnWindow(ctx, id); err != nil {
		return err
	}
	e.vm.ReleaseIfIdle(ctx)
	e.invalidateStatusCache()
	return nil
}
func (e *Engine) ReturnAllWindows(ctx context.Context) error {
	if e == nil || e.vm == nil {
		return nil
	}
	wb, ok := e.vm.backend.(windowBorrower)
	if !ok {
		return nil
	}
	err := wb.ReturnAllWindows(ctx)
	e.vm.ReleaseIfIdle(ctx)
	e.invalidateStatusCache()
	return err
}
func (e *Engine) BorrowedWindows() []BorrowedWindow {
	if e == nil || e.vm == nil {
		return nil
	}
	wb, ok := e.vm.backend.(windowBorrower)
	if !ok {
		return nil
	}
	return wb.BorrowedWindows()
}
func (e *Engine) tryCloseIfStopped() bool {
	if e == nil || e.vm == nil {
		return false
	}
	return e.vm.tryCloseIfStopped()
}
func (e *Engine) Power(ctx context.Context, action string) (*HostStatus, error) {
	if e == nil || e.vm == nil {
		return nil, errors.New("desktop engine unavailable")
	}
	if strings.EqualFold(strings.TrimSpace(action), "stop") || strings.EqualFold(strings.TrimSpace(action), "freeze") {
		e.releaseStreamLease()
	}
	if err := e.vm.Power(ctx, action); err != nil {
		return nil, err
	}
	e.invalidateStatusCache()
	return e.Status(ctx)
}
func (e *Engine) Setup(ctx context.Context) (*SetupResult, error) {
	if e == nil || e.vm == nil {
		return nil, errors.New("desktop engine unavailable")
	}
	res, err := e.vm.Setup(ctx)
	e.invalidateStatusCache()
	return res, err
}
func (e *Engine) prepareActive(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if e.vm != nil {
		usedVirtual, err := e.vm.EnsureAwake(ctx)
		if err != nil {
			return err
		}
		if usedVirtual {
			return nil
		}
	}
	if runtime.GOOS == "linux" {
		wakeLinuxNativeDisplay()
	}
	return nil
}
func (e *Engine) acquireStreamLease() {
	if e == nil || e.vm == nil {
		return
	}
	e.streamMu.Lock()
	defer e.streamMu.Unlock()
	if e.streamLeaseCount == 0 {
		e.streamLease = e.vm.AcquireLease()
	}
	e.streamLeaseCount++
}
func (e *Engine) releaseStreamLease() {
	if e == nil {
		return
	}
	e.streamMu.Lock()
	var rel func()
	if e.streamLeaseCount > 0 {
		e.streamLeaseCount--
	}
	if e.streamLeaseCount == 0 {
		rel, e.streamLease = e.streamLease, nil
	}
	e.streamMu.Unlock()
	if rel != nil {
		rel()
	}
}
func (e *Engine) Status(ctx context.Context) (*HostStatus, error) {
	var vst VirtualStatus
	if e != nil && e.vm != nil {
		vst = e.vm.Status()
	}
	hostAvail := e != nil && e.host != nil && e.host.Available()
	cacheKey := fmt.Sprintf("%t:%s:%t:%t", vst.Virtual, vst.PowerState, vst.KeepAwake, hostAvail)
	if e != nil {
		e.statusMu.Lock()
		if e.cachedStatus != nil && e.statusCacheKey == cacheKey && time.Since(e.statusCachedAt) < statusFastCacheTTL {
			hit := cloneHostStatus(e.cachedStatus)
			e.statusMu.Unlock()
			return hit, nil
		}
		e.statusMu.Unlock()
	}
	b, hasFFmpeg := fallbackBounds(ctx), cachedHasFFmpeg()
	linuxSupported := runtime.GOOS == "linux" && (hostAvail || (vst.UsingNative && hasFFmpeg) || (vst.Virtual && vst.VirtualReady && hasFFmpeg))
	st := &HostStatus{Platform: runtime.GOOS, Supported: runtime.GOOS == "darwin" || runtime.GOOS == "windows" || linuxSupported, Backend: "fallback", LogicalX: b.X, LogicalY: b.Y, LogicalWidth: b.Width, LogicalHeight: b.Height, Virtual: vst.Virtual, PowerState: string(vst.PowerState), KeepAwake: vst.KeepAwake, Installable: vst.Installable, MissingDeps: vst.MissingDeps, InstallCommand: vst.InstallCommand, DisplayServer: vst.DisplayServer}
	if nativeCaptureAvailable() {
		st.Backend = "native (ScreenCaptureKit)"
	} else if hasFFmpeg {
		st.Backend = "native (ffmpeg)"
	}
	if e.host.Available() {
		type hostStatusPayload struct {
			Platform        string `json:"platform"`
			Supported       bool   `json:"supported"`
			Accessibility   string `json:"accessibility"`
			ScreenRecording string `json:"screenRecording"`
			Backend         string `json:"backend"`
			Displays        []struct {
				X         float64 `json:"x"`
				Y         float64 `json:"y"`
				Width     float64 `json:"width"`
				Height    float64 `json:"height"`
				IsPrimary bool    `json:"isPrimary"`
			} `json:"displays"`
		}
		var hs hostStatusPayload
		err := e.host.Request(ctx, "host.status", map[string]any{}, &hs)
		if err == nil {
			e.recordScreenRecording(hs.ScreenRecording)
		}
		if ((err == nil && len(hs.Displays) == 0 && !strings.EqualFold(hs.ScreenRecording, "denied")) || err != nil) && runtime.GOOS == "darwin" {
			if e.wakeMacDisplay(true) {
				var hsRetry hostStatusPayload
				if rerr := e.host.Request(ctx, "host.status", map[string]any{}, &hsRetry); rerr == nil {
					hs, err = hsRetry, nil
					e.recordScreenRecording(hs.ScreenRecording)
				}
			}
		}
		if err == nil {
			st.Supported, st.Backend, st.ScreenRecording, st.Accessibility = hs.Supported, "bot-host ("+hs.Backend+")", hs.ScreenRecording, hs.Accessibility
			for _, d := range hs.Displays {
				if d.IsPrimary || st.LogicalWidth == 0 {
					st.LogicalX, st.LogicalY, st.LogicalWidth, st.LogicalHeight = d.X, d.Y, d.Width, d.Height
					if d.IsPrimary {
						break
					}
				}
			}
		}
	}
	if runtime.GOOS == "darwin" && (st.ScreenRecording == "" || st.Accessibility == "") {
		for _, p := range platformPermissions(ctx) {
			if p.ID == "screen_recording" && st.ScreenRecording == "" && p.Status != "unsupported" {
				st.ScreenRecording = p.Status
			} else if p.ID == "accessibility" && st.Accessibility == "" && p.Status != "unsupported" {
				st.Accessibility = p.Status
			}
		}
	}
	if e != nil {
		e.statusMu.Lock()
		e.cachedStatus = cloneHostStatus(st)
		e.statusCachedAt, e.statusCacheKey = time.Now(), cacheKey
		e.statusMu.Unlock()
	}
	return st, nil
}
func (e *Engine) Windows(ctx context.Context) ([]WindowInfo, error) {
	if err := e.prepareActive(ctx); err != nil {
		return []WindowInfo{}, err
	}
	if e.host.Available() {
		if e.isScreenRecordingDenied(ctx) {
			return []WindowInfo{}, nil
		}
		var list []WindowInfo
		if err := e.host.Request(ctx, "window.list", map[string]any{}, &list); err != nil {
			return []WindowInfo{}, err
		}
		return list, nil
	}
	return listFallbackWindows(ctx, e.Env())
}
func (e *Engine) Focus(ctx context.Context, app, windowID string) error {
	if err := e.prepareActive(ctx); err != nil {
		return err
	}
	return focusFallbackWindow(ctx, e.Env(), app, windowID)
}
func (e *Engine) Frame(ctx context.Context, windowID string, maxDim, quality int) (*FrameResult, error) {
	if err := e.prepareActive(ctx); err != nil {
		return nil, err
	}
	if e.isScreenRecordingDenied(ctx) {
		return nil, ErrScreenRecordingDenied
	}
	zzSet(maxDim <= 0, &maxDim, 1440)
	zzSet(quality <= 0, &quality, 75)
	e.wakeMacDisplay(false)
	if e.host.Available() {
		params := map[string]any{"maxDim": maxDim, "quality": quality}
		if windowID != "" {
			params["target"] = windowID
		}
		type rawFramePayload struct {
			DataBase64     string  `json:"dataBase64"`
			Width          int     `json:"width"`
			Height         int     `json:"height"`
			LogicalWidth   float64 `json:"logicalWidth"`
			LogicalHeight  float64 `json:"logicalHeight"`
			LogicalOriginX float64 `json:"logicalOriginX"`
			LogicalOriginY float64 `json:"logicalOriginY"`
			Backend        string  `json:"backend"`
		}
		var raw rawFramePayload
		err := e.host.Request(ctx, "screen.capture", params, &raw)
		if (err != nil || raw.DataBase64 == "") && runtime.GOOS == "darwin" {
			if e.wakeMacDisplay(true) {
				var rawRetry rawFramePayload
				if rerr := e.host.Request(ctx, "screen.capture", params, &rawRetry); rerr == nil && rawRetry.DataBase64 != "" {
					raw, err = rawRetry, nil
				}
			}
		}
		if err == nil && raw.DataBase64 != "" {
			return &FrameResult{JPEGBase64: raw.DataBase64, ImageWidth: raw.Width, ImageHeight: raw.Height, LogicalX: raw.LogicalOriginX, LogicalY: raw.LogicalOriginY, LogicalWidth: raw.LogicalWidth, LogicalHeight: raw.LogicalHeight, Backend: "bot-host/" + raw.Backend, Timestamp: time.Now().UnixMilli()}, nil
		}
	}
	return captureFallbackFrame(ctx, e.Env(), windowID, maxDim, quality)
}
func (e *Engine) DisplayMetrics(ctx context.Context) DisplayMetrics {
	if e != nil && e.displayMetricsFn != nil {
		return e.displayMetricsFn(ctx)
	}
	var env []string
	if e != nil {
		env = e.Env()
	}
	if pw, ph, b, ok := mainDisplayMetricsWithEnv(ctx, env); ok && b.Width > 0 && b.Height > 0 {
		return DisplayMetrics{LogicalX: b.X, LogicalY: b.Y, LogicalWidth: b.Width, LogicalHeight: b.Height, PixelWidth: pw, PixelHeight: ph}
	}
	if e != nil && e.vm != nil {
		if vst := e.vm.Status(); vst.Virtual {
			if vw, vh, ok := parseWxH(e.vm.cfg.Resolution); ok {
				return DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: float64(vw), LogicalHeight: float64(vh), PixelWidth: vw, PixelHeight: vh}
			}
		}
	}
	b := fallbackBounds(ctx)
	return DisplayMetrics{LogicalX: b.X, LogicalY: b.Y, LogicalWidth: b.Width, LogicalHeight: b.Height, PixelWidth: int(math.Round(b.Width)), PixelHeight: int(math.Round(b.Height))}
}
func (e *Engine) StreamInputEnabled() bool {
	if e == nil {
		return false
	}
	return !e.streamInputDisabled.Load()
}
func (e *Engine) FocusedElementEditable(ctx context.Context) (bool, bool) {
	if e == nil {
		return false, false
	}
	if e.vm != nil && e.vm.Status().Virtual {
		return false, false
	}
	return focusedElementEditableNative(ctx)
}
func resolvePointCoords(nx, ny, x, y *float64, m DisplayMetrics) (*float64, *float64) {
	isFin := func(p *float64) bool { return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) }
	if isFin(nx) && isFin(ny) {
		cnx := math.Max(0, math.Min(1, *nx))
		cny := math.Max(0, math.Min(1, *ny))
		rx := m.LogicalX + cnx*m.LogicalWidth
		ry := m.LogicalY + cny*m.LogicalHeight
		return &rx, &ry
	}
	if isFin(x) && isFin(y) {
		rx := math.Max(m.LogicalX, math.Min(m.LogicalX+m.LogicalWidth, *x))
		ry := math.Max(m.LogicalY, math.Min(m.LogicalY+m.LogicalHeight, *y))
		return &rx, &ry
	}
	return x, y
}
func resolveInputCoordinates(ctx context.Context, ev UnifiedInput, metricsFn func(context.Context) DisplayMetrics) UnifiedInput {
	isFin := func(p *float64) bool { return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) }
	hasMain := (isFin(ev.NX) && isFin(ev.NY)) || (isFin(ev.X) && isFin(ev.Y))
	hasFrom := (isFin(ev.FromNX) && isFin(ev.FromNY)) || (isFin(ev.FromX) && isFin(ev.FromY))
	hasTo := (isFin(ev.ToNX) && isFin(ev.ToNY)) || (isFin(ev.ToX) && isFin(ev.ToY))
	if !hasMain && !hasFrom && !hasTo {
		return ev
	}
	if metricsFn == nil {
		return ev
	}
	m := metricsFn(ctx)
	if m.LogicalWidth <= 0 || m.LogicalHeight <= 0 {
		return ev
	}
	if hasMain {
		ev.X, ev.Y = resolvePointCoords(ev.NX, ev.NY, ev.X, ev.Y, m)
	}
	if hasFrom {
		ev.FromX, ev.FromY = resolvePointCoords(ev.FromNX, ev.FromNY, ev.FromX, ev.FromY, m)
	}
	if hasTo {
		ev.ToX, ev.ToY = resolvePointCoords(ev.ToNX, ev.ToNY, ev.ToX, ev.ToY, m)
	}
	return ev
}
func (e *Engine) SendInput(ctx context.Context, ev UnifiedInput) error {
	if e != nil && e.streamInputDisabled.Load() {
		return ErrInputDisabled
	}
	if err := e.prepareActive(ctx); err != nil {
		return err
	}
	if ev = resolveInputCoordinates(ctx, ev, e.DisplayMetrics); e.host != nil && e.host.Available() {
		if events, ok := toBotHostEvents(ev); ok {
			if ev.App != "" && strings.ToLower(ev.Kind) != "move" {
				_ = focusFallbackWindow(ctx, e.Env(), ev.App, ev.WindowID)
			}
			var firstErr error
			for _, item := range events {
				if err := e.host.Request(ctx, "input.inject", item, nil); err != nil {
					firstErr = err
					break
				}
			}
			if firstErr == nil {
				return nil
			}
		}
	}
	return injectFallbackInput(ctx, e.Env(), ev)
}
func (e *Engine) SetStreamInput(ctx context.Context, enabled bool) error {
	if e != nil {
		e.streamInputDisabled.Store(!enabled)
	}
	if !e.host.Available() {
		return nil
	}
	return e.host.Request(ctx, "stream.setInput", map[string]any{"enabled": enabled}, nil)
}

type keyModifiers struct {
	Shift, Ctrl, Alt, Meta bool
}

func (m keyModifiers) any() bool { return m.Shift || m.Ctrl || m.Alt || m.Meta }
func normalizeInputKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mouse_down":
		return "down"
	case "mouse_up":
		return "up"
	case "key_down":
		return "keydown"
	case "key_up":
		return "keyup"
	case "dblclick":
		return "double_click"
	case "tripleclick":
		return "triple_click"
	case "rightclick":
		return "right_click"
	case "middleclick":
		return "middle_click"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}
func normalizeMouseButton(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "left", "0":
		return "left"
	case "right", "2":
		return "right"
	case "middle", "center", "1":
		return "middle"
	case "back", "x1", "button3", "3":
		return "back"
	case "forward", "x2", "button4", "4":
		return "forward"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}
func applyModifierList(mods *keyModifiers, list []string) {
	if mods == nil {
		return
	}
	for _, raw := range list {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "cmd", "command", "meta", "super", "win", "os":
			mods.Meta = true
		case "ctrl", "control":
			mods.Ctrl = true
		case "alt", "option", "opt":
			mods.Alt = true
		case "shift":
			mods.Shift = true
		}
	}
}
func effectiveInputModifiers(ev UnifiedInput) keyModifiers {
	m := keyModifiers{Shift: ev.Shift, Ctrl: ev.Ctrl, Alt: ev.Alt, Meta: ev.Meta}
	applyModifierList(&m, ev.Modifiers)
	return m
}
func parseKeyCombo(combo string) (parts []string, mainKey string, mods keyModifiers) {
	for _, raw := range strings.Split(combo, "+") {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		switch strings.ToLower(p) {
		case "cmd", "command", "meta", "super", "win":
			mods.Meta = true
		case "ctrl", "control":
			mods.Ctrl = true
		case "alt", "option", "opt":
			mods.Alt = true
		case "shift":
			mods.Shift = true
		default:
			mainKey = p
		}
		parts = append(parts, p)
	}
	return parts, mainKey, mods
}
func normalizeWebKey(k string) (key, code string) {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "return", "enter":
		return "Enter", "Enter"
	case "esc", "escape":
		return "Escape", "Escape"
	case "tab":
		return "Tab", "Tab"
	case "space", "spacebar", " ":
		return " ", "Space"
	case "backspace":
		return "Backspace", "Backspace"
	case "delete", "del":
		return "Delete", "Delete"
	case "up", "arrowup":
		return "ArrowUp", "ArrowUp"
	case "down", "arrowdown":
		return "ArrowDown", "ArrowDown"
	case "left", "arrowleft":
		return "ArrowLeft", "ArrowLeft"
	case "right", "arrowright":
		return "ArrowRight", "ArrowRight"
	case "home":
		return "Home", "Home"
	case "end":
		return "End", "End"
	case "pageup":
		return "PageUp", "PageUp"
	case "pagedown":
		return "PageDown", "PageDown"
	}
	if len(k) == 1 {
		ch := strings.ToUpper(k)
		if ch[0] >= 'A' && ch[0] <= 'Z' {
			return strings.ToLower(k), "Key" + ch
		}
		if ch[0] >= '0' && ch[0] <= '9' {
			return k, "Digit" + k
		}
	}
	return k, k
}
func toBotHostEvents(ev UnifiedInput) ([]map[string]any, bool) {
	kind := normalizeInputKind(ev.Kind)
	evMods := effectiveInputModifiers(ev)
	makeMouseAt := func(t, btn string, x, y *float64, clicks int) map[string]any {
		m := map[string]any{"type": t}
		if x != nil {
			m["x"] = *x
		}
		if y != nil {
			m["y"] = *y
		}
		if btn != "" {
			m["button"] = btn
		}
		if clicks > 0 {
			m["clickCount"] = clicks
		}
		return m
	}
	makeMouse := func(t, btn string) map[string]any {
		return makeMouseAt(t, btn, ev.X, ev.Y, ev.ClickCount)
	}
	switch kind {
	case "move", "down", "up":
		btn := ev.Button
		if kind != "move" {
			btn = normalizeMouseButton(btn)
		}
		return []map[string]any{makeMouse(kind, btn)}, true
	case "click":
		btn := normalizeMouseButton(ev.Button)
		clicks := ev.ClickCount
		if clicks < 1 {
			clicks = 1
		}
		out := make([]map[string]any, 0, clicks*2)
		for i := 1; i <= clicks; i++ {
			out = append(out, makeMouseAt("down", btn, ev.X, ev.Y, i), makeMouseAt("up", btn, ev.X, ev.Y, i))
		}
		return out, true
	case "double_click":
		return []map[string]any{
			makeMouseAt("down", "left", ev.X, ev.Y, 1),
			makeMouseAt("up", "left", ev.X, ev.Y, 1),
			makeMouseAt("down", "left", ev.X, ev.Y, 2),
			makeMouseAt("up", "left", ev.X, ev.Y, 2),
		}, true
	case "triple_click":
		return []map[string]any{
			makeMouseAt("down", "left", ev.X, ev.Y, 1),
			makeMouseAt("up", "left", ev.X, ev.Y, 1),
			makeMouseAt("down", "left", ev.X, ev.Y, 2),
			makeMouseAt("up", "left", ev.X, ev.Y, 2),
			makeMouseAt("down", "left", ev.X, ev.Y, 3),
			makeMouseAt("up", "left", ev.X, ev.Y, 3),
		}, true
	case "right_click":
		return []map[string]any{makeMouseAt("down", "right", ev.X, ev.Y, 1), makeMouseAt("up", "right", ev.X, ev.Y, 1)}, true
	case "middle_click":
		return []map[string]any{makeMouseAt("down", "middle", ev.X, ev.Y, 1), makeMouseAt("up", "middle", ev.X, ev.Y, 1)}, true
	case "drag":
		btn := normalizeMouseButton(ev.Button)
		sx, sy := ev.FromX, ev.FromY
		ex, ey := ev.ToX, ev.ToY
		if ex == nil || ey == nil {
			ex, ey = ev.X, ev.Y
		}
		if sx == nil || sy == nil {
			sx, sy = ex, ey
		}
		if sx == nil || sy == nil || ex == nil || ey == nil {
			return nil, false
		}
		mx, my := (*sx+*ex)/2, (*sy+*ey)/2
		return []map[string]any{
			makeMouseAt("down", btn, sx, sy, 1),
			makeMouseAt("move", "", &mx, &my, 0),
			makeMouseAt("move", "", ex, ey, 0),
			makeMouseAt("up", btn, ex, ey, 1),
		}, true
	case "wheel", "scroll":
		dy, dx := ev.DY, ev.DX
		zzSet(dx == 0 && ev.DeltaX != 0, &dx, -ev.DeltaX*24)
		zzSet(dy == 0 && ev.DeltaY != 0, &dy, -ev.DeltaY*24)
		return []map[string]any{{"type": "wheel", "dx": dx, "dy": dy}}, true
	case "type", "text":
		return []map[string]any{{"type": "text", "text": ev.Text}}, true
	case "keydown", "keyup":
		k, code := normalizeWebKey(ev.Key)
		zzSet(ev.Code != "", &code, ev.Code)
		return []map[string]any{{"type": kind, "key": k, "code": code, "shift": evMods.Shift, "ctrl": evMods.Ctrl, "alt": evMods.Alt, "meta": evMods.Meta}}, true
	case "key", "shortcut":
		_, mainKey, mods := parseKeyCombo(ev.Key)
		if mainKey == "" && ev.Code == "" {
			return nil, false
		}
		shift, ctrl, alt, meta := mods.Shift || evMods.Shift, mods.Ctrl || evMods.Ctrl, mods.Alt || evMods.Alt, mods.Meta || evMods.Meta
		k, code := normalizeWebKey(mainKey)
		zzSet(ev.Code != "", &code, ev.Code)
		base := map[string]any{"key": k, "code": code, "shift": shift, "ctrl": ctrl, "alt": alt, "meta": meta}
		down := cloneMap(base)
		down["type"] = "keydown"
		up := cloneMap(base)
		up["type"] = "keyup"
		return []map[string]any{down, up}, true
	default:
		return nil, false
	}
}
func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
func NormalizeTarget(t string) string { return ParseTarget(t).Raw }
func FormatScreenError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("desktop action failed: %v", err)
}
