package channel

import (
	"bot-hub/internal/desktop"
	"github.com/jarvisluk/pebble-kit/desktop/mediaqueue"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	meshVideoStreamHandshakeWindow             = 4000 * time.Millisecond
	meshVideoStreamFirstAttemptHandshakeWindow = 1500 * time.Millisecond
	meshVideoStreamRelayHandshakeWindow        = 3000 * time.Millisecond
	meshVideoStreamFirstAttemptOpenWindow      = 1500 * time.Millisecond
	meshVideoStreamRetryOpenWindow             = 3500 * time.Millisecond
	meshVideoStreamMaxDeltas                   = mediaqueue.DefaultMaxQueuedDeltas
	meshVideoStreamMaxFrameAge                 = mediaqueue.DefaultMaxFrameAge
	meshVideoStreamPLICooldown                 = mediaqueue.DefaultPLICooldown
)

func meshVideoOpenStreamWindowForAttempt(attempt int) time.Duration {
	if attempt == 0 {
		return meshVideoStreamFirstAttemptOpenWindow
	}
	return meshVideoStreamRetryOpenWindow
}

func meshVideoHandshakeWindowForAttempt(attempt int) time.Duration {
	if attempt == 0 {
		return meshVideoStreamFirstAttemptHandshakeWindow
	}
	return meshVideoStreamHandshakeWindow
}

func meshVideoHandshakeWindowForAttemptAndRoute(attempt int, peerRoute string) time.Duration {
	if attempt == 0 && strings.EqualFold(strings.TrimSpace(peerRoute), "relay") {
		return meshVideoStreamRelayHandshakeWindow
	}
	return meshVideoHandshakeWindowForAttempt(attempt)
}

var (
	meshStreamJSONBufPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 256))
		},
	}
	meshSyntheticQoSBackpressureJSON = mustMarshalMeshJSON(V2VideoClientMsg{
		Type:          "qos_feedback",
		DecodedFPS:    30,
		DroppedFrames: 3,
		QueueDepth:    4,
	})
)

func mustMarshalMeshJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

type meshStreamVideoQueue struct {
	mu            sync.Mutex
	ctrlQueue     []peerVideoFrame
	ctrlHead      int
	ctrlBytes     int64
	cfgFrame      peerVideoFrame
	hasCfgFrame   bool
	stillFrame    peerVideoFrame
	hasStillFrame bool
	videoQ        *mediaqueue.MediaVideoSendQueue
	videoEnqBytes atomic.Uint64
	videoEnqCount atomic.Uint64
	peerDone      bool
	peerErr       error
	notifyCh      chan struct{}
}

func newMeshStreamVideoQueue(onRequestPLI func(reason string), now func() time.Time) *meshStreamVideoQueue {
	return &meshStreamVideoQueue{
		videoQ: mediaqueue.NewMediaVideoSendQueue(mediaqueue.VideoQueueConfig{
			MaxQueuedDeltas: meshVideoStreamMaxDeltas,
			MaxFrameAge:     meshVideoStreamMaxFrameAge,
			PLICooldown:     meshVideoStreamPLICooldown,
			OnRequestPLI:    onRequestPLI,
			Now:             now,
		}),
		notifyCh: make(chan struct{}, 1),
	}
}

func (q *meshStreamVideoQueue) Notify() <-chan struct{} { return q.notifyCh }

func (q *meshStreamVideoQueue) notify() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

func (q *meshStreamVideoQueue) Enqueue(kind byte, data []byte) {
	if kind == meshVideoStreamMsgJSON {
		q.mu.Lock()
		q.ctrlQueue = append(q.ctrlQueue, peerVideoFrame{typ: websocket.MessageText, data: data})
		q.ctrlBytes += int64(len(data))
		q.mu.Unlock()
		q.notify()
		return
	}
	f := peerVideoFrame{typ: websocket.MessageBinary, data: data}
	hdr, perr := DecodeV2FrameHeader(data)
	if perr != nil {
		q.mu.Lock()
		q.ctrlQueue = append(q.ctrlQueue, f)
		q.ctrlBytes += int64(len(data))
		q.mu.Unlock()
		q.notify()
		return
	}
	switch hdr.MsgType {
	case V2MsgCodecConfig:
		q.mu.Lock()
		q.cfgFrame = f
		q.hasCfgFrame = true
		q.mu.Unlock()
	case V2MsgStillJPEG:
		q.mu.Lock()
		q.stillFrame = f
		q.hasStillFrame = true
		q.mu.Unlock()
	case V2MsgVideoFrame:
		q.videoEnqBytes.Add(uint64(len(data)))
		q.videoEnqCount.Add(1)
		q.videoQ.Enqueue(mediaqueue.VideoFrame{
			Data:       data,
			IsKeyFrame: hdr.Flags&V2FlagKey != 0,
			Seq:        uint64(hdr.Seq),
			HostPTSMs:  int64(hdr.PTSUs / 1000),
		})
	default:
		q.mu.Lock()
		q.ctrlQueue = append(q.ctrlQueue, f)
		q.ctrlBytes += int64(len(data))
		q.mu.Unlock()
	}
	q.notify()
}

func (q *meshStreamVideoQueue) Pop() (peerVideoFrame, bool, bool, error) {
	q.mu.Lock()
	if q.ctrlHead < len(q.ctrlQueue) {
		f := q.ctrlQueue[q.ctrlHead]
		q.ctrlQueue[q.ctrlHead] = peerVideoFrame{}
		q.ctrlHead++
		if q.ctrlHead >= len(q.ctrlQueue) {
			q.ctrlQueue = q.ctrlQueue[:0]
			q.ctrlHead = 0
		} else if q.ctrlHead >= 32 && q.ctrlHead*2 >= len(q.ctrlQueue) {
			n := copy(q.ctrlQueue, q.ctrlQueue[q.ctrlHead:])
			clear(q.ctrlQueue[n:])
			q.ctrlQueue = q.ctrlQueue[:n]
			q.ctrlHead = 0
		}
		q.ctrlBytes -= int64(len(f.data))
		if q.ctrlBytes < 0 {
			q.ctrlBytes = 0
		}
		q.mu.Unlock()
		return f, true, false, nil
	}
	if q.hasCfgFrame {
		f := q.cfgFrame
		q.cfgFrame = peerVideoFrame{}
		q.hasCfgFrame = false
		q.mu.Unlock()
		return f, true, false, nil
	}
	q.mu.Unlock()

	if vf, ok := q.videoQ.TryDequeue(); ok {
		return peerVideoFrame{typ: websocket.MessageBinary, data: vf.Data}, true, false, nil
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.hasStillFrame {
		f := q.stillFrame
		q.stillFrame = peerVideoFrame{}
		q.hasStillFrame = false
		return f, true, false, nil
	}
	return peerVideoFrame{}, false, q.peerDone, q.peerErr
}

func (q *meshStreamVideoQueue) MarkPeerDone(err error) {
	q.mu.Lock()
	q.peerDone = true
	q.peerErr = err
	q.mu.Unlock()
	q.notify()
}

func (q *meshStreamVideoQueue) Stats() mediaqueue.VideoQueueStats {
	return q.videoQ.Stats()
}

func (q *meshStreamVideoQueue) RuntimeDepth() (frames int, bytes int64, dropped uint64) {
	if q == nil {
		return 0, 0, 0
	}
	q.mu.Lock()
	frames = len(q.ctrlQueue) - q.ctrlHead
	bytes = q.ctrlBytes
	if q.hasCfgFrame {
		frames++
		bytes += int64(len(q.cfgFrame.data))
	}
	if q.hasStillFrame {
		frames++
		bytes += int64(len(q.stillFrame.data))
	}
	q.mu.Unlock()
	st := q.videoQ.Stats()
	frames += st.Queued
	if st.Queued > 0 {
		if cnt := q.videoEnqCount.Load(); cnt > 0 {
			avg := int64(q.videoEnqBytes.Load() / cnt)
			bytes += int64(st.Queued) * avg
		}
	}
	dropped = st.ShedFrames + st.DroppedWhileAwaitingIDR
	return frames, bytes, dropped
}

func (q *meshStreamVideoQueue) Close() {
	q.videoQ.Close()
}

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
		const maxCoalescedBuf = meshVideoStreamHeaderLen + (64 << 10)
		total := meshVideoStreamHeaderLen + len(payload)
		var buf []byte
		if scratch != nil {
			if cap(*scratch) < total {
				nextCap := cap(*scratch) * 2
				if nextCap < total {
					nextCap = total
				}
				if nextCap > maxCoalescedBuf {
					nextCap = maxCoalescedBuf
				}
				*scratch = make([]byte, nextCap)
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
	return readMeshVideoFrameRawInto(r, dl, timeout, nil)
}

func readMeshVideoFrameRawInto(r io.Reader, dl meshStreamDeadliner, timeout time.Duration, scratch *[]byte) (byte, []byte, error) {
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
	var payload []byte
	if scratch != nil && cap(*scratch) >= int(n) {
		payload = (*scratch)[:n]
	} else {
		payload = make([]byte, n)
		if scratch != nil && int(n) <= meshVideoStreamMaxJSON {
			*scratch = payload
		}
	}
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return kind, payload, nil
}

func (mw *meshStreamWriter) writeJSON(v any) error {
	buf := meshStreamJSONBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= meshVideoStreamMaxJSON {
			buf.Reset()
			meshStreamJSONBufPool.Put(buf)
		}
	}()
	if err := json.NewEncoder(buf).Encode(v); err != nil {
		return err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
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

// capMeshStreamPresetForViewport caps auto-selected presets on non-LAN links so
// the host encoder respects the viewer's viewport cap (req.MaxW/req.MaxH) and
// does not encode oversized 2560x1440 keyframes over cellular/WAN/tunnel hops.
func capMeshStreamPresetForViewport(preset string, transport desktop.TransportClass, isAuto bool, maxViewportDim int) string {
	if !isAuto || transport == desktop.TransportLAN || transport == "" {
		return preset
	}
	capPreset := ""
	switch {
	case maxViewportDim > 0 && maxViewportDim <= 640:
		capPreset = "preview"
	case maxViewportDim > 0 && maxViewportDim <= 1280:
		capPreset = "low"
	case maxViewportDim > 0 && maxViewportDim <= 1920:
		capPreset = "medium"
	case maxViewportDim == 0 && (transport == desktop.TransportCellular || transport == desktop.TransportTailcat):
		capPreset = "medium"
	default:
		return preset
	}
	if desktop.PresetRank(preset) > desktop.PresetRank(capPreset) {
		return capPreset
	}
	return preset
}

func desktopTransportFromMeshStream(stream io.ReadWriteCloser, node *mesh.Node, peer mesh.PeerID) desktop.TransportClass {
	var remoteAddr net.Addr
	if nc, ok := stream.(net.Conn); ok && nc != nil {
		remoteAddr = mesh.UnwrapMeshPeerAddr(nc.RemoteAddr())
	}
	if remoteAddr == nil && node != nil && !peer.IsZero() {
		remoteAddr = mesh.UnwrapMeshPeerAddr(node.PeerRemoteAddr(peer))
	}
	if remoteAddr == nil {
		return desktop.TransportWAN
	}
	switch tunnel.ClassifyMeshPeer(node, peer, remoteAddr) {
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

	releaseActiveStream := b.srv.registerActiveVideoStream(canonical)
	defer releaseActiveStream()

	b.activeStreamConns.Add(1)
	defer b.activeStreamConns.Add(-1)

	reqCodec := b.srv.resolveRequestedV2VideoCodec(req.Codec)
	if reqCodec == "jpeg" {
		reqCodec = "h264"
	}
	traceID := sanitizeDesktopTraceID(req.TraceID)
	if traceID == "" {
		traceID = generateDesktopTraceID()
	}
	peerTransport := desktopTransportFromMeshStream(stream, b.node, peer)
	effTransport := peerTransport
	if clientTransport, ok := desktop.ParseTransportClass(req.TransportClass); ok {
		effTransport = desktop.MinTransportClass(peerTransport, clientTransport)
	}
	if effTransport != desktop.TransportLAN && mw.writeTimeout < 10*time.Second {
		mw.writeTimeout = 10 * time.Second
	}
	cleanReqPreset := strings.ToLower(strings.TrimSpace(req.Preset))
	if cleanReqPreset == "balanced" {
		cleanReqPreset = ""
	}
	qos := b.srv.newV2QoSController(desktop.QoSOptions{RequestedPreset: cleanReqPreset, Transport: effTransport, MaxViewportDim: max(req.MaxW, req.MaxH)})
	sessionStart := time.Now()
	var activeFrames, idleFrames, bytesSent, droppedFrames, keyframeRequests, keyFrames, stalls, qosMoves atomic.Uint64
	var readyMs, firstPktMs, ttffMs, maxGapMs, lastActiveAtNs atomic.Int64
	var sessionOpenLogged atomic.Bool
	var summaryMu sync.Mutex
	curMaxViewportDim := max(req.MaxW, req.MaxH)
	initialPreset := capMeshStreamPresetForViewport(qos.CurrentPreset(), effTransport, qos.IsAuto(), curMaxViewportDim)
	lastCodec := reqCodec
	lastPreset := initialPreset
	closeReason := "closed"
	closeErrCode := ""
	defer func() {
		durMs := time.Since(sessionStart).Milliseconds()
		summaryMu.Lock()
		cr, ec, lc, lp := closeReason, closeErrCode, lastCodec, lastPreset
		summaryMu.Unlock()
		b.srv.logDesktopSessionCloseTrace(traceID, durMs, target, cr, activeFrames.Load(), bytesSent.Load(), droppedFrames.Load())
		status, lvl := "ok", "info"
		if strings.Contains(cr, "error") || strings.Contains(cr, "denied") {
			status, lvl = "error", "warn"
		}
		b.srv.logDesktopSessionSummary(lvl, v2wire.SessionSummary{
			Side:         "server",
			TraceID:      traceID,
			Target:       target,
			Route:        "mesh_quic",
			Transport:    string(effTransport),
			Codec:        v2wire.NormalizeCodecMode(lc),
			Preset:       lp,
			ReadyMs:      readyMs.Load(),
			FirstPktMs:   firstPktMs.Load(),
			TTFFMs:       ttffMs.Load(),
			Status:       status,
			DurationMs:   durMs,
			ActiveFrames: activeFrames.Load(),
			IdleFrames:   idleFrames.Load(),
			Bytes:        bytesSent.Load(),
			Dropped:      droppedFrames.Load(),
			KeyFrames:    keyFrames.Load(),
			Stalls:       stalls.Load(),
			MaxGapMs:     maxGapMs.Load(),
			QoSMoves:     qosMoves.Load(),
			ErrCode:      ec,
		})
	}()
	encodeSlowLimiter := newDiagRateLimiter(desktopEncodeSlowMinInterval)

	var mu sync.Mutex
	var streamCtrl desktop.StreamControl
	var streamCancel context.CancelFunc
	var reconfigure, paused bool
	var wireEpoch uint16
	var lastFPS = 60
	activePreset := initialPreset
	resumeCh := make(chan struct{}, 1)

	effectivePreset := func() string {
		mu.Lock()
		md := curMaxViewportDim
		mu.Unlock()
		return capMeshStreamPresetForViewport(qos.CurrentPreset(), effTransport, qos.IsAuto(), md)
	}
	effectiveBitrate := func(preset string, rawKbps int) int {
		if rawKbps <= 0 {
			return rawKbps
		}
		if preset != qos.CurrentPreset() {
			_, _, ceilKbps := desktop.PresetBitrateBoundsForTransport(preset, effTransport)
			if ceilKbps > 0 && rawKbps > ceilKbps {
				return ceilKbps
			}
		}
		return rawKbps
	}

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
		var readBuf []byte
		for {
			mkind, data, rerr := readMeshVideoFrameRawInto(reader, nil, 0, &readBuf)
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
				_ = mw.writeJSON(V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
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
				mu.Lock()
				if maxDim > 0 {
					curMaxViewportDim = maxDim
				}
				prevPreset := activePreset
				mu.Unlock()
				action := qos.SetProfile(msg.Preset, maxDim)
				nextPreset := effectivePreset()
				if (action.PresetChanged && nextPreset != prevPreset) || (prevPreset != "" && nextPreset != prevPreset) {
					qosMoves.Add(1)
					b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
					qosMoves.Add(1)
					b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
					kbps := effectiveBitrate(nextPreset, action.NewBitrateKbps)
					mu.Lock()
					ctrl, ep, fps := streamCtrl, wireEpoch, lastFPS
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(kbps)
					}
					emitQoS(ep, nextPreset, fps, kbps)
				}
			case "qos_feedback":
				action := qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: msg.RTTMs, DecodeMs: msg.DecodeMs, DecodedFPS: msg.DecodedFPS, DroppedFrames: msg.DroppedFrames, QueueDepth: msg.QueueDepth})
				nextPreset := effectivePreset()
				mu.Lock()
				prevPreset := activePreset
				mu.Unlock()
				if action.PresetChanged && nextPreset != prevPreset {
					qosMoves.Add(1)
					b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged || action.PresetChanged {
					qosMoves.Add(1)
					b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
					kbps := effectiveBitrate(nextPreset, action.NewBitrateKbps)
					mu.Lock()
					ctrl, ep, fps := streamCtrl, wireEpoch, lastFPS
					mu.Unlock()
					if ctrl != nil && kbps > 0 {
						ctrl.SetBitrate(kbps)
					}
					emitQoS(ep, nextPreset, fps, kbps)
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

	var connWireBuf []byte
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
		preset := effectivePreset()
		_, presetCfg := desktop.ResolveVideoPreset(preset)
		subStart := time.Now()
		var firstCaptureFrameLogged bool
		sctx, scancel := context.WithCancel(ctx)
		mu.Lock()
		streamCancel, streamCtrl, reconfigure, lastFPS, activePreset = scancel, nil, false, presetCfg.FPS, preset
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
			summaryMu.Lock()
			lastCodec = c
			lastPreset = preset
			summaryMu.Unlock()
			if sessionOpenLogged.CompareAndSwap(false, true) {
				ms := time.Since(sessionStart).Milliseconds()
				readyMs.Store(ms)
				b.srv.logDesktopSessionOpenTrace(traceID, ms, target, "mesh_quic", effTransport, c, preset, fps, "ok", "", "", "")
			}
			capBackend, hwEnc := v2wire.ClassifyBackendPipeline(meta.Backend)
			return mw.writeJSON(V2VideoReadyMsg{
				Type:           "video_ready",
				StreamEpoch:    ep,
				Codec:          c,
				CodecMode:      v2wire.NormalizeCodecMode(c),
				Preset:         preset,
				FPS:            fps,
				BitrateKbps:    effectiveBitrate(preset, qos.CurrentBitrateKbps()),
				Backend:        "mesh/quic-stream",
				CaptureBackend: capBackend,
				HWEncode:       hwEnc,
				TransportClass: string(effTransport),
			})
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
					if kbps := effectiveBitrate(preset, qos.CurrentBitrateKbps()); kbps > 0 {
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
				wireBytes, encErr := encodeVideoPacketV2ToWireInto(connWireBuf, pkt, ep, lastMeta)
				if encErr != nil {
					return encErr
				}
				if cap(wireBytes) <= 4<<20 {
					connWireBuf = wireBytes
				} else {
					connWireBuf = nil
				}
				writeDur, werr := mw.writeBinary(sctx, wireBytes)
				if werr != nil {
					return werr
				}
				isIdleHeartbeat := pkt.Kind == desktop.PacketVideoFrame && pkt.Flags&desktop.FlagIdleHeartbeat != 0
				if isIdleHeartbeat {
					idleFrames.Add(1)
				} else if pkt.Kind == desktop.PacketVideoFrame {
					b.framesSent.Add(1)
					activeFrames.Add(1)
					bytesSent.Add(uint64(len(wireBytes)))
					if pkt.Flags&desktop.FlagIDR != 0 {
						keyFrames.Add(1)
					}
					nowNs := time.Now().UnixNano()
					if prevNs := lastActiveAtNs.Swap(nowNs); prevNs > 0 {
						gapMs := (nowNs - prevNs) / int64(time.Millisecond)
						if gapMs > 250 {
							stalls.Add(1)
						}
						for {
							curMax := maxGapMs.Load()
							if gapMs <= curMax || maxGapMs.CompareAndSwap(curMax, gapMs) {
								break
							}
						}
					}
				} else {
					bytesSent.Add(uint64(len(wireBytes)))
				}
				if pkt.Kind == desktop.PacketVideoFrame {
					if !firstCaptureFrameLogged && !isIdleHeartbeat {
						firstCaptureFrameLogged = true
						ms := time.Since(sessionStart).Milliseconds()
						firstPktMs.CompareAndSwap(0, ms)
						ttffMs.CompareAndSwap(0, ms)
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
						b.srv.logDesktopCaptureFirstFrameTrace(traceID, time.Since(subStart).Milliseconds(), "mesh/quic-stream", V2CodecName(pkt.Codec), w, h, fps, qos.CurrentBitrateKbps())
					}
					var action desktop.QoSAction
					if pkt.Flags&desktop.FlagDiscontinuity != 0 {
						droppedFrames.Add(1)
						b.framesDropped.Add(1)
						action = qos.OnCongestionSignal()
					} else {
						action = qos.OnFrameWriteEx(writeDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes), isIdleHeartbeat)
					}
					if writeDur.Milliseconds() >= desktopEncodeSlowThresholdMs && encodeSlowLimiter.Allow(time.Now()) {
						mu.Lock()
						fps := lastFPS
						mu.Unlock()
						b.srv.logDesktopWSWriteSlowTrace(traceID, writeDur.Milliseconds(), 0, droppedFrames.Load(), keyframeRequests.Load(), qos.CurrentBitrateKbps(), fps, V2CodecName(pkt.Codec))
					}
					if action.PresetChanged {
						nextPreset := effectivePreset()
						if nextPreset != preset {
							qosMoves.Add(1)
							b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
							mu.Lock()
							reconfigure = true
							mu.Unlock()
							scancel()
							return nil
						}
					}
					if action.BitrateChanged {
						qosMoves.Add(1)
						b.srv.logDesktopQoSAdaptTrace(traceID, target, effTransport, action)
						kbps := effectiveBitrate(preset, action.NewBitrateKbps)
						mu.Lock()
						ctrl, fps := streamCtrl, lastFPS
						mu.Unlock()
						if ctrl != nil && kbps > 0 {
							ctrl.SetBitrate(kbps)
						}
						emitQoS(ep, preset, fps, kbps)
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
			summaryMu.Lock()
			if code != "" {
				closeReason = "error:" + code
				closeErrCode = code
			} else {
				closeReason = "error:" + subErr.Error()
			}
			summaryMu.Unlock()
			if sessionOpenLogged.CompareAndSwap(false, true) {
				b.srv.logDesktopSessionOpenTrace(traceID, time.Since(sessionStart).Milliseconds(), target, "mesh_quic", effTransport, reqCodec, preset, presetCfg.FPS, "error", subErr.Error(), "", "")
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
	if transportClass != desktop.TransportLAN && (s.v2LocalHooks == nil || s.v2LocalHooks.writeTimeout <= 0) && writeTimeout < 10*time.Second {
		writeTimeout = 10 * time.Second
	}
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
	var streamRoute, streamPeerRoute, streamPeerAddr string
	for attempt := 0; attempt < 2; attempt++ {
		attemptNum := attempt + 1
		peerRoute, peerAddr := classifyMeshPeerRoute(nil, mn, remotePeer)
		if peerAddr == "" {
			peerRoute = ""
		}
		route := effectiveConnectRoute(transportClass, peerRoute)
		_ = trace.emitStage(parentCtx, stageWriter, V2ConnectStageMeshDialing, connectStageOpts{
			Detail:   "opening QUIC video stream",
			Route:    route,
			PeerAddr: peerAddr,
			Attempt:  attemptNum,
		})
		openCtx, openCancel := context.WithTimeout(parentCtx, meshVideoOpenStreamWindowForAttempt(attempt))
		st, err := mn.OpenStream(openCtx, remotePeer, mesh.StreamDesktopVideo)
		openCancel()
		if err != nil {
			s.logDesktopConnectEvent("warn", "desktop_quic_stream_open", trace.traceID, map[string]string{
				"target":    trace.target,
				"peerId":    remotePeer.String(),
				"attempt":   strconv.Itoa(attemptNum),
				"route":     route,
				"peerRoute": peerRoute,
				"transport": string(transportClass),
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				s.clearPeerMeshUpgradeCooldown(remotePeer)
				continue
			}
			return false
		}
		var stRemote net.Addr
		if nc, ok := st.(net.Conn); ok && nc != nil {
			stRemote = nc.RemoteAddr()
		}
		peerRoute, peerAddr = classifyMeshPeerRoute(stRemote, mn, remotePeer)
		route = effectiveConnectRoute(transportClass, peerRoute)
		s.logDesktopConnectEvent("info", "desktop_quic_stream_open", trace.traceID, map[string]string{
			"target":    trace.target,
			"peerId":    remotePeer.String(),
			"attempt":   strconv.Itoa(attemptNum),
			"route":     route,
			"peerRoute": peerRoute,
			"transport": string(transportClass),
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
				"peerRoute": peerRoute,
				"transport": string(transportClass),
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				s.clearPeerMeshUpgradeCooldown(remotePeer)
				continue
			}
			return false
		}
		r := bufio.NewReaderSize(st, 256<<10)
		dl, _ := st.(meshStreamDeadliner)
		fk, fd, err := readMeshVideoFrameRaw(r, dl, meshVideoHandshakeWindowForAttemptAndRoute(attempt, peerRoute))
		if err != nil {
			_ = st.Close()
			s.logDesktopConnectEvent("warn", "desktop_quic_stream_handshake", trace.traceID, map[string]string{
				"target":    trace.target,
				"peerId":    remotePeer.String(),
				"attempt":   strconv.Itoa(attemptNum),
				"route":     route,
				"peerRoute": peerRoute,
				"transport": string(transportClass),
				"peerAddr":  peerAddr,
				"status":    "error",
				"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
				"err":       err.Error(),
			})
			if attempt == 0 && parentCtx.Err() == nil {
				mn.DisconnectPeer(remotePeer)
				s.peerPool().evictMeshPeer(remotePeer)
				s.clearPeerMeshUpgradeCooldown(remotePeer)
				continue
			}
			return false
		}
		s.logDesktopConnectEvent("info", "desktop_quic_stream_handshake", trace.traceID, map[string]string{
			"target":    trace.target,
			"peerId":    remotePeer.String(),
			"attempt":   strconv.Itoa(attemptNum),
			"route":     route,
			"peerRoute": peerRoute,
			"transport": string(transportClass),
			"peerAddr":  peerAddr,
			"status":    "ok",
			"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
		})
		stream, mw, reader, firstKind, firstData, streamRoute, streamPeerRoute, streamPeerAddr = st, writer, r, fk, fd, route, peerRoute, peerAddr
		break
	}
	if stream == nil {
		return false
	}

	defer func() { _ = stream.Close() }()

	releaseActiveStream := s.registerActiveVideoStream(spec.Raw)
	defer releaseActiveStream()

	sctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var qosMu sync.Mutex
	var lastQoSFeedbackAt time.Time
	streamStartAt := time.Now()
	const minSyntheticQoSFeedbackInterval = 250 * time.Millisecond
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
		qosMu.Lock()
		defer qosMu.Unlock()
		if !lastQoSFeedbackAt.IsZero() && now.Sub(lastQoSFeedbackAt) < minSyntheticQoSFeedbackInterval {
			return false
		}
		lastQoSFeedbackAt = now
		return true
	}
	requestPeerKeyframe := func(_ string) {
		now := time.Now()
		sendBackpressure := now.Sub(streamStartAt) >= 1500*time.Millisecond && allowSyntheticQoS(now)
		enqueueFeedbackRaw(v2wire.PLIRequestJSON)
		if sendBackpressure {
			enqueueFeedbackRaw(meshSyntheticQoSBackpressureJSON)
		}
	}
	streamQ := newMeshStreamVideoQueue(requestPeerKeyframe, nil)
	unregisterForwardQ := bridge.registerForwardQueue(streamQ)
	var pxyActiveFrames, pxyIdleFrames, pxyBytes, pxyKeyFrames, pxyStalls atomic.Uint64
	var pxyFirstPktMs, pxyTTFFMs, pxyMaxGapMs, pxyLastActiveNs atomic.Int64
	var pxyStatus, pxyErrCode atomic.Value
	pxyStatus.Store("ok")
	defer func() {
		qStats := streamQ.Stats()
		unregisterForwardQ()
		streamQ.Close()
		status, _ := pxyStatus.Load().(string)
		if status == "" {
			status = "ok"
		}
		errCode, _ := pxyErrCode.Load().(string)
		lvl := "info"
		if status != "ok" {
			lvl = "warn"
		}
		s.logDesktopSessionSummary(lvl, v2wire.SessionSummary{
			Side:         "server",
			TraceID:      trace.traceID,
			Target:       trace.target,
			Route:        "mesh_quic_proxy",
			Transport:    string(transportClass),
			Codec:        v2wire.NormalizeCodecMode(rawCodec),
			Preset:       reqPreset,
			FirstPktMs:   pxyFirstPktMs.Load(),
			TTFFMs:       pxyTTFFMs.Load(),
			Status:       status,
			ErrCode:      errCode,
			DurationMs:   time.Since(streamStartAt).Milliseconds(),
			ActiveFrames: pxyActiveFrames.Load(),
			IdleFrames:   pxyIdleFrames.Load(),
			Bytes:        pxyBytes.Load(),
			KeyFrames:    pxyKeyFrames.Load(),
			Stalls:       pxyStalls.Load(),
			MaxGapMs:     pxyMaxGapMs.Load(),
			PxyDrop:      qStats.ShedFrames + qStats.DroppedWhileAwaitingIDR,
			PxyPLIs:      qStats.PLITriggered,
		})
	}()

	enqueuePeerMsg := func(kind byte, data []byte) {
		if kind != meshVideoStreamMsgJSON && bridge != nil {
			bridge.framesRecv.Add(1)
		}
		streamQ.Enqueue(kind, data)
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
				streamQ.MarkPeerDone(rerr)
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
				f, ok, done, perr := streamQ.Pop()
				if !ok {
					if done {
						resCh <- pumpResult{err: perr}
						return
					}
					break
				}
				wStart := time.Now()
				wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
				werr := conn.Write(wctx, f.typ, f.data)
				wcancel()
				wDur := time.Since(wStart)
				if werr != nil {
					resCh <- pumpResult{err: werr}
					return
				}
				if f.typ == websocket.MessageBinary {
					isActive, isIdle, isKey := classifyWireVideoFrame(f.data)
					if isIdle {
						pxyIdleFrames.Add(1)
					} else if isActive {
						if !firstFrameProxied {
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
							s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
								"target":    trace.target,
								"backend":   "mesh/quic-stream",
								"route":     streamRoute,
								"peerRoute": streamPeerRoute,
								"transport": string(transportClass),
								"peerAddr":  streamPeerAddr,
								"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
							})
						}
						pxyActiveFrames.Add(1)
						pxyBytes.Add(uint64(len(f.data)))
						if isKey {
							pxyKeyFrames.Add(1)
						}
						ms := time.Since(streamStartAt).Milliseconds()
						pxyFirstPktMs.CompareAndSwap(0, ms)
						pxyTTFFMs.CompareAndSwap(0, ms)
						nowNs := time.Now().UnixNano()
						if prevNs := pxyLastActiveNs.Swap(nowNs); prevNs > 0 {
							gapMs := (nowNs - prevNs) / int64(time.Millisecond)
							if gapMs > 250 {
								pxyStalls.Add(1)
							}
							for {
								curMax := pxyMaxGapMs.Load()
								if gapMs <= curMax || pxyMaxGapMs.CompareAndSwap(curMax, gapMs) {
									break
								}
							}
						}
					}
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
							enqueueFeedbackRaw(meshSyntheticQoSBackpressureJSON)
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
			case <-streamQ.Notify():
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

	firstRes := <-resCh
	if firstRes.err != nil && !errors.Is(firstRes.err, context.Canceled) && !errors.Is(firstRes.err, io.EOF) && websocket.CloseStatus(firstRes.err) != websocket.StatusNormalClosure && websocket.CloseStatus(firstRes.err) != websocket.StatusGoingAway {
		pxyStatus.Store("error")
		if code := mapDesktopErrorCode(firstRes.err); code != "" {
			pxyErrCode.Store(code)
		} else {
			pxyErrCode.Store(firstRes.err.Error())
		}
	}
	cancel()
	_ = stream.Close()
	_ = conn.CloseNow()
	<-resCh
	readerWG.Wait()
	feedbackWG.Wait()
	return true
}
