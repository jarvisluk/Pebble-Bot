package channel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
)

const (
	wsFrameH264Key   byte = 0x02
	wsFrameH264Delta byte = 0x03
	wsFrameHEVCKey   byte = 0x04
	wsFrameHEVCDelta byte = 0x05

	v1FrameQueueDeltaCap = 4
)

type wsClientMsg struct {
	Type        string               `json:"type"`
	ID          uint64               `json:"id,omitempty"`
	Preset      string               `json:"preset,omitempty"`
	BitrateKbps int                  `json:"kbps,omitempty"`
	Event       desktop.UnifiedInput `json:"event,omitempty"`
}

// v1FrameQueue buffers encoded chunks for a single v1 WebSocket writer with
// strict drop-to-next-IDR semantics: an IDR is never placed behind queued deltas,
// and deltas depending on a dropped frame are discarded until the next IDR.
type v1FrameQueue struct {
	mu         sync.Mutex
	pendingKey *desktop.H264Chunk
	deltas     []desktop.H264Chunk
	needIDR    bool
	closed     bool
	notifyCh   chan struct{}
}

func newV1FrameQueue() *v1FrameQueue {
	return &v1FrameQueue{
		deltas:   make([]desktop.H264Chunk, 0, v1FrameQueueDeltaCap),
		notifyCh: make(chan struct{}, 1),
	}
}

func (q *v1FrameQueue) signalLocked() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

func (q *v1FrameQueue) Push(chunk desktop.H264Chunk) (dropped bool, needKeyframe bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false, false
	}
	if chunk.Key {
		// Atomically discard stale deltas and keep the latest IDR at the head.
		hadStale := len(q.deltas) > 0 || q.pendingKey != nil
		q.deltas = q.deltas[:0]
		c := chunk
		q.pendingKey = &c
		q.needIDR = false
		q.signalLocked()
		return hadStale, false
	}
	if q.needIDR {
		return true, false
	}
	if len(q.deltas) < v1FrameQueueDeltaCap {
		q.deltas = append(q.deltas, chunk)
		q.signalLocked()
		return false, false
	}
	// Overflow: drop all stale deltas and wait cleanly for the next IDR.
	q.deltas = q.deltas[:0]
	q.needIDR = true
	return true, true
}

func (q *v1FrameQueue) Pop() (desktop.H264Chunk, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pendingKey != nil {
		c := *q.pendingKey
		q.pendingKey = nil
		return c, true
	}
	if len(q.deltas) > 0 {
		c := q.deltas[0]
		copy(q.deltas, q.deltas[1:])
		q.deltas = q.deltas[:len(q.deltas)-1]
		return c, true
	}
	return desktop.H264Chunk{}, false
}

func (q *v1FrameQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingKey = nil
	q.deltas = q.deltas[:0]
	q.signalLocked()
	q.mu.Unlock()
}

func resolveWSProfileUpdate(curPreset, maxPreset, rawWant string) (nextCur, nextMax string, reconfigure bool) {
	want := strings.ToLower(strings.TrimSpace(rawWant))
	nextCur = curPreset
	nextMax = maxPreset
	if want == "" || want == "auto" {
		initPreset, _, autoMax, _ := desktop.InitialAutoProfile(desktop.TransportWAN, 0)
		nextMax = autoMax
		if curPreset == "preview" {
			nextCur = initPreset
			reconfigure = true
		}
		return nextCur, nextMax, reconfigure
	}
	resolved, _ := desktop.ResolveVideoPreset(want)
	nextMax = resolved
	if curPreset != resolved {
		nextCur = resolved
		reconfigure = true
	}
	return nextCur, nextMax, reconfigure
}

func (s *HTTPServer) handleDesktopStreamWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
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
		InsecureSkipVerify: true, // Origin is already verified by s.guard.
	})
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
	spec := desktop.ParseTarget(target)
	selfHostID := s.selfHostID()
	if !spec.IsLocalFor(selfHostID) {
		s.serveRemoteDesktopWS(ctx, conn, selfHostID, target, spec)
		return
	}
	eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		if code == "" {
			code = ErrCodeUnsupportedSlot
		}
		_ = sendWSError(ctx, conn, code, err.Error())
		_ = conn.Close(websocket.StatusUnsupportedData, "unsupported slot")
		return
	}

	reqPreset := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset")))
	transportClass := classifyTransportClass(r)
	qos := s.newV2QoSController(desktop.QoSOptions{
		RequestedPreset: reqPreset,
		Transport:       transportClass,
	})
	reqCodec := desktop.NormalizeVideoCodec(r.URL.Query().Get("codec"))
	writeTimeout := s.v2VideoWriteDeadline()

	var (
		mu           sync.Mutex
		streamCtrl   desktop.StreamControl
		streamCancel context.CancelFunc
		reconfigure  bool
		writeMu      sync.Mutex
		lastKeyReqAt time.Time
	)
	congestionCh := make(chan struct{}, 4)

	writeText := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}

	// Non-blocking ordered input dispatcher: coalesces pointer moves atomically,
	// never blocks conn.Read, surfaces injection errors back to the client, and
	// releases all held modifiers/buttons on blur or disconnect.
	dispatcher := newInputDispatcher(
		ctx,
		func(ictx context.Context, ev desktop.UnifiedInput) error {
			return s.localSendInputV2(ictx, eng, spec.VirtualSlot, ev)
		},
		func(id uint64, _ bool, err error) {
			if err == nil {
				return
			}
			code := mapDesktopErrorCode(err)
			_ = writeText(V2InputAckMsg{
				Type:  "input_ack",
				ID:    id,
				OK:    false,
				Code:  code,
				Error: v2ErrorDetail(code, err),
			})
		},
	)
	defer dispatcher.Close()

	// Reader goroutine: handle input events, blur, keyframe, congestion, bitrate, and profile updates.
	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg wsClientMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "input":
				if !dispatcher.Enqueue(msg.ID, msg.Event) {
					_ = writeText(V2InputAckMsg{
						Type:  "input_ack",
						ID:    msg.ID,
						OK:    false,
						Code:  ErrCodeInputOverloaded,
						Error: V2ErrorMessage(ErrCodeInputOverloaded),
					})
				}
			case "blur":
				dispatcher.EnqueueBlur()
			case "keyframe":
				mu.Lock()
				ctrl := streamCtrl
				mu.Unlock()
				if ctrl != nil {
					ctrl.ForceKeyframe()
				}
			case "congestion":
				select {
				case congestionCh <- struct{}{}:
				default:
				}
			case "bitrate":
				if msg.BitrateKbps > 0 {
					mu.Lock()
					ctrl := streamCtrl
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(msg.BitrateKbps)
					}
				}
			case "profile":
				action := qos.SetProfile(msg.Preset, 0)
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
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					_ = writeText(map[string]any{
						"type":        "bitrate",
						"preset":      qos.CurrentPreset(),
						"bitrateKbps": action.NewBitrateKbps,
					})
				}
			}
		}
	}()

	subscribeV1 := func(
		sctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		if hooks := s.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
			return hooks.streamHub.Subscribe(sctx, preset, codec, onMeta, onReady, onChunk)
		}
		return eng.SubscribeVideoStream(sctx, preset, codec, onMeta, onReady, onChunk)
	}

	var pktBuf []byte

	for ctx.Err() == nil {
		// Drain any pending congestion triggers from a previous tier.
		for {
			select {
			case <-congestionCh:
			default:
				goto drained
			}
		}
	drained:

		preset := qos.CurrentPreset()
		sctx, scancel := context.WithCancel(ctx)
		mu.Lock()
		streamCancel = scancel
		streamCtrl = nil
		reconfigure = false
		mu.Unlock()

		activeCodec := reqCodec
		frameQ := newV1FrameQueue()
		writeErrCh := make(chan error, 1)
		steppedForCongestion := false

		// Non-blocking writer goroutine: drains frameQ, adapts bitrate smoothly via QoSController,
		// and never restarts the encoder on isolated write jitter.
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			notifyBitrate := func(kbps int) {
				_ = writeText(map[string]any{
					"type":        "bitrate",
					"preset":      qos.CurrentPreset(),
					"bitrateKbps": kbps,
				})
			}
			applyQoSAction := func(action desktop.QoSAction) bool {
				if action.PresetChanged {
					mu.Lock()
					steppedForCongestion = true
					mu.Unlock()
					scancel()
					return true
				}
				if action.BitrateChanged {
					mu.Lock()
					ctrl := streamCtrl
					mu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
					notifyBitrate(action.NewBitrateKbps)
				}
				return false
			}

			for {
				select {
				case <-sctx.Done():
					return
				case <-congestionCh:
					if applyQoSAction(qos.OnCongestionSignal()) {
						return
					}
				case <-frameQ.notifyCh:
					for {
						if sctx.Err() != nil {
							return
						}
						select {
						case <-congestionCh:
							if applyQoSAction(qos.OnCongestionSignal()) {
								return
							}
						default:
						}

						chunk, ok := frameQ.Pop()
						if !ok {
							break
						}

						needLen := 1 + len(chunk.Data)
						if cap(pktBuf) < needLen {
							pktBuf = make([]byte, needLen)
						} else {
							pktBuf = pktBuf[:needLen]
						}
						mu.Lock()
						codec := activeCodec
						mu.Unlock()
						if codec == "hevc" {
							if chunk.Key {
								pktBuf[0] = wsFrameHEVCKey
							} else {
								pktBuf[0] = wsFrameHEVCDelta
							}
						} else {
							if chunk.Key {
								pktBuf[0] = wsFrameH264Key
							} else {
								pktBuf[0] = wsFrameH264Delta
							}
						}
						copy(pktBuf[1:], chunk.Data)

						t0 := time.Now()
						writeMu.Lock()
						wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
						werr := conn.Write(wctx, websocket.MessageBinary, pktBuf)
						wcancel()
						writeMu.Unlock()
						if werr != nil {
							select {
							case writeErrCh <- werr:
							default:
							}
							scancel()
							return
						}

						if applyQoSAction(qos.OnFrameWrite(time.Since(t0), chunk.Key, len(pktBuf))) {
							return
						}
					}
				}
			}
		}()

		err := subscribeV1(
			sctx,
			preset,
			reqCodec,
			func(meta desktop.H264Meta) error {
				mu.Lock()
				if meta.Codec != "" {
					activeCodec = meta.Codec
				}
				codec := activeCodec
				mu.Unlock()
				kbps := qos.CurrentBitrateKbps()
				if kbps <= 0 {
					kbps = meta.BitrateKbps
				}
				return writeText(map[string]any{
					"type":          "meta",
					"codec":         codec,
					"preset":        meta.Preset,
					"auto":          qos.IsAuto(),
					"fps":           meta.FPS,
					"bitrateKbps":   kbps,
					"imageWidth":    meta.Width,
					"imageHeight":   meta.Height,
					"logicalX":      meta.LogicalX,
					"logicalY":      meta.LogicalY,
					"logicalWidth":  meta.LogicalWidth,
					"logicalHeight": meta.LogicalHeight,
					"backend":       meta.Backend,
				})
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
			func(chunk desktop.H264Chunk) error {
				if sctx.Err() != nil {
					return sctx.Err()
				}
				dropped, needKeyframe := frameQ.Push(chunk)
				if dropped {
					select {
					case congestionCh <- struct{}{}:
					default:
					}
				}
				if needKeyframe {
					mu.Lock()
					ctrl := streamCtrl
					now := time.Now()
					allowKey := ctrl != nil && (lastKeyReqAt.IsZero() || now.Sub(lastKeyReqAt) >= time.Second)
					if allowKey {
						lastKeyReqAt = now
					}
					mu.Unlock()
					if allowKey {
						ctrl.ForceKeyframe()
					}
				}
				return nil
			},
		)
		frameQ.Close()
		scancel()
		<-writerDone
		mu.Lock()
		needRestart := steppedForCongestion || reconfigure
		streamCancel = nil
		mu.Unlock()
		select {
		case werr := <-writeErrCh:
			if err == nil || errors.Is(err, context.Canceled) {
				err = werr
			}
		default:
		}

		if ctx.Err() != nil {
			break
		}
		// Restart triggered by auto-adaptation or client profile change.
		if needRestart {
			continue
		}
		if err != nil {
			code := mapDesktopErrorCode(err)
			_ = writeText(map[string]any{
				"type":  "error",
				"code":  code,
				"error": err.Error(),
			})
			_ = conn.Close(websocket.StatusInternalError, "stream failed")
			return
		}
	}
}

func (s *HTTPServer) serveRemoteDesktopWS(
	parentCtx context.Context,
	conn *websocket.Conn,
	selfHostID string,
	target string,
	spec desktop.TargetSpec,
) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var writeMu sync.Mutex
	writeText := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	writeJPEG := func(jpegBytes []byte) error {
		pkt := make([]byte, 1+len(jpegBytes))
		pkt[0] = wsSoloFrameJPEG
		copy(pkt[1:], jpegBytes)
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, 8*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageBinary, pkt)
	}

	sendRemoteInput := func(ictx context.Context, ev desktop.UnifiedInput) error {
		if spec.IsPeerHost(selfHostID) {
			return s.callPeerDesktopJSON(ictx, spec.HostID, http.MethodPost, "/api/peer/desktop/input", withSlotInput(ev, spec.VirtualSlot), nil)
		}
		return s.callRemoteDesktop(ictx, spec.NodeID, "desktop_input", withSlotInput(ev, spec.VirtualSlot), 4*time.Second, nil)
	}

	dispatcher := newInputDispatcher(
		ctx,
		sendRemoteInput,
		func(id uint64, _ bool, err error) {
			if err == nil {
				return
			}
			code := mapDesktopErrorCode(err)
			_ = writeText(V2InputAckMsg{
				Type:  "input_ack",
				ID:    id,
				OK:    false,
				Code:  code,
				Error: v2ErrorDetail(code, err),
			})
		},
	)
	defer dispatcher.Close()

	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg wsClientMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "input":
				if !dispatcher.Enqueue(msg.ID, msg.Event) {
					_ = writeText(V2InputAckMsg{
						Type:  "input_ack",
						ID:    msg.ID,
						OK:    false,
						Code:  ErrCodeInputOverloaded,
						Error: V2ErrorMessage(ErrCodeInputOverloaded),
					})
				}
			case "blur":
				dispatcher.EnqueueBlur()
			}
		}
	}()

	lastHash := ""
	sentMeta := false
	ticker := time.NewTicker(160 * time.Millisecond)
	defer ticker.Stop()

	for {
		fctx, fcancel := context.WithTimeout(ctx, 5*time.Second)
		jpegBytes, hash, stateStr, unchanged, ferr := s.fetchGridThumb(fctx, selfHostID, target, 1440, 75, lastHash)
		fcancel()

		if ctx.Err() != nil {
			return
		}
		if ferr != nil {
			code := mapDesktopErrorCode(ferr)
			if code == "" && stateStr == "permission_denied" {
				code = ErrCodeScreenRecordingDenied
			}
			_ = writeText(map[string]any{
				"type":   "target_state",
				"target": target,
				"state":  stateStr,
				"code":   code,
				"error":  ferr.Error(),
			})
		} else {
			if !sentMeta {
				sentMeta = true
				_ = writeText(map[string]any{
					"type":    "meta",
					"codec":   "jpeg",
					"preset":  "medium",
					"fps":     6,
					"backend": "remote/ws-jpeg",
				})
			}
			if !unchanged && len(jpegBytes) > 0 {
				lastHash = hash
				if werr := writeJPEG(jpegBytes); werr != nil {
					return
				}
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sendWSError(ctx context.Context, conn *websocket.Conn, code, msg string) error {
	b, _ := json.Marshal(map[string]any{
		"type":  "error",
		"code":  code,
		"error": msg,
	})
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}
