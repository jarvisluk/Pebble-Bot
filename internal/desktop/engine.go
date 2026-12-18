package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"runtime"
	"strconv"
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
	LogicalX        float64       `json:"logicalX"`
	LogicalY        float64       `json:"logicalY"`
	LogicalWidth    float64       `json:"logicalWidth"`
	LogicalHeight   float64       `json:"logicalHeight"`
	PixelWidth      int           `json:"pixelWidth"`
	PixelHeight     int           `json:"pixelHeight"`
	Displays        []DisplayInfo `json:"displays,omitempty"`
	ActiveDisplayID string        `json:"activeDisplayId,omitempty"`
}
type UnifiedInput struct {
	Kind        string   `json:"kind"`
	X           *float64 `json:"x,omitempty"`
	Y           *float64 `json:"y,omitempty"`
	NX          *float64 `json:"nx,omitempty"`
	NY          *float64 `json:"ny,omitempty"`
	FromX       *float64 `json:"fromX,omitempty"`
	FromY       *float64 `json:"fromY,omitempty"`
	FromNX      *float64 `json:"fromNX,omitempty"`
	FromNY      *float64 `json:"fromNY,omitempty"`
	ToX         *float64 `json:"toX,omitempty"`
	ToY         *float64 `json:"toY,omitempty"`
	ToNX        *float64 `json:"toNX,omitempty"`
	ToNY        *float64 `json:"toNY,omitempty"`
	Button      string   `json:"button,omitempty"`
	Buttons     uint8    `json:"buttons,omitempty"`
	ButtonsSet  bool     `json:"buttonsSet,omitempty"`
	ClickCount  int      `json:"clickCount,omitempty"`
	DX          float64  `json:"dx,omitempty"`
	DY          float64  `json:"dy,omitempty"`
	DeltaX      float64  `json:"deltaX,omitempty"`
	DeltaY      float64  `json:"deltaY,omitempty"`
	ScrollUnit  string   `json:"scrollUnit,omitempty"`
	Relative    bool     `json:"relative,omitempty"`
	Gesture     string   `json:"gesture,omitempty"`
	Scale       float64  `json:"scale,omitempty"`
	Rotation    float64  `json:"rotation,omitempty"`
	Pressure    float64  `json:"pressure,omitempty"`
	TiltX       float64  `json:"tiltX,omitempty"`
	TiltY       float64  `json:"tiltY,omitempty"`
	PointerType string   `json:"pointerType,omitempty"`
	Key         string   `json:"key,omitempty"`
	Code        string   `json:"code,omitempty"`
	Modifiers   []string `json:"modifiers,omitempty"`
	Shift       bool     `json:"shift,omitempty"`
	Ctrl        bool     `json:"ctrl,omitempty"`
	Alt         bool     `json:"alt,omitempty"`
	Meta        bool     `json:"meta,omitempty"`
	Text        string   `json:"text,omitempty"`
	WindowID    string   `json:"windowId,omitempty"`
	App         string   `json:"app,omitempty"`
}

// SimulatedMouseEvent captures a native mouse event emitted during testing.
type SimulatedMouseEvent struct {
	Action      string
	X, Y        float64
	Button      int
	ClickCount  int
	EventNumber int64
}

var simulateMacMouseSequenceHook func(ctx context.Context, events []UnifiedInput) ([]SimulatedMouseEvent, error)

// SimulateMacMouseSequenceForTest runs events through the darwin native mouse injector
// with a mocked CGEvent sink. Returns supported=false on non-darwin platforms.
func SimulateMacMouseSequenceForTest(ctx context.Context, events []UnifiedInput) ([]SimulatedMouseEvent, bool, error) {
	if simulateMacMouseSequenceHook == nil {
		return nil, false, nil
	}
	rec, err := simulateMacMouseSequenceHook(ctx, events)
	return rec, true, err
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

const ffmpegProbeCacheTTL, statusFastCacheTTL, displayCacheTTL, engineFrameCacheTTL = 30 * time.Second, 2 * time.Second, 2 * time.Second, 80 * time.Millisecond

type engineFrameKey struct {
	windowID string
	maxDim   int
	quality  int
}

type engineFrameEntry struct {
	frame     *FrameResult
	fetchedAt time.Time
}

type engineFrameCall struct {
	done  chan struct{}
	frame *FrameResult
	err   error
}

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
	audioHub            *AudioHub
	streamInputDisabled atomic.Bool
	displayMetricsFn    func(context.Context) DisplayMetrics
	listDisplaysFn      func(context.Context) []DisplayInfo
	displayCacheMu      sync.RWMutex
	cachedDisplays      []DisplayInfo
	displaysCachedAt    time.Time
	displaysCacheEnvKey string
	frameCacheMu        sync.Mutex
	frameCacheTTL       time.Duration
	frameCache          map[engineFrameKey]engineFrameEntry
	frameInflight       map[engineFrameKey]*engineFrameCall
	captureFrameFn      func(ctx context.Context, env []string, windowID string, maxDim, quality int) (*FrameResult, error)
	activeDisplayMu     sync.RWMutex
	activeDisplayID     string
	profileBoundsMu     sync.RWMutex
	profileMaxW         int
	profileMaxH         int
	profileScale        float64
	curtainMu           sync.Mutex
	curtainActive       bool
	savedBrightness     float32
	curtainSetFn        func(displayID uint32, enabled bool, savedBrightness *float32) error
	lockScreenFn        func(ctx context.Context) error
	prewarmOnce         sync.Once
	prewarmMu           sync.Mutex
	prewarmCancel       context.CancelFunc
}

var macDisplayIsAsleepFn = macDisplayIsAsleep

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
func (e *Engine) invalidateDisplayCache() {
	if e == nil {
		return
	}
	e.displayCacheMu.Lock()
	e.cachedDisplays, e.displaysCachedAt, e.displaysCacheEnvKey = nil, time.Time{}, ""
	e.displayCacheMu.Unlock()
}
func (e *Engine) invalidateFrameCache() {
	if e == nil {
		return
	}
	e.frameCacheMu.Lock()
	clear(e.frameCache)
	e.frameCacheMu.Unlock()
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
	if nativeCaptureAvailable() {
		if granted, supported := screenRecordingGrantedFn(); supported {
			if granted {
				e.recordScreenRecording("granted")
				return false
			}
			e.recordScreenRecording("denied")
			return true
		}
	}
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

// PrewarmCapture warms native ScreenCaptureKit/VideoToolbox XPC pipelines and
// seeds a Frame-0 bootstrap IDR snapshot for the default presets ("high"/hevc
// and "high"/h264) so the very first incoming viewer gets <15ms session open
// and <10ms Frame-0 paint with zero steady-state idle CPU/battery usage.
func (e *Engine) PrewarmCapture(ctx context.Context) {
	if e == nil || !nativeCaptureAvailable() {
		return
	}
	prewarmNativeCapture()
	if e.isScreenRecordingDenied(ctx) || macDisplayIsAsleepFn() {
		return
	}
	prewarmCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hub := e.ensureStreamHub()
	_ = hub.Prewarm(prewarmCtx, "high", "hevc")
	if prewarmCtx.Err() == nil {
		_ = hub.Prewarm(prewarmCtx, "high", "h264")
	}
}

// PrewarmCaptureAsync triggers a single non-blocking background capture prewarm.
func (e *Engine) PrewarmCaptureAsync() {
	if e == nil || !nativeCaptureAvailable() {
		return
	}
	e.prewarmOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		e.prewarmMu.Lock()
		e.prewarmCancel = cancel
		e.prewarmMu.Unlock()
		go func() {
			defer cancel()
			e.PrewarmCapture(ctx)
		}()
	})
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
	if !wait {
		go func() {
			cmd := exec.Command("/usr/bin/caffeinate", "-u", "-t", "5")
			_ = cmd.Run()
		}()
		return true
	}
	cmd := exec.Command("/usr/bin/caffeinate", "-u", "-t", "5")
	if err := cmd.Start(); err != nil {
		return false
	}
	go func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(450 * time.Millisecond)
	for macDisplayIsAsleep() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	return true
}
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.prewarmMu.Lock()
	pcancel := e.prewarmCancel
	e.prewarmCancel = nil
	e.prewarmMu.Unlock()
	if pcancel != nil {
		pcancel()
	}
	e.invalidateStatusCache()
	e.invalidateDisplayCache()
	e.invalidateFrameCache()
	e.hubMu.Lock()
	sh := e.streamHub
	e.streamHub = nil
	ah := e.audioHub
	e.audioHub = nil
	e.hubMu.Unlock()
	if sh != nil {
		sh.Close()
	}
	if ah != nil {
		ah.Close()
	}
	if e.CurtainActive() {
		_ = e.SetCurtain(context.Background(), false)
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
	e.invalidateDisplayCache()
	e.invalidateFrameCache()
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
		if sr, ax, ok := nativeFastPermissions(); ok {
			if st.ScreenRecording == "" && sr != "" && sr != "unsupported" {
				st.ScreenRecording = sr
			}
			if st.Accessibility == "" && ax != "" && ax != "unsupported" {
				st.Accessibility = ax
			}
		} else {
			for _, p := range platformPermissions(ctx) {
				if p.ID == "screen_recording" && st.ScreenRecording == "" && p.Status != "unsupported" {
					st.ScreenRecording = p.Status
				} else if p.ID == "accessibility" && st.Accessibility == "" && p.Status != "unsupported" {
					st.Accessibility = p.Status
				}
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
	e.invalidateFrameCache()
	return focusFallbackWindow(ctx, e.Env(), app, windowID)
}
func (e *Engine) effectiveFrameCacheTTL() time.Duration {
	if e != nil && e.frameCacheTTL > 0 {
		return e.frameCacheTTL
	}
	return engineFrameCacheTTL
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
	key := engineFrameKey{windowID: windowID, maxDim: maxDim, quality: quality}
	if e != nil {
		now := time.Now()
		ttl := e.effectiveFrameCacheTTL()
		e.frameCacheMu.Lock()
		if ent, ok := e.frameCache[key]; ok && ent.frame != nil && now.Sub(ent.fetchedAt) < ttl {
			fr := ent.frame
			e.frameCacheMu.Unlock()
			return fr, nil
		}
		if call, ok := e.frameInflight[key]; ok {
			e.frameCacheMu.Unlock()
			select {
			case <-call.done:
				return call.frame, call.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &engineFrameCall{done: make(chan struct{})}
		if e.frameInflight == nil {
			e.frameInflight = make(map[engineFrameKey]*engineFrameCall, 4)
		}
		e.frameInflight[key] = call
		e.frameCacheMu.Unlock()

		fr, err := e.captureFrameUncached(ctx, windowID, maxDim, quality)

		e.frameCacheMu.Lock()
		if e.frameInflight[key] == call {
			delete(e.frameInflight, key)
		}
		if err == nil && fr != nil {
			if e.frameCache == nil {
				e.frameCache = make(map[engineFrameKey]engineFrameEntry, 4)
			}
			if len(e.frameCache) >= 16 {
				clear(e.frameCache)
			}
			e.frameCache[key] = engineFrameEntry{frame: fr, fetchedAt: time.Now()}
		}
		call.frame, call.err = fr, err
		close(call.done)
		e.frameCacheMu.Unlock()
		return fr, err
	}
	return e.captureFrameUncached(ctx, windowID, maxDim, quality)
}
func (e *Engine) captureFrameUncached(ctx context.Context, windowID string, maxDim, quality int) (*FrameResult, error) {
	e.wakeMacDisplay(false)
	if e != nil && e.captureFrameFn != nil {
		return e.captureFrameFn(ctx, e.Env(), windowID, maxDim, quality)
	}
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
	if fr, handled, err := captureNativeMacFrame(ctx, e.Env(), e.activeNativeDisplayID(), windowID, maxDim, quality); handled {
		return fr, err
	}
	return captureFallbackFrame(ctx, e.Env(), windowID, maxDim, quality)
}
func (e *Engine) DisplayMetrics(ctx context.Context) DisplayMetrics {
	if e != nil && e.displayMetricsFn != nil {
		return e.displayMetricsFn(ctx)
	}
	var displays []DisplayInfo
	if e != nil {
		displays = e.listDisplaysRaw(ctx)
	}
	activeID := e.ActiveDisplayID()
	if len(displays) > 0 {
		resolvedID, active, marked := resolveActiveDisplay(displays, activeID)
		if active != nil && active.LogicalWidth > 0 && active.LogicalHeight > 0 {
			return DisplayMetrics{
				LogicalX:        active.LogicalX,
				LogicalY:        active.LogicalY,
				LogicalWidth:    active.LogicalWidth,
				LogicalHeight:   active.LogicalHeight,
				PixelWidth:      active.Width,
				PixelHeight:     active.Height,
				Displays:        marked,
				ActiveDisplayID: resolvedID,
			}
		}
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
func displayEnvCacheKey(env []string) string {
	if len(env) == 0 {
		return ""
	}
	var b strings.Builder
	for _, kv := range env {
		if strings.HasPrefix(kv, "DISPLAY=") || strings.HasPrefix(kv, "PEBBLE_VIRTUAL_DISPLAY_ID=") {
			if b.Len() > 0 {
				b.WriteByte('\x00')
			}
			b.WriteString(kv)
		}
	}
	return b.String()
}
func (e *Engine) listDisplaysRaw(ctx context.Context) []DisplayInfo {
	if e.listDisplaysFn != nil {
		return e.listDisplaysFn(ctx)
	}
	env := e.Env()
	envKey := displayEnvCacheKey(env)
	e.displayCacheMu.RLock()
	if !e.displaysCachedAt.IsZero() && e.displaysCacheEnvKey == envKey && time.Since(e.displaysCachedAt) < displayCacheTTL {
		cached := e.cachedDisplays
		e.displayCacheMu.RUnlock()
		return cached
	}
	e.displayCacheMu.RUnlock()
	raw := listDisplaysWithEnv(ctx, env)
	e.displayCacheMu.Lock()
	e.cachedDisplays = raw
	e.displaysCachedAt = time.Now()
	e.displaysCacheEnvKey = envKey
	e.displayCacheMu.Unlock()
	return raw
}
func (e *Engine) ListDisplays(ctx context.Context) []DisplayInfo {
	if e == nil {
		return nil
	}
	raw := e.listDisplaysRaw(ctx)
	if len(raw) == 0 {
		return nil
	}
	_, _, marked := resolveActiveDisplay(raw, e.ActiveDisplayID())
	return marked
}
func (e *Engine) ActiveDisplayID() string {
	if e == nil {
		return ""
	}
	e.activeDisplayMu.RLock()
	id := e.activeDisplayID
	e.activeDisplayMu.RUnlock()
	return id
}
func (e *Engine) activeNativeDisplayID() uint32 {
	if e == nil {
		return 0
	}
	if did := virtualDisplayIDFromEnv(e.Env()); did != 0 {
		return did
	}
	if raw := strings.TrimSpace(e.ActiveDisplayID()); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 32); err == nil && parsed > 0 {
			return uint32(parsed)
		}
	}
	return 0
}
func (e *Engine) SwitchDisplay(ctx context.Context, displayID string) (DisplayMetrics, error) {
	if e == nil {
		return DisplayMetrics{}, errors.New("desktop engine unavailable")
	}
	displays := e.ListDisplays(ctx)
	if len(displays) == 0 {
		return e.DisplayMetrics(ctx), errors.New("no displays available")
	}
	wanted := strings.TrimSpace(displayID)
	found := false
	resolvedID := ""
	if wanted == "" || strings.EqualFold(wanted, "primary") {
		for _, d := range displays {
			if d.Primary {
				resolvedID = d.ID
				found = true
				break
			}
		}
		if !found {
			resolvedID = displays[0].ID
			found = true
		}
	} else {
		for _, d := range displays {
			if d.ID == wanted {
				resolvedID = d.ID
				found = true
				break
			}
		}
		if !found {
			if idx, err := strconv.Atoi(wanted); err == nil && idx >= 0 && idx < len(displays) {
				resolvedID = displays[idx].ID
				found = true
			}
		}
	}
	if !found {
		return e.DisplayMetrics(ctx), fmt.Errorf("display %q not found", displayID)
	}
	e.activeDisplayMu.Lock()
	changed := e.activeDisplayID != resolvedID
	e.activeDisplayID = resolvedID
	e.activeDisplayMu.Unlock()
	if changed {
		e.invalidateStatusCache()
		e.invalidateDisplayCache()
		e.invalidateFrameCache()
		e.RestartStreams()
	}
	return e.DisplayMetrics(ctx), nil
}
func (e *Engine) RestartStreams() {
	if e == nil {
		return
	}
	e.hubMu.Lock()
	sh := e.streamHub
	e.hubMu.Unlock()
	if sh != nil {
		sh.RestartAll()
	}
}
func (e *Engine) AudioHub() *AudioHub {
	if e == nil {
		return nil
	}
	e.hubMu.Lock()
	defer e.hubMu.Unlock()
	if e.audioHub == nil {
		e.audioHub = NewAudioHub(nil)
	}
	return e.audioHub
}

type displayResizer interface {
	Resize(ctx context.Context, width, height int, scale float64) error
}

func (e *Engine) ResizeDisplay(ctx context.Context, width, height int, scale float64) (DisplayMetrics, bool, error) {
	if e == nil {
		return DisplayMetrics{}, false, errors.New("desktop engine unavailable")
	}
	if width < 640 {
		width = 640
	}
	if width > 7680 {
		width = 7680
	}
	if height < 480 {
		height = 480
	}
	if height > 4320 {
		height = 4320
	}
	if scale <= 0 {
		scale = 1.0
	}
	if scale > 3.0 {
		scale = 3.0
	}
	e.profileBoundsMu.Lock()
	e.profileMaxW = width
	e.profileMaxH = height
	e.profileScale = scale
	e.profileBoundsMu.Unlock()
	if e.vm != nil {
		if resizer, ok := e.vm.backend.(displayResizer); ok && e.vm.Status().Virtual && e.vm.Status().PowerState == PowerRunning {
			if err := resizer.Resize(ctx, width, height, scale); err != nil {
				return e.DisplayMetrics(ctx), false, err
			}
			e.invalidateStatusCache()
			e.invalidateDisplayCache()
			e.invalidateFrameCache()
			e.RestartStreams()
			return e.DisplayMetrics(ctx), true, nil
		}
	}
	return e.DisplayMetrics(ctx), false, nil
}
func (e *Engine) StreamProfileBounds() (maxW, maxH int, scale float64) {
	if e == nil {
		return 0, 0, 0
	}
	e.profileBoundsMu.RLock()
	defer e.profileBoundsMu.RUnlock()
	return e.profileMaxW, e.profileMaxH, e.profileScale
}
func (e *Engine) CurtainActive() bool {
	if e == nil {
		return false
	}
	e.curtainMu.Lock()
	defer e.curtainMu.Unlock()
	return e.curtainActive
}
func (e *Engine) SetCurtain(_ context.Context, enabled bool) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	e.curtainMu.Lock()
	defer e.curtainMu.Unlock()
	fn := e.curtainSetFn
	if fn == nil {
		fn = nativeSetCurtain
	}
	if err := fn(e.activeNativeDisplayID(), enabled, &e.savedBrightness); err != nil {
		return err
	}
	e.curtainActive = enabled
	return nil
}
func (e *Engine) LockScreen(ctx context.Context) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	fn := e.lockScreenFn
	if fn == nil {
		fn = nativeLockScreen
	}
	return fn(ctx)
}
func (e *Engine) WakeDisplay(_ context.Context) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	if runtime.GOOS == "darwin" {
		e.wakeMacDisplay(true)
		return nil
	}
	if runtime.GOOS == "linux" {
		wakeLinuxNativeDisplay()
		return nil
	}
	return nil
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
	if ev.Relative && normalizeInputKind(ev.Kind) == "move" {
		return ev
	}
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
// NotifyInputActivity wakes any active video stream capture backend on HID
// activity so idle-throttled capture returns to full 60fps in <16ms.
func (e *Engine) NotifyInputActivity() {
	if e == nil {
		return
	}
	e.hubMu.Lock()
	hub := e.streamHub
	e.hubMu.Unlock()
	if hub != nil {
		hub.NotifyInputActivity()
	}
}
func (e *Engine) SendInput(ctx context.Context, ev UnifiedInput) error {
	if e != nil && e.streamInputDisabled.Load() {
		return ErrInputDisabled
	}
	if err := e.prepareActive(ctx); err != nil {
		return err
	}
	e.NotifyInputActivity()
	e.invalidateFrameCache()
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
func (e *Engine) ReleaseAll(ctx context.Context) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	return e.SendInput(ctx, UnifiedInput{Kind: "release_all"})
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
var (
	webKeyLowerTable [128]string
	webKeyCodeTable  [128]string
)

func init() {
	for c := byte('A'); c <= 'Z'; c++ {
		lower := string(c + ('a' - 'A'))
		code := "Key" + string(c)
		webKeyLowerTable[c] = lower
		webKeyCodeTable[c] = code
		webKeyLowerTable[c+('a'-'A')] = lower
		webKeyCodeTable[c+('a'-'A')] = code
	}
	for c := byte('0'); c <= '9'; c++ {
		s := string(c)
		webKeyLowerTable[c] = s
		webKeyCodeTable[c] = "Digit" + s
	}
}

func asciiLowerTrimFast(raw string) string {
	s := strings.TrimSpace(raw)
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func normalizeInputKind(raw string) string {
	s := asciiLowerTrimFast(raw)
	switch s {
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
		return s
	}
}
func normalizeMouseButton(raw string) string {
	s := asciiLowerTrimFast(raw)
	switch s {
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
		return s
	}
}
func applyModifierList(mods *keyModifiers, list []string) {
	if mods == nil {
		return
	}
	for _, raw := range list {
		applyModifierToken(mods, strings.TrimSpace(raw))
	}
}
func applyModifierToken(mods *keyModifiers, p string) bool {
	switch len(p) {
	case 2:
		if strings.EqualFold(p, "os") {
			mods.Meta = true
			return true
		}
	case 3:
		switch {
		case strings.EqualFold(p, "cmd"), strings.EqualFold(p, "win"):
			mods.Meta = true
			return true
		case strings.EqualFold(p, "alt"), strings.EqualFold(p, "opt"):
			mods.Alt = true
			return true
		}
	case 4:
		switch {
		case strings.EqualFold(p, "meta"):
			mods.Meta = true
			return true
		case strings.EqualFold(p, "ctrl"):
			mods.Ctrl = true
			return true
		}
	case 5:
		switch {
		case strings.EqualFold(p, "super"):
			mods.Meta = true
			return true
		case strings.EqualFold(p, "shift"):
			mods.Shift = true
			return true
		}
	case 6:
		if strings.EqualFold(p, "option") {
			mods.Alt = true
			return true
		}
	case 7:
		switch {
		case strings.EqualFold(p, "command"):
			mods.Meta = true
			return true
		case strings.EqualFold(p, "control"):
			mods.Ctrl = true
			return true
		}
	}
	return false
}
func effectiveInputModifiers(ev UnifiedInput) keyModifiers {
	m := keyModifiers{Shift: ev.Shift, Ctrl: ev.Ctrl, Alt: ev.Alt, Meta: ev.Meta}
	if len(ev.Modifiers) > 0 {
		applyModifierList(&m, ev.Modifiers)
	}
	return m
}
func parseKeyComboMain(combo string) (mainKey string, mods keyModifiers) {
	rest := combo
	for {
		idx := strings.IndexByte(rest, '+')
		var raw string
		if idx >= 0 {
			raw = rest[:idx]
			rest = rest[idx+1:]
		} else {
			raw = rest
		}
		if p := strings.TrimSpace(raw); p != "" {
			switch {
			case strings.EqualFold(p, "cmd"), strings.EqualFold(p, "command"), strings.EqualFold(p, "meta"), strings.EqualFold(p, "super"), strings.EqualFold(p, "win"):
				mods.Meta = true
			case strings.EqualFold(p, "ctrl"), strings.EqualFold(p, "control"):
				mods.Ctrl = true
			case strings.EqualFold(p, "alt"), strings.EqualFold(p, "option"), strings.EqualFold(p, "opt"):
				mods.Alt = true
			case strings.EqualFold(p, "shift"):
				mods.Shift = true
			default:
				mainKey = p
			}
		}
		if idx < 0 {
			break
		}
	}
	return mainKey, mods
}
func parseKeyCombo(combo string) (parts []string, mainKey string, mods keyModifiers) {
	nParts := strings.Count(combo, "+") + 1
	parts = make([]string, 0, nParts)
	rest := combo
	for {
		idx := strings.IndexByte(rest, '+')
		var raw string
		if idx >= 0 {
			raw = rest[:idx]
			rest = rest[idx+1:]
		} else {
			raw = rest
		}
		if p := strings.TrimSpace(raw); p != "" {
			switch {
			case strings.EqualFold(p, "cmd"), strings.EqualFold(p, "command"), strings.EqualFold(p, "meta"), strings.EqualFold(p, "super"), strings.EqualFold(p, "win"):
				mods.Meta = true
			case strings.EqualFold(p, "ctrl"), strings.EqualFold(p, "control"):
				mods.Ctrl = true
			case strings.EqualFold(p, "alt"), strings.EqualFold(p, "option"), strings.EqualFold(p, "opt"):
				mods.Alt = true
			case strings.EqualFold(p, "shift"):
				mods.Shift = true
			default:
				mainKey = p
			}
			parts = append(parts, p)
		}
		if idx < 0 {
			break
		}
	}
	return parts, mainKey, mods
}
func normalizeWebKey(k string) (key, code string) {
	if len(k) == 1 {
		c := k[0]
		if c == ' ' {
			return " ", "Space"
		}
		if c < 128 && webKeyCodeTable[c] != "" {
			return webKeyLowerTable[c], webKeyCodeTable[c]
		}
		return k, k
	}
	s := strings.TrimSpace(k)
	switch len(s) {
	case 0:
		if k == " " {
			return " ", "Space"
		}
	case 2:
		if strings.EqualFold(s, "up") {
			return "ArrowUp", "ArrowUp"
		}
	case 3:
		switch {
		case strings.EqualFold(s, "esc"):
			return "Escape", "Escape"
		case strings.EqualFold(s, "tab"):
			return "Tab", "Tab"
		case strings.EqualFold(s, "del"):
			return "Delete", "Delete"
		case strings.EqualFold(s, "end"):
			return "End", "End"
		}
	case 4:
		switch {
		case strings.EqualFold(s, "down"):
			return "ArrowDown", "ArrowDown"
		case strings.EqualFold(s, "left"):
			return "ArrowLeft", "ArrowLeft"
		case strings.EqualFold(s, "home"):
			return "Home", "Home"
		}
	case 5:
		switch {
		case strings.EqualFold(s, "enter"):
			return "Enter", "Enter"
		case strings.EqualFold(s, "space"):
			return " ", "Space"
		case strings.EqualFold(s, "right"):
			return "ArrowRight", "ArrowRight"
		}
	case 6:
		switch {
		case strings.EqualFold(s, "return"):
			return "Enter", "Enter"
		case strings.EqualFold(s, "escape"):
			return "Escape", "Escape"
		case strings.EqualFold(s, "delete"):
			return "Delete", "Delete"
		case strings.EqualFold(s, "pageup"):
			return "PageUp", "PageUp"
		}
	case 7:
		if strings.EqualFold(s, "arrowup") {
			return "ArrowUp", "ArrowUp"
		}
	case 8:
		switch {
		case strings.EqualFold(s, "spacebar"):
			return " ", "Space"
		case strings.EqualFold(s, "pagedown"):
			return "PageDown", "PageDown"
		}
	case 9:
		switch {
		case strings.EqualFold(s, "backspace"):
			return "Backspace", "Backspace"
		case strings.EqualFold(s, "arrowdown"):
			return "ArrowDown", "ArrowDown"
		case strings.EqualFold(s, "arrowleft"):
			return "ArrowLeft", "ArrowLeft"
		}
	case 10:
		if strings.EqualFold(s, "arrowright") {
			return "ArrowRight", "ArrowRight"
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
		mainKey, mods := parseKeyComboMain(ev.Key)
		if mainKey == "" && ev.Code == "" {
			return nil, false
		}
		shift, ctrl, alt, meta := mods.Shift || evMods.Shift, mods.Ctrl || evMods.Ctrl, mods.Alt || evMods.Alt, mods.Meta || evMods.Meta
		k, code := normalizeWebKey(mainKey)
		zzSet(ev.Code != "", &code, ev.Code)
		down := map[string]any{"type": "keydown", "key": k, "code": code, "shift": shift, "ctrl": ctrl, "alt": alt, "meta": meta}
		up := map[string]any{"type": "keyup", "key": k, "code": code, "shift": shift, "ctrl": ctrl, "alt": alt, "meta": meta}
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
