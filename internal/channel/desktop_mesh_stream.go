package channel

import (
	"bot-hub/internal/desktop"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	meshVideoStreamMsgJSON   byte = 0x01
	meshVideoStreamMsgBinary byte = 0x02

	meshVideoStreamHeaderLen       = 5
	meshVideoStreamMaxJSON         = 64 << 10
	meshVideoStreamMaxBinary       = 16 << 20
	meshVideoStreamHandshakeWindow = 4000 * time.Millisecond
	meshVideoStreamMaxDeltas       = 6
)

type meshStreamDeadliner interface {
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type meshStreamWriter struct {
	w            io.Writer
	dl           meshStreamDeadliner
	writeTimeout time.Duration
	writeMu      sync.Mutex
	writeBuf     []byte
	ctrlPending  atomic.Int32
	ctrlDone     chan struct{}
	ctrlMu       sync.Mutex
}

func newMeshStreamWriter(w io.Writer, writeTimeout time.Duration) *meshStreamWriter {
	if writeTimeout <= 0 {
		writeTimeout = v2VideoWriteTimeout
	}
	dl, _ := w.(meshStreamDeadliner)
	return &meshStreamWriter{w: w, dl: dl, writeTimeout: writeTimeout}
}

func writeMeshVideoFrameRaw(w io.Writer, dl meshStreamDeadliner, timeout time.Duration, kind byte, payload []byte) error {
	return writeMeshVideoFrameRawBuf(w, dl, timeout, kind, payload, nil)
}

func writeMeshVideoFrameRawBuf(w io.Writer, dl meshStreamDeadliner, timeout time.Duration, kind byte, payload []byte, scratch *[]byte) error {
	if dl != nil && timeout > 0 {
		_ = dl.SetWriteDeadline(time.Now().Add(timeout))
	}
	// Coalesce header + payload into a single Write for packets <= 64 KiB so
	// QUIC emits one STREAM frame instead of splitting the 5-byte header.
	if len(payload) <= 64<<10 {
		total := meshVideoStreamHeaderLen + len(payload)
		var buf []byte
		if scratch != nil {
			if cap(*scratch) < total {
				*scratch = make([]byte, total)
			}
			buf = (*scratch)[:total]
		} else {
			var stackBuf [4096]byte
			if total <= len(stackBuf) {
				buf = stackBuf[:total]
			} else {
				buf = make([]byte, total)
			}
		}
		buf[0] = kind
		binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
		copy(buf[meshVideoStreamHeaderLen:], payload)
		_, err := w.Write(buf)
		return err
	}
	var hdr [meshVideoStreamHeaderLen]byte
	hdr[0] = kind
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readMeshVideoFrameRaw(r io.Reader, dl meshStreamDeadliner, timeout time.Duration) (byte, []byte, error) {
	if dl != nil && timeout > 0 {
		_ = dl.SetReadDeadline(time.Now().Add(timeout))
		defer func() { _ = dl.SetReadDeadline(time.Time{}) }()
	}
	var hdr [meshVideoStreamHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	kind := hdr[0]
	n := binary.BigEndian.Uint32(hdr[1:5])
	switch kind {
	case meshVideoStreamMsgJSON:
		if n > meshVideoStreamMaxJSON {
			return 0, nil, fmt.Errorf("mesh video json frame too large: %d", n)
		}
	case meshVideoStreamMsgBinary:
		if n > meshVideoStreamMaxBinary {
			return 0, nil, fmt.Errorf("mesh video binary frame too large: %d", n)
		}
	default:
		return 0, nil, fmt.Errorf("unknown mesh video stream frame kind 0x%02x", kind)
	}
	payload := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return kind, payload, nil
}

func (mw *meshStreamWriter) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return mw.writeRawJSON(b)
}

func (mw *meshStreamWriter) writeRawJSON(b []byte) error {
	mw.ctrlMu.Lock()
	if mw.ctrlPending.Add(1) == 1 {
		mw.ctrlDone = make(chan struct{})
	}
	mw.ctrlMu.Unlock()
	defer func() {
		mw.ctrlMu.Lock()
		if mw.ctrlPending.Add(-1) == 0 && mw.ctrlDone != nil {
			close(mw.ctrlDone)
			mw.ctrlDone = nil
		}
		mw.ctrlMu.Unlock()
	}()
	mw.writeMu.Lock()
	defer mw.writeMu.Unlock()
	return writeMeshVideoFrameRawBuf(mw.w, mw.dl, mw.writeTimeout, meshVideoStreamMsgJSON, b, &mw.writeBuf)
}

func (mw *meshStreamWriter) writeBinary(ctx context.Context, payload []byte) (time.Duration, error) {
	for mw.ctrlPending.Load() > 0 {
		mw.ctrlMu.Lock()
		ch := mw.ctrlDone
		mw.ctrlMu.Unlock()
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
	mw.writeMu.Lock()
	defer mw.writeMu.Unlock()
	err := writeMeshVideoFrameRawBuf(mw.w, mw.dl, mw.writeTimeout, meshVideoStreamMsgBinary, payload, &mw.writeBuf)
	return time.Since(t0), err
}

func desktopTransportFromMeshStream(stream io.ReadWriteCloser, node *mesh.Node, peer mesh.PeerID) desktop.TransportClass {
	var remoteAddr net.Addr
	if nc, ok := stream.(net.Conn); ok && nc != nil {
		remoteAddr = nc.RemoteAddr()
	}
	if mpa, ok := remoteAddr.(mesh.MeshPeerAddr); ok && mpa.Underlying == nil {
		remoteAddr = nil
	}
	if remoteAddr == nil && node != nil && !peer.IsZero() {
		remoteAddr = node.PeerRemoteAddr(peer)
	}
	if remoteAddr == nil {
		return desktop.TransportWAN
	}
	switch tunnel.ClassifyMeshRemoteAddr(remoteAddr) {
	case tunnel.ClassLoopback, tunnel.ClassLAN:
		return desktop.TransportLAN
	case tunnel.ClassRelay:
		return desktop.TransportTailcat
	default:
		return desktop.TransportWAN
	}
}

func (b *DesktopMeshBridge) handleInboundVideoStream(connCtx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if b == nil || b.srv == nil || peer.IsZero() || stream == nil {
		return
	}
	if !b.isPeerTrusted(peer) {
		mw := newMeshStreamWriter(stream, b.srv.v2VideoWriteDeadline())
		_ = mw.writeJSON(NewV2ErrorMsg("peer_untrusted", "mesh peer is not paired or trusted"))
		_ = stream.Close()
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.wg.Add(1)
	b.mu.Unlock()
	defer b.wg.Done()

	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	go func() {
		select {
		case <-connCtx.Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	reader := bufio.NewReaderSize(stream, 64<<10)
	dl, _ := stream.(meshStreamDeadliner)
	mw := newMeshStreamWriter(stream, b.srv.v2VideoWriteDeadline())

	kind, rawReq, err := readMeshVideoFrameRaw(reader, dl, meshVideoStreamHandshakeWindow)
	if err != nil || kind != meshVideoStreamMsgJSON {
		return
	}
	var req peerDesktopMeshStartReq
	if err := json.Unmarshal(rawReq, &req); err != nil {
		_ = mw.writeJSON(NewV2ErrorMsg("invalid_request", "invalid mesh video start request"))
		return
	}

	slot := strings.TrimSpace(req.Slot)
	target, canonical, _ := b.targetForSlot(slot)
	if !b.srv.peerDesktopViewAllowed() {
		_ = mw.writeJSON(V2TargetStateMsg{Type: "target_state", Target: target, State: "permission_denied", Code: ErrCodePeerViewDisabled, Error: V2ErrorMessage(ErrCodePeerViewDisabled)})
		_ = mw.writeJSON(NewV2ErrorMsg(ErrCodePeerViewDisabled, V2ErrorMessage(ErrCodePeerViewDisabled)))
		return
	}

	eng, err := b.srv.localDeskPool().ForSlot(slot)
	if err != nil {
		code := cmp.Or(mapDesktopErrorCode(err), ErrCodeUnsupportedSlot)
		_ = mw.writeJSON(NewV2ErrorMsg(code, err.Error()))
		return
	}

	releaseViewer, ok := b.srv.acquireDesktopV2Viewer(canonical)
	if !ok {
		_ = mw.writeJSON(NewV2ErrorMsg(ErrCodeTooManyViewers, ""))
		return
	}
	defer releaseViewer()

	b.activeStreamConns.Add(1)
	defer b.activeStreamConns.Add(-1)

	reqCodec := b.srv.resolveRequestedV2VideoCodec(req.Codec)
	if reqCodec == "jpeg" {
		reqCodec = "h264"
	}
	peerTransport := desktopTransportFromMeshStream(stream, b.node, peer)
	effTransport := peerTransport
	if clientTransport, ok := desktop.ParseTransportClass(req.TransportClass); ok {
		effTransport = desktop.MinTransportClass(peerTransport, clientTransport)
	}
	cleanReqPreset := strings.ToLower(strings.TrimSpace(req.Preset))
	if cleanReqPreset == "balanced" {
		cleanReqPreset = ""
	}
	qos := b.srv.newV2QoSController(desktop.QoSOptions{RequestedPreset: cleanReqPreset, Transport: effTransport, MaxViewportDim: max(req.MaxW, req.MaxH)})
	sessionStart := time.Now()
	var framesSent, bytesSent, droppedFrames, keyframeRequests atomic.Uint64
	var sessionOpenLogged atomic.Bool
	closeReason := "closed"
	defer func() {
		b.srv.logDesktopSessionClose(time.Since(sessionStart).Milliseconds(), target, closeReason, framesSent.Load(), bytesSent.Load(), droppedFrames.Load())
	}()
	encodeSlowLimiter := newDiagRateLimiter(desktopEncodeSlowMinInterval)

	var mu sync.Mutex
	var streamCtrl desktop.StreamControl
	var streamCancel context.CancelFunc
	var reconfigure, paused bool
	var wireEpoch uint16
	var lastFPS = 60
	resumeCh := make(chan struct{}, 1)

	emitQoS := func(epoch uint16, preset string, fps, kbps int) {
		if epoch == 0 {
			return
		}
		if fps <= 0 {
			_, cfg := desktop.ResolveVideoPreset(preset)
			fps = cfg.FPS
		}
		_ = mw.writeJSON(V2VideoQoSMsg{Type: "video_qos", StreamEpoch: epoch, Preset: preset, FPS: fps, BitrateKbps: kbps})
	}

	go func() {
		defer cancel()
		for {
			mkind, data, rerr := readMeshVideoFrameRaw(reader, nil, 0)
			if rerr != nil {
				return
			}
			if mkind != meshVideoStreamMsgJSON {
				continue
			}
			var msg V2VideoClientMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			if v2wire.IsKeyframeRequestType(msg.Type) {
				b.pliRecv.Add(1)
				keyframeRequests.Add(1)
				mu.Lock()
				ctrl := streamCtrl
				mu.Unlock()
				if ctrl != nil {
					ctrl.ForceKeyframe()
				}
				continue
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "ping":
				_ = mw.writeJSON(V2PongMsg{Type: "pong", TS: msg.TS})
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
				maxDim := max(msg.MaxWidth, msg.MaxHeight)
				if action := qos.SetProfile(msg.Preset, maxDim); action.PresetChanged {
					b.srv.logDesktopQoSAdapt(target, effTransport, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					b.srv.logDesktopQoSAdapt(target, effTransport, action)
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
					b.srv.logDesktopQoSAdapt(target, effTransport, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					b.srv.logDesktopQoSAdapt(target, effTransport, action)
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
		if hooks := b.srv.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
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
				b.srv.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "mesh_quic", effTransport, c, preset, fps, "ok", "")
			}
			return mw.writeJSON(V2VideoReadyMsg{Type: "video_ready", StreamEpoch: ep, Codec: c, Preset: preset, FPS: fps, BitrateKbps: qos.CurrentBitrateKbps(), Backend: "mesh/quic-stream", TransportClass: string(effTransport)})
		}

		subErr := subscribeV2(sctx, preset, reqCodec, func(meta desktop.H264Meta) error {
			qos.SetSourceMaxDim(max(meta.Width, meta.Height))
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
				wireBytes, encErr := encodeVideoPacketV2ToWire(pkt, ep, lastMeta)
				if encErr != nil {
					return encErr
				}
				writeDur, werr := mw.writeBinary(sctx, wireBytes)
				if werr != nil {
					return werr
				}
				b.framesSent.Add(1)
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
						b.srv.logDesktopCaptureFirstFrame(time.Since(subStart).Milliseconds(), "mesh/quic-stream", V2CodecName(pkt.Codec), w, h, fps, qos.CurrentBitrateKbps())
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
						b.srv.logDesktopEncodeSlow(writeDur.Milliseconds(), 0, droppedFrames.Load(), keyframeRequests.Load(), qos.CurrentBitrateKbps(), fps, V2CodecName(pkt.Codec))
					}
					if action.PresetChanged {
						b.srv.logDesktopQoSAdapt(target, effTransport, action)
						mu.Lock()
						reconfigure = true
						mu.Unlock()
						scancel()
						return nil
					}
					if action.BitrateChanged {
						b.srv.logDesktopQoSAdapt(target, effTransport, action)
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
				b.srv.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "mesh_quic", effTransport, reqCodec, preset, presetCfg.FPS, "error", subErr.Error())
			}
			_ = mw.writeJSON(NewV2ErrorMsg(code, subErr.Error()))
			return
		}
	}
}

func (s *HTTPServer) tryServePeerDesktopV2VideoOverStream(parentCtx context.Context, conn *websocket.Conn, bridge *DesktopMeshBridge, mn *mesh.Node, remotePeer mesh.PeerID, spec desktop.TargetSpec, rawCodec, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass, trace *desktopConnectTrace) bool {
	if trace == nil {
		trace = newDesktopConnectTrace("", spec.Raw, transportClass)
	}
	writeTimeout := s.v2VideoWriteDeadline()
	stageWriter := newPriorityWSWriter(conn, writeTimeout)
	startReq := peerDesktopMeshStartReq{
		PeerID:         mn.PeerID().String(),
		Slot:           spec.VirtualSlot,
		Codec:          rawCodec,
		Preset:         reqPreset,
		MaxW:           reqMaxW,
		MaxH:           reqMaxH,
		TransportClass: string(transportClass),
		TraceID:        trace.traceID,
	}
	var stream io.ReadWriteCloser
	var mw *meshStreamWriter
	var reader *bufio.Reader
	var firstKind byte
	var firstData []byte
	var streamRoute, streamPeerAddr string
	for attempt := 0; attempt < 2; attempt++ {
		attemptNum := attempt + 1
		route, peerAddr := classifyMeshPeerRoute(nil, mn, remotePeer)
		_ = trace.emitStage(parentCtx, stageWriter, V2ConnectStageMeshDialing, connectStageOpts{
			Detail:   "opening QUIC video stream",
			Route:    route,
			PeerAddr: peerAddr,
			Attempt:  attemptNum,
		})
		openCtx, openCancel := context.WithTimeout(parentCtx, 1500*time.Millisecond)
		st, err := mn.OpenStream(openCtx, remotePeer, mesh.StreamDesktopVideo)
		openCancel()
		if err != nil {
			s.logDesktopConnectEvent("warn", "desktop_quic_stream_open", trace.traceID, map[string]string{
				"target":    trace.target,
				"peerId":    remotePeer.String(),
				"attempt":   strconv.Itoa(attemptNum),
				"route":     route,
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				continue
			}
			return false
		}
		var stRemote net.Addr
		if nc, ok := st.(net.Conn); ok && nc != nil {
			stRemote = nc.RemoteAddr()
		}
		route, peerAddr = classifyMeshPeerRoute(stRemote, mn, remotePeer)
		s.logDesktopConnectEvent("info", "desktop_quic_stream_open", trace.traceID, map[string]string{
			"target":    trace.target,
			"peerId":    remotePeer.String(),
			"attempt":   strconv.Itoa(attemptNum),
			"route":     route,
			"peerAddr":  peerAddr,
			"status":    "ok",
			"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
		})
		_ = trace.emitStage(parentCtx, stageWriter, V2ConnectStageMeshStreamHandshake, connectStageOpts{
			Detail:   "negotiating host video stream handshake",
			Route:    route,
			PeerAddr: peerAddr,
			Attempt:  attemptNum,
		})
		writer := newMeshStreamWriter(st, writeTimeout)
		if err := writer.writeJSON(startReq); err != nil {
			_ = st.Close()
			s.logDesktopConnectEvent("warn", "desktop_quic_stream_handshake", trace.traceID, map[string]string{
				"target":    trace.target,
				"peerId":    remotePeer.String(),
				"attempt":   strconv.Itoa(attemptNum),
				"route":     route,
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				continue
			}
			return false
		}
		r := bufio.NewReaderSize(st, 256<<10)
		dl, _ := st.(meshStreamDeadliner)
		fk, fd, err := readMeshVideoFrameRaw(r, dl, meshVideoStreamHandshakeWindow)
		if err != nil {
			_ = st.Close()
			s.logDesktopConnectEvent("warn", "desktop_quic_stream_handshake", trace.traceID, map[string]string{
				"target":    trace.target,
				"peerId":    remotePeer.String(),
				"attempt":   strconv.Itoa(attemptNum),
				"route":     route,
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				continue
			}
			return false
		}
		s.logDesktopConnectEvent("info", "desktop_quic_stream_handshake", trace.traceID, map[string]string{
			"target":    trace.target,
			"peerId":    remotePeer.String(),
			"attempt":   strconv.Itoa(attemptNum),
			"route":     route,
			"peerAddr":  peerAddr,
			"status":    "ok",
			"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
		})
		stream, mw, reader, firstKind, firstData, streamRoute, streamPeerAddr = st, writer, r, fk, fd, route, peerAddr
		break
	}
	if stream == nil {
		return false
	}

	defer func() { _ = stream.Close() }()

	sctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var qMu sync.Mutex
	var ctrlQueue []peerVideoFrame
	var cfgFrame, keyFrame, stillFrame *peerVideoFrame
	deltaQueue := make([]peerVideoFrame, 0, meshVideoStreamMaxDeltas)
	var needKey, peerDone bool
	var peerErr error
	var lastKeyReqAt time.Time
	var lastQoSFeedbackAt time.Time
	streamStartAt := time.Now()
	const minSyntheticQoSFeedbackInterval = 250 * time.Millisecond
	qNotify := make(chan struct{}, 1)
	notifyWriter := func() {
		select {
		case qNotify <- struct{}{}:
		default:
		}
	}
	feedbackCh := make(chan []byte, 4)
	var feedbackWG sync.WaitGroup
	feedbackWG.Add(1)
	go func() {
		defer feedbackWG.Done()
		for {
			select {
			case <-sctx.Done():
				return
			case msg := <-feedbackCh:
				_ = mw.writeRawJSON(msg)
			}
		}
	}()
	enqueueFeedbackRaw := func(raw []byte) {
		select {
		case feedbackCh <- raw:
		default:
		}
	}
	enqueueFeedbackJSON := func(v any) {
		if b, err := json.Marshal(v); err == nil {
			enqueueFeedbackRaw(b)
		}
	}
	allowSyntheticQoS := func(now time.Time) bool {
		qMu.Lock()
		defer qMu.Unlock()
		if !lastQoSFeedbackAt.IsZero() && now.Sub(lastQoSFeedbackAt) < minSyntheticQoSFeedbackInterval {
			return false
		}
		lastQoSFeedbackAt = now
		return true
	}
	requestPeerKeyframe := func(dropped int) {
		now := time.Now()
		qMu.Lock()
		if !lastKeyReqAt.IsZero() && now.Sub(lastKeyReqAt) < 150*time.Millisecond {
			qMu.Unlock()
			return
		}
		lastKeyReqAt = now
		qMu.Unlock()
		sendBackpressure := dropped > 0 && now.Sub(streamStartAt) >= 1500*time.Millisecond && allowSyntheticQoS(now)
		enqueueFeedbackRaw(v2wire.PLIRequestJSON)
		if sendBackpressure {
			enqueueFeedbackJSON(V2VideoClientMsg{Type: "qos_feedback", DecodedFPS: 30, DroppedFrames: 3, QueueDepth: 4})
		}
	}
	enqueuePeerMsg := func(kind byte, data []byte) {
		if kind == meshVideoStreamMsgJSON {
			qMu.Lock()
			ctrlQueue = append(ctrlQueue, peerVideoFrame{typ: websocket.MessageText, data: data})
			qMu.Unlock()
			notifyWriter()
			return
		}
		if bridge != nil {
			bridge.framesRecv.Add(1)
		}
		f := peerVideoFrame{typ: websocket.MessageBinary, data: data}
		hdr, perr := DecodeV2FrameHeader(data)
		if perr != nil {
			qMu.Lock()
			ctrlQueue = append(ctrlQueue, f)
			qMu.Unlock()
			notifyWriter()
			return
		}
		var droppedCount int
		qMu.Lock()
		switch hdr.MsgType {
		case V2MsgCodecConfig:
			cp := f
			clear(deltaQueue)
			cfgFrame, deltaQueue = &cp, deltaQueue[:0]
		case V2MsgStillJPEG:
			cp := f
			stillFrame = &cp
		case V2MsgVideoFrame:
			if hdr.Flags&V2FlagKey != 0 {
				cp := f
				clear(deltaQueue)
				keyFrame, deltaQueue, needKey = &cp, deltaQueue[:0], false
			} else if !needKey {
				if len(deltaQueue) < meshVideoStreamMaxDeltas {
					deltaQueue = append(deltaQueue, f)
				} else {
					droppedCount = len(deltaQueue) + 1
					clear(deltaQueue)
					deltaQueue, needKey = deltaQueue[:0], true
				}
			}
		default:
			ctrlQueue = append(ctrlQueue, f)
		}
		qMu.Unlock()
		if droppedCount > 0 {
			requestPeerKeyframe(droppedCount)
		}
		notifyWriter()
	}

	popNext := func() (peerVideoFrame, bool, bool, error) {
		qMu.Lock()
		defer qMu.Unlock()
		if len(ctrlQueue) > 0 {
			f := ctrlQueue[0]
			copy(ctrlQueue, ctrlQueue[1:])
			ctrlQueue[len(ctrlQueue)-1] = peerVideoFrame{}
			ctrlQueue = ctrlQueue[:len(ctrlQueue)-1]
			return f, true, false, nil
		}
		if cfgFrame != nil {
			f := *cfgFrame
			cfgFrame = nil
			return f, true, false, nil
		}
		if keyFrame != nil {
			f := *keyFrame
			keyFrame = nil
			return f, true, false, nil
		}
		if stillFrame != nil {
			f := *stillFrame
			stillFrame = nil
			return f, true, false, nil
		}
		if len(deltaQueue) > 0 {
			f := deltaQueue[0]
			copy(deltaQueue, deltaQueue[1:])
			deltaQueue[len(deltaQueue)-1] = peerVideoFrame{}
			deltaQueue = deltaQueue[:len(deltaQueue)-1]
			return f, true, false, nil
		}
		return peerVideoFrame{}, false, peerDone, peerErr
	}

	enqueuePeerMsg(firstKind, firstData)

	type pumpResult struct {
		err error
	}
	resCh := make(chan pumpResult, 2)
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			mkind, data, rerr := readMeshVideoFrameRaw(reader, nil, 0)
			if rerr != nil {
				qMu.Lock()
				peerDone, peerErr = true, rerr
				qMu.Unlock()
				notifyWriter()
				return
			}
			enqueuePeerMsg(mkind, data)
		}
	}()

	go func() {
		var slowWrites int
		var firstFrameProxied bool
		for {
			for {
				f, ok, done, perr := popNext()
				if !ok {
					if done {
						resCh <- pumpResult{err: perr}
						return
					}
					break
				}
				isFirstVideoFrame := false
				if !firstFrameProxied && f.typ == websocket.MessageBinary {
					if hdr, herr := DecodeV2FrameHeader(f.data); herr == nil && (hdr.MsgType == V2MsgVideoFrame || hdr.MsgType == V2MsgStillJPEG) {
						isFirstVideoFrame = true
						firstFrameProxied = true
						if stageBytes, merr := json.Marshal(trace.stageMsg(V2ConnectStageFirstFrameProxied, connectStageOpts{
							Detail:   "first QUIC stream video frame proxied",
							Route:    streamRoute,
							PeerAddr: streamPeerAddr,
						})); merr == nil {
							swctx, swcancel := context.WithTimeout(sctx, writeTimeout)
							_ = conn.Write(swctx, websocket.MessageText, stageBytes)
							swcancel()
						}
					}
				}
				wStart := time.Now()
				wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
				werr := conn.Write(wctx, f.typ, f.data)
				wcancel()
				if werr != nil {
					resCh <- pumpResult{err: werr}
					return
				}
				if isFirstVideoFrame {
					s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
						"target":    trace.target,
						"backend":   "mesh/quic-stream",
						"route":     streamRoute,
						"peerAddr":  streamPeerAddr,
						"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
					})
				}
				if f.typ == websocket.MessageBinary {
					wDur := time.Since(wStart)
					now := time.Now()
					if wDur >= 800*time.Millisecond {
						slowWrites = 0
						if allowSyntheticQoS(now) {
							rttMs := float64(wDur.Milliseconds())
							enqueueFeedbackJSON(V2VideoClientMsg{Type: "qos_feedback", RTTMs: rttMs, DecodedFPS: 15, DroppedFrames: 8, QueueDepth: 6})
						}
					} else if wDur >= 150*time.Millisecond {
						slowWrites++
						if slowWrites >= 3 && allowSyntheticQoS(now) {
							slowWrites = 0
							enqueueFeedbackJSON(V2VideoClientMsg{Type: "qos_feedback", DecodedFPS: 30, DroppedFrames: 3, QueueDepth: 4})
						}
					} else if wDur <= 60*time.Millisecond {
						slowWrites = 0
					}
				}
			}
			select {
			case <-sctx.Done():
				resCh <- pumpResult{err: sctx.Err()}
				return
			case <-qNotify:
			}
		}
	}()

	go func() {
		for {
			typ, data, rerr := conn.Read(sctx)
			if rerr != nil {
				resCh <- pumpResult{err: rerr}
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			if werr := mw.writeRawJSON(data); werr != nil {
				resCh <- pumpResult{err: werr}
				return
			}
		}
	}()

	<-resCh
	cancel()
	_ = stream.Close()
	_ = conn.CloseNow()
	<-resCh
	readerWG.Wait()
	feedbackWG.Wait()
	return true
}
