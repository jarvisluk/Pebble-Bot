package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
	"image/jpeg"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const v2VideoReadLimit, v2VideoWriteTimeout, v2VideoPeerSpliceReadLimit, defaultDesktopV2MaxViewers, v2StillPollInterval, v2StillTransientRetryDelay, v2StillOfflineRetryInterval, v2StillOfflineThreshold = 64 << 10, 3 * time.Second, 16 << 20, 16, 160 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second, 3

type priorityWSWriter struct {
	conn         *websocket.Conn
	writeTimeout time.Duration
	writeMu      sync.Mutex
	ctrlPending  atomic.Int32
	ctrlDone     chan struct{}
	ctrlMu       sync.Mutex
}

func newPriorityWSWriter(conn *websocket.Conn, writeTimeout time.Duration) *priorityWSWriter {
	return &priorityWSWriter{conn: conn, writeTimeout: writeTimeout}
}
func (w *priorityWSWriter) writeJSON(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.ctrlMu.Lock()
	if w.ctrlPending.Add(1) == 1 {
		w.ctrlDone = make(chan struct{})
	}
	w.ctrlMu.Unlock()
	defer func() {
		w.ctrlMu.Lock()
		if w.ctrlPending.Add(-1) == 0 && w.ctrlDone != nil {
			close(w.ctrlDone)
			w.ctrlDone = nil
		}
		w.ctrlMu.Unlock()
	}()
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, wcancel := context.WithTimeout(ctx, w.writeTimeout)
	defer wcancel()
	return w.conn.Write(wctx, websocket.MessageText, b)
}
func (w *priorityWSWriter) writeBinary(ctx context.Context, payload []byte) (time.Duration, error) {
	for w.ctrlPending.Load() > 0 {
		w.ctrlMu.Lock()
		ch := w.ctrlDone
		w.ctrlMu.Unlock()
		if ch == nil {
			break
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	t0 := time.Now()
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, wcancel := context.WithTimeout(ctx, w.writeTimeout)
	err := w.conn.Write(wctx, websocket.MessageBinary, payload)
	wcancel()
	return time.Since(t0), err
}
func parsePositiveQueryInt(r *http.Request, key string, maxVal int) int {
	if r == nil {
		return 0
	}
	v, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(key)))
	if err != nil || v <= 0 {
		return 0
	}
	return zzPick(maxVal > 0 && v > maxVal, maxVal, v)
}
func (s *HTTPServer) acquireDesktopV2Viewer(canonicalTarget string) (func(), bool) {
	key := strings.TrimSpace(canonicalTarget)
	if key == "" {
		key = "local"
	}
	s.v2ViewersMu.Lock()
	limit := s.v2MaxViewers
	if limit <= 0 {
		limit = defaultDesktopV2MaxViewers
	}
	if s.v2Viewers == nil {
		s.v2Viewers = make(map[string]int)
	}
	if s.v2Viewers[key] >= limit {
		s.v2ViewersMu.Unlock()
		return nil, false
	}
	s.v2Viewers[key]++
	s.v2ViewersMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.v2ViewersMu.Lock()
			if s.v2Viewers[key] <= 1 {
				delete(s.v2Viewers, key)
			} else {
				s.v2Viewers[key]--
			}
			s.v2ViewersMu.Unlock()
		})
	}, true
}
func (s *HTTPServer) desktopV2ViewerCount(canonicalTarget string) int {
	key := strings.TrimSpace(canonicalTarget)
	if key == "" {
		key = "local"
	}
	s.v2ViewersMu.Lock()
	defer s.v2ViewersMu.Unlock()
	return s.v2Viewers[key]
}
func (s *HTTPServer) handleDesktopV2VideoWS(w http.ResponseWriter, r *http.Request) {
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
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/v2", true, false) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2VideoReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchWSReset(ctx, cancel, resetCh, conn)
	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	canonicalTarget := desktop.CanonicalTarget(target, selfHostID)
	releaseViewer, ok := s.acquireDesktopV2Viewer(canonicalTarget)
	if !ok {
		_ = writeV2WSJSONDirect(ctx, conn, NewV2ErrorMsg(ErrCodeTooManyViewers, ""))
		_ = conn.Close(websocket.StatusTryAgainLater, ErrCodeTooManyViewers)
		return
	}
	defer releaseViewer()
	rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("codec"))), strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset"))), parsePositiveQueryInt(r, "maxW", 4096), parsePositiveQueryInt(r, "maxH", 4096), classifyTransportClass(r)
	trace := newDesktopConnectTrace(resolveDesktopTraceID(r), target, transportClass)
	s.logDesktopConnectEvent("info", "desktop_connect_start", trace.traceID, map[string]string{
		"target":    target,
		"codec":     rawCodec,
		"preset":    reqPreset,
		"transport": string(transportClass),
	})
	if spec.IsLocalFor(selfHostID) {
		s.serveLocalDesktopV2VideoWS(ctx, conn, r, target, spec.VirtualSlot, rawCodec, reqPreset, transportClass, trace)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		s.servePeerDesktopV2VideoWS(ctx, conn, target, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace)
		return
	}
	s.serveNodeDesktopV2VideoWS(ctx, conn, target, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass)
}
func (s *HTTPServer) handlePeerDesktopV2VideoWS(w http.ResponseWriter, r *http.Request) {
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
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/v2", true, false) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2VideoReadLimit)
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
	target := "local"
	if slot != "" {
		target = "virtual:" + slot
	}
	canonicalTarget := desktop.CanonicalTarget(target, s.selfHostID())
	releaseViewer, ok := s.acquireDesktopV2Viewer(canonicalTarget)
	if !ok {
		_ = writeV2WSJSONDirect(ctx, conn, NewV2ErrorMsg(ErrCodeTooManyViewers, ""))
		_ = conn.Close(websocket.StatusTryAgainLater, ErrCodeTooManyViewers)
		return
	}
	defer releaseViewer()
	rawCodec, reqPreset, transportClass := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("codec"))), strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset"))), classifyTransportClass(r)
	trace := newDesktopConnectTrace(resolveDesktopTraceID(r), target, transportClass)
	s.logDesktopConnectEvent("info", "desktop_connect_start", trace.traceID, map[string]string{
		"target":    target,
		"mode":      "peer_ws",
		"codec":     rawCodec,
		"preset":    reqPreset,
		"transport": string(transportClass),
	})
	s.serveLocalDesktopV2VideoWS(ctx, conn, r, target, slot, rawCodec, reqPreset, transportClass, trace)
}
func writeV2WSJSONDirect(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
	defer wcancel()
	return conn.Write(wctx, websocket.MessageText, b)
}
func (s *HTTPServer) resolveRequestedV2VideoCodec(rawCodec string) string {
	switch strings.ToLower(strings.TrimSpace(rawCodec)) {
	case "jpeg", "jpg", "mjpeg":
		return "jpeg"
	case "hevc", "h265", "h.265":
		if s.localHEVCSupported() {
			return "hevc"
		}
		return "h264"
	case "h264", "avc", "h.264":
		return "h264"
	default:
		if s.localHEVCSupported() {
			return "hevc"
		}
		return "h264"
	}
}
func (s *HTTPServer) newV2QoSController(opts desktop.QoSOptions) *desktop.QoSController {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.qosFactory != nil {
		return hooks.qosFactory(opts)
	}
	return desktop.NewQoSController(opts)
}
func (s *HTTPServer) v2VideoWriteDeadline() time.Duration {
	if hooks := s.v2LocalHooks; hooks != nil && hooks.writeTimeout > 0 {
		return hooks.writeTimeout
	}
	return v2VideoWriteTimeout
}
func (s *HTTPServer) serveLocalDesktopV2VideoWS(parentCtx context.Context, conn *websocket.Conn, r *http.Request, target, slot, rawCodec, reqPreset string, transportClass desktop.TransportClass, trace *desktopConnectTrace) {
	if trace == nil {
		trace = newDesktopConnectTrace("", target, transportClass)
	}
	sessionStart := time.Now()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		if code == "" {
			code = ErrCodeUnsupportedSlot
		}
		pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
		s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v2_local", transportClass, rawCodec, reqPreset, 0, "error", err.Error())
		s.logDesktopSessionClose(time.Since(sessionStart).Milliseconds(), target, "error:"+code, 0, 0, 0)
		_ = pw.writeJSON(parentCtx, NewV2ErrorMsg(code, err.Error()))
		_ = trace.emitStage(parentCtx, pw, V2ConnectStageFatalError, connectStageOpts{
			Detail:    err.Error(),
			Route:     "local",
			ErrorCode: code,
		})
		_ = conn.Close(websocket.StatusUnsupportedData, code)
		return
	}

	var streamHub *desktop.StreamHub
	var qosFactory func(desktop.QoSOptions) *desktop.QoSController
	var stillFrameFn func(context.Context, desktopv2.StillFrameRequest) (desktopv2.StillFrame, error)
	if hooks := s.v2LocalHooks; hooks != nil {
		streamHub = hooks.streamHub
		qosFactory = hooks.qosFactory
		if hooks.frame != nil {
			frameHook := hooks.frame
			stillFrameFn = func(fctx context.Context, req desktopv2.StillFrameRequest) (desktopv2.StillFrame, error) {
				fr, ferr := frameHook(fctx, slot, req.MaxDim, req.Quality)
				if ferr != nil {
					return desktopv2.StillFrame{}, ferr
				}
				raw, derr := desktop.DecodeFrameBytes(fr)
				if derr != nil {
					return desktopv2.StillFrame{}, derr
				}
				hash := desktop.FrameBytesHash(raw)
				if req.IfNoneMatch != "" && hash == req.IfNoneMatch {
					return desktopv2.StillFrame{Hash: hash, Unchanged: true}, nil
				}
				imgW, imgH := resolveJPEGDimensions(raw, fr.ImageWidth, fr.ImageHeight)
				logW, logH, logX, logY := fr.LogicalWidth, fr.LogicalHeight, fr.LogicalX, fr.LogicalY
				if logW <= 0 || logH <= 0 {
					if m := s.localDisplayMetricsV2(fctx, eng, slot); m.LogicalWidth > 0 && m.LogicalHeight > 0 {
						logW, logH, logX, logY = m.LogicalWidth, m.LogicalHeight, m.LogicalX, m.LogicalY
					}
				}
				return desktopv2.StillFrame{
					JPEG:          raw,
					Hash:          hash,
					ImageWidth:    imgW,
					ImageHeight:   imgH,
					LogicalX:      logX,
					LogicalY:      logY,
					LogicalWidth:  logW,
					LogicalHeight: logH,
				}, nil
			}
		}
	}

	h := desktopv2.NewHandler(desktopv2.Options{
		Engine:                eng,
		StreamHub:             streamHub,
		WriteTimeout:          s.v2VideoWriteDeadline(),
		Target:                target,
		CanonicalTarget:       target,
		HEVCSupported:         s.localHEVCSupported,
		QoSFactory:            qosFactory,
		StillFrameFunc:        stillFrameFn,
		DisplayMetrics: func(dctx context.Context) desktop.DisplayMetrics {
			if hooks := s.v2LocalHooks; hooks != nil && hooks.displayMetrics != nil {
				return hooks.displayMetrics(dctx, slot)
			}
			if eng != nil {
				return eng.DisplayMetrics(dctx)
			}
			return desktop.DisplayMetrics{}
		},
		TransportClassFunc:    func(*http.Request) desktop.TransportClass { return transportClass },
		SlowEncodeThreshold:   desktopEncodeSlowThresholdMs * time.Millisecond,
		SlowEncodeMinInterval: desktopEncodeSlowMinInterval,
		OnVideoReady: func(_ context.Context, writeJSON func(any) error, info desktopv2.VideoReadyInfo) {
			if info.First {
				_ = writeJSON(trace.stageMsg(V2ConnectStageCaptureStarting, connectStageOpts{
					Detail: "local screen capture started",
					Route:  "local",
				}))
			}
		},
		OnFirstVideoFrame: func(_ context.Context, writeJSON func(any) error, _ desktopv2.FirstVideoFrameInfo) {
			_ = writeJSON(trace.stageMsg(V2ConnectStageFirstFrameProxied, connectStageOpts{
				Detail: "first local video frame ready",
				Route:  "local",
			}))
		},
		OnVideoError: func(_ context.Context, writeJSON func(any) error, code string, verr error) {
			detail := ""
			if verr != nil {
				detail = verr.Error()
			}
			_ = writeJSON(trace.stageMsg(V2ConnectStageFatalError, connectStageOpts{
				Detail:    detail,
				Route:     "local",
				ErrorCode: code,
			}))
		},
		OnTelemetry: func(level, _, msg string, fields map[string]string) {
			switch msg {
			case "desktop_session_open":
				sessionMs, _ := strconv.ParseInt(fields["sessionMs"], 10, 64)
				fps, _ := strconv.Atoi(fields["fps"])
				mode := "v2_local"
				if fields["mode"] == "still_jpeg" {
					mode = "v2_jpeg"
				}
				s.logDesktopSessionOpen(sessionMs, target, mode, transportClass, fields["codec"], fields["preset"], fps, fields["status"], fields["err"])
			case "desktop_session_close":
				durationMs, _ := strconv.ParseInt(fields["durationMs"], 10, 64)
				frames, _ := strconv.ParseUint(fields["framesSent"], 10, 64)
				bytes, _ := strconv.ParseUint(fields["bytesSent"], 10, 64)
				dropped, _ := strconv.ParseUint(fields["droppedFrames"], 10, 64)
				s.logDesktopSessionClose(durationMs, target, fields["reason"], frames, bytes, dropped)
			case "desktop_capture_first_frame":
				captureStartMs, _ := strconv.ParseInt(fields["captureStartMs"], 10, 64)
				w, _ := strconv.Atoi(fields["width"])
				hgt, _ := strconv.Atoi(fields["height"])
				fps, _ := strconv.Atoi(fields["fps"])
				kbps, _ := strconv.Atoi(fields["bitrateKbps"])
				s.logDesktopCaptureFirstFrame(captureStartMs, fields["backend"], fields["codec"], w, hgt, fps, kbps)
				if fields["codec"] != "jpeg" {
					s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
						"target":    target,
						"backend":   fields["backend"],
						"route":     "local",
						"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
					})
				}
			case "desktop_encode_slow":
				encodeMs, _ := strconv.ParseInt(fields["encodeMs"], 10, 64)
				queueDepth, _ := strconv.Atoi(fields["queueDepth"])
				dropped, _ := strconv.ParseUint(fields["droppedFrames"], 10, 64)
				kfReqs, _ := strconv.ParseUint(fields["keyframeRequests"], 10, 64)
				kbps, _ := strconv.Atoi(fields["bitrateKbps"])
				fps, _ := strconv.Atoi(fields["fps"])
				s.logDesktopEncodeSlow(encodeMs, queueDepth, dropped, kfReqs, kbps, fps, fields["codec"])
			case "desktop_qos_adapt":
				out := make(map[string]string, len(fields)+2)
				for k, v := range fields {
					out[k] = v
				}
				if target != "" {
					out["target"] = target
				}
				if transportClass != "" {
					out["transport"] = string(transportClass)
				}
				s.logDiag(level, "perf", "desktop_qos_adapt "+out["reason"]+" ("+out["prevPreset"]+"->"+out["preset"]+" "+out["prevBitrateKbps"]+"->"+out["bitrateKbps"]+"kbps)", out)
			}
		},
	})
	h.ServeVideoConn(parentCtx, conn, r)
}
func clampToUint16(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}
func clampToInt16(v int) int16 {
	if v < math.MinInt16 {
		return math.MinInt16
	}
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(v)
}
func encodeVideoPacketV2ToWire(pkt desktop.VideoPacketV2, wireEpoch uint16, fallbackMeta desktop.H264Meta) ([]byte, error) {
	return desktopv2.EncodePacketToWire(pkt, wireEpoch, fallbackMeta)
}
func encodeVideoPacketV2ToWireInto(dst []byte, pkt desktop.VideoPacketV2, wireEpoch uint16, fallbackMeta desktop.H264Meta) ([]byte, error) {
	return desktopv2.EncodePacketToWireInto(dst, pkt, wireEpoch, fallbackMeta)
}
func stillMaxDimForPreset(preset string, reqMaxW, reqMaxH int) int {
	maxDim := 1440
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "ultra":
		maxDim = 2560
	case "high":
		maxDim = 1920
	case "medium", "", "auto":
		maxDim = 1440
	case "low":
		maxDim = 1080
	case "preview":
		maxDim = 640
	}
	if capDim := max(reqMaxW, reqMaxH); capDim > 0 && capDim < maxDim {
		maxDim = capDim
	}
	if maxDim < 320 {
		maxDim = 320
	}
	return maxDim
}
func stillBaseQualityForTransport(transport desktop.TransportClass) int {
	switch transport {
	case desktop.TransportCellular:
		return 50
	case desktop.TransportTailcat:
		return 58
	case desktop.TransportWAN, desktop.TransportTailscale:
		return 66
	default:
		return 75
	}
}
func stillDefaultPresetForTransport(reqPreset string, transport desktop.TransportClass) string {
	clean := strings.ToLower(strings.TrimSpace(reqPreset))
	if clean == "" || clean == "auto" {
		return zzPick(transport == desktop.TransportCellular, "low", "medium")
	}
	resolved, _ := desktop.ResolveVideoPreset(clean)
	return resolved
}
func resolveJPEGDimensions(raw []byte, imgW, imgH int) (int, int) {
	if imgW > 0 && imgH > 0 {
		return imgW, imgH
	}
	if len(raw) > 0 {
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			return cfg.Width, cfg.Height
		}
	}
	return imgW, imgH
}

type v2RemoteFrame struct {
	JPEG                                            []byte
	Hash, State, Code                               string
	Transient, Unchanged                            bool
	ImageWidth, ImageHeight                         int
	LogicalX, LogicalY, LogicalWidth, LogicalHeight float64
}

func (s *HTTPServer) servePeerDesktopV2VideoWS(parentCtx context.Context, conn *websocket.Conn, target string, spec desktop.TargetSpec, rawCodec, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass, trace *desktopConnectTrace) {
	if trace == nil {
		trace = newDesktopConnectTrace("", target, transportClass)
	}
	if s.tryServePeerDesktopV2VideoOverMesh(parentCtx, conn, target, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace) {
		return
	}
	pwStage := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	s.logDesktopConnectEvent("warn", "desktop_mesh_fallback", trace.traceID, map[string]string{
		"target":    target,
		"hostId":    spec.HostID,
		"from":      "mesh",
		"to":        "ws",
		"reason":    "mesh_unavailable_or_timeout",
		"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
	})
	_ = trace.emitStage(parentCtx, pwStage, V2ConnectStageMeshFallbackWS, connectStageOpts{
		Detail: "falling back to WebSocket video proxy",
		Route:  "ws",
	})
	q := url.Values{}
	if spec.VirtualSlot != "" {
		q.Set("slot", spec.VirtualSlot)
	}
	if rawCodec != "" {
		q.Set("codec", rawCodec)
	}
	if reqPreset != "" {
		q.Set("preset", reqPreset)
	}
	if reqMaxW > 0 {
		q.Set("maxW", strconv.Itoa(reqMaxW))
	}
	if reqMaxH > 0 {
		q.Set("maxH", strconv.Itoa(reqMaxH))
	}
	if transportClass == desktop.TransportCellular {
		q.Set("net", "cellular")
	}
	if trace.traceID != "" {
		q.Set("trace_id", trace.traceID)
	}
	endpoint := "/api/peer/desktop/v2/video/ws"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	extraHdr := make(http.Header)
	if transportClass != "" {
		extraHdr.Set(headerClientTransportClass, string(transportClass))
	}
	if trace.traceID != "" {
		extraHdr.Set(headerDesktopTraceID, trace.traceID)
	}
	peerConn, resp, cleanup, err := s.dialPeerWebSocket(parentCtx, spec.HostID, endpoint, extraHdr)
	if err != nil && resp == nil && parentCtx.Err() == nil {
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-parentCtx.Done():
			timer.Stop()
		case <-timer.C:
			peerConn, resp, cleanup, err = s.dialPeerWebSocket(parentCtx, spec.HostID, endpoint, extraHdr)
		}
	}
	if err == nil {
		defer cleanup()
		defer peerConn.CloseNow()
		_ = splicePeerV2VideoWebSockets(parentCtx, conn, peerConn, v2VideoReadLimit, v2VideoPeerSpliceReadLimit, s.v2VideoWriteDeadline())
		return
	}
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error { return pw.writeJSON(ctx, v) }
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}
	if resp != nil && resp.StatusCode == http.StatusForbidden {
		code, detail := readPeerErrorResponse(resp)
		if code == "" {
			code = ErrCodePeerViewDisabled
		}
		_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "permission_denied", Code: code, Error: v2ErrorDetail(code, errors.New(detail))})
		_ = writeJSONMsg(NewV2ErrorMsg(code, detail))
		_ = trace.emitStage(ctx, pw, V2ConnectStageFatalError, connectStageOpts{
			Detail:    detail,
			Route:     "ws",
			ErrorCode: code,
		})
		_ = conn.Close(websocket.StatusPolicyViolation, code)
		return
	}
	if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented) {
		preset := stillDefaultPresetForTransport(reqPreset, transportClass)
		s.serveStillJPEGV2Loop(ctx, cancel, conn, target, preset, reqMaxW, reqMaxH, "peer/v2-jpeg-fallback", transportClass, V2FlagRemoteFallback, writeJSONMsg, writeBinaryMsg, func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
			return s.fetchPeerStillJPEGV2(fctx, spec.HostID, spec.VirtualSlot, maxDim, quality, ifNoneMatch)
		})
		return
	}
	s.logDiag("warn", "desktop", "peer v2 video dial failed", map[string]string{"target": target, "hostId": spec.HostID, "traceId": trace.traceID, "err": err.Error()})
	_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "offline", Code: ErrCodeTargetOffline, Error: v2ErrorDetail(ErrCodeTargetOffline, err)})
	_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeTargetOffline, err.Error()))
	_ = trace.emitStage(ctx, pw, V2ConnectStageFatalError, connectStageOpts{
		Detail:    err.Error(),
		Route:     "ws",
		ErrorCode: ErrCodeTargetOffline,
	})
	_ = conn.Close(websocket.StatusGoingAway, ErrCodeTargetOffline)
}
func (s *HTTPServer) fetchPeerStillJPEGV2(ctx context.Context, hostID, slot string, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
	q := url.Values{}
	if slot != "" {
		q.Set("slot", slot)
	}
	if maxDim > 0 {
		q.Set("maxDim", strconv.Itoa(maxDim))
	}
	if quality > 0 {
		q.Set("quality", strconv.Itoa(quality))
	}
	if ifNoneMatch != "" {
		q.Set("ifNoneMatchHash", ifNoneMatch)
	}
	var resp struct {
		Asleep        bool    `json:"asleep"`
		Unchanged     bool    `json:"unchanged"`
		PowerState    string  `json:"powerState"`
		Hash          string  `json:"hash"`
		JPEGBase64    string  `json:"jpegBase64"`
		ImageWidth    int     `json:"imageWidth"`
		ImageHeight   int     `json:"imageHeight"`
		LogicalX      float64 `json:"logicalX"`
		LogicalY      float64 `json:"logicalY"`
		LogicalWidth  float64 `json:"logicalWidth"`
		LogicalHeight float64 `json:"logicalHeight"`
	}
	if err := s.callPeerDesktopJSON(ctx, hostID, http.MethodGet, "/api/peer/desktop/thumb?"+q.Encode(), nil, &resp); err != nil {
		var pe *peerHTTPError
		if errors.As(err, &pe) && (pe.Code == ErrCodePeerViewDisabled || pe.Code == ErrCodeScreenRecordingDenied) {
			return v2RemoteFrame{State: "permission_denied", Code: pe.Code}, err
		}
		return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline, Transient: true}, err
	}
	if resp.Asleep {
		st := resp.PowerState
		if st == "" {
			st = "frozen"
		}
		return v2RemoteFrame{State: st}, nil
	}
	if resp.Unchanged || resp.JPEGBase64 == "" {
		return v2RemoteFrame{Hash: resp.Hash, State: "live", Unchanged: true}, nil
	}
	raw, derr := base64.StdEncoding.DecodeString(resp.JPEGBase64)
	if derr != nil {
		return v2RemoteFrame{State: "live"}, derr
	}
	imgW, imgH := resolveJPEGDimensions(raw, resp.ImageWidth, resp.ImageHeight)
	h := resp.Hash
	if h == "" {
		h = desktop.FrameBytesHash(raw)
	}
	return v2RemoteFrame{JPEG: raw, Hash: h, State: "live", ImageWidth: imgW, ImageHeight: imgH, LogicalX: resp.LogicalX, LogicalY: resp.LogicalY, LogicalWidth: resp.LogicalWidth, LogicalHeight: resp.LogicalHeight}, nil
}
func (s *HTTPServer) serveNodeDesktopV2VideoWS(parentCtx context.Context, conn *websocket.Conn, target string, spec desktop.TargetSpec, rawCodec, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error { return pw.writeJSON(ctx, v) }
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}
	if _, msg, _, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
		_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeUnsupportedSlot, msg))
		_ = conn.Close(websocket.StatusUnsupportedData, ErrCodeUnsupportedSlot)
		return
	}
	if s.tryServeNodeDesktopV2VideoTunnel(ctx, conn, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass) {
		return
	}
	preset := stillDefaultPresetForTransport(reqPreset, transportClass)
	s.serveStillJPEGV2Loop(ctx, cancel, conn, target, preset, reqMaxW, reqMaxH, "node/v2-jpeg", transportClass, V2FlagRemoteFallback, writeJSONMsg, writeBinaryMsg, func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
		return s.fetchNodeStillJPEGV2(fctx, spec.NodeID, spec.VirtualSlot, maxDim, quality, ifNoneMatch)
	})
}
func (s *HTTPServer) fetchNodeStillJPEGV2(ctx context.Context, nodeID, slot string, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
	if n, found := s.nodes().Get(nodeID); !found || !n.Connected {
		return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline}, errors.New(V2ErrorMessage(ErrCodeTargetOffline))
	}
	var resp struct {
		Asleep        bool    `json:"asleep"`
		Unchanged     bool    `json:"unchanged"`
		PowerState    string  `json:"powerState"`
		Hash          string  `json:"hash"`
		JPEGBase64    string  `json:"jpegBase64"`
		ImageWidth    int     `json:"imageWidth"`
		ImageHeight   int     `json:"imageHeight"`
		LogicalX      float64 `json:"logicalX"`
		LogicalY      float64 `json:"logicalY"`
		LogicalWidth  float64 `json:"logicalWidth"`
		LogicalHeight float64 `json:"logicalHeight"`
	}
	if rerr := s.callRemoteDesktop(ctx, nodeID, "desktop_thumb", withSlotArg(map[string]any{"maxDim": maxDim, "quality": quality, "ifNoneMatchHash": ifNoneMatch}, slot), 4*time.Second, &resp); rerr != nil {
		if errLower := strings.ToLower(rerr.Error()); strings.Contains(errLower, "unknown desktop action") || strings.Contains(errLower, "unsupported node action") || strings.Contains(errLower, "unsupported action") {
			var fr desktop.FrameResult
			if ferr := s.callRemoteDesktop(ctx, nodeID, "desktop_frame", withSlotArg(map[string]any{"maxDim": maxDim, "quality": quality}, slot), 4*time.Second, &fr); ferr != nil {
				if desktop.IsScreenRecordingDeniedError(ferr) {
					return v2RemoteFrame{State: "permission_denied", Code: ErrCodeScreenRecordingDenied}, ferr
				}
				n2, ok2 := s.nodes().Get(nodeID)
				return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline, Transient: ok2 && n2.Connected}, ferr
			}
			raw, derr := desktop.DecodeFrameBytes(&fr)
			if derr != nil {
				return v2RemoteFrame{State: "live"}, derr
			}
			h := desktop.FrameBytesHash(raw)
			if ifNoneMatch != "" && h == ifNoneMatch {
				return v2RemoteFrame{Hash: h, State: "live", Unchanged: true}, nil
			}
			imgW, imgH := resolveJPEGDimensions(raw, fr.ImageWidth, fr.ImageHeight)
			return v2RemoteFrame{JPEG: raw, Hash: h, State: "live", ImageWidth: imgW, ImageHeight: imgH, LogicalX: fr.LogicalX, LogicalY: fr.LogicalY, LogicalWidth: fr.LogicalWidth, LogicalHeight: fr.LogicalHeight}, nil
		}
		if desktop.IsScreenRecordingDeniedError(rerr) {
			return v2RemoteFrame{State: "permission_denied", Code: ErrCodeScreenRecordingDenied}, rerr
		}
		n2, ok2 := s.nodes().Get(nodeID)
		return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline, Transient: ok2 && n2.Connected}, rerr
	}
	if resp.Asleep {
		st := resp.PowerState
		if st == "" {
			st = "frozen"
		}
		return v2RemoteFrame{State: st}, nil
	}
	if resp.Unchanged || resp.JPEGBase64 == "" {
		return v2RemoteFrame{Hash: resp.Hash, State: "live", Unchanged: true}, nil
	}
	raw, derr := base64.StdEncoding.DecodeString(resp.JPEGBase64)
	if derr != nil {
		return v2RemoteFrame{State: "live"}, derr
	}
	imgW, imgH := resolveJPEGDimensions(raw, resp.ImageWidth, resp.ImageHeight)
	h := resp.Hash
	if h == "" {
		h = desktop.FrameBytesHash(raw)
	}
	return v2RemoteFrame{JPEG: raw, Hash: h, State: "live", ImageWidth: imgW, ImageHeight: imgH, LogicalX: resp.LogicalX, LogicalY: resp.LogicalY, LogicalWidth: resp.LogicalWidth, LogicalHeight: resp.LogicalHeight}, nil
}
func (s *HTTPServer) serveStillJPEGV2Loop(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, target, initialPreset string, initialMaxW, initialMaxH int, backend string, transportClass desktop.TransportClass, baseFlags uint8, writeJSONMsg func(any) error, writeBinaryMsg func(context.Context, []byte) (time.Duration, error), fetchFn func(ctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error)) {
	sessionStart := time.Now()
	var framesSent, bytesSent atomic.Uint64
	var sessionOpenLogged, firstFrameLogged bool
	closeReason := "closed"
	defer func() {
		s.logDesktopSessionClose(time.Since(sessionStart).Milliseconds(), target, closeReason, framesSent.Load(), bytesSent.Load(), 0)
	}()
	baseQuality := stillBaseQualityForTransport(transportClass)
	var mu sync.Mutex
	var preset, viewportW, viewportH, baseMaxDim, curQuality, dimScale = initialPreset, initialMaxW, initialMaxH, stillMaxDimForPreset(initialPreset, initialMaxW, initialMaxH), baseQuality, 1.0
	var clientRTTMs float64
	var paused, forceKey bool
	effectiveStillParamsLocked := func() (int, int) {
		dim := int(math.Round(float64(baseMaxDim) * dimScale))
		if dim < 480 {
			dim = 480
		}
		if dim > baseMaxDim {
			dim = baseMaxDim
		}
		q := curQuality
		if q < 36 {
			q = 36
		}
		if q > 85 {
			q = 85
		}
		return dim, q
	}
	wakeCh := make(chan struct{}, 1)
	triggerWake := func() {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}
	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg V2VideoClientMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "ping":
				_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
			case "pause":
				mu.Lock()
				paused = true
				mu.Unlock()
			case "resume":
				mu.Lock()
				paused, forceKey = false, true
				mu.Unlock()
				triggerWake()
			case "keyframe":
				mu.Lock()
				forceKey = true
				mu.Unlock()
				triggerWake()
			case "profile":
				mu.Lock()
				if msg.Preset != "" {
					preset = stillDefaultPresetForTransport(msg.Preset, transportClass)
				}
				if msg.MaxWidth > 0 {
					viewportW = msg.MaxWidth
				}
				if msg.MaxHeight > 0 {
					viewportH = msg.MaxHeight
				}
				baseMaxDim = stillMaxDimForPreset(preset, viewportW, viewportH)
				dimScale, curQuality, forceKey = 1.0, baseQuality, true
				mu.Unlock()
				triggerWake()
			case "qos_feedback":
				mu.Lock()
				if clientRTTMs = msg.RTTMs; msg.RTTMs >= 450 {
					if curQuality > 38 {
						curQuality -= 8
					}
					if dimScale > 0.65 {
						dimScale -= 0.15
					}
				} else if msg.RTTMs >= 260 {
					if curQuality > 44 {
						curQuality -= 4
					}
				} else if msg.RTTMs > 0 && msg.RTTMs < 110 {
					if curQuality < baseQuality {
						curQuality += 3
						if curQuality > baseQuality {
							curQuality = baseQuality
						}
					}
					if dimScale < 1.0 {
						dimScale += 0.1
						if dimScale > 1.0 {
							dimScale = 1.0
						}
					}
				}
				mu.Unlock()
			}
		}
	}()
	var epoch uint16 = 1
	var seq uint32
	var sentReady bool
	var lastHash, lastState string
	var lastCached *v2RemoteFrame
	var consecutiveErrors int
	for ctx.Err() == nil {
		mu.Lock()
		isPaused := paused
		curDim, curQual := effectiveStillParamsLocked()
		curPreset, wantKey := preset, forceKey
		forceKey = false
		mu.Unlock()
		if isPaused {
			select {
			case <-ctx.Done():
				return
			case <-wakeCh:
				continue
			}
		}
		ifNone := zzPick(wantKey, "", lastHash)
		fctx, fcancel := context.WithTimeout(ctx, 5*time.Second)
		fr, ferr := fetchFn(fctx, curDim, curQual, ifNone)
		fcancel()
		if ctx.Err() != nil {
			return
		}
		nextDelay := v2StillPollInterval
		if ferr != nil || (fr.State != "" && fr.State != "live") {
			st := fr.State
			if st == "" {
				st = "offline"
			}
			code := fr.Code
			if code == "" && ferr != nil {
				code = mapDesktopErrorCode(ferr)
			}
			errText := ""
			if ferr != nil {
				errText = ferr.Error()
			}
			if st == "offline" && fr.Transient {
				consecutiveErrors++
				if consecutiveErrors < v2StillOfflineThreshold {
					s.logDiag("warn", "desktop", "still jpeg transient fetch error ignored", map[string]string{"target": target, "backend": backend, "attempt": strconv.Itoa(consecutiveErrors), "err": errText})
					nextDelay = v2StillTransientRetryDelay
					timer := time.NewTimer(nextDelay)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-wakeCh:
						timer.Stop()
					case <-timer.C:
					}
					continue
				}
			}
			if st != lastState || ferr != nil {
				lastState = st
				s.logDiag("warn", "desktop", "still jpeg emitting non-live target_state", map[string]string{"target": target, "backend": backend, "state": st, "code": code, "err": errText})
				_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: st, Code: code, Error: errText})
			}
			if st == "permission_denied" {
				if code == "" {
					code = ErrCodeScreenRecordingDenied
				}
				_ = writeJSONMsg(NewV2ErrorMsg(code, errText))
				_ = conn.Close(websocket.StatusPolicyViolation, code)
				return
			}
			nextDelay = v2StillOfflineRetryInterval
		} else {
			if consecutiveErrors = 0; lastState != "live" && lastState != "" {
				lastState = "live"
				_ = writeJSONMsg(V2TargetStateMsg{Type: "target_state", Target: target, State: "live"})
			} else if lastState == "" {
				lastState = "live"
			}
			if !sentReady {
				sentReady = true
				if !sessionOpenLogged {
					sessionOpenLogged = true
					s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v2_jpeg", transportClass, "jpeg", curPreset, 6, "ok", "")
				}
				if err := writeJSONMsg(V2VideoReadyMsg{Type: "video_ready", StreamEpoch: epoch, Codec: "jpeg", Preset: curPreset, FPS: 6, BitrateKbps: 0, Backend: backend, TransportClass: string(transportClass)}); err != nil {
					closeReason = "error:write_ready"
					return
				}
			}
			var sendFr *v2RemoteFrame
			flags := baseFlags
			if !fr.Unchanged && len(fr.JPEG) > 0 {
				lastHash = fr.Hash
				copyFr := fr
				lastCached, sendFr = &copyFr, &copyFr
			} else if wantKey && lastCached != nil {
				flags |= V2FlagIdleHeartbeat
				sendFr = lastCached
			}
			if sendFr != nil && sendFr.ImageWidth > 0 && sendFr.ImageHeight > 0 {
				seq++
				if wireBytes, berr := BuildV2StillJPEGFrame(V2StillJPEGParams{StreamEpoch: epoch, Seq: seq, PTSUs: uint64(time.Now().UnixMicro()), Flags: flags, Width: clampToUint16(sendFr.ImageWidth), Height: clampToUint16(sendFr.ImageHeight), LogicalW: clampToUint16(int(math.Round(sendFr.LogicalWidth))), LogicalH: clampToUint16(int(math.Round(sendFr.LogicalHeight))), LogicalX: clampToInt16(int(math.Round(sendFr.LogicalX))), LogicalY: clampToInt16(int(math.Round(sendFr.LogicalY))), JPEG: sendFr.JPEG}); berr == nil {
					writeDur, werr := writeBinaryMsg(ctx, wireBytes)
					if werr != nil {
						closeReason = "error:write_frame"
						return
					}
					framesSent.Add(1)
					bytesSent.Add(uint64(len(wireBytes)))
					if !firstFrameLogged {
						firstFrameLogged = true
						s.logDesktopCaptureFirstFrame(time.Since(sessionStart).Milliseconds(), backend, "jpeg", sendFr.ImageWidth, sendFr.ImageHeight, 6, 0)
					}
					mu.Lock()
					if writeDur > 350*time.Millisecond {
						if curQuality > 36 {
							curQuality -= 6
						}
						if dimScale > 0.6 {
							dimScale -= 0.15
						}
					} else if writeDur < 90*time.Millisecond && (clientRTTMs <= 0 || clientRTTMs < 150) {
						if curQuality < baseQuality {
							curQuality += 2
							if curQuality > baseQuality {
								curQuality = baseQuality
							}
						}
						if dimScale < 1.0 {
							dimScale += 0.08
							if dimScale > 1.0 {
								dimScale = 1.0
							}
						}
					}
					mu.Unlock()
					if writeDur > nextDelay {
						nextDelay = min(writeDur, time.Second)
					}
				}
			}
		}
		timer := time.NewTimer(nextDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wakeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}
