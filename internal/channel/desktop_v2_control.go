package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const v2ControlReadLimit, v2MaxClipboardBytes, v2MaxClipboardImageBytes, v2MaxTypeTextRunes, v2ControlWriteTimeout, v2ControlMonitorInterval, v2InputDiscreteQueueCap, v2InputSendTimeout, errCodeControlHeld = 4 << 20, 256 << 10, 3 << 20, 4096, 5 * time.Second, 3 * time.Second, 64, 4 * time.Second, "control_held"

const (
	defaultV2CursorPollInterval = 120 * time.Millisecond
	v2CursorPollActiveInterval  = 20 * time.Millisecond
	v2CursorPollIdleInterval    = 250 * time.Millisecond
	v2CursorActiveWindow        = 1 * time.Second
)

var v2ClipboardWatchIntervalNative, v2ClipboardWatchIntervalPoll, v2CursorPollInterval = 250 * time.Millisecond, 650 * time.Millisecond, defaultV2CursorPollInterval

type V2FocusEditableMsg struct {
	Type     string `json:"type"`
	ID       uint64 `json:"id,omitempty"`
	Editable bool   `json:"editable"`
}

type desktopV2LocalHooks struct {
	streamHub       *desktop.StreamHub
	audioHub        *desktop.AudioHub
	transferDir     string
	sendInput       func(ctx context.Context, slot string, ev desktop.UnifiedInput) error
	focusedEditable func(ctx context.Context, slot string) (bool, bool)
	displayMetrics  func(ctx context.Context, slot string) desktop.DisplayMetrics
	permissions     func(ctx context.Context, slot string) V2PermissionsState
	frame           func(ctx context.Context, slot string, maxDim, quality int) (*desktop.FrameResult, error)
	clipboardGet    func(ctx context.Context, slot string) (string, error)
	clipboardSet    func(ctx context.Context, slot, text string) error
	clipboardGetPNG func(ctx context.Context, slot string) ([]byte, error)
	clipboardSetPNG func(ctx context.Context, slot string, pngData []byte) error
	cursorShape     func() (string, bool)
	switchDisplay   func(ctx context.Context, slot, displayID string) (desktop.DisplayMetrics, error)
	resizeDisplay   func(ctx context.Context, slot string, width, height int, scale float64) (desktop.DisplayMetrics, bool, error)
	setCurtain      func(ctx context.Context, slot string, enabled bool) error
	curtainActive   func(slot string) bool
	lockScreen      func(ctx context.Context) error
	wakeDisplay     func(ctx context.Context) error
	releaseAll      func(ctx context.Context, slot string) error
	refreshStream   func(slot string)
	osPassword      func() string
	qosFactory             func(opts desktop.QoSOptions) *desktop.QoSController
	writeTimeout           time.Duration
	dgramStallWarnTimeout  time.Duration
	dgramFirstFrameTimeout time.Duration
}

const headerClientTransportClass = "X-Pebble-Client-Transport"

func classifyTransportClass(r *http.Request) desktop.TransportClass {
	if r == nil {
		return desktop.TransportWAN
	}
	localClass := classifyDirectSocketTransport(r)
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("net")), "cellular") || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pebble-Client-Net")), "cellular") {
		localClass = desktop.MinTransportClass(localClass, desktop.TransportCellular)
	}
	if hinted, ok := desktop.ParseTransportClass(r.Header.Get(headerClientTransportClass)); ok {
		localClass = desktop.MinTransportClass(localClass, hinted)
	}
	return localClass
}
func classifyDirectSocketTransport(r *http.Request) desktop.TransportClass {
	if viaTailcat(r) {
		return desktop.TransportTailcat
	}
	if viaTailscale(r) {
		return desktop.TransportTailscale
	}
	if meta, ok := tunnel.PeerMetaFromContext(r.Context()); ok && meta.Scheme == "mesh" {
		switch meta.TransportClass {
		case tunnel.ClassLoopback, tunnel.ClassLAN:
			return desktop.TransportLAN
		case tunnel.ClassRelay:
			return desktop.TransportTailcat
		default:
			return desktop.TransportWAN
		}
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if zoneIdx := strings.IndexByte(host, '%'); zoneIdx >= 0 {
		host = host[:zoneIdx]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return desktop.TransportWAN
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return desktop.TransportTailscale
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || mesh.IsLocalSubnetIP(ip) {
		return desktop.TransportLAN
	}
	return desktop.TransportWAN
}
func mapDesktopErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if desktop.IsScreenRecordingDeniedError(err) {
		return ErrCodeScreenRecordingDenied
	}
	if desktop.IsAccessibilityDeniedError(err) {
		return ErrCodeAccessibilityDenied
	}
	if desktop.IsInputDisabledError(err) {
		return ErrCodeInputDisabled
	}
	if desktop.IsCaptureStalledError(err) {
		return ErrCodeCaptureStalled
	}
	if desktop.IsCaptureInterruptedError(err) {
		return ErrCodeCaptureInterrupted
	}
	var held *desktop.ErrControlHeld
	if errors.As(err, &held) {
		return errCodeControlHeld
	}
	var pe *peerHTTPError
	if errors.As(err, &pe) && strings.TrimSpace(pe.Code) != "" {
		return strings.TrimSpace(pe.Code)
	}
	if errors.Is(err, desktop.ErrMaxVirtualSlots) {
		return ErrCodeUnsupportedSlot
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, errCodeControlHeld):
		return errCodeControlHeld
	case strings.Contains(msg, ErrCodePeerViewDisabled):
		return ErrCodePeerViewDisabled
	case strings.Contains(msg, ErrCodePeerControlDisabled):
		return ErrCodePeerControlDisabled
	case strings.Contains(msg, ErrCodeSelfControlBlocked):
		return ErrCodeSelfControlBlocked
	case strings.Contains(msg, ErrCodeTooManyViewers):
		return ErrCodeTooManyViewers
	case strings.Contains(msg, ErrCodeUnsupportedSlot), strings.Contains(msg, "does not support dedicated virtual screens"), strings.Contains(msg, "invalid virtual screen slot"):
		return ErrCodeUnsupportedSlot
	case strings.Contains(msg, ErrCodeInputDisabled):
		return ErrCodeInputDisabled
	case strings.Contains(msg, ErrCodeInputOverloaded):
		return ErrCodeInputOverloaded
	case strings.Contains(msg, ErrCodeCaptureStalled):
		return ErrCodeCaptureStalled
	case strings.Contains(msg, ErrCodeCaptureInterrupted):
		return ErrCodeCaptureInterrupted
	case strings.Contains(msg, ErrCodeTargetOffline), strings.Contains(msg, "not connected"), strings.Contains(msg, "not configured"):
		return ErrCodeTargetOffline
	default:
		return ""
	}
}
func v2ErrorDetail(code string, err error) string {
	if err != nil {
		if msg := strings.TrimSpace(err.Error()); msg != "" {
			return msg
		}
	}
	return V2ErrorMessage(code)
}
func writeV2DisabledResponse(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "desktop v2 streaming is disabled on this server", "code": protocol.ErrCodeCapabilityUnsupported})
}
func readPeerErrorResponse(resp *http.Response) (code, msg string) {
	if resp == nil || resp.Body == nil {
		return "", ""
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err != nil || len(raw) == 0 {
		return "", ""
	}
	var payload struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &payload) == nil {
		return strings.TrimSpace(payload.Code), strings.TrimSpace(payload.Error)
	}
	return "", ""
}

type queuedInput struct {
	id               uint64
	event            desktop.UnifiedInput
	flushMove        *queuedInput
	isBlur, hasCoord bool
	enqueuedAt       time.Time
}
type inputDispatcher struct {
	ctx           context.Context
	cancel        context.CancelFunc
	sendFn        func(context.Context, desktop.UnifiedInput) error
	onResult      func(id uint64, isMove bool, err error)
	onEventResult func(id uint64, ev desktop.UnifiedInput, isMove, queueEmpty bool, err error)
	onSlowInput   func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error)
	sess          *desktop.InputSession
	mu            sync.Mutex
	pendingMove   *queuedInput
	moveWake      chan struct{}
	discreteCh    chan queuedInput
	blurPending   atomic.Bool
	done          chan struct{}
	closeOnce     sync.Once
}

func (d *inputDispatcher) SetSlowInputHook(fn func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error)) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.onSlowInput = fn
	d.mu.Unlock()
}

func newInputDispatcher(parentCtx context.Context, sendFn func(context.Context, desktop.UnifiedInput) error, onResult func(id uint64, isMove bool, err error)) *inputDispatcher {
	return newInputDispatcherWithEventResult(parentCtx, sendFn, onResult, nil)
}
func newInputDispatcherWithEventResult(parentCtx context.Context, sendFn func(context.Context, desktop.UnifiedInput) error, onResult func(id uint64, isMove bool, err error), onEventResult func(id uint64, ev desktop.UnifiedInput, isMove, queueEmpty bool, err error)) *inputDispatcher {
	ctx, cancel := context.WithCancel(parentCtx)
	d := &inputDispatcher{ctx: ctx, cancel: cancel, sendFn: sendFn, onResult: onResult, onEventResult: onEventResult, sess: desktop.NewInputSession(), moveWake: make(chan struct{}, 1), discreteCh: make(chan queuedInput, v2InputDiscreteQueueCap), done: make(chan struct{})}
	go d.run()
	return d
}
func (d *inputDispatcher) Enqueue(id uint64, ev desktop.UnifiedInput) bool {
	if d == nil {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	if kind == "blur" {
		d.clearPendingMove()
		select {
		case d.discreteCh <- queuedInput{id: id, event: ev, isBlur: true}:
		default:
			d.blurPending.Store(true)
			select {
			case d.moveWake <- struct{}{}:
			default:
			}
		}
		return true
	}
	now := time.Now()
	hasCoord := ev.X != nil || ev.Y != nil || ev.NX != nil || ev.NY != nil
	if kind == "move" || kind == "mouse_move" || kind == "mousemove" {
		d.mu.Lock()
		if ev.Relative && d.pendingMove != nil && d.pendingMove.event.Relative {
			ev.DX += d.pendingMove.event.DX
			ev.DY += d.pendingMove.event.DY
		}
		d.pendingMove = &queuedInput{id: id, event: ev, hasCoord: hasCoord, enqueuedAt: now}
		d.mu.Unlock()
		select {
		case d.moveWake <- struct{}{}:
		default:
		}
		return true
	}
	item := queuedInput{id: id, event: ev, hasCoord: hasCoord, enqueuedAt: now}
	var savedMove *queuedInput
	d.mu.Lock()
	if d.pendingMove != nil {
		if kind == "up" || kind == "mouse_up" || kind == "mouseup" || !hasCoord {
			item.flushMove = d.pendingMove
			savedMove = d.pendingMove
			d.pendingMove = nil
		} else {
			savedMove = d.pendingMove
			d.pendingMove = nil
		}
	}
	d.mu.Unlock()
	select {
	case d.discreteCh <- item:
		return true
	default:
		if savedMove != nil {
			d.mu.Lock()
			if d.pendingMove == nil {
				d.pendingMove = savedMove
			}
			d.mu.Unlock()
		}
		return false
	}
}
func (d *inputDispatcher) EnqueueBlur() {
	if d == nil {
		return
	}
	d.clearPendingMove()
	select {
	case d.discreteCh <- queuedInput{isBlur: true}:
	default:
		d.blurPending.Store(true)
		select {
		case d.moveWake <- struct{}{}:
		default:
		}
	}
}
func (d *inputDispatcher) clearPendingMove() {
	d.mu.Lock()
	d.pendingMove = nil
	d.mu.Unlock()
}
func (d *inputDispatcher) takePendingMove() *queuedInput {
	d.mu.Lock()
	mv := d.pendingMove
	d.pendingMove = nil
	d.mu.Unlock()
	return mv
}
func (d *inputDispatcher) sendWithTimeout(parent context.Context, ev desktop.UnifiedInput) error {
	if d.sendFn == nil {
		return nil
	}
	ictx, icancel := context.WithTimeout(parent, v2InputSendTimeout)
	defer icancel()
	return d.sendFn(ictx, ev)
}
func (d *inputDispatcher) releaseHeld(parent context.Context) {
	rels := d.sess.ReleaseEvents()
	if len(rels) == 0 || d.sendFn == nil {
		return
	}
	rctx, rcancel := context.WithTimeout(parent, 2*time.Second)
	defer rcancel()
	for _, ev := range rels {
		_ = d.sendFn(rctx, ev)
	}
}
func (d *inputDispatcher) processDiscrete(item queuedInput) {
	if item.isBlur {
		d.clearPendingMove()
		d.releaseHeld(d.ctx)
		if item.id != 0 {
			if d.onEventResult != nil {
				d.onEventResult(item.id, item.event, false, len(d.discreteCh) == 0, nil)
			} else if d.onResult != nil {
				d.onResult(item.id, false, nil)
			}
		}
		return
	}
	if item.flushMove != nil {
		d.processMove(*item.flushMove)
	}
	d.sess.Track(item.event)
	err := d.sendWithTimeout(d.ctx, item.event)
	d.reportSlowInput(item, err)
	if d.onEventResult != nil {
		d.onEventResult(item.id, item.event, false, len(d.discreteCh) == 0, err)
	} else if d.onResult != nil {
		d.onResult(item.id, false, err)
	}
}
func (d *inputDispatcher) processMove(item queuedInput) {
	err := d.sendWithTimeout(d.ctx, item.event)
	d.reportSlowInput(item, err)
	if d.onEventResult != nil {
		d.onEventResult(item.id, item.event, true, len(d.discreteCh) == 0, err)
	} else if d.onResult != nil {
		d.onResult(item.id, true, err)
	}
}
func (d *inputDispatcher) reportSlowInput(item queuedInput, err error) {
	if item.enqueuedAt.IsZero() {
		return
	}
	rttMs := time.Since(item.enqueuedAt).Milliseconds()
	if rttMs < desktopInputRTTWarnThresholdMs {
		return
	}
	d.mu.Lock()
	fn := d.onSlowInput
	d.mu.Unlock()
	if fn != nil {
		fn(item.event, rttMs, len(d.discreteCh), err)
	}
}
func (d *inputDispatcher) run() {
	defer close(d.done)
	for {
		select {
		case <-d.ctx.Done():
			return
		case item := <-d.discreteCh:
			d.processDiscrete(item)
			continue
		default:
		}
		if d.blurPending.Swap(false) {
			d.clearPendingMove()
			d.releaseHeld(d.ctx)
			continue
		}
		if mv := d.takePendingMove(); mv != nil {
			d.processMove(*mv)
			continue
		}
		select {
		case <-d.ctx.Done():
			return
		case item := <-d.discreteCh:
			d.processDiscrete(item)
		case <-d.moveWake:
		}
	}
}
func (d *inputDispatcher) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		d.cancel()
		<-d.done
		d.releaseHeld(context.Background())
	})
}
func displayMetricsToV2(m desktop.DisplayMetrics) V2DisplayMetrics {
	out := V2DisplayMetrics{
		LogicalX:        m.LogicalX,
		LogicalY:        m.LogicalY,
		LogicalWidth:    m.LogicalWidth,
		LogicalHeight:   m.LogicalHeight,
		PixelWidth:      m.PixelWidth,
		PixelHeight:     m.PixelHeight,
		ActiveDisplayID: m.ActiveDisplayID,
	}
	if len(m.Displays) > 0 {
		out.Displays = make([]V2DisplayInfo, len(m.Displays))
		for i, d := range m.Displays {
			out.Displays[i] = V2DisplayInfo{
				ID:            d.ID,
				Index:         d.Index,
				Name:          d.Name,
				Width:         d.Width,
				Height:        d.Height,
				LogicalWidth:  d.LogicalWidth,
				LogicalHeight: d.LogicalHeight,
				LogicalX:      d.LogicalX,
				LogicalY:      d.LogicalY,
				Primary:       d.Primary,
				Active:        d.Active,
			}
		}
	}
	return out
}
func v2DisplayMetricsEqual(a, b V2DisplayMetrics) bool {
	if a.LogicalX != b.LogicalX || a.LogicalY != b.LogicalY || a.LogicalWidth != b.LogicalWidth || a.LogicalHeight != b.LogicalHeight || a.PixelWidth != b.PixelWidth || a.PixelHeight != b.PixelHeight || a.ActiveDisplayID != b.ActiveDisplayID || len(a.Displays) != len(b.Displays) {
		return false
	}
	for i := range a.Displays {
		if a.Displays[i] != b.Displays[i] {
			return false
		}
	}
	return true
}
func v2DisplayMetricsMsgFrom(m V2DisplayMetrics) V2DisplayMetricsMsg {
	return V2DisplayMetricsMsg{
		Type:            "display_metrics",
		LogicalX:        m.LogicalX,
		LogicalY:        m.LogicalY,
		LogicalWidth:    m.LogicalWidth,
		LogicalHeight:   m.LogicalHeight,
		PixelWidth:      m.PixelWidth,
		PixelHeight:     m.PixelHeight,
		Displays:        m.Displays,
		ActiveDisplayID: m.ActiveDisplayID,
	}
}
func permissionsFromResponse(resp *desktop.PermissionsResponse) V2PermissionsState {
	out := V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	if resp == nil {
		return out
	}
	for _, it := range resp.Items {
		st := strings.TrimSpace(it.Status)
		if st == "" {
			continue
		}
		switch it.ID {
		case "screen_recording":
			out.ScreenRecording = st
		case "accessibility":
			out.Accessibility = st
		}
	}
	return out
}
func permissionsFromHostStatus(st desktop.HostStatus) V2PermissionsState {
	out := V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	if sr := strings.TrimSpace(st.ScreenRecording); sr != "" {
		out.ScreenRecording = sr
	}
	if ax := strings.TrimSpace(st.Accessibility); ax != "" {
		out.Accessibility = ax
	}
	return out
}
func v2ScreenStateFromCoord(sc desktop.ScreenState, target string) V2ScreenState {
	t := strings.TrimSpace(sc.Target)
	t = cmp.Or(t, target)
	owner := cmp.Or(strings.TrimSpace(sc.Owner), desktop.OwnerIdle)
	return V2ScreenState{Target: t, Owner: owner}
}
func (s *HTTPServer) localDisplayMetricsV2(ctx context.Context, eng *desktop.Engine, slot string) V2DisplayMetrics {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.displayMetrics != nil {
		return displayMetricsToV2(hooks.displayMetrics(ctx, slot))
	}
	if eng == nil {
		return V2DisplayMetrics{}
	}
	return displayMetricsToV2(eng.DisplayMetrics(ctx))
}
func (s *HTTPServer) localPermissionsV2(ctx context.Context, eng *desktop.Engine, slot string) V2PermissionsState {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.permissions != nil {
		return hooks.permissions(ctx, slot)
	}
	if eng == nil {
		return V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	}
	resp, err := eng.Permissions(ctx)
	if err != nil {
		return V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	}
	return permissionsFromResponse(resp)
}
func (s *HTTPServer) localSendInputV2(ctx context.Context, eng *desktop.Engine, slot string, ev desktop.UnifiedInput) error {
	if eng != nil && !eng.StreamInputEnabled() {
		return desktop.ErrInputDisabled
	}
	if hooks := s.v2LocalHooks; hooks != nil && hooks.sendInput != nil {
		return hooks.sendInput(ctx, slot, ev)
	}
	if eng == nil {
		return errors.New("desktop engine unavailable")
	}
	return eng.SendInput(ctx, ev)
}
func (s *HTTPServer) localFocusedEditableV2(ctx context.Context, eng *desktop.Engine, slot string) (bool, bool) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.focusedEditable != nil {
		return hooks.focusedEditable(ctx, slot)
	}
	if eng == nil {
		return false, false
	}
	return eng.FocusedElementEditable(ctx)
}
func shouldProbeEditableForEvent(ev desktop.UnifiedInput) bool {
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	switch kind {
	case "click", "double_click", "dblclick", "triple_click", "tripleclick", "up", "mouse_up", "mouseup":
		btn := strings.ToLower(strings.TrimSpace(ev.Button))
		return btn == "" || btn == "left"
	default:
		return false
	}
}
func (s *HTTPServer) localClipboardGet(ctx context.Context, eng *desktop.Engine, slot string) (string, error) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.clipboardGet != nil {
		return hooks.clipboardGet(ctx, slot)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var env []string
	if eng != nil {
		env = eng.Env()
	}
	return readLocalClipboardText(cctx, env)
}
func (s *HTTPServer) localClipboardSet(ctx context.Context, eng *desktop.Engine, slot, text string) error {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.clipboardSet != nil {
		return hooks.clipboardSet(ctx, slot, text)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var env []string
	if eng != nil {
		env = eng.Env()
	}
	return writeLocalClipboardText(cctx, env, text)
}
func (s *HTTPServer) localClipboardGetPNG(ctx context.Context, eng *desktop.Engine, slot string) ([]byte, error) {
	if hooks := s.v2LocalHooks; hooks != nil {
		if hooks.clipboardGetPNG != nil {
			return hooks.clipboardGetPNG(ctx, slot)
		}
		if hooks.clipboardGet != nil {
			return nil, nil
		}
	}
	data, supported, err := desktop.NativeClipboardGetPNG(v2MaxClipboardImageBytes)
	if !supported {
		return nil, nil
	}
	return data, err
}
func (s *HTTPServer) localClipboardSetPNG(ctx context.Context, eng *desktop.Engine, slot string, pngData []byte) error {
	if hooks := s.v2LocalHooks; hooks != nil {
		if hooks.clipboardSetPNG != nil {
			return hooks.clipboardSetPNG(ctx, slot, pngData)
		}
		if hooks.clipboardSet != nil {
			return errors.New("image clipboard is not supported on this platform")
		}
	}
	supported, err := desktop.NativeClipboardSetPNG(pngData)
	if !supported {
		return errors.New("image clipboard is not supported on this platform")
	}
	return err
}
func isValidPNG(data []byte) bool {
	return len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
}
func (s *HTTPServer) localCursorShape() (string, bool) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.cursorShape != nil {
		return hooks.cursorShape()
	}
	return desktop.NativeCursorShape()
}
func (s *HTTPServer) localSwitchDisplay(ctx context.Context, eng *desktop.Engine, slot, displayID string) (V2DisplayMetrics, error) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.switchDisplay != nil {
		m, err := hooks.switchDisplay(ctx, slot, displayID)
		return displayMetricsToV2(m), err
	}
	if eng == nil {
		return V2DisplayMetrics{}, errors.New("desktop engine unavailable")
	}
	m, err := eng.SwitchDisplay(ctx, displayID)
	return displayMetricsToV2(m), err
}
func (s *HTTPServer) localResizeDisplay(ctx context.Context, eng *desktop.Engine, slot string, width, height int, scale float64) (V2DisplayMetrics, bool, error) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.resizeDisplay != nil {
		m, resized, err := hooks.resizeDisplay(ctx, slot, width, height, scale)
		return displayMetricsToV2(m), resized, err
	}
	if eng == nil {
		return V2DisplayMetrics{}, false, errors.New("desktop engine unavailable")
	}
	m, resized, err := eng.ResizeDisplay(ctx, width, height, scale)
	return displayMetricsToV2(m), resized, err
}
func (s *HTTPServer) localSetCurtain(ctx context.Context, eng *desktop.Engine, slot string, enabled bool) error {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.setCurtain != nil {
		return hooks.setCurtain(ctx, slot, enabled)
	}
	if eng == nil {
		return errors.New("desktop engine unavailable")
	}
	return eng.SetCurtain(ctx, enabled)
}
func (s *HTTPServer) localCurtainActive(eng *desktop.Engine, slot string) bool {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.curtainActive != nil {
		return hooks.curtainActive(slot)
	}
	return eng != nil && eng.CurtainActive()
}
func (s *HTTPServer) localLockScreen(ctx context.Context, eng *desktop.Engine) error {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.lockScreen != nil {
		return hooks.lockScreen(ctx)
	}
	if eng == nil {
		return errors.New("desktop engine unavailable")
	}
	return eng.LockScreen(ctx)
}
func (s *HTTPServer) localWakeDisplay(ctx context.Context, eng *desktop.Engine) error {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.wakeDisplay != nil {
		return hooks.wakeDisplay(ctx)
	}
	if eng == nil {
		return errors.New("desktop engine unavailable")
	}
	return eng.WakeDisplay(ctx)
}
func (s *HTTPServer) localReleaseAll(ctx context.Context, eng *desktop.Engine, slot string) error {
	if eng != nil && !eng.StreamInputEnabled() {
		return desktop.ErrInputDisabled
	}
	if hooks := s.v2LocalHooks; hooks != nil && hooks.releaseAll != nil {
		return hooks.releaseAll(ctx, slot)
	}
	if eng == nil {
		return errors.New("desktop engine unavailable")
	}
	return eng.ReleaseAll(ctx)
}
func (s *HTTPServer) localRefreshStream(eng *desktop.Engine, slot string) {
	if hooks := s.v2LocalHooks; hooks != nil {
		if hooks.refreshStream != nil {
			hooks.refreshStream(slot)
			return
		}
		if hooks.streamHub != nil {
			hooks.streamHub.RestartAll()
			return
		}
	}
	if eng != nil {
		eng.RestartStreams()
	}
}
func (s *HTTPServer) lookupLocalOSPassword() string {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.osPassword != nil {
		return hooks.osPassword()
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil || svc == nil {
		return ""
	}
	items, err := svc.ListItems("", "", "")
	if err != nil || len(items) == 0 {
		return ""
	}
	selfID := strings.TrimSpace(s.selfHostID())
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	var fallbackID string
	for _, it := range items {
		isOSPass := strings.EqualFold(strings.TrimSpace(it.Subkind), "os_password") ||
			strings.EqualFold(strings.TrimSpace(it.Kind), "os_password") ||
			strings.EqualFold(strings.TrimSpace(it.Title), "os_password")
		if !isOSPass {
			continue
		}
		matchedHost := false
		for _, h := range it.Hosts {
			h = strings.TrimSpace(h)
			if h == "" {
				continue
			}
			if (selfID != "" && strings.EqualFold(h, selfID)) ||
				(hostname != "" && strings.EqualFold(h, hostname)) ||
				strings.EqualFold(h, "local") || strings.EqualFold(h, "localhost") {
				matchedHost = true
				break
			}
		}
		if matchedHost {
			if rev, rerr := svc.RevealItem(it.ID); rerr == nil && rev.Secret.Password != "" {
				return rev.Secret.Password
			}
		}
		if fallbackID == "" && len(it.Hosts) == 0 {
			fallbackID = it.ID
		}
	}
	if fallbackID != "" {
		if rev, rerr := svc.RevealItem(fallbackID); rerr == nil && rev.Secret.Password != "" {
			return rev.Secret.Password
		}
	}
	return ""
}
func readLocalClipboardText(ctx context.Context, extraEnv []string) (string, error) {
	if txt, supported, err := desktop.NativeClipboardGetText(v2MaxClipboardBytes); supported && err == nil {
		return txt, nil
	}
	env := desktop.ResolveClipboardEnv(extraEnv)
	runCmd := func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = env
		var out bytes.Buffer
		cmd.Stdout = &limitedWriter{w: &out, rem: v2MaxClipboardBytes}
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return out.String(), nil
	}
	switch runtime.GOOS {
	case "darwin":
		return runCmd("/usr/bin/pbpaste")
	case "linux":
		hasWayland := false
		for _, kv := range env {
			if strings.HasPrefix(kv, "WAYLAND_DISPLAY=") && len(kv) > len("WAYLAND_DISPLAY=") {
				hasWayland = true
				break
			}
		}
		if hasWayland {
			if _, err := exec.LookPath("wl-paste"); err == nil {
				if txt, rerr := runCmd("wl-paste", "--no-newline"); rerr == nil {
					return txt, nil
				}
			}
		}
		if _, err := exec.LookPath("xclip"); err == nil {
			if txt, rerr := runCmd("xclip", "-o", "-selection", "clipboard"); rerr == nil {
				return txt, nil
			}
		}
		if _, err := exec.LookPath("xsel"); err == nil {
			return runCmd("xsel", "--clipboard", "--output")
		}
		return "", errors.New("clipboard tool not available on this host")
	case "windows":
		if _, err := exec.LookPath("powershell"); err == nil {
			return runCmd("powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding = [Text.Encoding]::UTF8; Get-Clipboard -Raw")
		}
		return "", errors.New("clipboard tool not available on this host")
	default:
		return "", errors.New("clipboard read is not supported on this platform")
	}
}
func writeLocalClipboardText(ctx context.Context, extraEnv []string, text string) error {
	if supported, err := desktop.NativeClipboardSetText(text); supported && err == nil {
		return nil
	}
	env := desktop.ResolveClipboardEnv(extraEnv)
	runCmd := func(detachOutput bool, name string, args ...string) error {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env, cmd.Stdin = env, strings.NewReader(text)
		if detachOutput {
			if devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
				defer devNull.Close()
				cmd.Stdout, cmd.Stderr = devNull, devNull
			}
		}
		return cmd.Run()
	}
	switch runtime.GOOS {
	case "darwin":
		return runCmd(false, "/usr/bin/pbcopy")
	case "linux":
		hasWayland := false
		for _, kv := range env {
			if strings.HasPrefix(kv, "WAYLAND_DISPLAY=") && len(kv) > len("WAYLAND_DISPLAY=") {
				hasWayland = true
				break
			}
		}
		if hasWayland {
			if _, err := exec.LookPath("wl-copy"); err == nil {
				if werr := runCmd(true, "wl-copy"); werr == nil {
					return nil
				}
			}
		}
		if _, err := exec.LookPath("xsel"); err == nil {
			if werr := runCmd(true, "xsel", "--clipboard", "--input"); werr == nil {
				return nil
			}
		}
		if _, err := exec.LookPath("xclip"); err == nil {
			return runCmd(true, "xclip", "-i", "-selection", "clipboard")
		}
		return errors.New("clipboard tool not available on this host")
	case "windows":
		if _, err := exec.LookPath("powershell"); err == nil {
			return runCmd(false, "powershell", "-NoProfile", "-Command", "[Console]::InputEncoding = [Text.Encoding]::UTF8; $input | Set-Clipboard")
		}
		return errors.New("clipboard tool not available on this host")
	default:
		return errors.New("clipboard write is not supported on this platform")
	}
}
func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

type limitedWriter struct {
	w   io.Writer
	rem int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.rem <= 0 {
		return len(p), nil
	}
	n := len(p)
	zzSet(n > l.rem, &n, l.rem)
	_, err := l.w.Write(p[:n])
	l.rem -= n
	if err != nil {
		return n, err
	}
	return len(p), nil
}
func watchWSReset(ctx context.Context, cancel context.CancelFunc, resetCh <-chan struct{}, conn *websocket.Conn) {
	go func() {
		select {
		case <-resetCh:
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = conn.Close(websocket.StatusPolicyViolation, "token rotated")
			}()
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
			cancel()
		case <-ctx.Done():
		}
	}()
}
func (s *HTTPServer) handleDesktopV2ControlWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	resetCh := s.sseResetChan()
	select {
	case <-resetCh:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token rotated"})
		return
	default:
	}
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/control", false, true) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2ControlReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchWSReset(ctx, cancel, resetCh, conn)
	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	canonicalTarget, clientID := desktop.CanonicalTarget(target, selfHostID), desktopClientIDFromRequest(r, "")
	if s.isSelfControlTarget(r, target) {
		s.serveSelfControlReadOnlyV2ControlWS(ctx, conn, target, canonicalTarget)
		return
	}
	if spec.IsLocalFor(selfHostID) {
		s.serveLocalDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec.VirtualSlot, false, clientID)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		s.servePeerDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID)
		return
	}
	s.serveNodeDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID)
}
func (s *HTTPServer) handlePeerDesktopV2ControlWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": V2ErrorMessage(ErrCodePeerViewDisabled), "code": ErrCodePeerViewDisabled})
		return
	}
	resetCh := s.sseResetChan()
	select {
	case <-resetCh:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token rotated"})
		return
	default:
	}
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/control", false, true) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2ControlReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchWSReset(ctx, cancel, resetCh, conn)
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	if slot == "" {
		if rawTarget := strings.TrimSpace(r.URL.Query().Get("target")); rawTarget != "" {
			slot = desktop.ParseTarget(rawTarget).VirtualSlot
		}
	}
	selfHostID, target := s.selfHostID(), "local"
	zzSet(slot != "", &target, "virtual:"+slot)
	canonicalTarget, clientID := desktop.CanonicalTarget(target, selfHostID), desktopClientIDFromRequest(r, "")
	s.serveLocalDesktopV2ControlWS(ctx, conn, target, canonicalTarget, slot, true, clientID)
}

type v2ControlClientEnvelope struct {
	V2ControlClientMsg
	ClientID string `json:"clientId,omitempty"`
}

func (s *HTTPServer) serveSelfControlReadOnlyV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string) {
	var writeMu sync.Mutex
	writeJSONMsg := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2ControlWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	coordTarget, perms := s.normalizeCoordTarget(target), V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	var metrics V2DisplayMetrics
	spec := desktop.ParseTarget(target)
	if spec.IsLocalFor(s.selfHostID()) {
		if eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot); err == nil {
			sctx, scancel := context.WithTimeout(ctx, 500*time.Millisecond)
			metrics = s.localDisplayMetricsV2(sctx, eng, spec.VirtualSlot)
			perms = s.localPermissionsV2(sctx, eng, spec.VirtualSlot)
			scancel()
		}
	}
	targetState := "live"
	if strings.EqualFold(perms.ScreenRecording, "denied") {
		targetState = "permission_denied"
	}
	hello := V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, Platform: runtime.GOOS, TargetState: targetState, InputEnabled: false, SelfControl: true, DisplayMetrics: metrics, Permissions: perms, Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(coordTarget), target)}
	if err := writeJSONMsg(hello); err != nil {
		return
	}
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			return
		}
		var msg v2ControlClientEnvelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "ping":
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
		case "input", "switch_display", "resize_display", "curtain", "session_options", "wake_unlock", "type_text", "release_all":
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
		case "clipboard_set":
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
		}
	}
}
func (s *HTTPServer) serveLocalDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget, slot string, peerMode bool, clientID string) {
	coordTarget := s.normalizeCoordTarget(target)
	var clientIDMu sync.RWMutex
	activeClientID := strings.TrimSpace(clientID)
	getClientID := func() string {
		clientIDMu.RLock()
		defer clientIDMu.RUnlock()
		return activeClientID
	}
	resolveClientID := func(msgClientID string) string {
		if id := strings.TrimSpace(msgClientID); id != "" {
			clientIDMu.Lock()
			activeClientID = id
			clientIDMu.Unlock()
			return id
		}
		return getClientID()
	}
	var writeMu sync.Mutex
	writeJSONMsg := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2ControlWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		code = cmp.Or(code, ErrCodeUnsupportedSlot)
		_ = writeJSONMsg(NewV2ErrorMsg(code, err.Error()))
		_ = conn.Close(websocket.StatusUnsupportedData, "unsupported slot")
		return
	}
	initCtx, initCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	metrics, perms := s.localDisplayMetricsV2(initCtx, eng, slot), s.localPermissionsV2(initCtx, eng, slot)
	initCancel()
	targetState := "live"
	if vst := eng.VirtualStatus(); vst.Virtual && vst.PowerState != "" && vst.PowerState != desktop.PowerRunning {
		targetState = string(vst.PowerState)
	} else if strings.EqualFold(perms.ScreenRecording, "denied") {
		targetState = "permission_denied"
	}
	curtainActive := s.localCurtainActive(eng, slot)
	inputEnabled, screenState := eng.StreamInputEnabled() && (!peerMode || s.peerDesktopControlAllowed()), v2ScreenStateFromCoord(s.desktopCoord().ScreenState(coordTarget), target)
	screenState.CurtainActive = curtainActive
	var metricsMu sync.RWMutex
	curMetrics := metrics
	getMetrics := func() V2DisplayMetrics {
		metricsMu.RLock()
		defer metricsMu.RUnlock()
		return curMetrics
	}
	setMetrics := func(m V2DisplayMetrics) {
		metricsMu.Lock()
		curMetrics = m
		metricsMu.Unlock()
	}
	hello := V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, Platform: runtime.GOOS, TargetState: targetState, DisplayMetrics: metrics, Displays: metrics.Displays, ActiveDisplayID: metrics.ActiveDisplayID, InputEnabled: inputEnabled, CurtainActive: curtainActive, Permissions: perms, Screen: screenState}
	if err := writeJSONMsg(hello); err != nil {
		return
	}
	var curtainEnabledBySession atomic.Bool
	var lockOnDisconnect atomic.Bool
	defer func() {
		if curtainEnabledBySession.Load() {
			dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.localSetCurtain(dctx, eng, slot, false)
			dcancel()
		}
		if lockOnDisconnect.Load() && eng.StreamInputEnabled() && (!peerMode || s.peerDesktopControlAllowed()) {
			lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.localLockScreen(lctx, eng)
			lcancel()
		}
	}()
	monitorWakeCh := make(chan struct{}, 1)
	triggerMonitor := func() {
		select {
		case monitorWakeCh <- struct{}{}:
		default:
		}
	}
	go func() {
		ticker := time.NewTicker(v2ControlMonitorInterval)
		defer ticker.Stop()
		var hubSubID uint64
		var hubEvCh <-chan hub.Event
		if s.hub != nil {
			hubSubID, hubEvCh = s.hub.Subscribe()
			defer s.hub.Unsubscribe(hubSubID)
		}
		lastMetrics, lastPerms, lastScreen := metrics, perms, screenState
		checkOnce := func() {
			pctx, pcancel := context.WithTimeout(ctx, 500*time.Millisecond)
			nextMetrics, nextPerms := s.localDisplayMetricsV2(pctx, eng, slot), s.localPermissionsV2(pctx, eng, slot)
			pcancel()
			if !v2DisplayMetricsEqual(nextMetrics, lastMetrics) && (nextMetrics.LogicalWidth > 0 || nextMetrics.PixelWidth > 0) {
				lastMetrics = nextMetrics
				setMetrics(nextMetrics)
				_ = writeJSONMsg(v2DisplayMetricsMsgFrom(nextMetrics))
			}
			if nextPerms != lastPerms {
				prevSR := lastPerms.ScreenRecording
				lastPerms = nextPerms
				_ = writeJSONMsg(V2PermissionsMsg{Type: "permissions", ScreenRecording: nextPerms.ScreenRecording, Accessibility: nextPerms.Accessibility})
				if strings.EqualFold(nextPerms.ScreenRecording, "denied") && !strings.EqualFold(prevSR, "denied") {
					_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", State: "permission_denied", Code: ErrCodeScreenRecordingDenied, Error: V2ErrorMessage(ErrCodeScreenRecordingDenied)})
				} else if !strings.EqualFold(nextPerms.ScreenRecording, "denied") && strings.EqualFold(prevSR, "denied") {
					_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", State: "live"})
				}
			}
			nextScreen := v2ScreenStateFromCoord(s.desktopCoord().ScreenState(coordTarget), target)
			nextScreen.CurtainActive = s.localCurtainActive(eng, slot)
			if nextScreen != lastScreen {
				lastScreen = nextScreen
				_ = writeJSONMsg(V2ScreenStateMsg{Type: "screen_state", Target: nextScreen.Target, Owner: nextScreen.Owner, CurtainActive: nextScreen.CurtainActive})
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkOnce()
			case <-monitorWakeCh:
				checkOnce()
			case ev, ok := <-hubEvCh:
				if !ok {
					hubEvCh = nil
					continue
				}
				if ev.Type == "desktop" || ev.Type == "desktop_target" || ev.Type == "nodes_changed" {
					checkOnce()
				}
			}
		}
	}()
	var lastInputAt atomic.Int64
	cursorWakeCh := make(chan struct{}, 1)
	noteCursorActivity := func() {
		lastInputAt.Store(time.Now().UnixNano())
		select {
		case cursorWakeCh <- struct{}{}:
		default:
		}
	}
	canWatchCursor := (s.v2LocalHooks != nil && s.v2LocalHooks.cursorShape != nil) || (s.v2LocalHooks == nil && desktop.NativeCursorShapeSupported())
	if canWatchCursor {
		go func() {
			customOverride := v2CursorPollInterval != defaultV2CursorPollInterval && v2CursorPollInterval > 0
			nextInterval := func() time.Duration {
				if customOverride {
					return v2CursorPollInterval
				}
				if ts := lastInputAt.Load(); ts > 0 && time.Since(time.Unix(0, ts)) < v2CursorActiveWindow {
					return v2CursorPollActiveInterval
				}
				return v2CursorPollIdleInterval
			}
			timer := time.NewTimer(nextInterval())
			defer timer.Stop()
			lastShape := ""
			for {
				select {
				case <-ctx.Done():
					return
				case <-cursorWakeCh:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(nextInterval())
					continue
				case <-timer.C:
				}
				shape, ok := s.localCursorShape()
				if ok && shape != "" && shape != lastShape {
					lastShape = shape
					_ = writeJSONMsg(V2CursorShapeMsg{Type: "cursor_shape", Shape: shape})
				}
				timer.Reset(nextInterval())
			}
		}()
	}
	var clipSyncMu sync.Mutex
	var lastSyncedClipPNG []byte
	lastSyncedClipText, lastClipChangeCount, hasHookClipGet := "", int64(-1), s.v2LocalHooks != nil && (s.v2LocalHooks.clipboardGet != nil || s.v2LocalHooks.clipboardGetPNG != nil)
	useNativeClipWatch, canWatchClip := s.v2LocalHooks == nil && desktop.NativeClipboardSupported(), (!peerMode || s.peerDesktopViewAllowed()) && (s.v2LocalHooks == nil || hasHookClipGet)
	if canWatchClip {
		if useNativeClipWatch {
			if cc, ok := desktop.NativeClipboardChangeCount(); ok {
				lastClipChangeCount = cc
			} else {
				useNativeClipWatch = false
			}
		}
		go func() {
			seedCtx, seedCancel := context.WithTimeout(ctx, 400*time.Millisecond)
			if seedTxt, serr := s.localClipboardGet(seedCtx, eng, slot); serr == nil {
				if len(seedTxt) > v2MaxClipboardBytes {
					seedTxt = truncateUTF8Bytes(seedTxt, v2MaxClipboardBytes)
				}
				clipSyncMu.Lock()
				if lastSyncedClipText == "" {
					lastSyncedClipText = seedTxt
				}
				clipSyncMu.Unlock()
			}
			if seedPNG, perr := s.localClipboardGetPNG(seedCtx, eng, slot); perr == nil && len(seedPNG) > 0 && len(seedPNG) <= v2MaxClipboardImageBytes {
				clipSyncMu.Lock()
				if len(lastSyncedClipPNG) == 0 {
					lastSyncedClipPNG = append([]byte(nil), seedPNG...)
				}
				clipSyncMu.Unlock()
			}
			seedCancel()
			interval := zzPick(useNativeClipWatch, v2ClipboardWatchIntervalNative, v2ClipboardWatchIntervalPoll)
			zzSet(interval <= 0, &interval, 250*time.Millisecond)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				if peerMode && !s.peerDesktopViewAllowed() {
					continue
				}
				if useNativeClipWatch {
					cc, ok := desktop.NativeClipboardChangeCount()
					if !ok {
						continue
					}
					clipSyncMu.Lock()
					unchanged := cc == lastClipChangeCount
					zzSet(!unchanged, &lastClipChangeCount, cc)
					clipSyncMu.Unlock()
					if unchanged {
						continue
					}
				}
				ctxt, ccancel := context.WithTimeout(ctx, 1200*time.Millisecond)
				pngBytes, perr := s.localClipboardGetPNG(ctxt, eng, slot)
				if perr == nil && len(pngBytes) > 0 && len(pngBytes) <= v2MaxClipboardImageBytes {
					ccancel()
					clipSyncMu.Lock()
					samePNG := bytes.Equal(pngBytes, lastSyncedClipPNG)
					if !samePNG {
						lastSyncedClipPNG = append([]byte(nil), pngBytes...)
					}
					clipSyncMu.Unlock()
					if !samePNG {
						_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: 0, OK: true, MIME: "image/png", ImageBase64: base64.StdEncoding.EncodeToString(pngBytes), Auto: true})
					}
					continue
				}
				txt, cerr := s.localClipboardGet(ctxt, eng, slot)
				ccancel()
				if cerr != nil || txt == "" {
					continue
				}
				if len(txt) > v2MaxClipboardBytes {
					txt = truncateUTF8Bytes(txt, v2MaxClipboardBytes)
				}
				clipSyncMu.Lock()
				same := txt == lastSyncedClipText
				zzSet(!same, &lastSyncedClipText, txt)
				clipSyncMu.Unlock()
				if same {
					continue
				}
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: 0, OK: true, Text: txt, MIME: "text/plain", Auto: true})
			}
		}()
	}
	var editableProbeSeq atomic.Uint64
	dispatcher := newInputDispatcherWithEventResult(ctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		if peerMode && !s.peerDesktopControlAllowed() {
			return errors.New(ErrCodePeerControlDisabled)
		}
		if err := s.desktopCoord().AllowManualInput(coordTarget, getClientID()); err != nil {
			return err
		}
		return s.localSendInputV2(ictx, eng, slot, ev)
	},
		nil,
		func(id uint64, ev desktop.UnifiedInput, isMove, queueEmpty bool, err error) {
			if err != nil {
				code := mapDesktopErrorCode(err)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				return
			}
			if !isMove && id > 0 {
				// Emit input_ack immediately (<1ms after HID injection) without waiting for AX editable focus probe.
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: true})
				if shouldProbeEditableForEvent(ev) {
					seq := editableProbeSeq.Add(1)
					go func(ackID, mySeq uint64, waitFocus bool) {
						if waitFocus {
							timer := time.NewTimer(25 * time.Millisecond)
							select {
							case <-ctx.Done():
								timer.Stop()
								return
							case <-timer.C:
							}
						}
						if editableProbeSeq.Load() == mySeq {
							pctx, pcancel := context.WithTimeout(ctx, 150*time.Millisecond)
							if editable, known := s.localFocusedEditableV2(pctx, eng, slot); known {
								_ = writeJSONMsg(V2FocusEditableMsg{Type: v2wire.MsgTypeFocusEditable, ID: ackID, Editable: editable})
							}
							pcancel()
						}
					}(id, seq, queueEmpty)
				}
			}
		},
	)
	inputRTTLimiter := newDiagRateLimiter(desktopInputRTTMinInterval)
	dispatcher.SetSlowInputHook(func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
		if inputRTTLimiter.Allow(time.Now()) {
			s.logDesktopInputRTT(target, ev.Kind, rttMs, queueDepth, err)
		}
	})
	defer dispatcher.Close()
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			return
		}
		var msg v2ControlClientEnvelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "ping":
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
		case "blur":
			dispatcher.EnqueueBlur()
		case "input":
			if msg.Event == nil {
				if msg.ID > 0 {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Error: "missing input event"})
				}
				continue
			}
			if peerMode && !s.peerDesktopControlAllowed() {
				if b := s.DesktopMeshBridge(); b != nil {
					b.inputDenied.Add(1)
				}
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			effectiveClientID := resolveClientID(msg.ClientID)
			if err := s.desktopCoord().AllowManualInput(coordTarget, effectiveClientID); err != nil {
				if peerMode {
					if b := s.DesktopMeshBridge(); b != nil {
						b.inputDenied.Add(1)
					}
				}
				code := mapDesktopErrorCode(err)
				code = cmp.Or(code, errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			noteCursorActivity()
			ev := v2EventToUnified(*msg.Event, getMetrics())
			if !dispatcher.Enqueue(msg.ID, ev) {
				if peerMode {
					if b := s.DesktopMeshBridge(); b != nil {
						b.inputDenied.Add(1)
					}
				}
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			} else if peerMode {
				if b := s.DesktopMeshBridge(); b != nil {
					b.inputHandled.Add(1)
				}
			}
		case "clipboard_get":
			if peerMode && !s.peerDesktopViewAllowed() {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodePeerViewDisabled, Error: V2ErrorMessage(ErrCodePeerViewDisabled)})
				continue
			}
			reqMIME := strings.ToLower(strings.TrimSpace(msg.MIME))
			if reqMIME == "image/png" {
				pngBytes, perr := s.localClipboardGetPNG(ctx, eng, slot)
				if perr != nil {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: perr.Error()})
					continue
				}
				if len(pngBytes) > v2MaxClipboardImageBytes {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: "clipboard_too_large", Error: "clipboard image exceeds 3 MiB limit"})
					continue
				}
				clipSyncMu.Lock()
				if len(pngBytes) > 0 {
					lastSyncedClipPNG = append([]byte(nil), pngBytes...)
				}
				if useNativeClipWatch {
					if cc, ok := desktop.NativeClipboardChangeCount(); ok {
						lastClipChangeCount = cc
					}
				}
				clipSyncMu.Unlock()
				b64 := ""
				if len(pngBytes) > 0 {
					b64 = base64.StdEncoding.EncodeToString(pngBytes)
				}
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, MIME: "image/png", ImageBase64: b64})
				continue
			}
			txt, cerr := s.localClipboardGet(ctx, eng, slot)
			if cerr != nil {
				if reqMIME == "" {
					if pngBytes, perr := s.localClipboardGetPNG(ctx, eng, slot); perr == nil && len(pngBytes) > 0 && len(pngBytes) <= v2MaxClipboardImageBytes {
						clipSyncMu.Lock()
						lastSyncedClipPNG = append([]byte(nil), pngBytes...)
						if useNativeClipWatch {
							if cc, ok := desktop.NativeClipboardChangeCount(); ok {
								lastClipChangeCount = cc
							}
						}
						clipSyncMu.Unlock()
						_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, MIME: "image/png", ImageBase64: base64.StdEncoding.EncodeToString(pngBytes)})
						continue
					}
				}
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: cerr.Error()})
				continue
			}
			if txt == "" && reqMIME == "" {
				if pngBytes, perr := s.localClipboardGetPNG(ctx, eng, slot); perr == nil && len(pngBytes) > 0 && len(pngBytes) <= v2MaxClipboardImageBytes {
					clipSyncMu.Lock()
					lastSyncedClipPNG = append([]byte(nil), pngBytes...)
					if useNativeClipWatch {
						if cc, ok := desktop.NativeClipboardChangeCount(); ok {
							lastClipChangeCount = cc
						}
					}
					clipSyncMu.Unlock()
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, MIME: "image/png", ImageBase64: base64.StdEncoding.EncodeToString(pngBytes)})
					continue
				}
			}
			if len(txt) > v2MaxClipboardBytes {
				txt = truncateUTF8Bytes(txt, v2MaxClipboardBytes)
			}
			clipSyncMu.Lock()
			if lastSyncedClipText = txt; useNativeClipWatch {
				if cc, ok := desktop.NativeClipboardChangeCount(); ok {
					lastClipChangeCount = cc
				}
			}
			clipSyncMu.Unlock()
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, Text: txt, MIME: "text/plain"})
		case "clipboard_set":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			effectiveClientID := resolveClientID(msg.ClientID)
			if err := s.desktopCoord().AllowManualInput(coordTarget, effectiveClientID); err != nil {
				code := mapDesktopErrorCode(err)
				code = cmp.Or(code, errCodeControlHeld)
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			reqMIME := strings.ToLower(strings.TrimSpace(msg.MIME))
			if reqMIME == "image/png" || (strings.TrimSpace(msg.ImageBase64) != "" && msg.Text == "") {
				pngBytes, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(msg.ImageBase64))
				if derr != nil || !isValidPNG(pngBytes) {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: "invalid_clipboard_image", Error: "clipboard image must be valid base64-encoded PNG"})
					continue
				}
				if len(pngBytes) > v2MaxClipboardImageBytes {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: "clipboard_too_large", Error: "clipboard image exceeds 3 MiB limit"})
					continue
				}
				clipSyncMu.Lock()
				lastSyncedClipPNG = append([]byte(nil), pngBytes...)
				clipSyncMu.Unlock()
				if cerr := s.localClipboardSetPNG(ctx, eng, slot, pngBytes); cerr != nil {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: cerr.Error()})
					continue
				}
				if useNativeClipWatch {
					if cc, ok := desktop.NativeClipboardChangeCount(); ok {
						clipSyncMu.Lock()
						lastClipChangeCount = cc
						clipSyncMu.Unlock()
					}
				}
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, MIME: "image/png"})
				continue
			}
			if len(msg.Text) > v2MaxClipboardBytes {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: "clipboard_too_large", Error: "clipboard text exceeds 256 KiB limit"})
				continue
			}
			clipSyncMu.Lock()
			lastSyncedClipText = msg.Text
			clipSyncMu.Unlock()
			if cerr := s.localClipboardSet(ctx, eng, slot, msg.Text); cerr != nil {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: cerr.Error()})
				continue
			}
			if useNativeClipWatch {
				if cc, ok := desktop.NativeClipboardChangeCount(); ok {
					clipSyncMu.Lock()
					lastClipChangeCount = cc
					clipSyncMu.Unlock()
				}
			}
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: true, MIME: "text/plain"})
		case "switch_display":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			nextM, serr := s.localSwitchDisplay(ctx, eng, slot, strings.TrimSpace(msg.DisplayID))
			if serr != nil {
				code := mapDesktopErrorCode(serr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, serr)})
				continue
			}
			setMetrics(nextM)
			_ = writeJSONMsg(v2DisplayMetricsMsgFrom(nextM))
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
			triggerMonitor()
		case "resize_display":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			nextM, _, rerr := s.localResizeDisplay(ctx, eng, slot, msg.Width, msg.Height, msg.Scale)
			if rerr != nil {
				code := mapDesktopErrorCode(rerr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, rerr)})
				continue
			}
			if nextM.LogicalWidth > 0 || nextM.PixelWidth > 0 {
				setMetrics(nextM)
				_ = writeJSONMsg(v2DisplayMetricsMsgFrom(nextM))
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		case "curtain":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			enabled := msg.Enabled != nil && *msg.Enabled
			if cerr := s.localSetCurtain(ctx, eng, slot, enabled); cerr != nil {
				code := mapDesktopErrorCode(cerr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, cerr)})
				continue
			}
			curtainEnabledBySession.Store(enabled)
			nextScreen := v2ScreenStateFromCoord(s.desktopCoord().ScreenState(coordTarget), target)
			nextScreen.CurtainActive = s.localCurtainActive(eng, slot)
			_ = writeJSONMsg(V2ScreenStateMsg{Type: "screen_state", Target: nextScreen.Target, Owner: nextScreen.Owner, CurtainActive: nextScreen.CurtainActive})
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		case "session_options":
			if peerMode && !s.peerDesktopControlAllowed() {
				if msg.ID > 0 {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				}
				continue
			}
			if !eng.StreamInputEnabled() {
				if msg.ID > 0 {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				}
				continue
			}
			if msg.LockOnDisconnect != nil {
				lockOnDisconnect.Store(*msg.LockOnDisconnect)
			}
			if msg.ID > 0 {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
			}
		case "wake_unlock":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if werr := s.localWakeDisplay(ctx, eng); werr != nil {
				code := mapDesktopErrorCode(werr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, werr)})
				continue
			}
			if pw := s.lookupLocalOSPassword(); pw != "" {
				if terr := s.localSendInputV2(ctx, eng, slot, desktop.UnifiedInput{Kind: "text", Text: pw}); terr != nil {
					code := mapDesktopErrorCode(terr)
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: "failed to inject unlock credentials"})
					continue
				}
				if kerr := s.localSendInputV2(ctx, eng, slot, desktop.UnifiedInput{Kind: "key", Key: "Enter"}); kerr != nil {
					code := mapDesktopErrorCode(kerr)
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: "failed to submit unlock credentials"})
					continue
				}
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		case "type_text":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if msg.Text == "" || utf8.RuneCountInString(msg.Text) > v2MaxTypeTextRunes {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: "invalid_input", Error: "text must be between 1 and 4096 characters"})
				continue
			}
			if terr := s.localSendInputV2(ctx, eng, slot, desktop.UnifiedInput{Kind: "text", Text: msg.Text}); terr != nil {
				code := mapDesktopErrorCode(terr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, terr)})
				continue
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		case "release_all":
			if peerMode && !s.peerDesktopControlAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if !eng.StreamInputEnabled() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			dispatcher.EnqueueBlur()
			if rerr := s.localReleaseAll(ctx, eng, slot); rerr != nil {
				code := mapDesktopErrorCode(rerr)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, rerr)})
				continue
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		case "refresh_stream":
			if peerMode && !s.peerDesktopViewAllowed() {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerViewDisabled, Error: V2ErrorMessage(ErrCodePeerViewDisabled)})
				continue
			}
			s.localRefreshStream(eng, slot)
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: true})
		}
	}
}
func v2EventToUnified(ev V2InputEvent, metrics V2DisplayMetrics) desktop.UnifiedInput {
	u := v2InputEventToUnified(ev, metrics)
	if u.X == nil && ev.NX != nil && ev.NY != nil && isFinite(*ev.NX) && isFinite(*ev.NY) {
		nx, ny := clampFloat64(*ev.NX, 0, 1), clampFloat64(*ev.NY, 0, 1)
		u.NX, u.NY = &nx, &ny
	}
	if u.FromX == nil && ev.FromNX != nil && ev.FromNY != nil && isFinite(*ev.FromNX) && isFinite(*ev.FromNY) {
		nx, ny := clampFloat64(*ev.FromNX, 0, 1), clampFloat64(*ev.FromNY, 0, 1)
		u.FromNX, u.FromNY = &nx, &ny
	}
	if u.ToX == nil && ev.ToNX != nil && ev.ToNY != nil && isFinite(*ev.ToNX) && isFinite(*ev.ToNY) {
		nx, ny := clampFloat64(*ev.ToNX, 0, 1), clampFloat64(*ev.ToNY, 0, 1)
		u.ToNX, u.ToNY = &nx, &ny
	}
	return u
}
func (s *HTTPServer) servePeerDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID string) {
	if s.tryServePeerDesktopV2ControlOverMesh(ctx, conn, target, canonicalTarget, spec, clientID) {
		return
	}
	endpoint := "/api/peer/desktop/v2/control/ws"
	if spec.VirtualSlot != "" {
		endpoint += "?slot=" + url.QueryEscape(spec.VirtualSlot)
	}
	var extraHeaders http.Header
	if id := strings.TrimSpace(clientID); id != "" {
		extraHeaders = http.Header{"X-Pebble-Client-Id": []string{id}}
	}
	peerConn, resp, cleanup, err := s.dialPeerWebSocket(ctx, spec.HostID, endpoint, extraHeaders)
	if err != nil && resp == nil && ctx.Err() == nil {
		timer := time.NewTimer(400 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
			peerConn, resp, cleanup, err = s.dialPeerWebSocket(ctx, spec.HostID, endpoint, extraHeaders)
		}
	}
	if err == nil {
		defer cleanup()
		defer peerConn.CloseNow()
		_ = splicePeerWebSockets(ctx, conn, peerConn, v2ControlReadLimit, v2ControlReadLimit)
		return
	}
	var writeMu sync.Mutex
	writeJSONMsg := func(v any) error {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2ControlWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if resp != nil && resp.StatusCode == http.StatusForbidden {
		code, detail := readPeerErrorResponse(resp)
		code = cmp.Or(code, ErrCodePeerViewDisabled)
		_ = writeJSONMsg(NewV2ErrorMsg(code, detail))
		_ = conn.Close(websocket.StatusPolicyViolation, code)
		return
	}
	if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented) {
		s.serveLegacyPeerDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID, writeJSONMsg)
		return
	}
	s.logDiag("warn", "desktop", "peer v2 control dial failed", map[string]string{"target": target, "hostId": spec.HostID, "err": err.Error()})
	_ = writeJSONMsg(V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, TargetState: "offline", InputEnabled: false, Permissions: V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}, Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(s.normalizeCoordTarget(target)), target)})
	_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "offline", Code: ErrCodeTargetOffline, Error: v2ErrorDetail(ErrCodeTargetOffline, err)})
	_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeTargetOffline, err.Error()))
	_ = conn.Close(websocket.StatusGoingAway, "peer offline")
}
func (s *HTTPServer) serveLegacyPeerDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID string, writeJSONMsg func(any) error) {
	coordTarget := s.normalizeCoordTarget(target)
	var clientIDMu sync.RWMutex
	activeClientID := strings.TrimSpace(clientID)
	getClientID := func() string {
		clientIDMu.RLock()
		defer clientIDMu.RUnlock()
		return activeClientID
	}
	resolveClientID := func(msgClientID string) string {
		if id := strings.TrimSpace(msgClientID); id != "" {
			clientIDMu.Lock()
			activeClientID = id
			clientIDMu.Unlock()
			return id
		}
		return getClientID()
	}
	q := ""
	if spec.VirtualSlot != "" {
		q = "?slot=" + url.QueryEscape(spec.VirtualSlot)
	}
	var peerState struct {
		Status           desktop.HostStatus `json:"status"`
		AllowPeerView    bool               `json:"allowPeerView"`
		AllowPeerControl bool               `json:"allowPeerControl"`
	}
	stCtx, stCancel := context.WithTimeout(ctx, 4*time.Second)
	stErr := s.callPeerDesktopJSON(stCtx, spec.HostID, http.MethodGet, "/api/peer/desktop/state"+q, nil, &peerState)
	stCancel()
	if stErr != nil {
		code := mapDesktopErrorCode(stErr)
		code = cmp.Or(code, ErrCodeTargetOffline)
		_ = writeJSONMsg(NewV2ErrorMsg(code, stErr.Error()))
		_ = conn.Close(websocket.StatusGoingAway, code)
		return
	}
	metrics, targetState := V2DisplayMetrics{LogicalX: peerState.Status.LogicalX, LogicalY: peerState.Status.LogicalY, LogicalWidth: peerState.Status.LogicalWidth, LogicalHeight: peerState.Status.LogicalHeight, PixelWidth: int(math.Round(peerState.Status.LogicalWidth)), PixelHeight: int(math.Round(peerState.Status.LogicalHeight))}, "live"
	if peerState.Status.Virtual && peerState.Status.PowerState != "" && peerState.Status.PowerState != string(desktop.PowerRunning) {
		targetState = peerState.Status.PowerState
	}
	if err := writeJSONMsg(V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, Platform: peerState.Status.Platform, TargetState: targetState, DisplayMetrics: metrics, InputEnabled: peerState.AllowPeerControl, Permissions: permissionsFromHostStatus(peerState.Status), Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(s.normalizeCoordTarget(target)), target)}); err != nil {
		return
	}
	dispatcher := newInputDispatcher(ctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		if err := s.desktopCoord().AllowManualInput(coordTarget, getClientID()); err != nil {
			return err
		}
		return s.callPeerDesktopJSON(ictx, spec.HostID, http.MethodPost, "/api/peer/desktop/input", withSlotInput(ev, spec.VirtualSlot), nil)
	},
		func(id uint64, isMove bool, err error) {
			if err != nil {
				code := mapDesktopErrorCode(err)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				return
			}
			if !isMove && id > 0 {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: true})
			}
		},
	)
	peerInputRTTLimiter := newDiagRateLimiter(desktopInputRTTMinInterval)
	dispatcher.SetSlowInputHook(func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
		if peerInputRTTLimiter.Allow(time.Now()) {
			s.logDesktopInputRTT(target, ev.Kind, rttMs, queueDepth, err)
		}
	})
	defer dispatcher.Close()
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			return
		}
		var msg v2ControlClientEnvelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "ping":
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
		case "blur":
			dispatcher.EnqueueBlur()
		case "input":
			if msg.Event == nil {
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := mapDesktopErrorCode(err)
				code = cmp.Or(code, errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			ev := v2EventToUnified(*msg.Event, metrics)
			if !dispatcher.Enqueue(msg.ID, ev) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "type_text":
			if !peerState.AllowPeerControl {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if msg.Text == "" || utf8.RuneCountInString(msg.Text) > v2MaxTypeTextRunes {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: "invalid_input", Error: "text must be between 1 and 4096 characters"})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "text", Text: msg.Text}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "release_all":
			if !peerState.AllowPeerControl {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "blur"}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "switch_display", "resize_display", "curtain", "session_options", "wake_unlock", "refresh_stream":
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: protocol.ErrCodeCapabilityUnsupported, Error: strings.TrimSpace(msg.Type) + " requires desktop v2 on peer host"})
		case "clipboard_get", "clipboard_set":
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: "clipboard sync requires desktop v2 on peer host"})
		}
	}
}
func (s *HTTPServer) serveNodeDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID string) {
	coordTarget := s.normalizeCoordTarget(target)
	var clientIDMu sync.RWMutex
	activeClientID := strings.TrimSpace(clientID)
	getClientID := func() string {
		clientIDMu.RLock()
		defer clientIDMu.RUnlock()
		return activeClientID
	}
	resolveClientID := func(msgClientID string) string {
		if id := strings.TrimSpace(msgClientID); id != "" {
			clientIDMu.Lock()
			activeClientID = id
			clientIDMu.Unlock()
			return id
		}
		return getClientID()
	}
	var writeMu sync.Mutex
	writeJSONMsg := func(v any) error {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2ControlWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if _, msg, _, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
		_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeUnsupportedSlot, msg))
		_ = conn.Close(websocket.StatusUnsupportedData, "unsupported slot")
		return
	}
	n, found := s.nodes().Get(spec.NodeID)
	online, platform, targetState := found && n.Connected, n.OS, "offline"
	var metrics V2DisplayMetrics
	perms := V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}
	if online {
		targetState = "live"
		var st desktop.HostStatus
		stCtx, stCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		if err := s.callRemoteDesktop(stCtx, spec.NodeID, "desktop_status", withSlotArg(map[string]any{}, spec.VirtualSlot), 2500*time.Millisecond, &st); err == nil {
			zzSet(st.Platform != "", &platform, st.Platform)
			metrics = V2DisplayMetrics{LogicalX: st.LogicalX, LogicalY: st.LogicalY, LogicalWidth: st.LogicalWidth, LogicalHeight: st.LogicalHeight, PixelWidth: int(math.Round(st.LogicalWidth)), PixelHeight: int(math.Round(st.LogicalHeight))}
			perms = permissionsFromHostStatus(st)
			zzSet(st.Virtual && st.PowerState != "" && st.PowerState != string(desktop.PowerRunning), &targetState, st.PowerState)
		}
		stCancel()
	}
	if !online {
		s.logDiag("warn", "desktop", "node v2 control hello: node offline", map[string]string{"target": target, "nodeId": spec.NodeID, "found": strconv.FormatBool(found)})
	}
	if err := writeJSONMsg(V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, Platform: platform, TargetState: targetState, DisplayMetrics: metrics, InputEnabled: online, Permissions: perms, Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(s.normalizeCoordTarget(target)), target)}); err != nil {
		return
	}
	var metricsMu sync.RWMutex
	curMetrics := metrics
	getMetrics := func() V2DisplayMetrics {
		metricsMu.RLock()
		defer metricsMu.RUnlock()
		return curMetrics
	}
	setMetrics := func(m V2DisplayMetrics) {
		metricsMu.Lock()
		curMetrics = m
		metricsMu.Unlock()
	}
	go func() {
		ticker := time.NewTicker(v2ControlMonitorInterval)
		defer ticker.Stop()
		var hubSubID uint64
		var hubEvCh <-chan hub.Event
		if s.hub != nil {
			hubSubID, hubEvCh = s.hub.Subscribe()
			defer s.hub.Unsubscribe(hubSubID)
		}
		lastState, offlineStreak := targetState, 0
		for {
			eventDriven := false
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case ev, ok := <-hubEvCh:
				if !ok {
					hubEvCh = nil
					continue
				}
				if ev.Type != "nodes_changed" {
					continue
				}
				eventDriven = true
			}
			curNode, curFound := s.nodes().Get(spec.NodeID)
			curOnline := curFound && curNode.Connected
			if curOnline {
				if offlineStreak = 0; lastState == "offline" {
					lastState = "live"
					s.logDiag("info", "desktop", "node v2 control recovered online", map[string]string{"target": target, "nodeId": spec.NodeID})
					var st desktop.HostStatus
					stCtx, stCancel := context.WithTimeout(ctx, 2*time.Second)
					if err := s.callRemoteDesktop(stCtx, spec.NodeID, "desktop_status", withSlotArg(map[string]any{}, spec.VirtualSlot), 2*time.Second, &st); err == nil {
						nextM := V2DisplayMetrics{LogicalX: st.LogicalX, LogicalY: st.LogicalY, LogicalWidth: st.LogicalWidth, LogicalHeight: st.LogicalHeight, PixelWidth: int(math.Round(st.LogicalWidth)), PixelHeight: int(math.Round(st.LogicalHeight))}
						if nextM.LogicalWidth > 0 || nextM.PixelWidth > 0 {
							setMetrics(nextM)
							_ = writeJSONMsg(V2DisplayMetricsMsg{Type: "display_metrics", LogicalX: nextM.LogicalX, LogicalY: nextM.LogicalY, LogicalWidth: nextM.LogicalWidth, LogicalHeight: nextM.LogicalHeight, PixelWidth: nextM.PixelWidth, PixelHeight: nextM.PixelHeight})
						}
						nextP := permissionsFromHostStatus(st)
						_ = writeJSONMsg(V2PermissionsMsg{Type: "permissions", ScreenRecording: nextP.ScreenRecording, Accessibility: nextP.Accessibility})
					}
					stCancel()
					_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "live"})
				}
			} else if lastState != "offline" {
				offlineStreak++
				if eventDriven || offlineStreak >= 2 {
					lastState = "offline"
					s.logDiag("warn", "desktop", "node v2 control confirmed node offline", map[string]string{"target": target, "nodeId": spec.NodeID})
					_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "offline", Code: ErrCodeTargetOffline, Error: V2ErrorMessage(ErrCodeTargetOffline)})
				}
			}
		}
	}()
	dispatcher := newInputDispatcher(ctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		if err := s.desktopCoord().AllowManualInput(coordTarget, getClientID()); err != nil {
			return err
		}
		if n, ok := s.nodes().Get(spec.NodeID); ok && n.Connected && n.HasCapability(protocol.CapNodeDesktopV2Video) {
			return s.nodes().SendDesktopInput(ictx, spec.NodeID, node.DesktopFastInputFrame{Slot: spec.VirtualSlot, Event: ev})
		}
		return s.callRemoteDesktop(ictx, spec.NodeID, "desktop_input", withSlotInput(ev, spec.VirtualSlot), v2InputSendTimeout, nil)
	},
		func(id uint64, isMove bool, err error) {
			if err != nil {
				code := mapDesktopErrorCode(err)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				return
			}
			if !isMove && id > 0 {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: true})
			}
		},
	)
	nodeInputRTTLimiter := newDiagRateLimiter(desktopInputRTTMinInterval)
	dispatcher.SetSlowInputHook(func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
		if nodeInputRTTLimiter.Allow(time.Now()) {
			s.logDesktopInputRTT(target, ev.Kind, rttMs, queueDepth, err)
		}
	})
	defer dispatcher.Close()
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			return
		}
		var msg v2ControlClientEnvelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "ping":
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
		case "blur":
			dispatcher.EnqueueBlur()
		case "input":
			if msg.Event == nil {
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := mapDesktopErrorCode(err)
				code = cmp.Or(code, errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			ev := v2EventToUnified(*msg.Event, getMetrics())
			if !dispatcher.Enqueue(msg.ID, ev) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "type_text":
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if msg.Text == "" || utf8.RuneCountInString(msg.Text) > v2MaxTypeTextRunes {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: "invalid_input", Error: "text must be between 1 and 4096 characters"})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "text", Text: msg.Text}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "release_all":
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "blur"}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "switch_display", "resize_display", "curtain", "session_options", "wake_unlock", "refresh_stream":
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: protocol.ErrCodeCapabilityUnsupported, Error: strings.TrimSpace(msg.Type) + " is not supported on execution nodes"})
		case "clipboard_get", "clipboard_set":
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Error: "clipboard sync is not supported on execution nodes yet"})
		}
	}
}
