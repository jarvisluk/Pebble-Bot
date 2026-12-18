package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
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

	var ah *desktop.AudioHub
	var eng *desktop.Engine
	if hooks := s.v2LocalHooks; hooks != nil && hooks.audioHub != nil {
		ah = hooks.audioHub
	} else {
		var err error
		eng, err = s.localDeskPool().ForSlot(slot)
		if err != nil {
			s.logDesktopAudioPerf("start", target, "unavailable", time.Since(sessionStart).Milliseconds(), 0, 0, 0, err.Error())
			_ = writeV2WSJSONDirect(parentCtx, conn, NewV2ErrorMsg(ErrCodeAudioUnavailable, err.Error()))
			_ = conn.Close(websocket.StatusUnsupportedData, ErrCodeAudioUnavailable)
			return
		}
		ah = eng.AudioHub()
	}
	if eng != nil || (s.v2LocalHooks != nil && s.v2LocalHooks.permissions != nil) {
		pctx, pcancel := context.WithTimeout(parentCtx, 500*time.Millisecond)
		perms := s.localPermissionsV2(pctx, eng, slot)
		pcancel()
		if strings.EqualFold(perms.ScreenRecording, "denied") {
			_ = writeV2WSJSONDirect(parentCtx, conn, NewV2ErrorMsg(ErrCodeScreenRecordingDenied, V2ErrorMessage(ErrCodeScreenRecordingDenied)))
			_ = conn.Close(websocket.StatusGoingAway, ErrCodeScreenRecordingDenied)
			return
		}
	}

	h := desktopv2.NewHandler(desktopv2.Options{
		Engine:       eng,
		AudioHub:     ah,
		WriteTimeout: v2AudioWriteTimeout,
		OnTelemetry: func(level, _, _ string, fields map[string]string) {
			status := fields["status"]
			startMs, _ := strconv.ParseInt(fields["audioStartMs"], 10, 64)
			underruns, _ := strconv.ParseUint(fields["underruns"], 10, 64)
			phase := "close"
			if status == "started" || status == "unavailable" {
				phase = "start"
			}
			s.logDesktopAudioPerf(phase, target, status, startMs, 0, 0, underruns, "")
		},
	})
	h.ServeAudioConn(parentCtx, conn)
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
