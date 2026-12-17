package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/mesh"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type peerDesktopMeshStartReq struct {
	PeerID         string `json:"peerId,omitempty"`
	Slot           string `json:"slot,omitempty"`
	Codec          string `json:"codec,omitempty"`
	Preset         string `json:"preset,omitempty"`
	MaxW           int    `json:"maxW,omitempty"`
	MaxH           int    `json:"maxH,omitempty"`
	TransportClass string `json:"transportClass,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	TraceID        string `json:"traceId,omitempty"`
}
type peerDesktopMeshStartResp struct {
	OK               bool               `json:"ok"`
	PeerID           string             `json:"peerId,omitempty"`
	DisplaySlot      uint16             `json:"displaySlot"`
	SessionID        string             `json:"sessionId,omitempty"`
	Codec            string             `json:"codec,omitempty"`
	Preset           string             `json:"preset,omitempty"`
	BitrateKbps      int                `json:"bitrateKbps,omitempty"`
	AllowPeerControl bool               `json:"allowPeerControl"`
	Status           desktop.HostStatus `json:"status,omitempty"`
}
type peerDesktopMeshStopReq struct {
	PeerID      string `json:"peerId,omitempty"`
	Slot        string `json:"slot,omitempty"`
	DisplaySlot uint16 `json:"displaySlot,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
}
type peerDesktopMeshQoSReq struct {
	PeerID        string  `json:"peerId,omitempty"`
	Slot          string  `json:"slot,omitempty"`
	DisplaySlot   uint16  `json:"displaySlot,omitempty"`
	SessionID     string  `json:"sessionId,omitempty"`
	RTTMs         float64 `json:"rttMs,omitempty"`
	DecodeMs      float64 `json:"decodeMs,omitempty"`
	DecodedFPS    float64 `json:"decodedFps,omitempty"`
	DroppedFrames int     `json:"droppedFrames,omitempty"`
	QueueDepth    int     `json:"queueDepth,omitempty"`
}
type peerDesktopMeshQoSResp struct {
	OK          bool   `json:"ok"`
	Preset      string `json:"preset,omitempty"`
	BitrateKbps int    `json:"bitrateKbps,omitempty"`
	Changed     bool   `json:"changed,omitempty"`
}
type peerDesktopMeshClipboardReq struct {
	Action   string `json:"action"`
	Slot     string `json:"slot,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	Text     string `json:"text,omitempty"`
}
type peerDesktopMeshClipboardResp struct {
	OK    bool   `json:"ok"`
	Text  string `json:"text,omitempty"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

func (s *HTTPServer) resolveRequestViewerMeshPeer(r *http.Request, requestedPeerID string) (mesh.PeerID, int, string, string) {
	reqRaw := strings.TrimSpace(requestedPeerID)
	if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok && strings.EqualFold(strings.TrimSpace(pm.Scheme), "mesh") && !pm.PeerID.IsZero() {
		if reqRaw != "" {
			if parsed, err := mesh.ParsePeerID(reqRaw); err != nil || parsed != pm.PeerID {
				return mesh.ZeroPeerID, http.StatusForbidden, "forbidden", "requested peerId does not match mTLS mesh identity"
			}
		}
		if s.hub != nil && s.hub.IsMeshPeerRevoked(pm.PeerID) {
			return mesh.ZeroPeerID, http.StatusForbidden, "forbidden", "mesh peer is revoked"
		}
		return pm.PeerID, 0, "", ""
	}
	if reqRaw == "" {
		return mesh.ZeroPeerID, http.StatusBadRequest, "invalid_request", "peerId is required"
	}
	parsed, err := mesh.ParsePeerID(reqRaw)
	if err != nil || parsed.IsZero() {
		return mesh.ZeroPeerID, http.StatusBadRequest, "invalid_request", "invalid peerId"
	}
	if s.hub != nil && s.hub.IsMeshPeerRevoked(parsed) {
		return mesh.ZeroPeerID, http.StatusForbidden, "forbidden", "mesh peer is revoked"
	}
	return parsed, 0, "", ""
}
func (s *HTTPServer) handlePeerDesktopMeshStart(w http.ResponseWriter, r *http.Request) {
	bridge := s.DesktopMeshBridge()
	var mn *mesh.Node
	if s.hub != nil {
		mn = s.hub.MeshNode()
	}
	if bridge == nil || mn == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "mesh desktop streaming is unavailable", "code": "mesh_desktop_unavailable"})
		return
	}
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": ErrCodePeerViewDisabled})
		return
	}
	var req peerDesktopMeshStartReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	viewerPeer, errStatus, errCode, errMsg := s.resolveRequestViewerMeshPeer(r, req.PeerID)
	if errStatus != 0 {
		writeJSON(w, errStatus, map[string]any{"error": errMsg, "code": errCode})
		return
	}
	slot := strings.TrimSpace(req.Slot)
	displaySlot, peerClass := bridge.ResolveOrAssignDisplaySlot(slot), classifyTransportClass(r)
	transportClass := peerClass
	if hinted, ok := desktop.ParseTransportClass(req.TransportClass); ok {
		transportClass = desktop.MinTransportClass(peerClass, hinted)
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = strconv.FormatUint(bridge.nextSessionGen.Add(1), 10)
	}
	if err := bridge.StartVideoStream(viewerPeer, displaySlot, req.Codec, req.Preset, MeshVideoStreamOptions{MaxW: req.MaxW, MaxH: req.MaxH, TransportClass: transportClass, SessionID: sessionID, TraceID: strings.TrimSpace(req.TraceID)}); err != nil {
		code, status := mapDesktopErrorCode(err), http.StatusBadRequest
		if code == ErrCodePeerViewDisabled {
			status = http.StatusForbidden
		} else if code == ErrCodeTooManyViewers {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
		return
	}
	reqCodec := s.resolveRequestedV2VideoCodec(req.Codec)
	zzSet(reqCodec == "jpeg", &reqCodec, "h264")
	cleanReqPreset := strings.ToLower(strings.TrimSpace(req.Preset))
	zzSet(cleanReqPreset == "balanced", &cleanReqPreset, "")
	effQoS := desktop.NewQoSController(desktop.QoSOptions{RequestedPreset: cleanReqPreset, Transport: transportClass, MaxViewportDim: max(req.MaxW, req.MaxH)})
	preset, bitrateKbps := effQoS.CurrentPreset(), effQoS.CurrentBitrateKbps()
	var st desktop.HostStatus
	if eng, err := s.localDeskPool().ForSlot(slot); err == nil && eng != nil {
		stCtx, stCancel := context.WithTimeout(r.Context(), 2*time.Second)
		if got, serr := eng.Status(stCtx); serr == nil && got != nil {
			st = *got
		}
		stCancel()
	}
	writeJSON(w, http.StatusOK, peerDesktopMeshStartResp{OK: true, PeerID: mn.PeerID().String(), DisplaySlot: displaySlot, SessionID: sessionID, Codec: reqCodec, Preset: preset, BitrateKbps: bitrateKbps, AllowPeerControl: s.peerDesktopControlAllowed(), Status: st})
}
func (s *HTTPServer) handlePeerDesktopMeshStop(w http.ResponseWriter, r *http.Request) {
	bridge := s.DesktopMeshBridge()
	if bridge == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "mesh desktop streaming is unavailable", "code": "mesh_desktop_unavailable"})
		return
	}
	var req peerDesktopMeshStopReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	viewerPeer, errStatus, errCode, errMsg := s.resolveRequestViewerMeshPeer(r, req.PeerID)
	if errStatus != 0 {
		writeJSON(w, errStatus, map[string]any{"error": errMsg, "code": errCode})
		return
	}
	displaySlot := req.DisplaySlot
	if displaySlot == 0 && strings.TrimSpace(req.Slot) != "" {
		displaySlot = bridge.ResolveOrAssignDisplaySlot(req.Slot)
	}
	bridge.StopVideoStreamSession(viewerPeer, displaySlot, strings.TrimSpace(req.SessionID))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handlePeerDesktopMeshQoS(w http.ResponseWriter, r *http.Request) {
	bridge := s.DesktopMeshBridge()
	if bridge == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "mesh desktop streaming is unavailable", "code": "mesh_desktop_unavailable"})
		return
	}
	var req peerDesktopMeshQoSReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	viewerPeer, errStatus, errCode, errMsg := s.resolveRequestViewerMeshPeer(r, req.PeerID)
	if errStatus != 0 {
		writeJSON(w, errStatus, map[string]any{"error": errMsg, "code": errCode})
		return
	}
	displaySlot := req.DisplaySlot
	if displaySlot == 0 && strings.TrimSpace(req.Slot) != "" {
		displaySlot = bridge.ResolveOrAssignDisplaySlot(req.Slot)
	}
	preset, kbps, changed, ok := bridge.ApplyVideoQoSFeedback(viewerPeer, displaySlot, strings.TrimSpace(req.SessionID), desktop.QoSFeedback{
		RTTMs:         req.RTTMs,
		DecodeMs:      req.DecodeMs,
		DecodedFPS:    req.DecodedFPS,
		DroppedFrames: req.DroppedFrames,
		QueueDepth:    req.QueueDepth,
	})
	writeJSON(w, http.StatusOK, peerDesktopMeshQoSResp{OK: ok, Preset: preset, BitrateKbps: kbps, Changed: changed})
}
func (s *HTTPServer) handlePeerDesktopMeshClipboard(w http.ResponseWriter, r *http.Request) {
	var req peerDesktopMeshClipboardReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, (512 << 10))).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	slot := strings.TrimSpace(req.Slot)
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": mapDesktopErrorCode(err)})
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "get":
		if !s.peerDesktopViewAllowed() {
			writeJSON(w, http.StatusForbidden, peerDesktopMeshClipboardResp{OK: false, Code: ErrCodePeerViewDisabled, Error: V2ErrorMessage(ErrCodePeerViewDisabled)})
			return
		}
		txt, cerr := s.localClipboardGet(r.Context(), eng, slot)
		if cerr != nil {
			writeJSON(w, http.StatusOK, peerDesktopMeshClipboardResp{OK: false, Error: cerr.Error()})
			return
		}
		if len(txt) > v2MaxClipboardBytes {
			txt = txt[:v2MaxClipboardBytes]
		}
		writeJSON(w, http.StatusOK, peerDesktopMeshClipboardResp{OK: true, Text: txt})
	case "set":
		if !s.peerDesktopControlAllowed() {
			writeJSON(w, http.StatusForbidden, peerDesktopMeshClipboardResp{OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
			return
		}
		if !eng.StreamInputEnabled() {
			writeJSON(w, http.StatusBadRequest, peerDesktopMeshClipboardResp{OK: false, Code: ErrCodeInputDisabled, Error: V2ErrorMessage(ErrCodeInputDisabled)})
			return
		}
		coordTarget := s.normalizeCoordTarget("local")
		if slot != "" {
			coordTarget = s.normalizeCoordTarget("virtual:" + slot)
		}
		if err := s.desktopCoord().AllowManualInput(coordTarget, strings.TrimSpace(req.ClientID)); err != nil {
			code := mapDesktopErrorCode(err)
			code = cmp.Or(code, errCodeControlHeld)
			writeJSON(w, http.StatusConflict, peerDesktopMeshClipboardResp{OK: false, Code: code, Error: v2ErrorDetail(code, err)})
			return
		}
		if len(req.Text) > v2MaxClipboardBytes {
			writeJSON(w, http.StatusBadRequest, peerDesktopMeshClipboardResp{OK: false, Code: "clipboard_too_large", Error: "clipboard text exceeds 256 KiB limit"})
			return
		}
		if cerr := s.localClipboardSet(r.Context(), eng, slot, req.Text); cerr != nil {
			writeJSON(w, http.StatusOK, peerDesktopMeshClipboardResp{OK: false, Error: cerr.Error()})
			return
		}
		writeJSON(w, http.StatusOK, peerDesktopMeshClipboardResp{OK: true})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported clipboard action"})
	}
}
const (
	peerMeshDirectUpgradeCooldown = 30 * time.Second
	peerMeshDirectUpgradeTimeout  = 100 * time.Millisecond
	meshDgramStallWarningTimeout  = 2500 * time.Millisecond
	meshDgramFirstFrameTimeout    = 6 * time.Second
)

func (s *HTTPServer) meshDgramStallWarnTimeout() time.Duration {
	if s != nil && s.v2LocalHooks != nil && s.v2LocalHooks.dgramStallWarnTimeout > 0 {
		return s.v2LocalHooks.dgramStallWarnTimeout
	}
	return meshDgramStallWarningTimeout
}

func (s *HTTPServer) meshDgramFirstFrameTimeout() time.Duration {
	if s != nil && s.v2LocalHooks != nil && s.v2LocalHooks.dgramFirstFrameTimeout > 0 {
		return s.v2LocalHooks.dgramFirstFrameTimeout
	}
	return meshDgramFirstFrameTimeout
}

func classifyMeshPeerRoute(addr net.Addr, node *mesh.Node, peer mesh.PeerID) (route, peerAddr string) {
	if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
		addr = mpa.Underlying
	}
	if addr == nil && node != nil && !peer.IsZero() {
		addr = node.PeerRemoteAddr(peer)
		if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
			addr = mpa.Underlying
		}
	}
	if addr == nil {
		return "relay", ""
	}
	peerAddr = strings.TrimSpace(addr.String())
	switch tunnel.ClassifyMeshRemoteAddr(addr) {
	case tunnel.ClassLoopback, tunnel.ClassLAN:
		return "lan-direct", peerAddr
	case tunnel.ClassWANP2P:
		return "wan-direct", peerAddr
	default:
		return "relay", peerAddr
	}
}

func hasMeshPeerLANCandidate(mn *mesh.Node, remotePeer mesh.PeerID) bool {
	if mn == nil || remotePeer.IsZero() {
		return false
	}
	for _, rawAddr := range mn.PeerAddrs(remotePeer) {
		udpAddr, err := net.ResolveUDPAddr("udp", rawAddr)
		if err != nil || udpAddr == nil || udpAddr.IP == nil {
			continue
		}
		if mesh.IsLANIP(udpAddr.IP) {
			return true
		}
	}
	return false
}

func (s *HTTPServer) maybeUpgradePeerToDirectLANSync(ctx context.Context, mn *mesh.Node, remotePeer mesh.PeerID) {
	if s == nil || mn == nil || remotePeer.IsZero() {
		return
	}
	curAddr := mn.PeerRemoteAddr(remotePeer)
	if curAddr != nil {
		if cls := tunnel.ClassifyMeshRemoteAddr(curAddr); cls == tunnel.ClassLAN || cls == tunnel.ClassLoopback {
			return
		}
	}
	if !hasMeshPeerLANCandidate(mn, remotePeer) {
		return
	}
	now := time.Now()
	s.peerMeshMu.Lock()
	if s.peerMeshUpgrading != nil {
		if inFlight, ok := s.peerMeshUpgrading[remotePeer]; ok {
			s.peerMeshMu.Unlock()
			select {
			case <-inFlight:
			case <-ctx.Done():
			}
			return
		}
	}
	if s.peerMeshUpgradeAt == nil {
		s.peerMeshUpgradeAt = make(map[mesh.PeerID]time.Time)
	}
	if last, ok := s.peerMeshUpgradeAt[remotePeer]; ok && now.Sub(last) < peerMeshDirectUpgradeCooldown {
		s.peerMeshMu.Unlock()
		return
	}
	s.peerMeshUpgradeAt[remotePeer] = now
	if s.peerMeshUpgrading == nil {
		s.peerMeshUpgrading = make(map[mesh.PeerID]chan struct{})
	}
	doneCh := make(chan struct{})
	s.peerMeshUpgrading[remotePeer] = doneCh
	s.peerMeshMu.Unlock()

	defer func() {
		s.peerMeshMu.Lock()
		delete(s.peerMeshUpgrading, remotePeer)
		s.peerMeshMu.Unlock()
		close(doneCh)
	}()

	uctx, ucancel := context.WithTimeout(ctx, peerMeshDirectUpgradeTimeout)
	_ = mn.UpgradePeerToDirectLAN(uctx, remotePeer)
	ucancel()
}

func (s *HTTPServer) resolvePeerDesktopMeshTarget(ctx context.Context, hostID string) (*DesktopMeshBridge, *mesh.Node, config.SyncPeerConfig, mesh.PeerID, bool) {
	if s == nil || s.hub == nil {
		return nil, nil, config.SyncPeerConfig{}, mesh.ZeroPeerID, false
	}
	bridge, mn := s.DesktopMeshBridge(), s.hub.MeshNode()
	if bridge == nil || mn == nil {
		return nil, nil, config.SyncPeerConfig{}, mesh.ZeroPeerID, false
	}
	p, ok := s.findPeerHost(hostID)
	if !ok {
		return nil, nil, config.SyncPeerConfig{}, mesh.ZeroPeerID, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	remotePeer, ok := s.resolvePeerMeshID(probeCtx, p)
	if !ok || remotePeer.IsZero() || remotePeer == mn.PeerID() || s.hub.IsMeshPeerRevoked(remotePeer) {
		return nil, nil, config.SyncPeerConfig{}, mesh.ZeroPeerID, false
	}
	upCtx, upCancel := context.WithTimeout(ctx, peerMeshDirectUpgradeTimeout+100*time.Millisecond)
	s.maybeUpgradePeerToDirectLANSync(upCtx, mn, remotePeer)
	upCancel()
	return bridge, mn, p, remotePeer, true
}
func (s *HTTPServer) tryServePeerDesktopV2VideoOverMesh(parentCtx context.Context, conn *websocket.Conn, target string, spec desktop.TargetSpec, rawCodec, reqPreset string, reqMaxW, reqMaxH int, transportClass desktop.TransportClass, trace *desktopConnectTrace) bool {
	if strings.EqualFold(strings.TrimSpace(rawCodec), "jpeg") {
		return false
	}
	if trace == nil {
		trace = newDesktopConnectTrace("", target, transportClass)
	}
	pw := newPriorityWSWriter(conn, s.v2VideoWriteDeadline())
	_ = trace.emitStage(parentCtx, pw, V2ConnectStageMeshResolving, connectStageOpts{Detail: "resolving mesh peer route"})
	bridge, mn, _, remotePeer, ok := s.resolvePeerDesktopMeshTarget(parentCtx, spec.HostID)
	if !ok {
		return false
	}
	route, peerAddr := classifyMeshPeerRoute(nil, mn, remotePeer)
	s.logDesktopConnectEvent("info", "desktop_mesh_route_select", trace.traceID, map[string]string{
		"target":    target,
		"peerId":    remotePeer.String(),
		"route":     route,
		"peerAddr":  peerAddr,
		"transport": string(transportClass),
		"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
	})
	if s.tryServePeerDesktopV2VideoOverStream(parentCtx, conn, bridge, mn, remotePeer, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace) {
		return true
	}
	route, peerAddr = classifyMeshPeerRoute(nil, mn, remotePeer)
	s.logDesktopConnectEvent("warn", "desktop_mesh_fallback", trace.traceID, map[string]string{
		"target":    target,
		"peerId":    remotePeer.String(),
		"from":      "quic-stream",
		"to":        "quic-datagram",
		"reason":    "stream_unavailable",
		"route":     route,
		"peerAddr":  peerAddr,
		"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
	})
	_ = trace.emitStage(parentCtx, pw, V2ConnectStageMeshFallbackDatagram, connectStageOpts{
		Detail:   "QUIC stream unavailable; falling back to datagram mode",
		Route:    route,
		PeerAddr: peerAddr,
	})
	preSlot := uint16(0)
	if spec.VirtualSlot != "" {
		var stResp struct {
			MeshDisplaySlot uint16 `json:"meshDisplaySlot"`
		}
		stCtx, stCancel := context.WithTimeout(parentCtx, 3*time.Second)
		_ = s.callPeerDesktopJSON(stCtx, spec.HostID, http.MethodGet, "/api/peer/desktop/state?slot="+url.QueryEscape(spec.VirtualSlot), nil, &stResp)
		stCancel()
		preSlot = stResp.MeshDisplaySlot
	}
	framesCh, unsub := bridge.SubscribeVideoFrames(remotePeer, preSlot)
	var startResp peerDesktopMeshStartResp
	startCtx, startCancel := context.WithTimeout(parentCtx, 5*time.Second)
	startErr := s.callPeerDesktopJSON(startCtx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/start", peerDesktopMeshStartReq{PeerID: mn.PeerID().String(), Slot: spec.VirtualSlot, Codec: rawCodec, Preset: reqPreset, MaxW: reqMaxW, MaxH: reqMaxH, TransportClass: string(transportClass), TraceID: trace.traceID}, &startResp)
	startCancel()
	if startErr != nil {
		unsub()
		var pe *peerHTTPError
		if errors.As(startErr, &pe) && (pe.Status == http.StatusForbidden || pe.Code == ErrCodePeerViewDisabled) {
			code := cmp.Or(pe.Code, ErrCodePeerViewDisabled)
			_ = pw.writeJSON(parentCtx, V2TargetStateMsg{Type: "target_state", Target: target, State: "permission_denied", Code: code, Error: v2ErrorDetail(code, startErr)})
			_ = pw.writeJSON(parentCtx, NewV2ErrorMsg(code, pe.Msg))
			_ = trace.emitStage(parentCtx, pw, V2ConnectStageFatalError, connectStageOpts{
				Detail:    v2ErrorDetail(code, startErr),
				Route:     route,
				PeerAddr:  peerAddr,
				ErrorCode: code,
			})
			_ = conn.Close(websocket.StatusPolicyViolation, code)
			return true
		}
		return false
	}
	displaySlot := startResp.DisplaySlot
	sessionID := startResp.SessionID
	if displaySlot != preSlot {
		unsub()
		framesCh, unsub = bridge.SubscribeVideoFrames(remotePeer, displaySlot)
	}
	defer unsub()
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.callPeerDesktopJSON(stopCtx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/stop", peerDesktopMeshStopReq{PeerID: mn.PeerID().String(), Slot: spec.VirtualSlot, DisplaySlot: displaySlot, SessionID: sessionID}, nil)
		stopCancel()
	}()
	s.logDesktopConnectEvent("info", "desktop_mesh_dgram_start", trace.traceID, map[string]string{
		"role":        "viewer",
		"target":      target,
		"peerId":      remotePeer.String(),
		"sessionId":   sessionID,
		"displaySlot": strconv.Itoa(int(displaySlot)),
		"route":       route,
		"peerAddr":    peerAddr,
		"elapsedMs":   strconv.FormatInt(trace.elapsedMs(), 10),
	})
	_ = trace.emitStage(parentCtx, pw, V2ConnectStageCaptureStarting, connectStageOpts{
		Detail:   "waiting for first datagram video frame",
		Route:    route,
		PeerAddr: peerAddr,
	})
	pliCtx, pliCancel := context.WithTimeout(parentCtx, time.Second)
	_ = mn.SendVideoPLI(pliCtx, remotePeer, displaySlot, 0)
	pliCancel()

	stallWarnDur := s.meshDgramStallWarnTimeout()
	firstFrameTimeoutDur := s.meshDgramFirstFrameTimeout()
	stallTimer := time.NewTimer(stallWarnDur)
	timeoutTimer := time.NewTimer(firstFrameTimeoutDur)
	defer stallTimer.Stop()
	defer timeoutTimer.Stop()
	var firstFrame mesh.ReassembledFrame
	gotFirstFrame := false
	for !gotFirstFrame {
		select {
		case <-parentCtx.Done():
			return true
		case <-bridge.Done():
			return false
		case <-stallTimer.C:
			_ = trace.emitStage(parentCtx, pw, V2ConnectStageStallWarning, connectStageOpts{
				Detail:   "waiting for first datagram video frame",
				Route:    route,
				PeerAddr: peerAddr,
				Warning:  "no video frame received within 2.5s; requesting keyframe",
			})
			rpliCtx, rpliCancel := context.WithTimeout(parentCtx, time.Second)
			_ = mn.SendVideoPLI(rpliCtx, remotePeer, displaySlot, 0)
			rpliCancel()
		case <-timeoutTimer.C:
			s.logDesktopConnectEvent("warn", "desktop_mesh_first_frame_timeout", trace.traceID, map[string]string{
				"target":      target,
				"peerId":      remotePeer.String(),
				"sessionId":   sessionID,
				"displaySlot": strconv.Itoa(int(displaySlot)),
				"route":       route,
				"peerAddr":    peerAddr,
				"elapsedMs":   strconv.FormatInt(trace.elapsedMs(), 10),
			})
			return false
		case fr, ok := <-framesCh:
			if !ok {
				return false
			}
			if len(fr.Payload) == 0 {
				continue
			}
			firstFrame = fr
			gotFirstFrame = true
		}
	}
	stallTimer.Stop()
	timeoutTimer.Stop()

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	codec := strings.ToLower(strings.TrimSpace(startResp.Codec))
	if codec == "" {
		codec = s.resolveRequestedV2VideoCodec(rawCodec)
		zzSet(codec == "jpeg", &codec, "h264")
	}
	preset := strings.ToLower(strings.TrimSpace(startResp.Preset))
	if preset == "" || preset == "balanced" {
		preset, _, _, _ = desktop.InitialAutoProfile(transportClass, max(reqMaxW, reqMaxH))
	}
	_, presetCfg := desktop.ResolveVideoPreset(preset)
	initBitrate := startResp.BitrateKbps
	zzSet(initBitrate <= 0, &initBitrate, presetCfg.BitrateKbps)
	if err := pw.writeJSON(ctx, V2VideoReadyMsg{Type: "video_ready", StreamEpoch: 1, Codec: codec, Preset: preset, FPS: presetCfg.FPS, BitrateKbps: initBitrate, Backend: "mesh/quic-datagram", TransportClass: string(transportClass)}); err != nil {
		return true
	}
	_ = trace.emitStage(ctx, pw, V2ConnectStageFirstFrameProxied, connectStageOpts{
		Detail:   "first datagram video frame proxied",
		Route:    route,
		PeerAddr: peerAddr,
	})
	if _, werr := pw.writeBinary(ctx, firstFrame.Payload); werr != nil {
		return true
	}
	s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
		"target":    target,
		"backend":   "mesh/quic-datagram",
		"route":     route,
		"peerAddr":  peerAddr,
		"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
	})
	var paused atomic.Bool
	qosCh := make(chan V2VideoClientMsg, 1)
	var lastReasmDropped uint64
	if st, ok := bridge.VideoReassemblerStats(remotePeer); ok {
		lastReasmDropped = st.Dropped
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-qosCh:
				dropped := msg.DroppedFrames
				if st, ok := bridge.VideoReassemblerStats(remotePeer); ok && st.Dropped > lastReasmDropped {
					dropped += int(st.Dropped - lastReasmDropped)
					lastReasmDropped = st.Dropped
				}
				var qosResp peerDesktopMeshQoSResp
				qctx, qcancel := context.WithTimeout(ctx, 2*time.Second)
				qerr := s.callPeerDesktopJSON(qctx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/qos", peerDesktopMeshQoSReq{
					PeerID:        mn.PeerID().String(),
					Slot:          spec.VirtualSlot,
					DisplaySlot:   displaySlot,
					SessionID:     sessionID,
					RTTMs:         msg.RTTMs,
					DecodeMs:      msg.DecodeMs,
					DecodedFPS:    msg.DecodedFPS,
					DroppedFrames: dropped,
					QueueDepth:    msg.QueueDepth,
				}, &qosResp)
				qcancel()
				if qerr == nil && qosResp.OK && qosResp.Changed && qosResp.Preset != "" {
					_, qcfg := desktop.ResolveVideoPreset(qosResp.Preset)
					kbps := qosResp.BitrateKbps
					zzSet(kbps <= 0, &kbps, qcfg.BitrateKbps)
					_ = pw.writeJSON(ctx, V2VideoQoSMsg{Type: "video_qos", StreamEpoch: 1, Preset: qosResp.Preset, FPS: qcfg.FPS, BitrateKbps: kbps})
				}
			}
		}
	}()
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
				_ = pw.writeJSON(ctx, V2PongMsg{Type: "pong", TS: msg.TS})
			case "keyframe":
				kctx, kcancel := context.WithTimeout(ctx, time.Second)
				_ = mn.SendVideoPLI(kctx, remotePeer, displaySlot, 0)
				kcancel()
			case "pause":
				paused.Store(true)
			case "resume":
				paused.Store(false)
				rctx, rcancel := context.WithTimeout(ctx, time.Second)
				_ = mn.SendVideoPLI(rctx, remotePeer, displaySlot, 0)
				rcancel()
			case "profile":
				var updResp peerDesktopMeshStartResp
				uctx, ucancel := context.WithTimeout(ctx, 4*time.Second)
				uerr := s.callPeerDesktopJSON(uctx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/start", peerDesktopMeshStartReq{PeerID: mn.PeerID().String(), Slot: spec.VirtualSlot, Codec: rawCodec, Preset: msg.Preset, MaxW: msg.MaxWidth, MaxH: msg.MaxHeight, TransportClass: string(transportClass), SessionID: sessionID}, &updResp)
				ucancel()
				if uerr == nil && updResp.Preset != "" {
					_, ucfg := desktop.ResolveVideoPreset(updResp.Preset)
					kbps := updResp.BitrateKbps
					zzSet(kbps <= 0, &kbps, ucfg.BitrateKbps)
					_ = pw.writeJSON(ctx, V2VideoQoSMsg{Type: "video_qos", StreamEpoch: 1, Preset: updResp.Preset, FPS: ucfg.FPS, BitrateKbps: kbps})
				}
			case "qos_feedback":
				select {
				case qosCh <- msg:
				default:
					select {
					case <-qosCh:
					default:
					}
					select {
					case qosCh <- msg:
					default:
					}
				}
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return true
		case <-bridge.Done():
			return true
		case fr := <-framesCh:
			if paused.Load() || len(fr.Payload) == 0 {
				continue
			}
			if _, werr := pw.writeBinary(ctx, fr.Payload); werr != nil {
				return true
			}
		}
	}
}
func (s *HTTPServer) tryServePeerDesktopV2ControlOverMesh(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID string) bool {
	_, mn, _, remotePeer, ok := s.resolvePeerDesktopMeshTarget(ctx, spec.HostID)
	if !ok {
		return false
	}
	q := ""
	if spec.VirtualSlot != "" {
		q = "?slot=" + url.QueryEscape(spec.VirtualSlot)
	}
	var peerState struct {
		Status           desktop.HostStatus `json:"status"`
		AllowPeerView    bool               `json:"allowPeerView"`
		AllowPeerControl bool               `json:"allowPeerControl"`
		MeshEnabled      bool               `json:"meshEnabled"`
		MeshDisplaySlot  uint16             `json:"meshDisplaySlot"`
	}
	stCtx, stCancel := context.WithTimeout(ctx, 4*time.Second)
	stErr := s.callPeerDesktopJSON(stCtx, spec.HostID, http.MethodGet, "/api/peer/desktop/state"+q, nil, &peerState)
	stCancel()
	if stErr != nil || !peerState.MeshEnabled {
		return false
	}
	mctx, mcancel := context.WithCancel(ctx)
	defer mcancel()
	var writeMu sync.Mutex
	writeRawMsg := func(typ websocket.MessageType, raw []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(mctx, v2ControlWriteTimeout)
		defer wcancel()
		return conn.Write(wctx, typ, raw)
	}
	writeJSONMsg := func(v any) error {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		return writeRawMsg(websocket.MessageText, b)
	}
	// Dial companion v2 control WS so all control commands (switch_display,
	// resize_display, curtain, session_options, wake_unlock, type_text,
	// release_all, refresh_stream, clipboard) and server-to-client push events
	// (cursor_shape, display_metrics, screen_state, clipboard_data) pass through
	// with full parity while pointer/key inputs keep the fast mesh datagram path.
	wsEndpoint := "/api/peer/desktop/v2/control/ws" + q
	var extraHeaders http.Header
	if id := strings.TrimSpace(clientID); id != "" {
		extraHeaders = http.Header{"X-Pebble-Client-Id": []string{id}}
	}
	peerCtrlConn, _, peerCtrlCleanup, peerCtrlErr := s.dialPeerWebSocket(mctx, spec.HostID, wsEndpoint, extraHeaders)
	var peerWriteMu sync.Mutex
	forwardToPeerCtrl := func(raw []byte) error {
		if peerCtrlConn == nil {
			return errors.New("peer control ws unavailable")
		}
		peerWriteMu.Lock()
		defer peerWriteMu.Unlock()
		wctx, wcancel := context.WithTimeout(mctx, v2ControlWriteTimeout)
		defer wcancel()
		return peerCtrlConn.Write(wctx, websocket.MessageText, raw)
	}
	if peerCtrlErr == nil && peerCtrlConn != nil {
		peerCtrlConn.SetReadLimit(v2ControlReadLimit)
		defer peerCtrlCleanup()
		defer peerCtrlConn.CloseNow()
		go func() {
			defer mcancel()
			for {
				typ, raw, rerr := peerCtrlConn.Read(mctx)
				if rerr != nil {
					return
				}
				if werr := writeRawMsg(typ, raw); werr != nil {
					return
				}
			}
		}()
	} else {
		peerCtrlConn = nil
	}
	metrics, targetState := V2DisplayMetrics{LogicalX: peerState.Status.LogicalX, LogicalY: peerState.Status.LogicalY, LogicalWidth: peerState.Status.LogicalWidth, LogicalHeight: peerState.Status.LogicalHeight, PixelWidth: int(math.Round(peerState.Status.LogicalWidth)), PixelHeight: int(math.Round(peerState.Status.LogicalHeight))}, "live"
	if peerState.Status.Virtual && peerState.Status.PowerState != "" && peerState.Status.PowerState != string(desktop.PowerRunning) {
		targetState = peerState.Status.PowerState
	}
	if peerCtrlConn == nil {
		if err := writeJSONMsg(V2ControlHelloMsg{Type: "hello", Target: target, CanonicalTarget: canonicalTarget, Platform: peerState.Status.Platform, TargetState: targetState, DisplayMetrics: metrics, InputEnabled: peerState.AllowPeerControl, Permissions: permissionsFromHostStatus(peerState.Status), Screen: v2ScreenStateFromCoord(s.desktopCoord().ScreenState(s.normalizeCoordTarget(target)), target)}); err != nil {
			return true
		}
	}
	coordTarget := s.normalizeCoordTarget(target)
	var clientIDMu sync.RWMutex
	activeClientID := strings.TrimSpace(clientID)
	getClientID := func() string {
		clientIDMu.RLock()
		defer clientIDMu.RUnlock()
		return activeClientID
	}
	resolveClientID := func(msgClientID string) string {
		if id := strings.TrimSpace(msgClientID); id != "" {
			clientIDMu.Lock()
			activeClientID = id
			clientIDMu.Unlock()
			return id
		}
		return getClientID()
	}
	displaySlot := peerState.MeshDisplaySlot
	var inputSeq atomic.Uint32
	dispatcher := newInputDispatcher(mctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		cid := getClientID()
		if err := s.desktopCoord().AllowManualInput(coordTarget, cid); err != nil {
			return err
		}
		payload, merr := json.Marshal(MeshDesktopInputEnvelope{ClientID: cid, Unified: &ev})
		if merr != nil {
			return merr
		}
		seq := inputSeq.Add(1)
		return mn.SendInputEvent(ictx, remotePeer, displaySlot, seq, payload)
	},
		func(id uint64, isMove bool, err error) {
			if err != nil {
				code := mapDesktopErrorCode(err)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				return
			}
			if !isMove && id > 0 {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: id, OK: true})
			}
		},
	)
	defer dispatcher.Close()
	for {
		_, data, rerr := conn.Read(mctx)
		if rerr != nil {
			return true
		}
		var msg v2ControlClientEnvelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "ping":
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: msg.TS})
		case "blur":
			dispatcher.EnqueueBlur()
			if peerCtrlConn != nil {
				_ = forwardToPeerCtrl(data)
			}
		case "input":
			if msg.Event == nil {
				continue
			}
			if !peerState.AllowPeerControl {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := mapDesktopErrorCode(err)
				code = cmp.Or(code, errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if ev := v2EventToUnified(*msg.Event, metrics); !dispatcher.Enqueue(msg.ID, ev) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "release_all":
			dispatcher.EnqueueBlur()
			if peerCtrlConn != nil {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			if !peerState.AllowPeerControl {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "blur"}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "type_text":
			if peerCtrlConn != nil {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			if !peerState.AllowPeerControl {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
				continue
			}
			if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
				code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
				continue
			}
			if msg.Text == "" || utf8.RuneCountInString(msg.Text) > v2MaxTypeTextRunes {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: "invalid_input", Error: "text must be between 1 and 4096 characters"})
				continue
			}
			if !dispatcher.Enqueue(msg.ID, desktop.UnifiedInput{Kind: "text", Text: msg.Text}) {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "switch_display", "resize_display", "curtain", "session_options", "wake_unlock", "refresh_stream":
			if peerCtrlConn != nil {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: protocol.ErrCodeCapabilityUnsupported, Error: strings.TrimSpace(msg.Type) + " requires desktop v2 on peer host"})
		case "clipboard_get":
			if peerCtrlConn != nil {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			var resp peerDesktopMeshClipboardResp
			if cerr := s.callPeerDesktopJSON(mctx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/clipboard", peerDesktopMeshClipboardReq{Action: "get", Slot: spec.VirtualSlot}, &resp); cerr != nil {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: mapDesktopErrorCode(cerr), Error: cerr.Error()})
				continue
			}
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: resp.OK, Text: resp.Text, Code: resp.Code, Error: resp.Error})
		case "clipboard_set":
			if peerCtrlConn != nil {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			var resp peerDesktopMeshClipboardResp
			if cerr := s.callPeerDesktopJSON(mctx, spec.HostID, http.MethodPost, "/api/peer/desktop/mesh/clipboard", peerDesktopMeshClipboardReq{Action: "set", Slot: spec.VirtualSlot, ClientID: resolveClientID(msg.ClientID), Text: msg.Text}, &resp); cerr != nil {
				_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: false, Code: mapDesktopErrorCode(cerr), Error: cerr.Error()})
				continue
			}
			_ = writeJSONMsg(V2ClipboardDataMsg{Type: "clipboard_data", ID: msg.ID, OK: resp.OK, Code: resp.Code, Error: resp.Error})
		default:
			if peerCtrlConn != nil {
				_ = forwardToPeerCtrl(data)
			}
		}
	}
}
