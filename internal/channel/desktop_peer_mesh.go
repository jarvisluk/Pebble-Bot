package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"github.com/jarvisluk/pebble-kit/mesh"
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
	traceID := v2wire.ResolveTraceID(req.TraceID, r.Header.Get(v2wire.HeaderTraceID))
	if err := bridge.StartVideoStream(viewerPeer, displaySlot, req.Codec, req.Preset, MeshVideoStreamOptions{MaxW: req.MaxW, MaxH: req.MaxH, TransportClass: transportClass, SessionID: sessionID, TraceID: traceID}); err != nil {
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
	peerMeshDirectUpgradeCooldown    = 10 * time.Second
	peerMeshDirectUpgradeTimeout     = 400 * time.Millisecond
	peerMeshSameSubnetUpgradeTimeout = 800 * time.Millisecond
	meshDgramStallWarningTimeout     = 2500 * time.Millisecond
	meshDgramFirstFrameTimeout       = 6 * time.Second
	defaultMeshHIDDatagramCooldown   = 10 * time.Second
)

type meshHIDTier uint8

const (
	meshHIDTier1Hybrid       meshHIDTier = 1
	meshHIDTier2DatagramOnly meshHIDTier = 2
	meshHIDTier3FullWS       meshHIDTier = 3
)

func (t meshHIDTier) String() string {
	switch t {
	case meshHIDTier1Hybrid:
		return "tier1_hybrid"
	case meshHIDTier2DatagramOnly:
		return "tier2_datagram_only"
	case meshHIDTier3FullWS:
		return "tier3_full_ws"
	default:
		return "unknown"
	}
}

func isMeshHIDMoveKind(kind string) bool {
	return kind == "move" || kind == "mouse_move" || kind == "mousemove"
}

func isMeshHIDDownKind(kind string) bool {
	return kind == "down" || kind == "mouse_down" || kind == "mousedown"
}

func isMeshHIDUpKind(kind string) bool {
	return kind == "up" || kind == "mouse_up" || kind == "mouseup"
}

func unifiedToV2InputEvent(ev desktop.UnifiedInput) *V2InputEvent {
	return &V2InputEvent{
		Kind:        ev.Kind,
		NX:          ev.NX,
		NY:          ev.NY,
		X:           ev.X,
		Y:           ev.Y,
		FromNX:      ev.FromNX,
		FromNY:      ev.FromNY,
		FromX:       ev.FromX,
		FromY:       ev.FromY,
		ToNX:        ev.ToNX,
		ToNY:        ev.ToNY,
		ToX:         ev.ToX,
		ToY:         ev.ToY,
		Button:      ev.Button,
		Buttons:     ev.Buttons,
		ButtonsSet:  ev.ButtonsSet,
		ClickCount:  ev.ClickCount,
		DX:          ev.DX,
		DY:          ev.DY,
		DeltaX:            ev.DeltaX,
		DeltaY:            ev.DeltaY,
		ScrollUnit:        ev.ScrollUnit,
		DirectionInverted: ev.DirectionInverted,
		Relative:          ev.Relative,
		Gesture:     ev.Gesture,
		Scale:       ev.Scale,
		Rotation:      ev.Rotation,
		Phase:         ev.Phase,
		MomentumPhase: ev.MomentumPhase,
		Pressure:      ev.Pressure,
		TiltX:       ev.TiltX,
		TiltY:       ev.TiltY,
		PointerType: ev.PointerType,
		Key:         ev.Key,
		Code:        ev.Code,
		Repeat:      ev.Repeat,
		Shift:       ev.Shift,
		Ctrl:        ev.Ctrl,
		Alt:         ev.Alt,
		Meta:        ev.Meta,
		Modifiers:   ev.Modifiers,
		Text:        ev.Text,
	}
}

// meshHIDRouter implements the 4-Tier Resilient HID Transport & Fallback Architecture:
//   - Tier 1 (Hybrid): Discrete/stateful events + active drag moves over reliable peerCtrlConn;
//     non-dragging hover moves over compact Binary HID QUIC Datagrams.
//   - Tier 2 (Datagram-Only Fallback): When peerCtrlConn is unavailable/failed, all events use
//     Binary HID QUIC Datagrams with dual-send (same seq) for down/up and Buttons bitmask on moves.
//   - Tier 3 (Full WS Fallback): When QUIC Datagram send fails while peerCtrlConn is alive,
//     automatically route hover moves over peerCtrlConn with a cooldown before re-probing datagrams.
//   - Tier 4 (Clean Transport-Switch & Disconnect Safety): Structured telemetry on tier transitions
//     and clean held-input release across fallback switches and teardown.
type meshHIDRouter struct {
	mu              sync.Mutex
	tier            meshHIDTier
	peerCtrlAvail   bool
	peerCtrlUsed    bool
	heldButtons     uint8
	dgramTrippedAt  time.Time
	dgramCooldown   time.Duration
	nowFn           func() time.Time
	inputSeq        atomic.Uint32
	forwardPeerCtrl func(raw []byte) error
	sendDatagram    func(ctx context.Context, seq uint32, payload []byte) error
	onFallback      func(from, to, reason string, heldButtons uint8)
}

func newMeshHIDRouter(
	peerCtrlAvail bool,
	forwardPeerCtrl func(raw []byte) error,
	sendDatagram func(ctx context.Context, seq uint32, payload []byte) error,
	onFallback func(from, to, reason string, heldButtons uint8),
) *meshHIDRouter {
	tier := meshHIDTier2DatagramOnly
	if peerCtrlAvail && forwardPeerCtrl != nil {
		tier = meshHIDTier1Hybrid
	} else {
		peerCtrlAvail = false
	}
	return &meshHIDRouter{
		tier:            tier,
		peerCtrlAvail:   peerCtrlAvail,
		dgramCooldown:   defaultMeshHIDDatagramCooldown,
		nowFn:           time.Now,
		forwardPeerCtrl: forwardPeerCtrl,
		sendDatagram:    sendDatagram,
		onFallback:      onFallback,
	}
}

func (r *meshHIDRouter) now() time.Time {
	if r != nil && r.nowFn != nil {
		return r.nowFn()
	}
	return time.Now()
}

func (r *meshHIDRouter) Tier() meshHIDTier {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tier
}

func (r *meshHIDRouter) PeerCtrlAvailable() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.peerCtrlAvail
}

func (r *meshHIDRouter) HeldButtons() uint8 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.heldButtons
}

func (r *meshHIDRouter) ClearHeldButtons() {
	r.mu.Lock()
	r.heldButtons = 0
	r.mu.Unlock()
}

func (r *meshHIDRouter) updateHeldButtonsLocked(kind string, ev desktop.UnifiedInput) {
	switch {
	case isMeshHIDDownKind(kind):
		r.heldButtons |= meshMouseButtonBit(ev.Button)
	case isMeshHIDUpKind(kind):
		r.heldButtons &^= meshMouseButtonBit(ev.Button)
	case kind == "blur" || kind == "release_all":
		r.heldButtons = 0
	case isMeshHIDMoveKind(kind) && (ev.ButtonsSet || ev.Buttons != 0):
		r.heldButtons = ev.Buttons & 0x1F
	}
}

func (r *meshHIDRouter) tripPeerCtrlDown(reason string) (wasAvail bool, hadHeld bool) {
	var fromTier, toTier string
	var held uint8
	r.mu.Lock()
	wasAvail = r.peerCtrlAvail
	hadHeld = r.heldButtons != 0
	held = r.heldButtons
	if r.peerCtrlAvail {
		fromTier = r.tier.String()
		r.peerCtrlAvail = false
		r.tier = meshHIDTier2DatagramOnly
		toTier = r.tier.String()
	}
	r.mu.Unlock()
	if wasAvail && r.onFallback != nil {
		r.onFallback(fromTier, toTier, reason, held)
	}
	return wasAvail, hadHeld
}

func (r *meshHIDRouter) tripDatagramError(reason string) {
	var emit bool
	var fromTier, toTier string
	var held uint8
	now := r.now()
	r.mu.Lock()
	if r.peerCtrlAvail {
		r.dgramTrippedAt = now
		if r.tier != meshHIDTier3FullWS {
			fromTier = r.tier.String()
			r.tier = meshHIDTier3FullWS
			toTier = r.tier.String()
			held = r.heldButtons
			emit = true
		}
	}
	r.mu.Unlock()
	if emit && r.onFallback != nil {
		r.onFallback(fromTier, toTier, reason, held)
	}
}

func (r *meshHIDRouter) recoverDatagramProbe() {
	var emit bool
	var fromTier, toTier string
	var held uint8
	r.mu.Lock()
	if r.peerCtrlAvail && r.tier == meshHIDTier3FullWS {
		fromTier = r.tier.String()
		r.tier = meshHIDTier1Hybrid
		toTier = r.tier.String()
		held = r.heldButtons
		emit = true
	}
	r.mu.Unlock()
	if emit && r.onFallback != nil {
		r.onFallback(fromTier, toTier, "datagram_probe_recovered", held)
	}
}

// RouteInput routes an incoming V2 control WS "input" message across Tiers 1-3.
// If handledByPeerCtrl is true, peerCtrlConn forwarded the raw WS message and will emit input_ack.
// Otherwise the event was handed to enqueueDispatcher (local dispatcher sends over datagram and emits input_ack).
func (r *meshHIDRouter) RouteInput(raw []byte, ev desktop.UnifiedInput, clearPendingMove func(), enqueueDispatcher func(desktop.UnifiedInput) bool) (handledByPeerCtrl bool, enqueued bool) {
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	now := r.now()

	r.mu.Lock()
	isMove := isMeshHIDMoveKind(kind)
	isDragMove := isMove && (r.heldButtons != 0 || ev.Buttons != 0)
	isHoverMove := isMove && !isDragMove
	r.updateHeldButtonsLocked(kind, ev)
	peerAvail := r.peerCtrlAvail && r.forwardPeerCtrl != nil
	routeHoverToWS := r.tier == meshHIDTier3FullWS && now.Sub(r.dgramTrippedAt) < r.dgramCooldown
	usePeerCtrl := peerAvail && (!isHoverMove || routeHoverToWS)
	r.mu.Unlock()

	if usePeerCtrl {
		if !isMove && clearPendingMove != nil {
			clearPendingMove()
		}
		if err := r.forwardPeerCtrl(raw); err == nil {
			r.mu.Lock()
			r.peerCtrlUsed = true
			r.mu.Unlock()
			return true, false
		}
		// Tier 1/3 -> Tier 2 fallback on peerCtrlConn write failure.
		r.tripPeerCtrlDown("peer_ctrl_write_error")
	}

	if enqueueDispatcher == nil {
		return false, false
	}
	return false, enqueueDispatcher(ev)
}

// SendDatagramEvent encodes and sends ev over QUIC datagram (binary fastpath with JSON fallback),
// applying Tier 2 dual-send + Buttons piggybacking and Tier 3 WS fallback on datagram send error.
func (r *meshHIDRouter) SendDatagramEvent(ctx context.Context, clientID string, ev desktop.UnifiedInput) error {
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))

	r.mu.Lock()
	tier := r.tier
	peerAvail := r.peerCtrlAvail && r.forwardPeerCtrl != nil
	heldMask := r.heldButtons
	r.mu.Unlock()

	// On Tier 2 (datagram-only), piggyback tracked Buttons bitmask on every move so receiver
	// can self-heal lost down/up packets. Never allow ButtonsSet on Tier 1/3 non-dragging hover
	// datagrams (even if the client sent buttons=0, buttonsSet=true) so an out-of-order pre-down
	// hover datagram cannot clobber a reliable mouse_down sent on peerCtrlConn during long-press.
	if tier == meshHIDTier2DatagramOnly && isMeshHIDMoveKind(kind) {
		if !ev.ButtonsSet && ev.Buttons == 0 {
			ev.Buttons = heldMask
			ev.ButtonsSet = true
		}
	} else if isMeshHIDMoveKind(kind) && heldMask == 0 && ev.Buttons == 0 {
		ev.ButtonsSet = false
	}

	var stackBuf [MeshHIDBinaryMaxFrameLen]byte
	var payload []byte
	if n, ok := EncodeMeshHIDBinaryTo(stackBuf[:], clientID, ev); ok {
		payload = stackBuf[:n]
	} else {
		var merr error
		payload, merr = json.Marshal(MeshDesktopInputEnvelope{ClientID: clientID, Unified: &ev})
		if merr != nil {
			return merr
		}
	}

	seq := r.inputSeq.Add(1)
	err := r.sendDatagram(ctx, seq, payload)
	isDualSend := tier == meshHIDTier2DatagramOnly && (isMeshHIDDownKind(kind) || isMeshHIDUpKind(kind))
	if err == nil {
		if tier == meshHIDTier3FullWS {
			r.recoverDatagramProbe()
		}
		if isDualSend && ctx.Err() == nil {
			_ = r.sendDatagram(ctx, seq, payload)
		}
		return nil
	}

	if isDualSend && ctx.Err() == nil {
		if err2 := r.sendDatagram(ctx, seq, payload); err2 == nil {
			return nil
		}
	}

	// Tier 3 fallback: datagram send failed while peerCtrlConn is alive -> forward over reliable WS.
	if peerAvail {
		r.tripDatagramError("datagram_send_error")
		raw, merr := json.Marshal(V2ControlClientMsg{Type: "input", Event: unifiedToV2InputEvent(ev)})
		if merr == nil {
			if ferr := r.forwardPeerCtrl(raw); ferr == nil {
				r.mu.Lock()
				r.peerCtrlUsed = true
				r.mu.Unlock()
				return nil
			}
			r.tripPeerCtrlDown("peer_ctrl_fallback_write_error")
		}
	}
	return err
}

// OnPeerCtrlReadError handles unexpected peerCtrlConn disconnect by transitioning to Tier 2
// and releasing any held buttons across the transport boundary.
func (r *meshHIDRouter) OnPeerCtrlReadError(enqueueBlur func()) {
	r.mu.Lock()
	used := r.peerCtrlUsed
	r.mu.Unlock()
	wasAvail, hadHeld := r.tripPeerCtrlDown("peer_ctrl_read_error")
	if wasAvail && hadHeld && used {
		r.ClearHeldButtons()
		if enqueueBlur != nil {
			enqueueBlur()
		}
	}
}

// ReleaseOnTeardown sends a final blur over peerCtrlConn if it was used or buttons remain held.
func (r *meshHIDRouter) ReleaseOnTeardown() {
	r.mu.Lock()
	shouldSend := r.peerCtrlAvail && r.forwardPeerCtrl != nil && (r.heldButtons != 0 || r.peerCtrlUsed)
	r.heldButtons = 0
	r.mu.Unlock()
	if shouldSend {
		_ = r.forwardPeerCtrl([]byte(`{"type":"blur"}`))
	}
}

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
	addr = mesh.UnwrapMeshPeerAddr(addr)
	if addr == nil && node != nil && !peer.IsZero() {
		addr = mesh.UnwrapMeshPeerAddr(node.PeerRemoteAddr(peer))
	}
	if addr == nil {
		return "relay", ""
	}
	peerAddr = strings.TrimSpace(addr.String())
	switch tunnel.ClassifyMeshPeer(node, peer, addr) {
	case tunnel.ClassLoopback, tunnel.ClassLAN:
		return "lan-direct", peerAddr
	case tunnel.ClassTailscale, tunnel.ClassWANP2P:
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

func hasMeshPeerSameSubnetLANCandidate(mn *mesh.Node, remotePeer mesh.PeerID) bool {
	if mn == nil || remotePeer.IsZero() {
		return false
	}
	for _, rawAddr := range mn.PeerAddrs(remotePeer) {
		udpAddr, err := net.ResolveUDPAddr("udp", rawAddr)
		if err != nil || udpAddr == nil || udpAddr.IP == nil {
			continue
		}
		if mesh.IsLANIP(udpAddr.IP) && (udpAddr.IP.IsLoopback() || mesh.IsLocalSubnetIP(udpAddr.IP)) {
			return true
		}
	}
	return false
}

func (s *HTTPServer) clearPeerMeshUpgradeCooldown(peer mesh.PeerID) {
	if s == nil || peer.IsZero() {
		return
	}
	s.peerMeshMu.Lock()
	delete(s.peerMeshUpgradeAt, peer)
	s.peerMeshMu.Unlock()
}

func shouldUpgradePeerToDirectLANAsync(curAddr net.Addr) bool {
	if curAddr == nil || tunnel.IsMeshUnderlayAddr(curAddr) {
		return false
	}
	cls := tunnel.ClassifyMeshRemoteAddr(curAddr)
	return cls != tunnel.ClassLAN && cls != tunnel.ClassLoopback && cls != tunnel.ClassRelay && cls != tunnel.ClassTailcat
}

func (s *HTTPServer) maybeUpgradePeerToDirectLANSync(ctx context.Context, mn *mesh.Node, remotePeer mesh.PeerID) {
	if s == nil || mn == nil || remotePeer.IsZero() {
		return
	}
	curAddr := mn.PeerRemoteAddr(remotePeer)
	if curAddr != nil && !tunnel.IsMeshUnderlayAddr(curAddr) {
		if cls := tunnel.ClassifyMeshPeer(mn, remotePeer, curAddr); cls == tunnel.ClassLAN || cls == tunnel.ClassLoopback {
			return
		}
	}
	if !hasMeshPeerLANCandidate(mn, remotePeer) {
		return
	}
	upgradeTimeout := peerMeshDirectUpgradeTimeout
	if hasMeshPeerSameSubnetLANCandidate(mn, remotePeer) {
		upgradeTimeout = peerMeshSameSubnetUpgradeTimeout
	}
	runAsync := shouldUpgradePeerToDirectLANAsync(curAddr)
	now := time.Now()
	s.peerMeshMu.Lock()
	if s.peerMeshUpgrading != nil {
		if inFlight, ok := s.peerMeshUpgrading[remotePeer]; ok {
			s.peerMeshMu.Unlock()
			if runAsync {
				return
			}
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

	runUpgrade := func(parent context.Context) {
		defer func() {
			s.peerMeshMu.Lock()
			delete(s.peerMeshUpgrading, remotePeer)
			s.peerMeshMu.Unlock()
			close(doneCh)
		}()
		uctx, ucancel := context.WithTimeout(parent, upgradeTimeout)
		upgraded := mn.UpgradePeerToDirectLAN(uctx, remotePeer)
		ucancel()
		if upgraded {
			s.clearPeerMeshUpgradeCooldown(remotePeer)
			s.peerPool().evictMeshPeer(remotePeer)
		}
	}

	if runAsync {
		go runUpgrade(context.Background())
		return
	}
	runUpgrade(ctx)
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
	upCtx, upCancel := context.WithTimeout(ctx, peerMeshSameSubnetUpgradeTimeout+100*time.Millisecond)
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
	writeTimeout := s.v2VideoWriteDeadline()
	if transportClass != desktop.TransportLAN && (s.v2LocalHooks == nil || s.v2LocalHooks.writeTimeout <= 0) && writeTimeout < 10*time.Second {
		writeTimeout = 10 * time.Second
	}
	pw := newPriorityWSWriter(conn, writeTimeout)
	defer pw.Close()
	_ = trace.emitStage(parentCtx, pw, V2ConnectStageMeshResolving, connectStageOpts{
		Detail: "resolving mesh peer route",
		Route:  effectiveConnectRoute(transportClass, ""),
	})
	bridge, mn, _, remotePeer, ok := s.resolvePeerDesktopMeshTarget(parentCtx, spec.HostID)
	if !ok {
		return false
	}
	peerRoute, peerAddr := classifyMeshPeerRoute(nil, mn, remotePeer)
	route := effectiveConnectRoute(transportClass, peerRoute)
	s.logDesktopConnectEvent("info", "desktop_mesh_route_select", trace.traceID, map[string]string{
		"target":    target,
		"peerId":    remotePeer.String(),
		"route":     route,
		"peerRoute": peerRoute,
		"peerAddr":  peerAddr,
		"transport": string(transportClass),
		"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
	})
	if s.tryServePeerDesktopV2VideoOverStream(parentCtx, conn, bridge, mn, remotePeer, spec, rawCodec, reqPreset, reqMaxW, reqMaxH, transportClass, trace) {
		return true
	}
	peerRoute, peerAddr = classifyMeshPeerRoute(nil, mn, remotePeer)
	if peerAddr == "" {
		peerRoute = ""
	}
	route = effectiveConnectRoute(transportClass, peerRoute)
	s.logDesktopConnectEvent("warn", "desktop_mesh_fallback", trace.traceID, map[string]string{
		"target":    target,
		"peerId":    remotePeer.String(),
		"from":      "quic-stream",
		"to":        "quic-datagram",
		"reason":    "stream_unavailable",
		"route":     route,
		"peerRoute": peerRoute,
		"transport": string(transportClass),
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
		s.logDesktopConnectEvent("warn", "desktop_mesh_dgram_start_err", trace.traceID, map[string]string{
			"target":    target,
			"hostId":    spec.HostID,
			"peerId":    remotePeer.String(),
			"err":       startErr.Error(),
			"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
		})
		var pe *peerHTTPError
		if errors.As(startErr, &pe) && (pe.Status == http.StatusForbidden || pe.Code == ErrCodePeerViewDisabled) {
			code := cmp.Or(pe.Code, ErrCodePeerViewDisabled)
			s.logDesktopSessionSummary("warn", v2wire.SessionSummary{
				Side:       "server",
				TraceID:    trace.traceID,
				Target:     target,
				Route:      "mesh_dgram",
				Transport:  string(transportClass),
				Codec:      v2wire.NormalizeCodecMode(rawCodec),
				Preset:     reqPreset,
				Status:     "error",
				DurationMs: trace.elapsedMs(),
				ErrCode:    code,
			})
			_ = pw.WriteJSON(parentCtx, V2TargetStateMsg{Type: "target_state", Target: target, State: "permission_denied", Code: code, Error: v2ErrorDetail(code, startErr)})
			_ = pw.WriteJSON(parentCtx, NewV2ErrorMsg(code, pe.Msg))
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
	if refreshedPeerRoute, refreshedPeerAddr := classifyMeshPeerRoute(nil, mn, remotePeer); refreshedPeerAddr != "" {
		peerRoute, peerAddr = refreshedPeerRoute, refreshedPeerAddr
		route = effectiveConnectRoute(transportClass, peerRoute)
	}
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
	dgramStartAt := time.Now()
	var baseReasmDropped uint64
	if st, ok := bridge.VideoReassemblerStats(remotePeer); ok {
		baseReasmDropped = st.Dropped
	}
	var emitDgramSummary bool
	dgramCodec := rawCodec
	dgramPreset := reqPreset
	var dgramReadyMs, dgramFirstPktMs, dgramTTFFMs, dgramMaxGapMs, dgramLastActiveNs int64
	var dgramActiveFrames, dgramIdleFrames, dgramBytes, dgramKeyFrames, dgramStalls uint64
	recordDgramFrame := func(payload []byte) {
		isActive, isIdle, isKey := classifyWireVideoFrame(payload)
		if isIdle {
			dgramIdleFrames++
			return
		}
		if !isActive {
			return
		}
		dgramActiveFrames++
		dgramBytes += uint64(len(payload))
		if isKey {
			dgramKeyFrames++
		}
		if dgramFirstPktMs == 0 {
			ms := time.Since(dgramStartAt).Milliseconds()
			dgramFirstPktMs = ms
			dgramTTFFMs = ms
		}
		nowNs := time.Now().UnixNano()
		if dgramLastActiveNs > 0 {
			gapMs := (nowNs - dgramLastActiveNs) / int64(time.Millisecond)
			if gapMs > 250 {
				dgramStalls++
			}
			if gapMs > dgramMaxGapMs {
				dgramMaxGapMs = gapMs
			}
		}
		dgramLastActiveNs = nowNs
	}
	defer func() {
		if !emitDgramSummary {
			return
		}
		var dropped uint64
		if st, ok := bridge.VideoReassemblerStats(remotePeer); ok && st.Dropped > baseReasmDropped {
			dropped = st.Dropped - baseReasmDropped
		}
		s.logDesktopSessionSummary("info", v2wire.SessionSummary{
			Side:         "server",
			TraceID:      trace.traceID,
			Target:       target,
			Route:        "mesh_dgram",
			Transport:    string(transportClass),
			Codec:        v2wire.NormalizeCodecMode(dgramCodec),
			Preset:       dgramPreset,
			ReadyMs:      dgramReadyMs,
			FirstPktMs:   dgramFirstPktMs,
			TTFFMs:       dgramTTFFMs,
			Status:       "ok",
			DurationMs:   time.Since(dgramStartAt).Milliseconds(),
			ActiveFrames: dgramActiveFrames,
			IdleFrames:   dgramIdleFrames,
			Bytes:        dgramBytes,
			Dropped:      dropped,
			KeyFrames:    dgramKeyFrames,
			Stalls:       dgramStalls,
			MaxGapMs:     dgramMaxGapMs,
		})
	}()
	s.logDesktopConnectEvent("info", "desktop_mesh_dgram_start", trace.traceID, map[string]string{
		"role":        "viewer",
		"target":      target,
		"peerId":      remotePeer.String(),
		"sessionId":   sessionID,
		"displaySlot": strconv.Itoa(int(displaySlot)),
		"route":       route,
		"peerRoute":   peerRoute,
		"transport":   string(transportClass),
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
			emitDgramSummary = true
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
				"peerRoute":   peerRoute,
				"transport":   string(transportClass),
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
			if _, isIdle, _ := classifyWireVideoFrame(fr.Payload); isIdle {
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
	emitDgramSummary = true
	dgramCodec = codec
	dgramPreset = preset
	dgramReadyMs = time.Since(dgramStartAt).Milliseconds()
	if err := pw.WriteJSON(ctx, V2VideoReadyMsg{
		Type:           "video_ready",
		StreamEpoch:    1,
		Codec:          codec,
		CodecMode:      v2wire.NormalizeCodecMode(codec),
		Preset:         preset,
		FPS:            presetCfg.FPS,
		BitrateKbps:    initBitrate,
		Backend:        "mesh/quic-datagram",
		TransportClass: string(transportClass),
		HostIP:         v2wire.ExtractIPFromAddr(peerAddr),
	}); err != nil {
		return true
	}
	var firstFrameProxied bool
	emitFirstFrameProxied := func(payload []byte) {
		if firstFrameProxied {
			return
		}
		isActive, _, _ := classifyWireVideoFrame(payload)
		if !isActive {
			return
		}
		firstFrameProxied = true
		_ = trace.emitStage(ctx, pw, V2ConnectStageFirstFrameProxied, connectStageOpts{
			Detail:   "first datagram video frame proxied",
			Route:    route,
			PeerAddr: peerAddr,
		})
		s.logDesktopConnectEvent("info", "desktop_first_frame_proxied", trace.traceID, map[string]string{
			"target":    target,
			"backend":   "mesh/quic-datagram",
			"route":     route,
			"peerRoute": peerRoute,
			"transport": string(transportClass),
			"peerAddr":  peerAddr,
			"elapsedMs": strconv.FormatInt(trace.elapsedMs(), 10),
		})
	}
	if _, werr := pw.WriteBinary(ctx, firstFrame.Payload); werr != nil {
		return true
	}
	recordDgramFrame(firstFrame.Payload)
	emitFirstFrameProxied(firstFrame.Payload)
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
					_ = pw.WriteJSON(ctx, V2VideoQoSMsg{Type: "video_qos", StreamEpoch: 1, Preset: qosResp.Preset, FPS: qcfg.FPS, BitrateKbps: kbps})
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
				_ = pw.WriteJSON(ctx, V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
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
					_ = pw.WriteJSON(ctx, V2VideoQoSMsg{Type: "video_qos", StreamEpoch: 1, Preset: updResp.Preset, FPS: ucfg.FPS, BitrateKbps: kbps})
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
			if _, werr := pw.WriteBinary(ctx, fr.Payload); werr != nil {
				return true
			}
			recordDgramFrame(fr.Payload)
			emitFirstFrameProxied(fr.Payload)
		}
	}
}
func (s *HTTPServer) tryServePeerDesktopV2ControlOverMesh(ctx context.Context, conn *websocket.Conn, target, canonicalTarget string, spec desktop.TargetSpec, clientID, traceID string) bool {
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
	wsEndpoint := "/api/peer/desktop/v2/control/ws"
	ctrlQ := url.Values{}
	if spec.VirtualSlot != "" {
		ctrlQ.Set("slot", spec.VirtualSlot)
	}
	if traceID != "" {
		ctrlQ.Set("trace_id", traceID)
	}
	if enc := ctrlQ.Encode(); enc != "" {
		wsEndpoint += "?" + enc
	}
	extraHeaders := make(http.Header)
	if id := strings.TrimSpace(clientID); id != "" {
		extraHeaders.Set("X-Pebble-Client-Id", id)
	}
	if traceID != "" {
		extraHeaders.Set(headerDesktopTraceID, traceID)
	}
	if len(extraHeaders) == 0 {
		extraHeaders = nil
	}
	peerCtrlConn, _, peerCtrlCleanup, peerCtrlErr := s.dialPeerWebSocket(mctx, spec.HostID, wsEndpoint, extraHeaders)
	var peerCtrlMu sync.RWMutex
	var peerWriteMu sync.Mutex
	var hidRouter *meshHIDRouter
	forwardToPeerCtrl := func(raw []byte) error {
		peerCtrlMu.RLock()
		pc := peerCtrlConn
		peerCtrlMu.RUnlock()
		if pc == nil {
			return errors.New("peer control ws unavailable")
		}
		peerWriteMu.Lock()
		defer peerWriteMu.Unlock()
		wctx, wcancel := context.WithTimeout(mctx, v2ControlWriteTimeout)
		defer wcancel()
		return pc.Write(wctx, websocket.MessageText, raw)
	}
	if peerCtrlErr == nil && peerCtrlConn != nil {
		peerCtrlConn.SetReadLimit(v2ControlReadLimit)
		defer peerCtrlCleanup()
		defer peerCtrlConn.CloseNow()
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
	hidRouter = newMeshHIDRouter(
		peerCtrlConn != nil,
		forwardToPeerCtrl,
		func(ictx context.Context, seq uint32, payload []byte) error {
			return mn.SendInputEvent(ictx, remotePeer, displaySlot, seq, payload)
		},
		func(from, to, reason string, heldButtons uint8) {
			fields := map[string]string{
				"target":      target,
				"peerId":      remotePeer.String(),
				"from":        from,
				"to":          to,
				"reason":      reason,
				"heldButtons": strconv.Itoa(int(heldButtons)),
			}
			putDesktopTraceID(fields, traceID)
			s.logDiag("warn", "desktop", "desktop_hid_fallback", fields)
		},
	)
	dispatcher := newInputDispatcher(mctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		cid := getClientID()
		if err := s.desktopCoord().AllowManualInput(coordTarget, cid); err != nil {
			return err
		}
		return hidRouter.SendDatagramEvent(ictx, cid, ev)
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
	defer hidRouter.ReleaseOnTeardown()
	if peerCtrlConn != nil {
		pc := peerCtrlConn
		go func() {
			for {
				typ, raw, rerr := pc.Read(mctx)
				if rerr != nil {
					if mctx.Err() == nil {
						peerCtrlMu.Lock()
						peerCtrlConn = nil
						peerCtrlMu.Unlock()
						hidRouter.OnPeerCtrlReadError(func() { dispatcher.EnqueueBlur(0) })
					}
					return
				}
				if werr := writeRawMsg(typ, raw); werr != nil {
					mcancel()
					return
				}
			}
		}()
	}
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
			_ = writeJSONMsg(V2PongMsg{Type: "pong", TS: time.Now().UnixMilli(), Seq: msg.Seq, ClientTS: msg.ClientTS})
		case "blur":
			hidRouter.ClearHeldButtons()
			dispatcher.EnqueueBlur(0)
			if hidRouter.PeerCtrlAvailable() {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					hidRouter.tripPeerCtrlDown("peer_ctrl_blur_write_error")
				}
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
			ev := v2EventToRemoteUnified(*msg.Event, metrics)
			handledByPeer, enqueued := hidRouter.RouteInput(data, ev, dispatcher.ClearPendingMove, func(u desktop.UnifiedInput) bool {
				return dispatcher.Enqueue(msg.ID, u)
			})
			if !handledByPeer && !enqueued {
				_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
			}
		case "release_all":
			hidRouter.ClearHeldButtons()
			dispatcher.EnqueueBlur(0)
			if hidRouter.PeerCtrlAvailable() {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					hidRouter.tripPeerCtrlDown("peer_ctrl_release_all_write_error")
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
			if hidRouter.PeerCtrlAvailable() {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					hidRouter.tripPeerCtrlDown("peer_ctrl_type_text_write_error")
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
			if hidRouter.PeerCtrlAvailable() {
				if ferr := forwardToPeerCtrl(data); ferr != nil {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeTargetOffline, Error: ferr.Error()})
				}
				continue
			}
			_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: protocol.ErrCodeCapabilityUnsupported, Error: strings.TrimSpace(msg.Type) + " requires desktop v2 on peer host"})
		case "clipboard_get":
			if hidRouter.PeerCtrlAvailable() {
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
			if hidRouter.PeerCtrlAvailable() {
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
			if desktopv2.IsFlatHIDMessageType(msg.Type) {
				if !peerState.AllowPeerControl {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodePeerControlDisabled, Error: V2ErrorMessage(ErrCodePeerControlDisabled)})
					continue
				}
				if err := s.desktopCoord().AllowManualInput(coordTarget, resolveClientID(msg.ClientID)); err != nil {
					code := cmp.Or(mapDesktopErrorCode(err), errCodeControlHeld)
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: code, Error: v2ErrorDetail(code, err)})
					continue
				}
				ev := v2EventToRemoteUnified(desktopv2.FlatControlMsgToInputEvent(msg.V2ControlClientMsg), metrics)
				handledByPeer, enqueued := hidRouter.RouteInput(data, ev, dispatcher.ClearPendingMove, func(u desktop.UnifiedInput) bool {
					return dispatcher.Enqueue(msg.ID, u)
				})
				if !handledByPeer && !enqueued {
					_ = writeJSONMsg(V2InputAckMsg{Type: "input_ack", ID: msg.ID, OK: false, Code: ErrCodeInputOverloaded, Error: V2ErrorMessage(ErrCodeInputOverloaded)})
				}
				continue
			}
			if hidRouter.PeerCtrlAvailable() {
				_ = forwardToPeerCtrl(data)
			}
		}
	}
}
