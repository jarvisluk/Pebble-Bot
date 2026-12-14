package channel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/jpeg"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
)

const (
	v2VideoReadLimit            = 64 << 10
	v2VideoWriteTimeout         = 8 * time.Second
	v2VideoPeerSpliceReadLimit  = 16 << 20
	defaultDesktopV2MaxViewers  = 16
	v2StillPollInterval         = 160 * time.Millisecond
	v2StillTransientRetryDelay  = 500 * time.Millisecond
	v2StillOfflineRetryInterval = 2 * time.Second
	v2StillOfflineThreshold     = 3
)

type priorityWSWriter struct {
	conn         *websocket.Conn
	writeTimeout time.Duration
	writeMu      sync.Mutex
	ctrlPending  atomic.Int32
	ctrlDone     chan struct{}
	ctrlMu       sync.Mutex
}

func newPriorityWSWriter(conn *websocket.Conn, writeTimeout time.Duration) *priorityWSWriter {
	return &priorityWSWriter{
		conn:         conn,
		writeTimeout: writeTimeout,
	}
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
	if maxVal > 0 && v > maxVal {
		return maxVal
	}
	return v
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

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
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
	spec := desktop.ParseTarget(target)
	selfHostID := s.selfHostID()
	canonicalTarget := desktop.CanonicalTarget(target, selfHostID)

	releaseViewer, ok := s.acquireDesktopV2Viewer(canonicalTarget)
	if !ok {
		_ = writeV2WSJSONDirect(ctx, conn, NewV2ErrorMsg(ErrCodeTooManyViewers, ""))
		_ = conn.Close(websocket.StatusTryAgainLater, ErrCodeTooManyViewers)
		return
	}
	defer releaseViewer()

	rawCodec := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("codec")))
	reqPreset := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset")))
	reqMaxW := parsePositiveQueryInt(r, "maxW", 4096)
	reqMaxH := parsePositiveQueryInt(r, "maxH", 4096)
	transportClass := classifyTransportClass(r)

	if spec.IsLocalFor(selfHostID) {
		s.serveLocalDesktopV2VideoWS(ctx, conn, target, spec.VirtualSlot, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		s.servePeerDesktopV2VideoWS(ctx, conn, target, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass)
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
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": V2ErrorMessage(ErrCodePeerViewDisabled),
			"code":  ErrCodePeerViewDisabled,
		})
		return
	}
	resetCh := s.sseResetChan()
	select {
	case <-resetCh:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token rotated"})
		return
	default:
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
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

	rawCodec := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("codec")))
	reqPreset := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset")))
	reqMaxW := parsePositiveQueryInt(r, "maxW", 4096)
	reqMaxH := parsePositiveQueryInt(r, "maxH", 4096)
	transportClass := classifyTransportClass(r)
	s.serveLocalDesktopV2VideoWS(ctx, conn, target, slot, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass)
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

func (s *HTTPServer) serveLocalDesktopV2VideoWS(
	parentCtx context.Context,
	conn *websocket.Conn,
	target string,
	slot string,
	rawCodec string,
	reqPreset string,
	reqMaxW int,
	reqMaxH int,
	transportClass desktop.TransportClass,
) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error {
		return pw.writeJSON(ctx, v)
	}
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}

	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		if code == "" {
			code = ErrCodeUnsupportedSlot
		}
		_ = writeJSONMsg(NewV2ErrorMsg(code, err.Error()))
		_ = conn.Close(websocket.StatusUnsupportedData, code)
		return
	}

	reqCodec := s.resolveRequestedV2VideoCodec(rawCodec)
	if reqCodec == "jpeg" {
		s.serveLocalDesktopV2JPEGWS(ctx, cancel, conn, eng, target, slot, reqPreset, reqMaxW, reqMaxH, transportClass, writeJSONMsg, writeBinaryMsg)
		return
	}

	qos := s.newV2QoSController(desktop.QoSOptions{
		RequestedPreset: reqPreset,
		Transport:       transportClass,
		MaxViewportDim:  max(reqMaxW, reqMaxH),
	})

	var (
		mu           sync.Mutex
		streamCtrl   desktop.StreamControl
		streamCancel context.CancelFunc
		reconfigure  bool
		paused       bool
		wireEpoch    uint16
		lastFPS      = 30
	)
	resumeCh := make(chan struct{}, 1)

	emitQoS := func(epoch uint16, preset string, fps, kbps int) {
		if epoch == 0 {
			return
		}
		if fps <= 0 {
			_, cfg := desktop.ResolveVideoPreset(preset)
			fps = cfg.FPS
		}
		_ = writeJSONMsg(V2VideoQoSMsg{
			Type:        "video_qos",
			StreamEpoch: epoch,
			Preset:      preset,
			FPS:         fps,
			BitrateKbps: kbps,
		})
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
					paused = true
					cancelFn = streamCancel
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
				action := qos.SetProfile(msg.Preset, maxDim)
				if action.PresetChanged {
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure = true
					cancelFn = streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					mu.Lock()
					ctrl := streamCtrl
					ep := wireEpoch
					fps := lastFPS
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					emitQoS(ep, qos.CurrentPreset(), fps, action.NewBitrateKbps)
				}

			case "qos_feedback":
				action := qos.OnClientFeedback(desktop.QoSFeedback{
					RTTMs:         msg.RTTMs,
					DecodeMs:      msg.DecodeMs,
					DecodedFPS:    msg.DecodedFPS,
					DroppedFrames: msg.DroppedFrames,
					QueueDepth:    msg.QueueDepth,
				})
				if action.PresetChanged {
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure = true
					cancelFn = streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					mu.Lock()
					ctrl := streamCtrl
					ep := wireEpoch
					fps := lastFPS
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					emitQoS(ep, qos.CurrentPreset(), fps, action.NewBitrateKbps)
				}
			}
		}
	}()

	subscribeV2 := func(
		sctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onPacket func(desktop.VideoPacketV2) error,
	) error {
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
		sctx, scancel := context.WithCancel(ctx)

		mu.Lock()
		streamCancel = scancel
		streamCtrl = nil
		reconfigure = false
		lastFPS = presetCfg.FPS
		mu.Unlock()

		var (
			subEpochMapped   bool
			lastSubEpoch     uint16
			readySentThisSub bool
			lastMeta         desktop.H264Meta
		)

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
			return writeJSONMsg(V2VideoReadyMsg{
				Type:           "video_ready",
				StreamEpoch:    ep,
				Codec:          c,
				Preset:         preset,
				FPS:            fps,
				BitrateKbps:    qos.CurrentBitrateKbps(),
				Backend:        meta.Backend,
				TransportClass: string(transportClass),
			})
		}

		subErr := subscribeV2(
			sctx,
			preset,
			reqCodec,
			func(meta desktop.H264Meta) error {
				lastMeta = meta
				if !subEpochMapped && !readySentThisSub {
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
					subEpochMapped = true
					lastSubEpoch = pkt.Epoch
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

				wireBytes, encErr := encodeVideoPacketV2ToWire(pkt, ep, lastMeta)
				if encErr != nil {
					return encErr
				}
				writeDur, werr := writeBinaryMsg(sctx, wireBytes)
				if werr != nil {
					return werr
				}

				if pkt.Kind == desktop.PacketVideoFrame {
					action := qos.OnFrameWrite(writeDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes))
					if action.PresetChanged {
						mu.Lock()
						reconfigure = true
						mu.Unlock()
						scancel()
						return nil
					}
					if action.BitrateChanged {
						mu.Lock()
						ctrl := streamCtrl
						fps := lastFPS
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
		needRestart := reconfigure
		nowPaused := paused
		mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if needRestart || nowPaused {
			continue
		}
		if subErr != nil {
			code := mapDesktopErrorCode(subErr)
			_ = writeJSONMsg(NewV2ErrorMsg(code, subErr.Error()))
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
	w := pkt.Width
	h := pkt.Height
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
	lw := pkt.LogicalW
	lh := pkt.LogicalH
	lx := pkt.LogicalX
	ly := pkt.LogicalY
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

	hdr := V2FrameHeader{
		Version:     V2WireVersion,
		MsgType:     pkt.MsgType,
		Codec:       pkt.Codec,
		Flags:       pkt.Flags,
		StreamEpoch: wireEpoch,
		PTSUs:       pkt.PTSUs,
		Seq:         pkt.Seq,
		Width:       w,
		Height:      h,
		LogicalW:    lw,
		LogicalH:    lh,
		LogicalX:    lx,
		LogicalY:    ly,
	}

	switch pkt.Kind {
	case desktop.PacketCodecConfig:
		if pkt.Config != nil {
			isHEVC := pkt.Codec == V2CodecHEVC
			v2Cfg := V2CodecConfig{
				CodecStr:    pkt.Config.CodecString,
				Description: pkt.Config.Description,
				ParamSets:   make([]V2ParamSet, 0, len(pkt.Config.ParamSets)),
			}
			if v2Cfg.CodecStr == "" {
				if isHEVC {
					v2Cfg.CodecStr = "hvc1.1.6.L120.90"
				} else {
					v2Cfg.CodecStr = "avc1.640028"
				}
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
				v2Cfg.ParamSets = append(v2Cfg.ParamSets, V2ParamSet{
					NALType: nt,
					Data:    ps,
				})
			}
			return BuildV2CodecConfigFrame(hdr, v2Cfg)
		}
		hdr.MsgType = V2MsgCodecConfig
		hdr.Flags |= V2FlagConfigChanged
		return EncodeV2Frame(hdr, pkt.Payload)

	case desktop.PacketVideoFrame:
		return BuildV2VideoFrame(hdr, pkt.Payload)

	case desktop.PacketStillJPEG:
		return BuildV2StillJPEGFrame(V2StillJPEGParams{
			StreamEpoch: wireEpoch,
			Seq:         pkt.Seq,
			PTSUs:       pkt.PTSUs,
			Flags:       pkt.Flags,
			Width:       w,
			Height:      h,
			LogicalW:    lw,
			LogicalH:    lh,
			LogicalX:    lx,
			LogicalY:    ly,
			JPEG:        pkt.Payload,
		})

	default:
		return EncodeV2Frame(hdr, pkt.Payload)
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
		if transport == desktop.TransportCellular {
			return "low"
		}
		return "medium"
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

func (s *HTTPServer) serveLocalDesktopV2JPEGWS(
	ctx context.Context,
	cancel context.CancelFunc,
	conn *websocket.Conn,
	eng *desktop.Engine,
	target string,
	slot string,
	reqPreset string,
	reqMaxW int,
	reqMaxH int,
	transportClass desktop.TransportClass,
	writeJSONMsg func(any) error,
	writeBinaryMsg func(context.Context, []byte) (time.Duration, error),
) {
	preset := stillDefaultPresetForTransport(reqPreset, transportClass)
	s.serveStillJPEGV2Loop(
		ctx,
		cancel,
		conn,
		target,
		preset,
		reqMaxW,
		reqMaxH,
		"local/v2-jpeg",
		transportClass,
		0,
		writeJSONMsg,
		writeBinaryMsg,
		func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
			var (
				fr  *desktop.FrameResult
				err error
			)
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
			logW, logH := fr.LogicalWidth, fr.LogicalHeight
			logX, logY := fr.LogicalX, fr.LogicalY
			if logW <= 0 || logH <= 0 {
				m := s.localDisplayMetricsV2(fctx, eng, slot)
				if m.LogicalWidth > 0 && m.LogicalHeight > 0 {
					logW, logH = m.LogicalWidth, m.LogicalHeight
					logX, logY = m.LogicalX, m.LogicalY
				}
			}
			return v2RemoteFrame{
				JPEG:          raw,
				Hash:          h,
				State:         "live",
				ImageWidth:    imgW,
				ImageHeight:   imgH,
				LogicalX:      logX,
				LogicalY:      logY,
				LogicalWidth:  logW,
				LogicalHeight: logH,
			}, nil
		},
	)
}

type v2RemoteFrame struct {
	JPEG          []byte
	Hash          string
	State         string
	Code          string
	Transient     bool
	Unchanged     bool
	ImageWidth    int
	ImageHeight   int
	LogicalX      float64
	LogicalY      float64
	LogicalWidth  float64
	LogicalHeight float64
}

func (s *HTTPServer) servePeerDesktopV2VideoWS(
	parentCtx context.Context,
	conn *websocket.Conn,
	target string,
	spec desktop.TargetSpec,
	rawCodec string,
	reqPreset string,
	reqMaxW int,
	reqMaxH int,
	transportClass desktop.TransportClass,
) {
	if s.tryServePeerDesktopV2VideoOverMesh(parentCtx, conn, target, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass) {
		return
	}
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
	endpoint := "/api/peer/desktop/v2/video/ws"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}

	extraHdr := make(http.Header)
	if transportClass != "" {
		extraHdr.Set(headerClientTransportClass, string(transportClass))
	}
	peerConn, resp, cleanup, err := s.dialPeerWebSocket(parentCtx, spec.HostID, endpoint, extraHdr)
	if err == nil {
		defer cleanup()
		defer peerConn.CloseNow()
		_ = splicePeerV2VideoWebSockets(parentCtx, conn, peerConn, v2VideoReadLimit, v2VideoPeerSpliceReadLimit, s.v2VideoWriteDeadline())
		return
	}

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error {
		return pw.writeJSON(ctx, v)
	}
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}

	if resp != nil && resp.StatusCode == http.StatusForbidden {
		code, detail := readPeerErrorResponse(resp)
		if code == "" {
			code = ErrCodePeerViewDisabled
		}
		_ = writeJSONMsg(V2TargetStateMsg{
			Type:   "target_state",
			Target: target,
			State:  "permission_denied",
			Code:   code,
			Error:  v2ErrorDetail(code, errors.New(detail)),
		})
		_ = writeJSONMsg(NewV2ErrorMsg(code, detail))
		_ = conn.Close(websocket.StatusPolicyViolation, code)
		return
	}

	if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented) {
		preset := stillDefaultPresetForTransport(reqPreset, transportClass)
		s.serveStillJPEGV2Loop(
			ctx,
			cancel,
			conn,
			target,
			preset,
			reqMaxW,
			reqMaxH,
			"peer/v2-jpeg-fallback",
			transportClass,
			V2FlagRemoteFallback,
			writeJSONMsg,
			writeBinaryMsg,
			func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
				return s.fetchPeerStillJPEGV2(fctx, spec.HostID, spec.VirtualSlot, maxDim, quality, ifNoneMatch)
			},
		)
		return
	}

	s.logDiag("warn", "desktop", "peer v2 video dial failed", map[string]string{
		"target": target,
		"hostId": spec.HostID,
		"err":    err.Error(),
	})
	_ = writeJSONMsg(V2TargetStateMsg{
		Type:   "target_state",
		Target: target,
		State:  "offline",
		Code:   ErrCodeTargetOffline,
		Error:  v2ErrorDetail(ErrCodeTargetOffline, err),
	})
	_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeTargetOffline, err.Error()))
	_ = conn.Close(websocket.StatusGoingAway, ErrCodeTargetOffline)
}

func (s *HTTPServer) fetchPeerStillJPEGV2(
	ctx context.Context,
	hostID, slot string,
	maxDim, quality int,
	ifNoneMatch string,
) (v2RemoteFrame, error) {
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
	err := s.callPeerDesktopJSON(ctx, hostID, http.MethodGet, "/api/peer/desktop/thumb?"+q.Encode(), nil, &resp)
	if err != nil {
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
	return v2RemoteFrame{
		JPEG:          raw,
		Hash:          h,
		State:         "live",
		ImageWidth:    imgW,
		ImageHeight:   imgH,
		LogicalX:      resp.LogicalX,
		LogicalY:      resp.LogicalY,
		LogicalWidth:  resp.LogicalWidth,
		LogicalHeight: resp.LogicalHeight,
	}, nil
}

func (s *HTTPServer) serveNodeDesktopV2VideoWS(
	parentCtx context.Context,
	conn *websocket.Conn,
	target string,
	spec desktop.TargetSpec,
	rawCodec string,
	reqPreset string,
	reqMaxW int,
	reqMaxH int,
	transportClass desktop.TransportClass,
) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	writeJSONMsg := func(v any) error {
		return pw.writeJSON(ctx, v)
	}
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
	s.serveStillJPEGV2Loop(
		ctx,
		cancel,
		conn,
		target,
		preset,
		reqMaxW,
		reqMaxH,
		"node/v2-jpeg",
		transportClass,
		V2FlagRemoteFallback,
		writeJSONMsg,
		writeBinaryMsg,
		func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
			return s.fetchNodeStillJPEGV2(fctx, spec.NodeID, spec.VirtualSlot, maxDim, quality, ifNoneMatch)
		},
	)
}

func (s *HTTPServer) fetchNodeStillJPEGV2(
	ctx context.Context,
	nodeID, slot string,
	maxDim, quality int,
	ifNoneMatch string,
) (v2RemoteFrame, error) {
	n, found := s.nodes().Get(nodeID)
	if !found || !n.Connected {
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
	rerr := s.callRemoteDesktop(ctx, nodeID, "desktop_thumb", withSlotArg(map[string]any{
		"maxDim":          maxDim,
		"quality":         quality,
		"ifNoneMatchHash": ifNoneMatch,
	}, slot), 4*time.Second, &resp)
	if rerr != nil {
		errLower := strings.ToLower(rerr.Error())
		if strings.Contains(errLower, "unknown desktop action") ||
			strings.Contains(errLower, "unsupported node action") ||
			strings.Contains(errLower, "unsupported action") {
			var fr desktop.FrameResult
			if ferr := s.callRemoteDesktop(ctx, nodeID, "desktop_frame", withSlotArg(map[string]any{
				"maxDim":  maxDim,
				"quality": quality,
			}, slot), 4*time.Second, &fr); ferr != nil {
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
			return v2RemoteFrame{
				JPEG:          raw,
				Hash:          h,
				State:         "live",
				ImageWidth:    imgW,
				ImageHeight:   imgH,
				LogicalX:      fr.LogicalX,
				LogicalY:      fr.LogicalY,
				LogicalWidth:  fr.LogicalWidth,
				LogicalHeight: fr.LogicalHeight,
			}, nil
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
	return v2RemoteFrame{
		JPEG:          raw,
		Hash:          h,
		State:         "live",
		ImageWidth:    imgW,
		ImageHeight:   imgH,
		LogicalX:      resp.LogicalX,
		LogicalY:      resp.LogicalY,
		LogicalWidth:  resp.LogicalWidth,
		LogicalHeight: resp.LogicalHeight,
	}, nil
}

func (s *HTTPServer) serveStillJPEGV2Loop(
	ctx context.Context,
	cancel context.CancelFunc,
	conn *websocket.Conn,
	target string,
	initialPreset string,
	initialMaxW int,
	initialMaxH int,
	backend string,
	transportClass desktop.TransportClass,
	baseFlags uint8,
	writeJSONMsg func(any) error,
	writeBinaryMsg func(context.Context, []byte) (time.Duration, error),
	fetchFn func(ctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error),
) {
	baseQuality := stillBaseQualityForTransport(transportClass)
	var (
		mu          sync.Mutex
		preset      = initialPreset
		viewportW   = initialMaxW
		viewportH   = initialMaxH
		baseMaxDim  = stillMaxDimForPreset(initialPreset, initialMaxW, initialMaxH)
		curQuality  = baseQuality
		dimScale    = 1.0
		clientRTTMs float64
		paused      bool
		forceKey    bool
	)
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
				paused = false
				forceKey = true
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
				dimScale = 1.0
				curQuality = baseQuality
				forceKey = true
				mu.Unlock()
				triggerWake()
			case "qos_feedback":
				mu.Lock()
				clientRTTMs = msg.RTTMs
				if msg.RTTMs >= 450 {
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

	var (
		epoch             uint16 = 1
		seq               uint32
		sentReady         bool
		lastHash          string
		lastState         string
		lastCached        *v2RemoteFrame
		consecutiveErrors int
	)

	for ctx.Err() == nil {
		mu.Lock()
		isPaused := paused
		curDim, curQual := effectiveStillParamsLocked()
		curPreset := preset
		wantKey := forceKey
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

		ifNone := lastHash
		if wantKey {
			ifNone = ""
		}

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
			if st == "offline" && sentReady && fr.Transient {
				consecutiveErrors++
				if consecutiveErrors < v2StillOfflineThreshold {
					s.logDiag("warn", "desktop", "still jpeg transient fetch error ignored", map[string]string{
						"target":  target,
						"backend": backend,
						"attempt": strconv.Itoa(consecutiveErrors),
						"err":     errText,
					})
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
				s.logDiag("warn", "desktop", "still jpeg emitting non-live target_state", map[string]string{
					"target":  target,
					"backend": backend,
					"state":   st,
					"code":    code,
					"err":     errText,
				})
				_ = writeJSONMsg(V2TargetStateMsg{
					Type:   "target_state",
					Target: target,
					State:  st,
					Code:   code,
					Error:  errText,
				})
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
			consecutiveErrors = 0
			if lastState != "live" && lastState != "" {
				lastState = "live"
				_ = writeJSONMsg(V2TargetStateMsg{
					Type:   "target_state",
					Target: target,
					State:  "live",
				})
			} else if lastState == "" {
				lastState = "live"
			}

			if !sentReady {
				sentReady = true
				if err := writeJSONMsg(V2VideoReadyMsg{
					Type:           "video_ready",
					StreamEpoch:    epoch,
					Codec:          "jpeg",
					Preset:         curPreset,
					FPS:            6,
					BitrateKbps:    0,
					Backend:        backend,
					TransportClass: string(transportClass),
				}); err != nil {
					return
				}
			}

			var sendFr *v2RemoteFrame
			flags := baseFlags
			if !fr.Unchanged && len(fr.JPEG) > 0 {
				lastHash = fr.Hash
				copyFr := fr
				lastCached = &copyFr
				sendFr = &copyFr
			} else if wantKey && lastCached != nil {
				flags |= V2FlagIdleHeartbeat
				sendFr = lastCached
			}

			if sendFr != nil && sendFr.ImageWidth > 0 && sendFr.ImageHeight > 0 {
				seq++
				wireBytes, berr := BuildV2StillJPEGFrame(V2StillJPEGParams{
					StreamEpoch: epoch,
					Seq:         seq,
					PTSUs:       uint64(time.Now().UnixMicro()),
					Flags:       flags,
					Width:       clampToUint16(sendFr.ImageWidth),
					Height:      clampToUint16(sendFr.ImageHeight),
					LogicalW:    clampToUint16(int(math.Round(sendFr.LogicalWidth))),
					LogicalH:    clampToUint16(int(math.Round(sendFr.LogicalHeight))),
					LogicalX:    clampToInt16(int(math.Round(sendFr.LogicalX))),
					LogicalY:    clampToInt16(int(math.Round(sendFr.LogicalY))),
					JPEG:        sendFr.JPEG,
				})
				if berr == nil {
					writeDur, werr := writeBinaryMsg(ctx, wireBytes)
					if werr != nil {
						return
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
