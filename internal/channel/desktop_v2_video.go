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
		s.serveLocalDesktopV2VideoWS(ctx, conn, target, spec.VirtualSlot, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace)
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
	rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("codec"))), strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset"))), parsePositiveQueryInt(r, "maxW", 4096), parsePositiveQueryInt(r, "maxH", 4096), classifyTransportClass(r)
	trace := newDesktopConnectTrace(resolveDesktopTraceID(r), target, transportClass)
	s.logDesktopConnectEvent("info", "desktop_connect_start", trace.traceID, map[string]string{
		"target":    target,
		"mode":      "peer_ws",
		"codec":     rawCodec,
		"preset":    reqPreset,
		"transport": string(transportClass),
	})
	s.serveLocalDesktopV2VideoWS(ctx, conn, target, slot, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace)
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
func (s *HTTPServer) serveLocalDesktopV2VideoWS(parentCtx context.Context, conn *websocket.Conn, target, slot, rawCodec, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass, trace *desktopConnectTrace) {
	if trace == nil {
		trace = newDesktopConnectTrace("", target, transportClass)
	}
	sessionStart := time.Now()
	var framesSent, bytesSent, droppedFrames, keyframeRequests atomic.Uint64
	var sessionOpenLogged atomic.Bool
	closeReason := "closed"
	defer func() {
		s.logDesktopSessionClose(time.Since(sessionStart).Milliseconds(), target, closeReason, framesSent.Load(), bytesSent.Load(), droppedFrames.Load())
	}()
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error { return pw.writeJSON(ctx, v) }
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		if code == "" {
			code = ErrCodeUnsupportedSlot
		}
		closeReason = "error:" + code
		if sessionOpenLogged.CompareAndSwap(false, true) {
			s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v2_local", transportClass, rawCodec, reqPreset, 0, "error", err.Error())
		}
		_ = writeJSONMsg(NewV2ErrorMsg(code, err.Error()))
		_ = trace.emitStage(ctx, pw, V2ConnectStageFatalError, connectStageOpts{
			Detail:    err.Error(),
			Route:     "local",
			ErrorCode: code,
		})
		_ = conn.Close(websocket.StatusUnsupportedData, code)
		return
	}
	reqCodec := s.resolveRequestedV2VideoCodec(rawCodec)
	if reqCodec == "jpeg" {
		closeReason = "delegated_jpeg"
		s.serveLocalDesktopV2JPEGWS(ctx, cancel, conn, eng, target, slot, reqPreset, reqMaxW, reqMaxH, transportClass, writeJSONMsg, writeBinaryMsg)
		return
	}
	qos := s.newV2QoSController(desktop.QoSOptions{RequestedPreset: reqPreset, Transport: transportClass, MaxViewportDim: max(reqMaxW, reqMaxH)})
	encodeSlowLimiter := newDiagRateLimiter(desktopEncodeSlowMinInterval)
	var mu sync.Mutex
	var streamCtrl desktop.StreamControl
	var streamCancel context.CancelFunc
	var reconfigure, paused bool
	var wireEpoch uint16
	var lastFPS = 30
	resumeCh := make(chan struct{}, 1)
	emitQoS := func(epoch uint16, preset string, fps, kbps int) {
		if epoch == 0 {
			return
		}
		if fps <= 0 {
			_, cfg := desktop.ResolveVideoPreset(preset)
			fps = cfg.FPS
		}
		_ = writeJSONMsg(V2VideoQoSMsg{Type: "video_qos", StreamEpoch: epoch, Preset: preset, FPS: fps, BitrateKbps: kbps})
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
			case "keyframe":
				keyframeRequests.Add(1)
				mu.Lock()
				ctrl := streamCtrl
				mu.Unlock()
				if ctrl != nil {
					ctrl.ForceKeyframe()
				}
			case "pause":
				var cancelFn context.CancelFunc
				mu.Lock()
				if !paused {
					paused, cancelFn = true, streamCancel
				}
				mu.Unlock()
				if cancelFn != nil {
					cancelFn()
				}
			case "resume":
				mu.Lock()
				wasPaused := paused
				paused = false
				mu.Unlock()
				if wasPaused {
					select {
					case resumeCh <- struct{}{}:
					default:
					}
				}
			case "profile":
				maxDim := msg.MaxWidth
				if msg.MaxHeight > maxDim {
					maxDim = msg.MaxHeight
				}
				if action := qos.SetProfile(msg.Preset, maxDim); action.PresetChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					mu.Lock()
					ctrl, ep, fps := streamCtrl, wireEpoch, lastFPS
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					emitQoS(ep, qos.CurrentPreset(), fps, action.NewBitrateKbps)
				}
			case "qos_feedback":
				if action := qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: msg.RTTMs, DecodeMs: msg.DecodeMs, DecodedFPS: msg.DecodedFPS, DroppedFrames: msg.DroppedFrames, QueueDepth: msg.QueueDepth}); action.PresetChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					mu.Lock()
					ctrl, ep, fps := streamCtrl, wireEpoch, lastFPS
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					emitQoS(ep, qos.CurrentPreset(), fps, action.NewBitrateKbps)
				}
			}
		}
	}()
	subscribeV2 := func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onPacket func(desktop.VideoPacketV2) error) error {
		if hooks := s.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
			return hooks.streamHub.SubscribeV2(sctx, preset, codec, onMeta, onReady, onPacket)
		}
		return eng.SubscribeVideoStreamV2(sctx, preset, codec, onMeta, onReady, onPacket)
	}
	for ctx.Err() == nil {
		mu.Lock()
		isPaused := paused
		mu.Unlock()
		if isPaused {
			select {
			case <-ctx.Done():
				return
			case <-resumeCh:
				continue
			}
		}
		preset := qos.CurrentPreset()
		_, presetCfg := desktop.ResolveVideoPreset(preset)
		subStart := time.Now()
		var firstCaptureFrameLogged bool
		sctx, scancel := context.WithCancel(ctx)
		mu.Lock()
		streamCancel, streamCtrl, reconfigure, lastFPS = scancel, nil, false, presetCfg.FPS
		mu.Unlock()
		var subEpochMapped bool
		var lastSubEpoch uint16
		var readySentThisSub bool
		var lastMeta desktop.H264Meta
		nextWireEpoch := func() uint16 {
			mu.Lock()
			wireEpoch++
			if wireEpoch == 0 {
				wireEpoch = 1
			}
			ep := wireEpoch
			mu.Unlock()
			return ep
		}
		currentWireEpoch := func() uint16 {
			mu.Lock()
			ep := wireEpoch
			mu.Unlock()
			return ep
		}
		sendVideoReady := func(ep uint16, codecName string, meta desktop.H264Meta) error {
			c := strings.ToLower(strings.TrimSpace(codecName))
			if c == "" {
				c = reqCodec
			}
			fps := meta.FPS
			if fps <= 0 {
				fps = presetCfg.FPS
			}
			mu.Lock()
			lastFPS = fps
			mu.Unlock()
			if sessionOpenLogged.CompareAndSwap(false, true) {
				s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v2_local", transportClass, c, preset, fps, "ok", "")
				_ = trace.emitStage(ctx, pw, V2ConnectStageCaptureStarting, connectStageOpts{
					Detail: "local screen capture started",
					Route:  "local",
				})
			}
			return writeJSONMsg(V2VideoReadyMsg{Type: "video_ready", StreamEpoch: ep, Codec: c, Preset: preset, FPS: fps, BitrateKbps: qos.CurrentBitrateKbps(), Backend: meta.Backend, TransportClass: string(transportClass)})
		}
		var wireBuf []byte
		subErr := subscribeV2(sctx, preset, reqCodec, func(meta desktop.H264Meta) error {
			qos.SetSourceMaxDim(max(meta.Width, meta.Height))
			if lastMeta = meta; !subEpochMapped && !readySentThisSub {
				ep := nextWireEpoch()
				readySentThisSub = true
				return sendVideoReady(ep, meta.Codec, meta)
			}
			return nil
		},
			func(ctrl desktop.StreamControl) {
				mu.Lock()
				streamCtrl = ctrl
				mu.Unlock()
				if ctrl != nil {
					if kbps := qos.CurrentBitrateKbps(); kbps > 0 {
						ctrl.SetBitrate(kbps)
					}
				}
			},
			func(pkt desktop.VideoPacketV2) error {
				if sctx.Err() != nil {
					return sctx.Err()
				}
				var ep uint16
				if !subEpochMapped {
					subEpochMapped, lastSubEpoch = true, pkt.Epoch
					if !readySentThisSub {
						ep = nextWireEpoch()
						readySentThisSub = true
						if err := sendVideoReady(ep, V2CodecName(pkt.Codec), lastMeta); err != nil {
							return err
						}
					} else {
						ep = currentWireEpoch()
					}
				} else if pkt.Epoch != lastSubEpoch {
					lastSubEpoch = pkt.Epoch
					ep = nextWireEpoch()
					if err := sendVideoReady(ep, V2CodecName(pkt.Codec), lastMeta); err != nil {
						return err
					}
				} else {
					ep = currentWireEpoch()
				}
				wireBytes, encErr := encodeVideoPacketV2ToWireInto(wireBuf, pkt, ep, lastMeta)
				if encErr != nil {
					return encErr
				}
				if cap(wireBytes) <= 512*1024 {
					wireBuf = wireBytes
				}
				isFirstVideoFrame := pkt.Kind == desktop.PacketVideoFrame && !firstCaptureFrameLogged
				if isFirstVideoFrame {
					_ = trace.emitStage(sctx, pw, V2ConnectStageFirstFrameProxied, connectStageOpts{
						Detail: "first local video frame ready",
						Route:  "local",
					})
				}
				writeDur, werr := writeBinaryMsg(sctx, wireBytes)
				if werr != nil {
					return werr
				}
				framesSent.Add(1)
				bytesSent.Add(uint64(len(wireBytes)))
				if pkt.Kind == desktop.PacketVideoFrame {
					if !firstCaptureFrameLogged {
						firstCaptureFrameLogged = true
						w := int(pkt.Width)
						if w == 0 {
							w = lastMeta.Width
						}
						h := int(pkt.Height)
						if h == 0 {
							h = lastMeta.Height
						}
						fps := lastMeta.FPS
						if fps <= 0 {
							fps = presetCfg.FPS
						}
						s.logDesktopCaptureFirstFrame(time.Since(subStart).Milliseconds(), lastMeta.Backend, V2CodecName(pkt.Codec), w, h, fps, qos.CurrentBitrateKbps())
						s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
							"target":    target,
							"backend":   lastMeta.Backend,
							"route":     "local",
							"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
						})
					}
					var action desktop.QoSAction
					if pkt.Flags&desktop.FlagDiscontinuity != 0 {
						droppedFrames.Add(1)
						action = qos.OnCongestionSignal()
					} else {
						action = qos.OnFrameWriteEx(writeDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes), pkt.Flags&desktop.FlagIdleHeartbeat != 0)
					}
					if writeDur.Milliseconds() >= desktopEncodeSlowThresholdMs && encodeSlowLimiter.Allow(time.Now()) {
						mu.Lock()
						fps := lastFPS
						mu.Unlock()
						s.logDesktopEncodeSlow(writeDur.Milliseconds(), 0, droppedFrames.Load(), keyframeRequests.Load(), qos.CurrentBitrateKbps(), fps, V2CodecName(pkt.Codec))
					}
					if action.PresetChanged {
						s.logDesktopQoSAdapt(target, transportClass, action)
						mu.Lock()
						reconfigure = true
						mu.Unlock()
						scancel()
						return nil
					}
					if action.BitrateChanged {
						s.logDesktopQoSAdapt(target, transportClass, action)
						mu.Lock()
						ctrl, fps := streamCtrl, lastFPS
						mu.Unlock()
						if ctrl != nil {
							ctrl.SetBitrate(action.NewBitrateKbps)
						}
						emitQoS(ep, qos.CurrentPreset(), fps, action.NewBitrateKbps)
					}
				}
				return nil
			},
		)
		scancel()
		mu.Lock()
		streamCancel = nil
		needRestart, nowPaused := reconfigure, paused
		mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if needRestart || nowPaused {
			continue
		}
		if subErr != nil {
			code := mapDesktopErrorCode(subErr)
			closeReason = "error:" + code
			if sessionOpenLogged.CompareAndSwap(false, true) {
				s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v2_local", transportClass, reqCodec, preset, presetCfg.FPS, "error", subErr.Error())
			}
			_ = writeJSONMsg(NewV2ErrorMsg(code, subErr.Error()))
			_ = trace.emitStage(ctx, pw, V2ConnectStageFatalError, connectStageOpts{
				Detail:    subErr.Error(),
				Route:     "local",
				ErrorCode: code,
			})
			closeStatus := websocket.StatusInternalError
			if code == ErrCodeScreenRecordingDenied {
				closeStatus = websocket.StatusPolicyViolation
			}
			_ = conn.Close(closeStatus, code)
			return
		}
	}
}
func stripAnnexBStartCode(b []byte) []byte {
	if len(b) >= 4 && b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] == 1 {
		return b[4:]
	}
	if len(b) >= 3 && b[0] == 0 && b[1] == 0 && b[2] == 1 {
		return b[3:]
	}
	return b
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
	return encodeVideoPacketV2ToWireInto(nil, pkt, wireEpoch, fallbackMeta)
}
func encodeVideoPacketV2ToWireInto(dst []byte, pkt desktop.VideoPacketV2, wireEpoch uint16, fallbackMeta desktop.H264Meta) ([]byte, error) {
	w, h := pkt.Width, pkt.Height
	if w == 0 {
		w = clampToUint16(fallbackMeta.Width)
	}
	if h == 0 {
		h = clampToUint16(fallbackMeta.Height)
	}
	if w == 0 {
		w = 1280
	}
	if h == 0 {
		h = 720
	}
	lw, lh, lx, ly := pkt.LogicalW, pkt.LogicalH, pkt.LogicalX, pkt.LogicalY
	if lw == 0 && fallbackMeta.LogicalWidth > 0 {
		lw = clampToUint16(int(math.Round(fallbackMeta.LogicalWidth)))
		lx = clampToInt16(int(math.Round(fallbackMeta.LogicalX)))
	}
	if lh == 0 && fallbackMeta.LogicalHeight > 0 {
		lh = clampToUint16(int(math.Round(fallbackMeta.LogicalHeight)))
		ly = clampToInt16(int(math.Round(fallbackMeta.LogicalY)))
	}
	if lw == 0 {
		lw = w
	}
	if lh == 0 {
		lh = h
	}
	hdr := V2FrameHeader{Version: V2WireVersion, MsgType: pkt.MsgType, Codec: pkt.Codec, Flags: pkt.Flags, StreamEpoch: wireEpoch, PTSUs: pkt.PTSUs, Seq: pkt.Seq, Width: w, Height: h, LogicalW: lw, LogicalH: lh, LogicalX: lx, LogicalY: ly}
	switch pkt.Kind {
	case desktop.PacketCodecConfig:
		if pkt.Config != nil {
			isHEVC, v2Cfg := pkt.Codec == V2CodecHEVC, V2CodecConfig{CodecStr: pkt.Config.CodecString, Description: pkt.Config.Description, ParamSets: make([]V2ParamSet, 0, len(pkt.Config.ParamSets))}
			if v2Cfg.CodecStr == "" {
				v2Cfg.CodecStr = zzPick(isHEVC, "hvc1.1.6.L120.90", "avc1.640028")
			}
			for _, raw := range pkt.Config.ParamSets {
				ps := stripAnnexBStartCode(raw)
				if len(ps) == 0 || len(ps) > math.MaxUint16 {
					continue
				}
				var nt uint8
				if isHEVC {
					if len(ps) < 2 {
						continue
					}
					nt = (ps[0] >> 1) & 0x3F
				} else {
					nt = ps[0] & 0x1F
				}
				v2Cfg.ParamSets = append(v2Cfg.ParamSets, V2ParamSet{NALType: nt, Data: ps})
			}
			return BuildV2CodecConfigFrameInto(dst, hdr, v2Cfg)
		}
		hdr.MsgType = V2MsgCodecConfig
		hdr.Flags |= V2FlagConfigChanged
		return EncodeV2FrameInto(dst, hdr, pkt.Payload)
	case desktop.PacketVideoFrame:
		return BuildV2VideoFrameInto(dst, hdr, pkt.Payload)
	case desktop.PacketStillJPEG:
		return BuildV2StillJPEGFrameInto(dst, V2StillJPEGParams{StreamEpoch: wireEpoch, Seq: pkt.Seq, PTSUs: pkt.PTSUs, Flags: pkt.Flags, Width: w, Height: h, LogicalW: lw, LogicalH: lh, LogicalX: lx, LogicalY: ly, JPEG: pkt.Payload})
	default:
		return EncodeV2FrameInto(dst, hdr, pkt.Payload)
	}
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
func (s *HTTPServer) serveLocalDesktopV2JPEGWS(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, eng *desktop.Engine, target, slot, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass, writeJSONMsg func(any) error, writeBinaryMsg func(context.Context, []byte) (time.Duration, error)) {
	preset := stillDefaultPresetForTransport(reqPreset, transportClass)
	s.serveStillJPEGV2Loop(ctx, cancel, conn, target, preset, reqMaxW, reqMaxH, "local/v2-jpeg", transportClass, 0, writeJSONMsg, writeBinaryMsg, func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
		var fr *desktop.FrameResult
		var err error
		if hooks := s.v2LocalHooks; hooks != nil && hooks.frame != nil {
			fr, err = hooks.frame(fctx, slot, maxDim, quality)
		} else {
			fr, err = eng.Frame(fctx, "", maxDim, quality)
		}
		if err != nil {
			if desktop.IsScreenRecordingDeniedError(err) {
				return v2RemoteFrame{State: "permission_denied", Code: ErrCodeScreenRecordingDenied}, err
			}
			return v2RemoteFrame{State: "offline", Code: mapDesktopErrorCode(err)}, err
		}
		raw, derr := desktop.DecodeFrameBytes(fr)
		if derr != nil {
			return v2RemoteFrame{State: "live"}, derr
		}
		h := desktop.FrameBytesHash(raw)
		if ifNoneMatch != "" && h == ifNoneMatch {
			return v2RemoteFrame{Hash: h, State: "live", Unchanged: true}, nil
		}
		imgW, imgH := resolveJPEGDimensions(raw, fr.ImageWidth, fr.ImageHeight)
		logW, logH, logX, logY := fr.LogicalWidth, fr.LogicalHeight, fr.LogicalX, fr.LogicalY
		if logW <= 0 || logH <= 0 {
			if m := s.localDisplayMetricsV2(fctx, eng, slot); m.LogicalWidth > 0 && m.LogicalHeight > 0 {
				logW, logH, logX, logY = m.LogicalWidth, m.LogicalHeight, m.LogicalX, m.LogicalY
			}
		}
		return v2RemoteFrame{JPEG: raw, Hash: h, State: "live", ImageWidth: imgW, ImageHeight: imgH, LogicalX: logX, LogicalY: logY, LogicalWidth: logW, LogicalHeight: logH}, nil
	})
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
