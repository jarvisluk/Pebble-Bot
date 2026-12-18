package node

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const nodeDesktopVideoReadLimit, nodeDesktopVideoWriteTimeout, nodeFastInputMaxPendingEvents, nodeFastInputSendTimeout = 64 << 10, 8 * time.Second, 64, 2 * time.Second

type DesktopVideoOpenRequest struct {
	StreamID       string `json:"streamId"`
	Slot           string `json:"slot,omitempty"`
	Codec          string `json:"codec,omitempty"`
	Preset         string `json:"preset,omitempty"`
	MaxW           int    `json:"maxW,omitempty"`
	MaxH           int    `json:"maxH,omitempty"`
	TransportClass string `json:"transportClass,omitempty"`
}
type DesktopFastInputFrame struct {
	Slot  string               `json:"slot,omitempty"`
	Event desktop.UnifiedInput `json:"event"`
}
type NodeDesktopTestHooks struct {
	SubscribeV2 func(ctx context.Context, slot, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onPacket func(desktop.VideoPacketV2) error) error
	SendInput   func(ctx context.Context, slot string, ev desktop.UnifiedInput) error
	HEVCOK      *bool
}

func (a *Agent) SetDesktopTestHooks(h *NodeDesktopTestHooks) {
	a.deskMu.Lock()
	a.deskHooks = h
	a.deskMu.Unlock()
}
func (r *Registry) AuthorizeNodeAccess(nodeID string, auth NodeAuth) error {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return errors.New("node id is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, exists := r.nodes[id]
	if !exists || !e.connected {
		return fmt.Errorf("node %q is offline", id)
	}
	return r.authorizeNodeBindingLocked(id, e, exists, time.Now(), auth)
}
func (r *Registry) OpenDesktopVideoStream(ctx context.Context, nodeID string, req DesktopVideoOpenRequest) error {
	if strings.TrimSpace(req.StreamID) == "" {
		return errors.New("streamId is required")
	}
	targetID, e, err := r.resolveConnectedNodeLocked(nodeID, PermDesktop)
	if err != nil {
		return err
	}
	if e.ws == nil {
		r.mu.Unlock()
		return fmt.Errorf("node %q does not have an active WebSocket connection", targetID)
	}
	if !e.info.HasCapability(protocol.CapNodeDesktopV2Video) {
		r.mu.Unlock()
		return fmt.Errorf("node %q does not support desktop v2 video", targetID)
	}
	wsc := e.ws
	r.mu.Unlock()
	return wsc.writeFrame(ctx, FrameDesktopVideoOpen, req)
}
func (r *Registry) SendDesktopInput(ctx context.Context, nodeID string, frame DesktopFastInputFrame) error {
	targetID, e, err := r.resolveConnectedNodeLocked(nodeID, PermDesktop)
	if err != nil {
		return err
	}
	if e.ws == nil {
		r.mu.Unlock()
		return fmt.Errorf("node %q does not have an active WebSocket connection", targetID)
	}
	wsc := e.ws
	r.mu.Unlock()
	return wsc.writeFrame(ctx, FrameDesktopInput, frame)
}

type nodePriorityWSWriter struct {
	conn         *websocket.Conn
	writeTimeout time.Duration
	writeMu      sync.Mutex
	ctrlPending  atomic.Int32
	ctrlDone     chan struct{}
	ctrlMu       sync.Mutex
}

func newNodePriorityWSWriter(conn *websocket.Conn, writeTimeout time.Duration) *nodePriorityWSWriter {
	return &nodePriorityWSWriter{conn: conn, writeTimeout: writeTimeout}
}
func (w *nodePriorityWSWriter) writeJSON(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.writeRawText(ctx, b)
}
func (w *nodePriorityWSWriter) writeRawText(ctx context.Context, b []byte) error {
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

type videoClientMsg struct {
	Type          string  `json:"type"`
	TS            int64   `json:"ts,omitempty"`
	Preset        string  `json:"preset,omitempty"`
	MaxWidth      int     `json:"maxWidth,omitempty"`
	MaxHeight     int     `json:"maxHeight,omitempty"`
	RTTMs         float64 `json:"rttMs,omitempty"`
	DecodeMs      float64 `json:"decodeMs,omitempty"`
	DecodedFPS    float64 `json:"decodedFps,omitempty"`
	DroppedFrames int     `json:"droppedFrames,omitempty"`
	QueueDepth    int     `json:"queueDepth,omitempty"`
}

func marshalVideoPongMsg(ts int64) []byte {
	buf := make([]byte, 0, 40)
	buf = append(buf, `{"ts":`...)
	buf = strconv.AppendInt(buf, ts, 10)
	buf = append(buf, `,"type":"pong"}`...)
	return buf
}

func marshalVideoQoSMsg(epoch uint16, preset string, fps, kbps int) []byte {
	buf := make([]byte, 0, 96+len(preset))
	buf = append(buf, `{"bitrateKbps":`...)
	buf = strconv.AppendInt(buf, int64(kbps), 10)
	buf = append(buf, `,"fps":`...)
	buf = strconv.AppendInt(buf, int64(fps), 10)
	buf = append(buf, `,"preset":`...)
	buf = appendWSJSONString(buf, preset)
	buf = append(buf, `,"streamEpoch":`...)
	buf = strconv.AppendUint(buf, uint64(epoch), 10)
	buf = append(buf, `,"type":"video_qos"}`...)
	return buf
}

func parseVideoClientMsg(data []byte) (videoClientMsg, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var msg videoClientMsg
		return msg, json.Unmarshal(data, &msg)
	}
	i = skipWSJSONSpace(data, i+1)
	var out videoClientMsg
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var msg videoClientMsg
		return msg, json.Unmarshal(data, &msg)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var msg videoClientMsg
			return msg, json.Unmarshal(data, &msg)
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			i++
		}
		if i >= len(data) {
			var msg videoClientMsg
			return msg, json.Unmarshal(data, &msg)
		}
		key := data[keyStart:i]
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) || data[i] != ':' {
			var msg videoClientMsg
			return msg, json.Unmarshal(data, &msg)
		}
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) {
			var msg videoClientMsg
			return msg, json.Unmarshal(data, &msg)
		}
		readSimpleStr := func() ([]byte, bool) {
			if data[i] != '"' {
				return nil, false
			}
			start := i + 1
			j := start
			for j < len(data) && data[j] != '"' {
				if data[j] == '\\' || data[j] < 0x20 {
					return nil, false
				}
				j++
			}
			if j >= len(data) {
				return nil, false
			}
			i = j + 1
			return data[start:j], true
		}
		switch string(key) {
		case "type":
			b, ok := readSimpleStr()
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			switch string(b) {
			case "ping":
				out.Type = "ping"
			case "keyframe":
				out.Type = "keyframe"
			case "pause":
				out.Type = "pause"
			case "resume":
				out.Type = "resume"
			case "profile":
				out.Type = "profile"
			case "qos_feedback":
				out.Type = "qos_feedback"
			default:
				out.Type = string(b)
			}
		case "preset":
			b, ok := readSimpleStr()
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.Preset = string(b)
		case "ts":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.ParseInt(string(data[i:end]), 10, 64)
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.TS = v
			i = end
		case "maxWidth":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.Atoi(string(data[i:end]))
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.MaxWidth = v
			i = end
		case "maxHeight":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.Atoi(string(data[i:end]))
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.MaxHeight = v
			i = end
		case "droppedFrames":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.Atoi(string(data[i:end]))
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.DroppedFrames = v
			i = end
		case "queueDepth":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.Atoi(string(data[i:end]))
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.QueueDepth = v
			i = end
		case "rttMs":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.ParseFloat(string(data[i:end]), 64)
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.RTTMs = v
			i = end
		case "decodeMs":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.ParseFloat(string(data[i:end]), 64)
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.DecodeMs = v
			i = end
		case "decodedFps":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			v, err := strconv.ParseFloat(string(data[i:end]), 64)
			if err != nil {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			out.DecodedFPS = v
			i = end
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var msg videoClientMsg
				return msg, json.Unmarshal(data, &msg)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var msg videoClientMsg
			return msg, json.Unmarshal(data, &msg)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var msg videoClientMsg
		return msg, json.Unmarshal(data, &msg)
	}
}
func (w *nodePriorityWSWriter) writeBinary(ctx context.Context, payload []byte) (time.Duration, error) {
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
func (a *Agent) desktopVideoWSURL(streamID string) (string, error) {
	u, err := url.Parse(a.baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported base URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/nodes/desktop/v2/video/ws"
	q := u.Query()
	q.Set("streamId", strings.TrimSpace(streamID))
	q.Set("nodeId", a.nodeID)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
func (a *Agent) resolveNodeVideoCodec(rawCodec string) string {
	hevcOK := desktop.HardwareHEVCSupported()
	a.deskMu.Lock()
	if a.deskHooks != nil && a.deskHooks.HEVCOK != nil {
		hevcOK = *a.deskHooks.HEVCOK
	}
	a.deskMu.Unlock()
	switch strings.ToLower(strings.TrimSpace(rawCodec)) {
	case "hevc", "h265", "h.265":
		if hevcOK {
			return "hevc"
		}
		return "h264"
	case "h264", "avc", "h.264":
		return "h264"
	default:
		if hevcOK {
			return "hevc"
		}
		return "h264"
	}
}
func parseNodeTransportClass(raw string) desktop.TransportClass {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(desktop.TransportLAN):
		return desktop.TransportLAN
	case string(desktop.TransportTailscale):
		return desktop.TransportTailscale
	case string(desktop.TransportTailcat):
		return desktop.TransportTailcat
	case string(desktop.TransportCellular):
		return desktop.TransportCellular
	default:
		return desktop.TransportWAN
	}
}
func nodeDesktopErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if desktop.IsScreenRecordingDeniedError(err) {
		return "screen_recording_denied"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "accessibility"):
		return "accessibility_denied"
	case strings.Contains(low, "slot") && strings.Contains(low, "unsupported"):
		return "unsupported_slot"
	default:
		return "capture_interrupted"
	}
}
func (a *Agent) serveDesktopVideoTunnel(parentCtx context.Context, req DesktopVideoOpenRequest) {
	if !a.hasPerm(PermDesktop) {
		a.emitDiag("warn", "desktop", "video tunnel skipped: desktop permission disabled", map[string]string{"streamId": req.StreamID})
		return
	}
	streamID := strings.TrimSpace(req.StreamID)
	if streamID == "" {
		return
	}
	wsURL, err := a.desktopVideoWSURL(streamID)
	if err != nil {
		a.emitDiag("error", "desktop", "video tunnel url build failed", map[string]string{"streamId": streamID, "err": err.Error()})
		return
	}
	_, _, token := a.snapshot()
	hdr := http.Header{}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	dialStart := time.Now()
	dialCtx, dialCancel := context.WithTimeout(parentCtx, 8*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{HTTPClient: a.client, HTTPHeader: hdr})
	dialCancel()
	if err != nil {
		status := ""
		if resp != nil {
			if status = fmt.Sprintf("%d", resp.StatusCode); resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		a.emitDiag("error", "desktop", "video tunnel dial failed", map[string]string{"streamId": streamID, "status": status, "ms": fmt.Sprintf("%d", time.Since(dialStart).Milliseconds()), "err": err.Error()})
		return
	}
	a.emitDiag("info", "desktop", "video tunnel connected", map[string]string{"streamId": streamID, "codec": req.Codec, "preset": req.Preset, "transport": req.TransportClass, "ms": fmt.Sprintf("%d", time.Since(dialStart).Milliseconds())})
	defer conn.CloseNow()
	conn.SetReadLimit(nodeDesktopVideoReadLimit)
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	pw := newNodePriorityWSWriter(conn, nodeDesktopVideoWriteTimeout)
	writeJSONMsg := func(v any) error { return pw.writeJSON(ctx, v) }
	writeBinaryMsg := func(sctx context.Context, payload []byte) (time.Duration, error) {
		return pw.writeBinary(sctx, payload)
	}
	a.deskMu.Lock()
	hooks := a.deskHooks
	a.deskMu.Unlock()
	var eng *desktop.Engine
	if hooks == nil || hooks.SubscribeV2 == nil {
		if eng, err = a.desktopPool().ForSlot(req.Slot); err != nil {
			code := nodeDesktopErrorCode(err)
			code = cmp.Or(code, "unsupported_slot")
			_ = writeJSONMsg(map[string]any{"type": "error", "code": code, "error": err.Error(), "retryable": false})
			_ = conn.Close(websocket.StatusUnsupportedData, code)
			return
		}
	}
	reqCodec, transportClass := a.resolveNodeVideoCodec(req.Codec), parseNodeTransportClass(req.TransportClass)
	qos := desktop.NewQoSController(desktop.QoSOptions{RequestedPreset: req.Preset, Transport: transportClass, MaxViewportDim: max(req.MaxW, req.MaxH)})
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
		_ = pw.writeRawText(ctx, marshalVideoQoSMsg(epoch, preset, fps, kbps))
	}
	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			msg, perr := parseVideoClientMsg(data)
			if perr != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "ping":
				_ = pw.writeRawText(ctx, marshalVideoPongMsg(msg.TS))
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
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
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
					var cancelFn context.CancelFunc
					mu.Lock()
					reconfigure, cancelFn = true, streamCancel
					mu.Unlock()
					if cancelFn != nil {
						cancelFn()
					}
				} else if action.BitrateChanged {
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
		if hooks != nil && hooks.SubscribeV2 != nil {
			return hooks.SubscribeV2(sctx, req.Slot, preset, codec, onMeta, onReady, onPacket)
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
		streamCancel, streamCtrl, reconfigure, lastFPS = scancel, nil, false, presetCfg.FPS
		mu.Unlock()
		var subEpochMapped bool
		var lastSubEpoch uint16
		var readySentThisSub bool
		var lastMeta desktop.H264Meta
		nextWireEpoch := func() uint16 {
			mu.Lock()
			wireEpoch++
			zzSet(wireEpoch == 0, &wireEpoch, 1)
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
			c = cmp.Or(c, reqCodec)
			fps := meta.FPS
			zzSet(fps <= 0, &fps, presetCfg.FPS)
			mu.Lock()
			lastFPS = fps
			mu.Unlock()
			backend := strings.TrimSpace(meta.Backend)
			if backend == "" {
				backend = "node/v2"
			} else if !strings.HasPrefix(backend, "node/") {
				backend = "node/" + backend
			}
			return writeJSONMsg(map[string]any{"type": "video_ready", "streamEpoch": ep, "codec": c, "preset": preset, "fps": fps, "bitrateKbps": qos.CurrentBitrateKbps(), "backend": backend, "transportClass": string(transportClass)})
		}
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
						if err := sendVideoReady(ep, desktop.CodecWireName(pkt.Codec), lastMeta); err != nil {
							return err
						}
					} else {
						ep = currentWireEpoch()
					}
				} else if pkt.Epoch != lastSubEpoch {
					lastSubEpoch = pkt.Epoch
					ep = nextWireEpoch()
					if err := sendVideoReady(ep, desktop.CodecWireName(pkt.Codec), lastMeta); err != nil {
						return err
					}
				} else {
					ep = currentWireEpoch()
				}
				wireBytes, encErr := desktop.EncodeVideoPacketV2Wire(pkt, ep, lastMeta)
				if encErr != nil {
					return encErr
				}
				writeDur, werr := writeBinaryMsg(sctx, wireBytes)
				if werr != nil {
					return werr
				}
				if pkt.Kind == desktop.PacketVideoFrame {
					var action desktop.QoSAction
					if pkt.Flags&desktop.FlagDiscontinuity != 0 {
						action = qos.OnCongestionSignal()
					} else {
						action = qos.OnFrameWriteEx(writeDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes), pkt.Flags&desktop.FlagIdleHeartbeat != 0)
					}
					if action.PresetChanged {
						mu.Lock()
						reconfigure = true
						mu.Unlock()
						scancel()
						return nil
					}
					if action.BitrateChanged {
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
			code := nodeDesktopErrorCode(subErr)
			a.emitDiag("error", "desktop", "video tunnel capture error", map[string]string{"streamId": streamID, "code": code, "codec": reqCodec, "preset": preset, "err": subErr.Error()})
			_ = writeJSONMsg(map[string]any{"type": "error", "code": code, "error": subErr.Error(), "retryable": code != "screen_recording_denied"})
			closeStatus := websocket.StatusInternalError
			if code == "screen_recording_denied" {
				closeStatus = websocket.StatusPolicyViolation
			}
			_ = conn.Close(closeStatus, code)
			return
		}
	}
}

type nodeFastInputWorker struct {
	mu             sync.Mutex
	pendingMove    desktop.UnifiedInput
	hasPendingMove bool
	events         [nodeFastInputMaxPendingEvents]desktop.UnifiedInput
	head, count    int
	closed         bool
	notify, done   chan struct{}
}

func newNodeFastInputWorker(ctx context.Context, sendFn func(context.Context, desktop.UnifiedInput)) *nodeFastInputWorker {
	w := &nodeFastInputWorker{notify: make(chan struct{}, 1), done: make(chan struct{})}
	go w.run(ctx, sendFn)
	return w
}
func (w *nodeFastInputWorker) pushEventLocked(ev desktop.UnifiedInput) {
	if w.count == nodeFastInputMaxPendingEvents {
		w.events[w.head] = ev
		w.head++
		if w.head == nodeFastInputMaxPendingEvents {
			w.head = 0
		}
		return
	}
	tail := w.head + w.count
	if tail >= nodeFastInputMaxPendingEvents {
		tail -= nodeFastInputMaxPendingEvents
	}
	w.events[tail] = ev
	w.count++
}
func (w *nodeFastInputWorker) enqueue(ev desktop.UnifiedInput) {
	isMove := ev.Kind == "move" || strings.EqualFold(strings.TrimSpace(ev.Kind), "move")
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if isMove {
		w.pendingMove = ev
		w.hasPendingMove = true
	} else {
		if w.hasPendingMove {
			w.pushEventLocked(w.pendingMove)
			w.pendingMove = desktop.UnifiedInput{}
			w.hasPendingMove = false
		}
		w.pushEventLocked(ev)
	}
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}
func (w *nodeFastInputWorker) pop() (desktop.UnifiedInput, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.count > 0 {
		ev := w.events[w.head]
		w.events[w.head] = desktop.UnifiedInput{}
		w.head++
		if w.head == nodeFastInputMaxPendingEvents {
			w.head = 0
		}
		w.count--
		return ev, true
	}
	if w.hasPendingMove {
		ev := w.pendingMove
		w.pendingMove = desktop.UnifiedInput{}
		w.hasPendingMove = false
		return ev, true
	}
	return desktop.UnifiedInput{}, false
}
func (w *nodeFastInputWorker) run(ctx context.Context, sendFn func(context.Context, desktop.UnifiedInput)) {
	defer close(w.done)
	for {
		ev, ok := w.pop()
		if !ok {
			w.mu.Lock()
			closed := w.closed
			w.mu.Unlock()
			if closed {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-w.notify:
				continue
			}
		}
		ictx, cancel := context.WithTimeout(ctx, nodeFastInputSendTimeout)
		sendFn(ictx, ev)
		cancel()
	}
}
func (w *nodeFastInputWorker) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
	<-w.done
}
func (a *Agent) handleFastDesktopInput(ctx context.Context, frame DesktopFastInputFrame) {
	if !a.hasPerm(PermDesktop) {
		return
	}
	a.mu.Lock()
	closed, baseCtx := a.closed, a.taskBaseCtx
	a.mu.Unlock()
	if closed || baseCtx == nil {
		return
	}
	slot := strings.TrimSpace(frame.Slot)
	a.deskMu.Lock()
	if a.deskInputWorkers == nil {
		a.deskInputWorkers = make(map[string]*nodeFastInputWorker)
	}
	worker := a.deskInputWorkers[slot]
	if worker == nil {
		s := slot
		worker = newNodeFastInputWorker(baseCtx, func(ictx context.Context, ev desktop.UnifiedInput) {
			a.deskMu.Lock()
			hooks := a.deskHooks
			a.deskMu.Unlock()
			if hooks != nil && hooks.SendInput != nil {
				_ = hooks.SendInput(ictx, s, ev)
				return
			}
			eng, err := a.desktopPool().ForSlot(s)
			if err != nil {
				return
			}
			_ = eng.SendInput(ictx, ev)
		})
		a.deskInputWorkers[slot] = worker
	}
	a.deskMu.Unlock()
	_ = ctx
	worker.enqueue(frame.Event)
}
func (a *Agent) closeDesktopInputWorkers() {
	a.deskMu.Lock()
	workers := a.deskInputWorkers
	a.deskInputWorkers = nil
	a.deskMu.Unlock()
	for _, w := range workers {
		w.close()
	}
}
