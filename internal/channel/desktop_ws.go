package channel

import (
	"bot-hub/internal/desktop"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const wsFrameH264Key, wsFrameH264Delta, wsFrameHEVCKey, wsFrameHEVCDelta byte = 0x02, 0x03, 0x04, 0x05
const v1FrameQueueDeltaCap = 4

type wsClientMsg struct {
	Type        string               `json:"type"`
	ID          uint64               `json:"id,omitempty"`
	Preset      string               `json:"preset,omitempty"`
	BitrateKbps int                  `json:"kbps,omitempty"`
	Event       desktop.UnifiedInput `json:"event,omitempty"`
}
type v1FrameQueue struct {
	mu              sync.Mutex
	pendingKey      *desktop.H264Chunk
	deltas          []desktop.H264Chunk
	needIDR, closed bool
	notifyCh        chan struct{}
}

func newV1FrameQueue() *v1FrameQueue {
	return &v1FrameQueue{deltas: make([]desktop.H264Chunk, 0, v1FrameQueueDeltaCap), notifyCh: make(chan struct{}, 1)}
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
		hadStale := len(q.deltas) > 0 || q.pendingKey != nil
		q.deltas = q.deltas[:0]
		c := chunk
		q.pendingKey, q.needIDR = &c, false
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
	q.deltas, q.needIDR = q.deltas[:0], true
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
		q.deltas[len(q.deltas)-1] = desktop.H264Chunk{}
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
	nextCur, nextMax = curPreset, maxPreset
	if want == "" || want == "auto" {
		initPreset, _, autoMax, _ := desktop.InitialAutoProfile(desktop.TransportWAN, 0)
		nextMax = autoMax
		zzIf(curPreset == "preview", func() { nextCur, reconfigure = initPreset, true })
		return nextCur, nextMax, reconfigure
	}
	resolved, _ := desktop.ResolveVideoPreset(want)
	nextMax = resolved
	zzIf(curPreset != resolved, func() { nextCur, reconfigure = resolved, true })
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
	selfControl, spec := s.isSelfControlTarget(r, target), desktop.ParseTarget(target)
	if selfHostID := s.selfHostID(); !spec.IsLocalFor(selfHostID) {
		s.serveRemoteDesktopWS(ctx, conn, selfHostID, target, spec, selfControl)
		return
	}
	eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
	if err != nil {
		code := mapDesktopErrorCode(err)
		code = cmp.Or(code, ErrCodeUnsupportedSlot)
		_ = sendWSError(ctx, conn, code, err.Error())
		_ = conn.Close(websocket.StatusUnsupportedData, "unsupported slot")
		return
	}
	reqPreset, transportClass := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("preset"))), classifyTransportClass(r)
	qos, reqCodec, writeTimeout := s.newV2QoSController(desktop.QoSOptions{RequestedPreset: reqPreset, Transport: transportClass}), desktop.NormalizeVideoCodec(r.URL.Query().Get("codec")), s.v2VideoWriteDeadline()
	sessionStart := time.Now()
	var framesSent, bytesSent, droppedFrames, keyframeRequests atomic.Uint64
	var sessionOpenLogged atomic.Bool
	closeReason := "closed"
	defer func() {
		s.logDesktopSessionClose(time.Since(sessionStart).Milliseconds(), target, closeReason, framesSent.Load(), bytesSent.Load(), droppedFrames.Load())
	}()
	encodeSlowLimiter := newDiagRateLimiter(desktopEncodeSlowMinInterval)
	var mu sync.Mutex
	var streamCtrl desktop.StreamControl
	var streamCancel context.CancelFunc
	var reconfigure bool
	var writeMu sync.Mutex
	var lastKeyReqAt time.Time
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
	dispatcher := newInputDispatcher(ctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		return s.localSendInputV2(ictx, eng, spec.VirtualSlot, ev)
	},
		func(id uint64, _ bool, err error) {
			if err == nil {
				return
			}
			code := mapDesktopErrorCode(err)
			_ = writeText(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
		},
	)
	v1InputRTTLimiter := newDiagRateLimiter(desktopInputRTTMinInterval)
	dispatcher.SetSlowInputHook(func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
		if v1InputRTTLimiter.Allow(time.Now()) {
			s.logDesktopInputRTT(target, ev.Kind, rttMs, queueDepth, err)
		}
	})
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
				if selfControl {
					_ = writeText(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
					continue
				}
				if !dispatcher.Enqueue(msg.ID, msg.Event) {
					_ = writeText(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
				}
			case "blur":
				dispatcher.EnqueueBlur(0)
			case "keyframe":
				keyframeRequests.Add(1)
				mu.Lock()
				ctrl := streamCtrl
				mu.Unlock()
				zzIf(ctrl != nil, func() { ctrl.ForceKeyframe() })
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
					zzIf(ctrl != nil, func() { ctrl.SetBitrate(msg.BitrateKbps) })
				}
			case "profile":
				if action := qos.SetProfile(msg.Preset, 0); action.PresetChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					zzIf(cancelFn != nil, func() { cancelFn() })
				} else if action.BitrateChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					mu.Lock()
					ctrl := streamCtrl
					mu.Unlock()
					zzIf(ctrl != nil, func() { ctrl.SetBitrate(action.NewBitrateKbps) })
					_ = writeText(map[string]any{"type": "bitrate", "preset": qos.CurrentPreset(), "bitrateKbps": action.NewBitrateKbps})
				}
			}
		}
	}()
	subscribeV1 := func(sctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		if hooks := s.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
			return hooks.streamHub.Subscribe(sctx, preset, codec, onMeta, onReady, onChunk)
		}
		return eng.SubscribeVideoStream(sctx, preset, codec, onMeta, onReady, onChunk)
	}
	var pktBuf []byte
	for ctx.Err() == nil {
		for {
			select {
			case <-congestionCh:
			default:
				goto drained
			}
		}
	drained:
		preset := qos.CurrentPreset()
		subStart := time.Now()
		var firstCaptureFrameLogged atomic.Bool
		var lastMetaMu sync.Mutex
		var lastMeta desktop.H264Meta
		sctx, scancel := context.WithCancel(ctx)
		mu.Lock()
		streamCancel, streamCtrl, reconfigure = scancel, nil, false
		mu.Unlock()
		activeCodec, frameQ, writeErrCh, steppedForCongestion, writerDone := reqCodec, newV1FrameQueue(), make(chan error, 1), false, make(chan struct{})
		go func() {
			defer close(writerDone)
			notifyBitrate := func(kbps int) {
				_ = writeText(map[string]any{"type": "bitrate", "preset": qos.CurrentPreset(), "bitrateKbps": kbps})
			}
			applyQoSAction := func(action desktop.QoSAction) bool {
				if action.PresetChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					mu.Lock()
					steppedForCongestion = true
					mu.Unlock()
					scancel()
					return true
				}
				if action.BitrateChanged {
					s.logDesktopQoSAdapt(target, transportClass, action)
					mu.Lock()
					ctrl := streamCtrl
					mu.Unlock()
					zzIf(ctrl != nil, func() { ctrl.SetBitrate(action.NewBitrateKbps) })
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
						if needLen := 1 + len(chunk.Data); cap(pktBuf) < needLen {
							pktBuf = make([]byte, needLen)
						} else {
							pktBuf = pktBuf[:needLen]
						}
						mu.Lock()
						codec := activeCodec
						mu.Unlock()
						if codec == "hevc" {
							pktBuf[0] = zzPick(chunk.Key, wsFrameHEVCKey, wsFrameHEVCDelta)
						} else {
							pktBuf[0] = zzPick(chunk.Key, wsFrameH264Key, wsFrameH264Delta)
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
						writeDur := time.Since(t0)
						framesSent.Add(1)
						bytesSent.Add(uint64(len(pktBuf)))
						if firstCaptureFrameLogged.CompareAndSwap(false, true) {
							lastMetaMu.Lock()
							m := lastMeta
							lastMetaMu.Unlock()
							s.logDesktopCaptureFirstFrame(time.Since(subStart).Milliseconds(), m.Backend, codec, m.Width, m.Height, m.FPS, qos.CurrentBitrateKbps())
						}
						if writeDur.Milliseconds() >= desktopEncodeSlowThresholdMs && encodeSlowLimiter.Allow(time.Now()) {
							lastMetaMu.Lock()
							fps := lastMeta.FPS
							lastMetaMu.Unlock()
							s.logDesktopEncodeSlow(writeDur.Milliseconds(), 0, droppedFrames.Load(), keyframeRequests.Load(), qos.CurrentBitrateKbps(), fps, codec)
						}
						if applyQoSAction(qos.OnFrameWrite(writeDur, chunk.Key, len(pktBuf))) {
							return
						}
					}
				}
			}
		}()
		err := subscribeV1(sctx, preset, reqCodec, func(meta desktop.H264Meta) error {
			lastMetaMu.Lock()
			lastMeta = meta
			lastMetaMu.Unlock()
			mu.Lock()
			zzIf(meta.Codec != "", func() { activeCodec = meta.Codec })
			codec := activeCodec
			mu.Unlock()
			kbps := qos.CurrentBitrateKbps()
			zzIf(kbps <= 0, func() { kbps = meta.BitrateKbps })
			if sessionOpenLogged.CompareAndSwap(false, true) {
				s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v1_local", transportClass, codec, meta.Preset, meta.FPS, "ok", "")
			}
			return writeText(map[string]any{"type": "meta", "codec": codec, "preset": meta.Preset, "auto": qos.IsAuto(), "fps": meta.FPS, "bitrateKbps": kbps, "imageWidth": meta.Width, "imageHeight": meta.Height, "logicalX": meta.LogicalX, "logicalY": meta.LogicalY, "logicalWidth": meta.LogicalWidth, "logicalHeight": meta.LogicalHeight, "backend": meta.Backend})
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
					droppedFrames.Add(1)
					select {
					case congestionCh <- struct{}{}:
					default:
					}
				}
				if needKeyframe {
					keyframeRequests.Add(1)
					mu.Lock()
					ctrl, now := streamCtrl, time.Now()
					allowKey := ctrl != nil && (lastKeyReqAt.IsZero() || now.Sub(lastKeyReqAt) >= time.Second)
					zzIf(allowKey, func() { lastKeyReqAt = now })
					mu.Unlock()
					zzIf(allowKey, func() { ctrl.ForceKeyframe() })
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
			zzIf(err == nil || errors.Is(err, context.Canceled), func() { err = werr })
		default:
		}
		if ctx.Err() != nil {
			break
		}
		if needRestart {
			continue
		}
		if err != nil {
			code := mapDesktopErrorCode(err)
			closeReason = "error:" + code
			if sessionOpenLogged.CompareAndSwap(false, true) {
				s.logDesktopSessionOpen(time.Since(sessionStart).Milliseconds(), target, "v1_local", transportClass, reqCodec, preset, 0, "error", err.Error())
			}
			_ = writeText(map[string]any{"type": "error", "code": code, "error": err.Error()})
			_ = conn.Close(websocket.StatusInternalError, "stream failed")
			return
		}
	}
}
func (s *HTTPServer) serveRemoteDesktopWS(parentCtx context.Context, conn *websocket.Conn, selfHostID, target string, spec desktop.TargetSpec, selfControl bool) {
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
	var jpegBuf []byte
	writeJPEG := func(jpegBytes []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		needLen := 1 + len(jpegBytes)
		if cap(jpegBuf) < needLen {
			jpegBuf = make([]byte, needLen)
		} else {
			jpegBuf = jpegBuf[:needLen]
		}
		jpegBuf[0] = wsSoloFrameJPEG
		copy(jpegBuf[1:], jpegBytes)
		wctx, wcancel := context.WithTimeout(ctx, 8*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageBinary, jpegBuf)
	}
	sendRemoteInput := func(ictx context.Context, ev desktop.UnifiedInput) error {
		if spec.IsPeerHost(selfHostID) {
			return s.callPeerDesktopJSON(ictx, spec.HostID, http.MethodPost, "/api/peer/desktop/input", withSlotInput(ev, spec.VirtualSlot), nil)
		}
		return s.callRemoteDesktop(ictx, spec.NodeID, "desktop_input", withSlotInput(ev, spec.VirtualSlot), 4*time.Second, nil)
	}
	dispatcher := newInputDispatcher(ctx, sendRemoteInput, func(id uint64, _ bool, err error) {
		if err == nil {
			return
		}
		code := mapDesktopErrorCode(err)
		_ = writeText(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
	})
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
				if selfControl {
					_ = writeText(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeSelfControlBlocked, Error: V2ErrorMessage(ErrCodeSelfControlBlocked)})
					continue
				}
				if !dispatcher.Enqueue(msg.ID, msg.Event) {
					_ = writeText(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
				}
			case "blur":
				dispatcher.EnqueueBlur(0)
			}
		}
	}()
	lastHash, sentMeta, ticker := "", false, time.NewTicker(160*time.Millisecond)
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
			zzIf(code == "" && stateStr == "permission_denied", func() { code = ErrCodeScreenRecordingDenied })
			zzIf(code == "" && stateStr == "locked", func() { code = ErrCodeScreenLocked })
			zzIf(code == "" && stateStr == "asleep", func() { code = ErrCodeDisplayAsleep })
			_ = writeText(map[string]any{"type": "target_state", "target": target, "state": stateStr, "code": code, "error": ferr.Error()})
		} else if stateStr == "locked" || stateStr == "asleep" {
			code := zzPick(stateStr == "locked", ErrCodeScreenLocked, ErrCodeDisplayAsleep)
			_ = writeText(map[string]any{"type": "target_state", "target": target, "state": stateStr, "code": code, "error": V2ErrorMessage(code)})
		} else {
			if !sentMeta {
				sentMeta = true
				_ = writeText(map[string]any{"type": "meta", "codec": "jpeg", "preset": "medium", "fps": 6, "backend": "remote/ws-jpeg"})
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
	b, _ := json.Marshal(map[string]any{"type": "error", "code": code, "error": msg})
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}
