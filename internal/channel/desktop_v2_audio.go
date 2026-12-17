package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	v2AudioReadLimit    = 32 << 10
	v2AudioWriteTimeout = 3 * time.Second
)

func (s *HTTPServer) handleDesktopV2AudioWS(w http.ResponseWriter, r *http.Request) {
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
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/audio", true, false) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2AudioReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchWSReset(ctx, cancel, resetCh, conn)

	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	if spec.IsLocalFor(selfHostID) {
		s.serveLocalDesktopV2AudioWS(ctx, conn, spec.VirtualSlot)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		s.servePeerDesktopV2AudioWS(ctx, conn, spec)
		return
	}
	_ = writeV2WSJSONDirect(ctx, conn, NewV2ErrorMsg(ErrCodeAudioUnavailable, "system audio streaming is not supported on execution nodes"))
	_ = conn.Close(websocket.StatusUnsupportedData, ErrCodeAudioUnavailable)
}

func (s *HTTPServer) handlePeerDesktopV2AudioWS(w http.ResponseWriter, r *http.Request) {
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
	if s.tryProxyLocalDesktopWSToRemoteDesktop(w, r, "/ws/desktop/audio", true, false) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2AudioReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchWSReset(ctx, cancel, resetCh, conn)

	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	s.serveLocalDesktopV2AudioWS(ctx, conn, slot)
}

func (s *HTTPServer) serveLocalDesktopV2AudioWS(parentCtx context.Context, conn *websocket.Conn, slot string) {
	sessionStart := time.Now()
	target := "local"
	if slot != "" {
		target = "virtual:" + slot
	}
	var framesSent, bytesSent, underruns atomic.Uint64
	var firstFrameLogged bool
	var lastFrameAt time.Time
	underrunLimiter := newDiagRateLimiter(desktopAudioPerfMinInterval)
	status := "ok"
	errStr := ""
	defer func() {
		s.logDesktopAudioPerf("close", target, status, time.Since(sessionStart).Milliseconds(), framesSent.Load(), bytesSent.Load(), underruns.Load(), errStr)
	}()

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var writeMu sync.Mutex
	writeJSONMsg := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2AudioWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	writeBinaryMsg := func(payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, v2AudioWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageBinary, payload)
	}

	var ah *desktop.AudioHub
	var eng *desktop.Engine
	if hooks := s.v2LocalHooks; hooks != nil && hooks.audioHub != nil {
		ah = hooks.audioHub
	} else {
		var err error
		eng, err = s.localDeskPool().ForSlot(slot)
		if err != nil {
			status = "unavailable"
			errStr = err.Error()
			s.logDesktopAudioPerf("start", target, status, time.Since(sessionStart).Milliseconds(), 0, 0, 0, errStr)
			_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeAudioUnavailable, err.Error()))
			_ = conn.Close(websocket.StatusUnsupportedData, ErrCodeAudioUnavailable)
			return
		}
		ah = eng.AudioHub()
	}
	if eng != nil || (s.v2LocalHooks != nil && s.v2LocalHooks.permissions != nil) {
		pctx, pcancel := context.WithTimeout(ctx, 500*time.Millisecond)
		perms := s.localPermissionsV2(pctx, eng, slot)
		pcancel()
		if strings.EqualFold(perms.ScreenRecording, "denied") {
			_ = writeJSONMsg(NewV2ErrorMsg(ErrCodeScreenRecordingDenied, V2ErrorMessage(ErrCodeScreenRecordingDenied)))
			_ = conn.Close(websocket.StatusGoingAway, ErrCodeScreenRecordingDenied)
			return
		}
	}

	// Read loop handles ping/pong and client disconnect.
	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg V2PingMsg
			if json.Unmarshal(data, &msg) == nil && strings.EqualFold(strings.TrimSpace(msg.Type), "ping") {
				_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
			}
		}
	}()

	err := ah.Subscribe(ctx, func(frame []byte) error {
		now := time.Now()
		if !firstFrameLogged {
			firstFrameLogged = true
			s.logDesktopAudioPerf("start", target, "ok", now.Sub(sessionStart).Milliseconds(), 1, uint64(len(frame)), 0, "")
		} else if !lastFrameAt.IsZero() {
			if gapMs := now.Sub(lastFrameAt).Milliseconds(); gapMs >= desktopAudioUnderrunThresholdMs {
				u := underruns.Add(1)
				if underrunLimiter.Allow(now) {
					s.logDesktopAudioPerf("underrun", target, "warn", gapMs, framesSent.Load(), bytesSent.Load(), u, "")
				}
			}
		}
		lastFrameAt = now
		framesSent.Add(1)
		bytesSent.Add(uint64(len(frame)))
		return writeBinaryMsg(frame)
	})
	if err != nil && ctx.Err() == nil {
		code := ErrCodeAudioUnavailable
		if desktop.IsScreenRecordingDeniedError(err) {
			code = ErrCodeScreenRecordingDenied
		}
		status = "error"
		errStr = err.Error()
		if !firstFrameLogged {
			s.logDesktopAudioPerf("start", target, status, time.Since(sessionStart).Milliseconds(), 0, 0, 0, errStr)
		}
		_ = writeJSONMsg(NewV2ErrorMsg(code, err.Error()))
		_ = conn.Close(websocket.StatusGoingAway, code)
	}
}

func (s *HTTPServer) servePeerDesktopV2AudioWS(ctx context.Context, conn *websocket.Conn, spec desktop.TargetSpec) {
	endpoint := "/api/peer/desktop/v2/audio/ws"
	if spec.VirtualSlot != "" {
		endpoint += "?slot=" + url.QueryEscape(spec.VirtualSlot)
	}
	peerConn, resp, cleanup, err := s.dialPeerWebSocket(ctx, spec.HostID, endpoint, nil)
	if err != nil && resp == nil && ctx.Err() == nil {
		timer := time.NewTimer(400 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
			peerConn, resp, cleanup, err = s.dialPeerWebSocket(ctx, spec.HostID, endpoint, nil)
		}
	}
	if err == nil {
		defer cleanup()
		defer peerConn.CloseNow()
		_ = splicePeerWebSockets(ctx, conn, peerConn, v2AudioReadLimit, 2<<20)
		return
	}
	code, detail := ErrCodeAudioUnavailable, err.Error()
	if resp != nil && resp.StatusCode == http.StatusForbidden {
		code, detail = readPeerErrorResponse(resp)
		if code == "" {
			code = ErrCodePeerViewDisabled
		}
	}
	_ = writeV2WSJSONDirect(ctx, conn, NewV2ErrorMsg(code, detail))
	_ = conn.Close(websocket.StatusGoingAway, code)
}
