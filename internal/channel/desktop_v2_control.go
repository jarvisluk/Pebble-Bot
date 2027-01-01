package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
	"github.com/jarvisluk/pebble-kit/mesh"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const v2ControlReadLimit, v2MaxClipboardBytes, v2MaxClipboardImageBytes, v2MaxTypeTextRunes, v2ControlWriteTimeout, v2ControlMonitorInterval, v2InputDiscreteQueueCap, v2InputSendTimeout, errCodeControlHeld = 4 << 20, 256 << 10, 3 << 20, 4096, 5 * time.Second, 3 * time.Second, 64, 4 * time.Second, "control_held"

var v2ClipboardWatchIntervalNative, v2ClipboardWatchIntervalPoll, v2CursorPollInterval = 250 * time.Millisecond, 650 * time.Millisecond, 120 * time.Millisecond

type desktopV2LocalHooks struct {
	streamHub              *desktop.StreamHub
	audioHub               *desktop.AudioHub
	transferDir            string
	sendInput              func(ctx context.Context, slot string, ev desktop.UnifiedInput) error
	focusedEditable        func(ctx context.Context, slot string) (bool, bool)
	displayMetrics         func(ctx context.Context, slot string) desktop.DisplayMetrics
	permissions            func(ctx context.Context, slot string) V2PermissionsState
	frame                  func(ctx context.Context, slot string, maxDim, quality int) (*desktop.FrameResult, error)
	clipboardGet           func(ctx context.Context, slot string) (string, error)
	clipboardSet           func(ctx context.Context, slot, text string) error
	clipboardGetPNG        func(ctx context.Context, slot string) ([]byte, error)
	clipboardSetPNG        func(ctx context.Context, slot string, pngData []byte) error
	cursorShape            func() (string, bool)
	switchDisplay          func(ctx context.Context, slot, displayID string) (desktop.DisplayMetrics, error)
	resizeDisplay          func(ctx context.Context, slot string, width, height int, scale float64) (desktop.DisplayMetrics, bool, error)
	setCurtain             func(ctx context.Context, slot string, enabled bool) error
	curtainActive          func(slot string) bool
	lockScreen             func(ctx context.Context) error
	wakeDisplay            func(ctx context.Context) error
	releaseAll             func(ctx context.Context, slot string) error
	refreshStream          func(slot string)
	osPassword             func() string
	qosFactory             func(opts desktop.QoSOptions) *desktop.QoSController
	writeTimeout           time.Duration
	dgramStallWarnTimeout  time.Duration
	dgramFirstFrameTimeout time.Duration
}

func classifyTransportClass(r *http.Request) desktop.TransportClass {
	if r == nil {
		return desktop.TransportWAN
	}
	return desktopv2.ClassifyTransportClassWithBase(r, classifyDirectSocketTransport(r))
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
		case tunnel.ClassTailscale:
			return desktop.TransportTailscale
		case tunnel.ClassRelay, tunnel.ClassTailcat:
			return desktop.TransportTailcat
		default:
			return desktop.TransportWAN
		}
	}
	// Delegate IP/localhost/IPv6-zone classification to pebble-kit SSOT.
	if cls := desktopv2.ClassifyTransportClass(r); cls != desktop.TransportWAN {
		return cls
	}
	// Only apply bot-hub local-subnet fallback when generic classification returned WAN.
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if zoneIdx := strings.IndexByte(host, '%'); zoneIdx >= 0 {
		host = host[:zoneIdx]
	}
	if ip := net.ParseIP(host); ip != nil && mesh.IsLocalSubnetIP(ip) {
		return desktop.TransportLAN
	}
	return desktop.TransportWAN
}
func mapDesktopErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var pe *peerHTTPError
	if errors.As(err, &pe) && strings.TrimSpace(pe.Code) != "" {
		return strings.TrimSpace(pe.Code)
	}
	return desktopv2.MapDesktopErrorCode(err)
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

type inputDispatcher = desktopv2.InputDispatcher

func newInputDispatcher(parentCtx context.Context, sendFn func(context.Context, desktop.UnifiedInput) error, onResult func(id uint64, isMove bool, err error)) *inputDispatcher {
	var cb func(id uint64, ev desktop.UnifiedInput, isMove, queueEmpty bool, err error)
	if onResult != nil {
		cb = func(id uint64, _ desktop.UnifiedInput, isMove, _ bool, err error) {
			onResult(id, isMove, err)
		}
	}
	return desktopv2.NewInputDispatcher(parentCtx, sendFn, cb)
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
	return desktopv2.ShouldProbeEditableForEvent(ev)
}
func (s *HTTPServer) localClipboardGet(ctx context.Context, eng *desktop.Engine, slot string) (string, error) {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.clipboardGet != nil {
		return hooks.clipboardGet(ctx, slot)
	}
	if txt, supported, err := desktop.NativeClipboardGetText(v2MaxClipboardBytes); supported && err == nil {
		return txt, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var env []string
	if eng != nil {
		env = eng.Env()
	}
	return desktopv2.ReadOSClipboardText(cctx, env)
}
func (s *HTTPServer) localClipboardSet(ctx context.Context, eng *desktop.Engine, slot, text string) error {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.clipboardSet != nil {
		return hooks.clipboardSet(ctx, slot, text)
	}
	if supported, err := desktop.NativeClipboardSetText(text); supported && err == nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var env []string
	if eng != nil {
		env = eng.Env()
	}
	return desktopv2.WriteOSClipboardText(cctx, env, text)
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
func truncateUTF8Bytes(s string, maxBytes int) string {
	return desktopv2.TruncateUTF8Bytes(s, maxBytes)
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
	traceID := resolveDesktopTraceID(r)
	if s.isSelfControlTarget(r, target) {
		s.serveSelfControlReadOnlyV2ControlWS(ctx, conn, target, canonicalTarget)
		return
	}
	if spec.IsLocalFor(selfHostID) {
		s.serveLocalDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec.VirtualSlot, false, clientID, traceID)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		s.servePeerDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID, traceID)
		return
	}
	s.serveNodeDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID, traceID)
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
	traceID := resolveDesktopTraceID(r)
	s.serveLocalDesktopV2ControlWS(ctx, conn, target, canonicalTarget, slot, true, clientID, traceID)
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
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
		case "input", "switch_display", "resize_display", "curtain", "session_options", "wake_unlock", "type_text", "release_all":
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
		case "clipboard_set":
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
		default:
			if desktopv2.IsFlatHIDMessageType(msg.Type) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
			}
		}
	}
}
func (s *HTTPServer) serveLocalDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget, slot string, peerMode bool, clientID, traceID string) {
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		code := cmp.Or(mapDesktopErrorCode(err), ErrCodeUnsupportedSlot)
		if b, merr := json.Marshal(NewV2ErrorMsg(code, err.Error())); merr == nil {
			wctx, wcancel := context.WithTimeout(ctx, v2ControlWriteTimeout)
			_ = conn.Write(wctx, websocket.MessageText, b)
			wcancel()
		}
		_ = conn.Close(websocket.StatusUnsupportedData, "unsupported slot")
		return
	}
	coordTarget := s.normalizeCoordTarget(target)
	inputRTTLimiter := newDiagRateLimiter(desktopInputRTTMinInterval)
	clipWatchInterval := v2ClipboardWatchIntervalPoll
	if s.v2LocalHooks == nil && desktop.NativeClipboardSupported() {
		clipWatchInterval = v2ClipboardWatchIntervalNative
	} else if s.v2LocalHooks != nil && s.v2LocalHooks.clipboardGet == nil && s.v2LocalHooks.clipboardGetPNG == nil {
		clipWatchInterval = 24 * time.Hour
	}
	opts := desktopv2.Options{
		Engine:                 eng,
		SessionCoordinator:     s.desktopSessionCoord(slot),
		ControlWriteTimeout:    v2ControlWriteTimeout,
		ControlReadLimit:       v2ControlReadLimit,
		Target:                 target,
		CanonicalTarget:        canonicalTarget,
		ClientID:               clientID,
		CursorPollInterval:     v2CursorPollInterval,
		ClipboardWatchInterval: clipWatchInterval,
		Permissions: func(pctx context.Context) desktopv2.PermissionsState {
			return s.localPermissionsV2(pctx, eng, slot)
		},
		AuthorizeInput: func(cid string, isControl bool) error {
			if peerMode {
				if !isControl && !s.peerDesktopViewAllowed() {
					return errors.New(ErrCodePeerViewDisabled)
				}
				if isControl && !s.peerDesktopControlAllowed() {
					return errors.New(ErrCodePeerControlDisabled)
				}
			}
			if isControl {
				return s.desktopCoord().AllowManualInput(coordTarget, cid)
			}
			return nil
		},
		ScreenState: func() desktopv2.ScreenState {
			return v2ScreenStateFromCoord(s.desktopCoord().ScreenState(coordTarget), target)
		},
		LookupOSPassword: s.lookupLocalOSPassword,
		OnSlowInput: func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
			if inputRTTLimiter.Allow(time.Now()) {
				s.logDesktopInputRTTTrace(traceID, target, ev.Kind, rttMs, queueDepth, err)
			}
		},
	}
	if peerMode {
		opts.OnInputMetric = func(accepted bool) {
			if b := s.DesktopMeshBridge(); b != nil {
				if accepted {
					b.inputHandled.Add(1)
				} else {
					b.inputDenied.Add(1)
				}
			}
		}
	}
	if hooks := s.v2LocalHooks; hooks != nil {
		opts.StreamHub = hooks.streamHub
		if hooks.sendInput != nil {
			fn := hooks.sendInput
			opts.SendInput = func(ictx context.Context, ev desktop.UnifiedInput) error { return fn(ictx, slot, ev) }
		}
		if hooks.focusedEditable != nil {
			fn := hooks.focusedEditable
			opts.FocusedEditable = func(ictx context.Context) (bool, bool) { return fn(ictx, slot) }
		}
		if hooks.displayMetrics != nil {
			fn := hooks.displayMetrics
			opts.DisplayMetrics = func(ictx context.Context) desktop.DisplayMetrics { return fn(ictx, slot) }
		}
		if hooks.clipboardGet != nil {
			fn := hooks.clipboardGet
			opts.ClipboardGet = func(ictx context.Context) (string, error) { return fn(ictx, slot) }
		}
		if hooks.clipboardSet != nil {
			fn := hooks.clipboardSet
			opts.ClipboardSet = func(ictx context.Context, text string) error { return fn(ictx, slot, text) }
		}
		if hooks.clipboardGetPNG != nil {
			fn := hooks.clipboardGetPNG
			opts.ClipboardGetPNG = func(ictx context.Context) ([]byte, error) { return fn(ictx, slot) }
		} else if hooks.clipboardGet != nil {
			opts.ClipboardGetPNG = func(context.Context) ([]byte, error) { return nil, nil }
		}
		if hooks.clipboardSetPNG != nil {
			fn := hooks.clipboardSetPNG
			opts.ClipboardSetPNG = func(ictx context.Context, pngData []byte) error { return fn(ictx, slot, pngData) }
		} else if hooks.clipboardSet != nil {
			opts.ClipboardSetPNG = func(context.Context, []byte) error {
				return errors.New("image clipboard is not supported on this platform")
			}
		}
		if hooks.cursorShape != nil {
			opts.CursorShape = hooks.cursorShape
		}
		if hooks.switchDisplay != nil {
			fn := hooks.switchDisplay
			opts.SwitchDisplay = func(ictx context.Context, displayID string) (desktop.DisplayMetrics, error) {
				return fn(ictx, slot, displayID)
			}
		}
		if hooks.resizeDisplay != nil {
			fn := hooks.resizeDisplay
			opts.ResizeDisplay = func(ictx context.Context, width, height int, scale float64) (desktop.DisplayMetrics, bool, error) {
				return fn(ictx, slot, width, height, scale)
			}
		}
		if hooks.setCurtain != nil {
			fn := hooks.setCurtain
			opts.SetCurtain = func(ictx context.Context, enabled bool) error { return fn(ictx, slot, enabled) }
		}
		if hooks.curtainActive != nil {
			fn := hooks.curtainActive
			opts.CurtainActive = func() bool { return fn(slot) }
		}
		if hooks.lockScreen != nil {
			opts.LockScreen = hooks.lockScreen
		}
		if hooks.wakeDisplay != nil {
			opts.WakeDisplay = hooks.wakeDisplay
		}
		if hooks.releaseAll != nil {
			fn := hooks.releaseAll
			opts.ReleaseAll = func(ictx context.Context) error { return fn(ictx, slot) }
		}
		if hooks.refreshStream != nil {
			fn := hooks.refreshStream
			opts.RefreshStream = func() { fn(slot) }
		} else if hooks.streamHub != nil {
			hub := hooks.streamHub
			opts.RefreshStream = hub.RestartAll
		}
	}
	desktopv2.NewHandler(opts).ServeControlConn(ctx, conn, nil)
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
func (s *HTTPServer) servePeerDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID, traceID string) {
	if s.tryServePeerDesktopV2ControlOverMesh(ctx, conn, target, canonicalTarget, spec, clientID, traceID) {
		return
	}
	endpoint := "/api/peer/desktop/v2/control/ws"
	q := url.Values{}
	if spec.VirtualSlot != "" {
		q.Set("slot", spec.VirtualSlot)
	}
	if traceID != "" {
		q.Set("trace_id", traceID)
	}
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	extraHeaders := make(http.Header)
	if id := strings.TrimSpace(clientID); id != "" {
		extraHeaders.Set("X-Pebble-Client-Id", id)
	}
	if traceID != "" {
		extraHeaders.Set(headerDesktopTraceID, traceID)
	}
	if len(extraHeaders) == 0 {
		extraHeaders = nil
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
		s.serveLegacyPeerDesktopV2ControlWS(ctx, conn, target, canonicalTarget, spec, clientID, traceID, writeJSONMsg)
		return
	}
	s.logDiag("warn", "desktop", "peer v2 control dial failed", map[string]string{"target": target, "hostId": spec.HostID, "traceId": traceID, "err": err.Error()})
	_ = writeJSONMsg(V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, TargetState: "offline", InputEnabled: false, Permissions: V2PermissionsState{ScreenRecording: "unsupported", Accessibility: "unsupported"}, Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(s.normalizeCoordTarget(target)), target)})
	_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "offline", Code: ErrCodeTargetOffline, Error: v2ErrorDetail(ErrCodeTargetOffline, err)})
	_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeTargetOffline, err.Error()))
	_ = conn.Close(websocket.StatusGoingAway, "peer offline")
}
func (s *HTTPServer) serveLegacyPeerDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID, traceID string, writeJSONMsg func(any) error) {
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
			s.logDesktopInputRTTTrace(traceID, target, ev.Kind, rttMs, queueDepth, err)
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
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
		case "blur":
			dispatcher.EnqueueBlur(0)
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
			ev := v2EventToRemoteUnified(*msg.Event, metrics)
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
		default:
			if desktopv2.IsFlatHIDMessageType(msg.Type) {
				if !peerState.AllowPeerControl {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
					continue
				}
				if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
					code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
					continue
				}
				ev := v2EventToRemoteUnified(desktopv2.FlatControlMsgToInputEvent(msg.V2ControlClientMsg), metrics)
				if !dispatcher.Enqueue(msg.ID, ev) {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
				}
			}
		}
	}
}
func (s *HTTPServer) serveNodeDesktopV2ControlWS(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID, traceID string) {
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
		lastState, offlineStreak := targetState, 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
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
				if offlineStreak >= 2 {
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
			s.logDesktopInputRTTTrace(traceID, target, ev.Kind, rttMs, queueDepth, err)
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
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
		case "blur":
			dispatcher.EnqueueBlur(0)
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
			ev := v2EventToRemoteUnified(*msg.Event, getMetrics())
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
		default:
			if desktopv2.IsFlatHIDMessageType(msg.Type) {
				if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
					code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
					continue
				}
				ev := v2EventToRemoteUnified(desktopv2.FlatControlMsgToInputEvent(msg.V2ControlClientMsg), getMetrics())
				if !dispatcher.Enqueue(msg.ID, ev) {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
				}
			}
		}
	}
}
