package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type MeshDesktopInputEnvelope struct {
	ClientID string                `json:"clientId,omitempty"`
	Event    *V2InputEvent         `json:"event,omitempty"`
	Unified  *desktop.UnifiedInput `json:"unified,omitempty"`
}
type DesktopMeshBridgeStats struct {
	ActiveVideoStreams int    `json:"activeVideoStreams"`
	VideoFramesSent    uint64 `json:"videoFramesSent"`
	VideoFramesRecv    uint64 `json:"videoFramesRecv"`
	PLIReceived        uint64 `json:"pliReceived"`
	InputEventsHandled uint64 `json:"inputEventsHandled"`
	InputEventsDenied  uint64 `json:"inputEventsDenied"`
}
type meshPeerSlotKey struct {
	peer        mesh.PeerID
	displaySlot uint16
}

const meshVideoSendTimeout, meshVideoPeerWatchInterval, meshVideoPeerDisconnectTicks, meshVideoInitialConnectGrace, maxConsecutiveMeshVideoSendErrors = 750 * time.Millisecond, 200 * time.Millisecond, 15, 5 * time.Second, 3

const meshVideoSubscriberBuffer = 8
const meshReceiverPLIMinInterval = 250 * time.Millisecond

type meshVideoSubscriber struct {
	ch      chan mesh.ReassembledFrame
	needKey atomic.Bool
}

type meshVideoStreamSession struct {
	key              meshPeerSlotKey
	slotName, preset string
	sessionID        string
	traceID          string
	cancel           context.CancelFunc
	release          func()
	ctrlMu           sync.Mutex
	ctrl             desktop.StreamControl
	subCancel        context.CancelFunc
	reconfigure      atomic.Bool
	qos              *desktop.QoSController
	lastActive       atomic.Int64
}

func (s *meshVideoStreamSession) setControl(ctrl desktop.StreamControl) {
	s.ctrlMu.Lock()
	s.ctrl = ctrl
	s.ctrlMu.Unlock()
}
func (s *meshVideoStreamSession) setSubCancel(fn context.CancelFunc) {
	s.ctrlMu.Lock()
	s.subCancel = fn
	s.ctrlMu.Unlock()
}
func (s *meshVideoStreamSession) triggerReconfigure() {
	s.reconfigure.Store(true)
	s.ctrlMu.Lock()
	fn := s.subCancel
	s.ctrlMu.Unlock()
	if fn != nil {
		fn()
	}
}
func (s *meshVideoStreamSession) forceKeyframe() bool {
	s.ctrlMu.Lock()
	ctrl := s.ctrl
	s.ctrlMu.Unlock()
	if ctrl == nil {
		return false
	}
	ctrl.ForceKeyframe()
	return true
}

type meshInputSession struct {
	dispatcher                 *inputDispatcher
	eng                        *desktop.Engine
	slotName, target, coordKey string
	clientMu                   sync.RWMutex
	clientID                   string
	metrics                    V2DisplayMetrics
}

func (s *meshInputSession) setClientID(id string) {
	s.clientMu.Lock()
	s.clientID = id
	s.clientMu.Unlock()
}
func (s *meshInputSession) currentClientID() string {
	s.clientMu.RLock()
	id := s.clientID
	s.clientMu.RUnlock()
	return id
}

type DesktopMeshBridge struct {
	srv                                                        *HTTPServer
	node                                                       *mesh.Node
	ctx                                                        context.Context
	cancel                                                     context.CancelFunc
	wg                                                         sync.WaitGroup
	mu                                                         sync.Mutex
	closed                                                     bool
	slotNames                                                  map[uint16]string
	videoStreams                                               map[meshPeerSlotKey]*meshVideoStreamSession
	videoReasm, inputReasm                                     map[mesh.PeerID]*mesh.DatagramReassembler
	inputSess                                                  map[meshPeerSlotKey]*meshInputSession
	videoSubs                                                  map[meshPeerSlotKey]map[uint64]*meshVideoSubscriber
	lastPLISent                                                map[meshPeerSlotKey]time.Time
	nowFn                                                      func() time.Time
	pliMinInterval                                             time.Duration
	nextSubID                                                  uint64
	nextSessionGen                                             atomic.Uint64
	onVideoFrame                                               func(peer mesh.PeerID, frame mesh.ReassembledFrame)
	activeStreamConns                                          atomic.Int64
	framesSent, framesRecv, pliRecv, inputHandled, inputDenied atomic.Uint64
}

func NewDesktopMeshBridge(srv *HTTPServer, node *mesh.Node) *DesktopMeshBridge {
	if srv == nil || node == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(srv.serverBaseContext())
	b := &DesktopMeshBridge{srv: srv, node: node, ctx: ctx, cancel: cancel, slotNames: make(map[uint16]string), videoStreams: make(map[meshPeerSlotKey]*meshVideoStreamSession), videoReasm: make(map[mesh.PeerID]*mesh.DatagramReassembler), inputReasm: make(map[mesh.PeerID]*mesh.DatagramReassembler), inputSess: make(map[meshPeerSlotKey]*meshInputSession), videoSubs: make(map[meshPeerSlotKey]map[uint64]*meshVideoSubscriber), lastPLISent: make(map[meshPeerSlotKey]time.Time)}
	node.HandleStream(mesh.StreamDesktopVideo, b.handleInboundVideoStream)
	node.HandleDatagram(mesh.DatagramVideoNALU, b.handleInboundVideoNALU)
	node.HandleDatagram(mesh.DatagramVideoFEC, b.handleInboundVideoNALU)
	node.HandleDatagram(mesh.DatagramInputEvent, b.handleInboundInputEvent)
	node.HandleDatagram(mesh.DatagramVideoPLI, b.handleInboundVideoPLI)
	return b
}
func (b *DesktopMeshBridge) SetOnVideoFrame(fn func(peer mesh.PeerID, frame mesh.ReassembledFrame)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.onVideoFrame = fn
	b.mu.Unlock()
}
func (b *DesktopMeshBridge) Done() <-chan struct{} {
	if b == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return b.ctx.Done()
}
func (b *DesktopMeshBridge) SubscribeVideoFrames(peer mesh.PeerID, displaySlot uint16) (<-chan mesh.ReassembledFrame, func()) {
	if b == nil || peer.IsZero() {
		ch := make(chan mesh.ReassembledFrame)
		close(ch)
		return ch, func() {}
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	sub := &meshVideoSubscriber{ch: make(chan mesh.ReassembledFrame, meshVideoSubscriberBuffer)}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(sub.ch)
		return sub.ch, func() {}
	}
	zzIf(b.videoSubs == nil, func() { b.videoSubs = make(map[meshPeerSlotKey]map[uint64]*meshVideoSubscriber) })
	b.nextSubID++
	subID := b.nextSubID
	zzIf(b.videoSubs[key] == nil, func() { b.videoSubs[key] = make(map[uint64]*meshVideoSubscriber) })
	b.videoSubs[key][subID] = sub
	b.mu.Unlock()
	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			b.mu.Lock()
			if m := b.videoSubs[key]; m != nil {
				delete(m, subID)
				zzIf(len(m) == 0, func() { delete(b.videoSubs, key) })
			}
			b.mu.Unlock()
		})
	}
}
func (b *DesktopMeshBridge) ResolveOrAssignDisplaySlot(slotName string) uint16 {
	name := strings.TrimSpace(slotName)
	if b == nil || name == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	zzIf(b.slotNames == nil, func() { b.slotNames = make(map[uint16]string) })
	for id, existing := range b.slotNames {
		if existing == name && id != 0 {
			return id
		}
	}
	for cand := uint16(1); cand != 0; cand++ {
		if _, used := b.slotNames[cand]; !used {
			b.slotNames[cand] = name
			return cand
		}
	}
	return 0
}
func (b *DesktopMeshBridge) RegisterDisplaySlot(displaySlot uint16, slotName string) {
	if b == nil || displaySlot == 0 {
		return
	}
	b.mu.Lock()
	if strings.TrimSpace(slotName) == "" {
		delete(b.slotNames, displaySlot)
	} else {
		b.slotNames[displaySlot] = strings.TrimSpace(slotName)
	}
	b.mu.Unlock()
}
func (b *DesktopMeshBridge) resolveSlotName(displaySlot uint16) (string, bool) {
	if displaySlot == 0 {
		return "", true
	}
	b.mu.Lock()
	name, ok := b.slotNames[displaySlot]
	b.mu.Unlock()
	if !ok || strings.TrimSpace(name) == "" {
		return "", false
	}
	return name, true
}
func (b *DesktopMeshBridge) targetForSlot(slot string) (target, canonical, coordTarget string) {
	target = "local"
	zzIf(strings.TrimSpace(slot) != "", func() { target = "virtual:" + strings.TrimSpace(slot) })
	canonical = desktop.CanonicalTarget(target, b.srv.selfHostID())
	coordTarget = b.srv.normalizeCoordTarget(target)
	return target, canonical, coordTarget
}
func (b *DesktopMeshBridge) Stats() DesktopMeshBridgeStats {
	if b == nil {
		return DesktopMeshBridgeStats{}
	}
	b.mu.Lock()
	active := len(b.videoStreams)
	b.mu.Unlock()
	if sc := int(b.activeStreamConns.Load()); sc > 0 {
		active += sc
	}
	return DesktopMeshBridgeStats{ActiveVideoStreams: active, VideoFramesSent: b.framesSent.Load(), VideoFramesRecv: b.framesRecv.Load(), PLIReceived: b.pliRecv.Load(), InputEventsHandled: b.inputHandled.Load(), InputEventsDenied: b.inputDenied.Load()}
}
func (b *DesktopMeshBridge) isPeerTrusted(peer mesh.PeerID) bool {
	if b == nil || b.srv == nil || peer.IsZero() {
		return false
	}
	return b.srv.isMeshPeerTrusted(peer)
}
func (b *DesktopMeshBridge) isPeerConnected(peer mesh.PeerID) bool {
	if b == nil || b.node == nil || peer.IsZero() {
		return false
	}
	for _, p := range b.node.ConnectedPeers() {
		if p == peer {
			return true
		}
	}
	return false
}

type MeshVideoStreamOptions struct {
	MaxW, MaxH     int
	TransportClass desktop.TransportClass
	SessionID      string
	TraceID        string
}

func (b *DesktopMeshBridge) StartVideoStream(peer mesh.PeerID, displaySlot uint16, rawCodec, rawPreset string, opts ...MeshVideoStreamOptions) error {
	var opt MeshVideoStreamOptions
	zzIf(len(opts) > 0, func() { opt = opts[0] })
	return b.startVideoStreamWithSession(peer, displaySlot, rawCodec, rawPreset, opt.MaxW, opt.MaxH, opt.TransportClass, strings.TrimSpace(opt.SessionID), strings.TrimSpace(opt.TraceID))
}
func (b *DesktopMeshBridge) StartVideoStreamWithOptions(peer mesh.PeerID, displaySlot uint16, rawCodec, rawPreset string, maxW, maxH int, transportClass desktop.TransportClass) error {
	return b.startVideoStreamWithSession(peer, displaySlot, rawCodec, rawPreset, maxW, maxH, transportClass, "", "")
}
func (b *DesktopMeshBridge) startVideoStreamWithSession(peer mesh.PeerID, displaySlot uint16, rawCodec, rawPreset string, maxW, maxH int, transportClass desktop.TransportClass, sessionID, traceID string) error {
	if b == nil || b.node == nil || b.srv == nil {
		return errors.New("desktop mesh bridge unavailable")
	}
	if peer.IsZero() {
		return mesh.ErrInvalidPeerID
	}
	if !b.srv.peerDesktopViewAllowed() {
		return errors.New(ErrCodePeerViewDisabled)
	}
	slot, ok := b.resolveSlotName(displaySlot)
	if !ok {
		return errors.New(ErrCodeUnsupportedSlot)
	}
	_, canonical, _ := b.targetForSlot(slot)
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	transportClass = cmp.Or(transportClass, desktop.TransportWAN)
	cleanReqPreset := strings.ToLower(strings.TrimSpace(rawPreset))
	zzIf(cleanReqPreset == "balanced", func() { cleanReqPreset = "" })
	qos := desktop.NewQoSController(desktop.QoSOptions{RequestedPreset: cleanReqPreset, Transport: transportClass, MaxViewportDim: max(maxW, maxH)})
	preset := qos.CurrentPreset()
	var restartOld *meshVideoStreamSession
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return mesh.ErrNodeClosed
	}
	if existing, ok := b.videoStreams[key]; ok {
		if existing.preset == preset {
			if sessionID != "" {
				existing.sessionID = sessionID
			}
			b.mu.Unlock()
			existing.lastActive.Store(time.Now().UnixNano())
			if existing.qos != nil {
				if action := existing.qos.SetProfile(cleanReqPreset, max(maxW, maxH)); action.BitrateChanged {
					existing.ctrlMu.Lock()
					ctrl := existing.ctrl
					existing.ctrlMu.Unlock()
					zzIf(ctrl != nil, func() { ctrl.SetBitrate(action.NewBitrateKbps) })
				}
			}
			existing.forceKeyframe()
			return nil
		}
		delete(b.videoStreams, key)
		restartOld = existing
	}
	b.mu.Unlock()
	zzIf(restartOld != nil, func() { restartOld.cancel() })
	eng, err := b.srv.localDeskPool().ForSlot(slot)
	if err != nil {
		return err
	}
	releaseViewer, ok := b.srv.acquireDesktopV2Viewer(canonical)
	if !ok {
		return errors.New(ErrCodeTooManyViewers)
	}
	reqCodec := b.srv.resolveRequestedV2VideoCodec(rawCodec)
	zzIf(reqCodec == "jpeg", func() { reqCodec = "h264" })
	sctx, scancel := context.WithCancel(b.ctx)
	sess := &meshVideoStreamSession{key: key, slotName: slot, preset: preset, sessionID: sessionID, traceID: traceID, cancel: scancel, release: releaseViewer, qos: qos}
	sess.lastActive.Store(time.Now().UnixNano())
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		scancel()
		releaseViewer()
		return mesh.ErrNodeClosed
	}
	if existing, exists := b.videoStreams[key]; exists {
		if sessionID != "" {
			existing.sessionID = sessionID
		}
		b.mu.Unlock()
		scancel()
		releaseViewer()
		existing.forceKeyframe()
		return nil
	}
	b.videoStreams[key] = sess
	b.wg.Add(1)
	b.mu.Unlock()
	b.srv.logDesktopConnectEvent("info", "desktop_mesh_dgram_start", traceID, map[string]string{
		"role":        "host",
		"peerId":      peer.String(),
		"sessionId":   sessionID,
		"displaySlot": strconv.Itoa(int(displaySlot)),
		"slot":        slot,
		"codec":       reqCodec,
		"preset":      preset,
		"transport":   string(transportClass),
	})
	go func() {
		defer b.wg.Done()
		defer func() {
			scancel()
			b.mu.Lock()
			if cur, exists := b.videoStreams[key]; exists && cur == sess {
				delete(b.videoStreams, key)
			}
			b.mu.Unlock()
			releaseViewer()
		}()
		watchDone, watchStopped, startedAt, wasConnected := make(chan struct{}), make(chan struct{}), time.Now(), b.isPeerConnected(peer)
		go func() {
			defer close(watchStopped)
			ticker := time.NewTicker(meshVideoPeerWatchInterval)
			defer ticker.Stop()
			missed := 0
			for {
				select {
				case <-watchDone:
					return
				case <-sctx.Done():
					return
				case <-ticker.C:
					if b.isPeerConnected(peer) {
						wasConnected, missed = true, 0
						continue
					}
					if wasConnected {
						missed++
						if missed >= meshVideoPeerDisconnectTicks {
							scancel()
							return
						}
					} else if time.Since(startedAt) >= meshVideoInitialConnectGrace {
						scancel()
						return
					}
				}
			}
		}()
		defer func() {
			close(watchDone)
			<-watchStopped
		}()
		var metaMu sync.Mutex
		var lastMeta desktop.H264Meta
		var frameSeq atomic.Uint32
		var consecutiveErrors int
		subscribeV2 := func(subCtx context.Context, subPreset string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onPacket func(desktop.VideoPacketV2) error) error {
			if hooks := b.srv.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
				return hooks.streamHub.SubscribeV2(subCtx, subPreset, reqCodec, onMeta, onReady, onPacket)
			}
			return eng.SubscribeVideoStreamV2(subCtx, subPreset, reqCodec, onMeta, onReady, onPacket)
		}
		for sctx.Err() == nil {
			curPreset := qos.CurrentPreset()
			subCtx, subCancel := context.WithCancel(sctx)
			sess.reconfigure.Store(false)
			sess.setSubCancel(subCancel)
			var reconfigure bool
			subErr := subscribeV2(subCtx, curPreset, func(meta desktop.H264Meta) error {
				qos.SetSourceMaxDim(max(meta.Width, meta.Height))
				metaMu.Lock()
				lastMeta = meta
				metaMu.Unlock()
				return nil
			},
				func(ctrl desktop.StreamControl) {
					sess.setControl(ctrl)
					if ctrl != nil {
						if kbps := qos.CurrentBitrateKbps(); kbps > 0 {
							ctrl.SetBitrate(kbps)
						}
					}
				},
				func(pkt desktop.VideoPacketV2) error {
					if subCtx.Err() != nil {
						return subCtx.Err()
					}
					metaMu.Lock()
					meta := lastMeta
					metaMu.Unlock()
					ep := pkt.Epoch
					zzIf(ep == 0, func() { ep = 1 })
					wireBytes, encErr := encodeVideoPacketV2ToWire(pkt, ep, meta)
					if encErr != nil {
						return encErr
					}
					fid, isKey, t0 := frameSeq.Add(1), pkt.Kind == desktop.PacketCodecConfig || pkt.Flags&desktop.FlagIDR != 0, time.Now()
					sendCtx, sendCancel := context.WithTimeout(subCtx, meshVideoSendTimeout)
					sendErr := b.node.SendVideoNALU(sendCtx, peer, displaySlot, fid, isKey, wireBytes)
					sendCancel()
					sendDur := time.Since(t0)
					if sendErr != nil {
						if subCtx.Err() != nil || errors.Is(sendErr, mesh.ErrPeerRevoked) || errors.Is(sendErr, mesh.ErrNodeClosed) || errors.Is(sendErr, mesh.ErrUnknownPeer) || !b.isPeerConnected(peer) {
							return sendErr
						}
						consecutiveErrors++
						if consecutiveErrors >= maxConsecutiveMeshVideoSendErrors {
							return sendErr
						}
						return nil
					}
					consecutiveErrors = 0
					sess.lastActive.Store(time.Now().UnixNano())
					b.framesSent.Add(1)
					if pkt.Kind == desktop.PacketVideoFrame {
						var action desktop.QoSAction
						if pkt.Flags&desktop.FlagDiscontinuity != 0 {
							action = qos.OnCongestionSignal()
						} else {
							action = qos.OnFrameWriteEx(sendDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes), pkt.Flags&desktop.FlagIdleHeartbeat != 0)
						}
						if action.PresetChanged {
							reconfigure = true
							subCancel()
							return nil
						}
						if action.BitrateChanged {
							sess.ctrlMu.Lock()
							ctrl := sess.ctrl
							sess.ctrlMu.Unlock()
							zzIf(ctrl != nil, func() { ctrl.SetBitrate(action.NewBitrateKbps) })
						}
					}
					return nil
				},
			)
			sess.setSubCancel(nil)
			subCancel()
			if !reconfigure && !sess.reconfigure.Load() {
				if subErr != nil && sctx.Err() == nil {
					b.srv.logDesktopConnectEvent("error", "desktop_mesh_dgram_sub_err", sess.traceID, map[string]string{
						"sessionId":   sess.sessionID,
						"peerId":      peer.String(),
						"displaySlot": strconv.Itoa(int(displaySlot)),
						"slot":        slot,
						"preset":      curPreset,
						"err":         subErr.Error(),
					})
					scancel()
				}
				break
			}
		}
	}()
	return nil
}
func (b *DesktopMeshBridge) StopVideoStream(peer mesh.PeerID, displaySlot uint16) {
	b.StopVideoStreamSession(peer, displaySlot, "")
}
func (b *DesktopMeshBridge) StopVideoStreamSession(peer mesh.PeerID, displaySlot uint16, sessionID string) {
	if b == nil {
		return
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	b.mu.Lock()
	sess := b.videoStreams[key]
	if sess != nil {
		if sessionID != "" && sess.sessionID != "" && sess.sessionID != sessionID {
			b.mu.Unlock()
			return
		}
		delete(b.videoStreams, key)
	}
	b.mu.Unlock()
	zzIf(sess != nil, func() { sess.cancel() })
}
func (b *DesktopMeshBridge) ApplyVideoQoSFeedback(peer mesh.PeerID, displaySlot uint16, sessionID string, fb desktop.QoSFeedback) (preset string, bitrateKbps int, changed bool, ok bool) {
	if b == nil || peer.IsZero() {
		return "", 0, false, false
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return "", 0, false, false
	}
	sess := b.videoStreams[key]
	if sess == nil || sess.qos == nil || (sessionID != "" && sess.sessionID != "" && sess.sessionID != sessionID) {
		b.mu.Unlock()
		return "", 0, false, false
	}
	b.mu.Unlock()
	sess.lastActive.Store(time.Now().UnixNano())
	action := sess.qos.OnClientFeedback(fb)
	if action.PresetChanged {
		curPreset := sess.qos.CurrentPreset()
		b.mu.Lock()
		if cur, exists := b.videoStreams[key]; exists && cur == sess {
			sess.preset = curPreset
		}
		b.mu.Unlock()
		sess.triggerReconfigure()
		return curPreset, sess.qos.CurrentBitrateKbps(), true, true
	}
	if action.BitrateChanged {
		sess.ctrlMu.Lock()
		ctrl := sess.ctrl
		sess.ctrlMu.Unlock()
		zzIf(ctrl != nil, func() { ctrl.SetBitrate(action.NewBitrateKbps) })
		return sess.qos.CurrentPreset(), action.NewBitrateKbps, true, true
	}
	return sess.qos.CurrentPreset(), sess.qos.CurrentBitrateKbps(), false, true
}
func (b *DesktopMeshBridge) VideoReassemblerStats(peer mesh.PeerID) (mesh.ReassemblerStats, bool) {
	if b == nil || peer.IsZero() {
		return mesh.ReassemblerStats{}, false
	}
	b.mu.Lock()
	reasm := b.videoReasm[peer]
	b.mu.Unlock()
	if reasm == nil {
		return mesh.ReassemblerStats{}, false
	}
	return reasm.Stats(), true
}
func (b *DesktopMeshBridge) shouldSendPLI(peer mesh.PeerID, displaySlot uint16) bool {
	if b == nil || peer.IsZero() {
		return false
	}
	nowFn := b.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	minInterval := b.pliMinInterval
	if minInterval <= 0 {
		minInterval = meshReceiverPLIMinInterval
	}
	now := nowFn()
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	if b.lastPLISent == nil {
		b.lastPLISent = make(map[meshPeerSlotKey]time.Time)
	}
	if last, ok := b.lastPLISent[key]; ok && now.Sub(last) < minInterval {
		return false
	}
	b.lastPLISent[key] = now
	return true
}
func (b *DesktopMeshBridge) sendThrottledVideoPLI(peer mesh.PeerID, displaySlot uint16, lostFrameID uint32) bool {
	if b == nil || b.node == nil || b.ctx.Err() != nil {
		return false
	}
	if !b.shouldSendPLI(peer, displaySlot) {
		return false
	}
	go func() {
		pctx, pcancel := context.WithTimeout(b.ctx, time.Second)
		_ = b.node.SendVideoPLI(pctx, peer, displaySlot, lostFrameID)
		pcancel()
	}()
	return true
}
func (b *DesktopMeshBridge) handleInboundVideoPLI(peer mesh.PeerID, hdr mesh.DatagramHeader, _ []byte) {
	if b == nil || peer.IsZero() {
		return
	}
	if !b.isPeerTrusted(peer) {
		return
	}
	b.pliRecv.Add(1)
	if _, ok := b.resolveSlotName(hdr.DisplaySlot); !ok {
		return
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: hdr.DisplaySlot}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	sess := b.videoStreams[key]
	b.mu.Unlock()
	if sess != nil {
		sess.lastActive.Store(time.Now().UnixNano())
		sess.forceKeyframe()
		return
	}
	if !b.srv.peerDesktopViewAllowed() {
		return
	}
	_ = b.StartVideoStream(peer, hdr.DisplaySlot, "", "")
}
func (b *DesktopMeshBridge) handleInboundVideoNALU(peer mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
	if b == nil || peer.IsZero() {
		return
	}
	if !b.isPeerTrusted(peer) {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	reasm := b.videoReasm[peer]
	if reasm == nil {
		p := peer
		reasm = mesh.NewDatagramReassembler(mesh.ReassemblerConfig{
			OnPLI: func(displaySlot uint16, lostFrameID uint32, _ string) {
				b.sendThrottledVideoPLI(p, displaySlot, lostFrameID)
			},
		})
		b.videoReasm[peer] = reasm
	}
	cb := b.onVideoFrame
	b.mu.Unlock()
	frame, err := reasm.PushDecoded(hdr, payload)
	if err != nil || frame == nil {
		return
	}
	b.framesRecv.Add(1)
	zzIf(cb != nil, func() { cb(peer, *frame) })
	key := meshPeerSlotKey{peer: peer, displaySlot: frame.DisplaySlot}
	var subs []*meshVideoSubscriber
	b.mu.Lock()
	if !b.closed && b.videoSubs != nil {
		if m := b.videoSubs[key]; len(m) > 0 {
			subs = make([]*meshVideoSubscriber, 0, len(m))
			for _, sub := range m {
				subs = append(subs, sub)
			}
		}
	}
	b.mu.Unlock()
	if len(subs) > 0 {
		isKey := frame.Keyframe
		if !isKey {
			if v2hdr, perr := DecodeV2FrameHeader(frame.Payload); perr == nil {
				if v2hdr.MsgType == V2MsgCodecConfig || v2hdr.MsgType == V2MsgStillJPEG || (v2hdr.MsgType == V2MsgVideoFrame && v2hdr.Flags&V2FlagKey != 0) {
					isKey = true
				}
			}
		}
		dropped := false
		for _, sub := range subs {
			if sub.needKey.Load() && !isKey {
				continue
			}
			select {
			case sub.ch <- *frame:
				if isKey {
					sub.needKey.Store(false)
				}
			default:
				if isKey {
					// Drain stale buffered frames so the keyframe/config always gets delivered.
					for {
						select {
						case <-sub.ch:
						default:
							goto tryKey
						}
					}
				tryKey:
					select {
					case sub.ch <- *frame:
						sub.needKey.Store(false)
					default:
						dropped = true
					}
				} else {
					sub.needKey.Store(true)
					for {
						select {
						case <-sub.ch:
						default:
							goto doneDrain
						}
					}
				doneDrain:
					dropped = true
				}
			}
		}
		if dropped {
			b.sendThrottledVideoPLI(peer, frame.DisplaySlot, frame.FrameID)
		}
	}
}
func (b *DesktopMeshBridge) getOrCreateInputSession(peer mesh.PeerID, displaySlot uint16, clientID string) (*meshInputSession, error) {
	slot, ok := b.resolveSlotName(displaySlot)
	if !ok {
		return nil, errors.New(ErrCodeUnsupportedSlot)
	}
	effClient := strings.TrimSpace(clientID)
	zzIf(effClient == "", func() { effClient = "mesh:" + peer.ShortString() })
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, mesh.ErrNodeClosed
	}
	if sess, ok := b.inputSess[key]; ok {
		b.mu.Unlock()
		sess.setClientID(effClient)
		return sess, nil
	}
	b.mu.Unlock()
	target, _, coordTarget := b.targetForSlot(slot)
	eng, err := b.srv.localDeskPool().ForSlot(slot)
	if err != nil {
		return nil, err
	}
	mctx, mcancel := context.WithTimeout(b.ctx, 2*time.Second)
	metrics := b.srv.localDisplayMetricsV2(mctx, eng, slot)
	mcancel()
	sess := &meshInputSession{eng: eng, slotName: slot, target: target, coordKey: coordTarget, clientID: effClient, metrics: metrics}
	disp := newInputDispatcher(b.ctx, func(ictx context.Context, ev desktop.UnifiedInput) error {
		if !b.srv.peerDesktopControlAllowed() {
			return errors.New(ErrCodePeerControlDisabled)
		}
		if err := b.srv.desktopCoord().AllowManualInput(coordTarget, sess.currentClientID()); err != nil {
			return err
		}
		return b.srv.localSendInputV2(ictx, eng, slot, ev)
	},
		nil,
	)
	sess.dispatcher = disp
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		disp.Close()
		return nil, mesh.ErrNodeClosed
	}
	if existing, exists := b.inputSess[key]; exists {
		b.mu.Unlock()
		disp.Close()
		existing.setClientID(effClient)
		return existing, nil
	}
	b.inputSess[key] = sess
	b.mu.Unlock()
	return sess, nil
}
func (b *DesktopMeshBridge) handleInboundInputEvent(peer mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
	if b == nil || peer.IsZero() {
		return
	}
	if !b.isPeerTrusted(peer) {
		b.inputDenied.Add(1)
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	reasm := b.inputReasm[peer]
	if reasm == nil {
		reasm = mesh.NewDatagramReassembler(mesh.ReassemblerConfig{})
		b.inputReasm[peer] = reasm
	}
	b.mu.Unlock()
	frame, err := reasm.PushDecoded(hdr, payload)
	if err != nil || frame == nil || len(frame.Payload) == 0 {
		return
	}
	if !b.srv.peerDesktopControlAllowed() {
		b.inputDenied.Add(1)
		return
	}
	var env MeshDesktopInputEnvelope
	if err := json.Unmarshal(frame.Payload, &env); err != nil {
		return
	}
	if env.Event == nil && env.Unified == nil {
		var direct V2InputEvent
		zzIf(json.Unmarshal(frame.Payload, &direct) == nil && strings.TrimSpace(direct.Kind) != "", func() { env.Event = &direct })
	}
	if env.Event == nil && env.Unified == nil {
		return
	}
	clientID := strings.TrimSpace(env.ClientID)
	zzIf(clientID == "", func() { clientID = "mesh:" + peer.ShortString() })
	slot, ok := b.resolveSlotName(hdr.DisplaySlot)
	if !ok {
		b.inputDenied.Add(1)
		return
	}
	_, _, coordTarget := b.targetForSlot(slot)
	if err := b.srv.desktopCoord().AllowManualInput(coordTarget, clientID); err != nil {
		b.inputDenied.Add(1)
		return
	}
	sess, err := b.getOrCreateInputSession(peer, hdr.DisplaySlot, clientID)
	if err != nil {
		b.inputDenied.Add(1)
		return
	}
	var ev desktop.UnifiedInput
	if env.Unified != nil {
		ev = *env.Unified
	} else {
		ev = v2EventToUnified(*env.Event, sess.metrics)
	}
	if sess.dispatcher.Enqueue(uint64(hdr.FrameID), ev) {
		b.inputHandled.Add(1)
	} else {
		b.inputDenied.Add(1)
	}
}
func (b *DesktopMeshBridge) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	streams := make([]*meshVideoStreamSession, 0, len(b.videoStreams))
	for _, st := range b.videoStreams {
		streams = append(streams, st)
	}
	b.videoStreams = make(map[meshPeerSlotKey]*meshVideoStreamSession)
	inputs := make([]*meshInputSession, 0, len(b.inputSess))
	for _, in := range b.inputSess {
		inputs = append(inputs, in)
	}
	b.inputSess, b.videoSubs, b.videoReasm, b.inputReasm, b.lastPLISent = make(map[meshPeerSlotKey]*meshInputSession), make(map[meshPeerSlotKey]map[uint64]*meshVideoSubscriber), make(map[mesh.PeerID]*mesh.DatagramReassembler), make(map[mesh.PeerID]*mesh.DatagramReassembler), make(map[meshPeerSlotKey]time.Time)
	b.mu.Unlock()
	if b.node != nil {
		b.node.HandleStream(mesh.StreamDesktopVideo, nil)
		b.node.HandleDatagram(mesh.DatagramVideoNALU, nil)
		b.node.HandleDatagram(mesh.DatagramVideoFEC, nil)
		b.node.HandleDatagram(mesh.DatagramInputEvent, nil)
		b.node.HandleDatagram(mesh.DatagramVideoPLI, nil)
	}
	b.cancel()
	for _, st := range streams {
		st.cancel()
	}
	b.wg.Wait()
	for _, in := range inputs {
		in.dispatcher.Close()
	}
}
func (s *HTTPServer) attachDesktopMeshBridge(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	s.meshBridgeMu.Lock()
	if s.meshBridgeClosed {
		s.meshBridgeMu.Unlock()
		return
	}
	if s.meshBridge != nil && s.meshBridge.node == mn {
		s.meshBridgeMu.Unlock()
		return
	}
	prev, next := s.meshBridge, NewDesktopMeshBridge(s, mn)
	s.meshBridge = next
	s.meshBridgeMu.Unlock()
	zzIf(prev != nil, func() { prev.Close() })
}
func (s *HTTPServer) DesktopMeshBridge() *DesktopMeshBridge {
	if s == nil {
		return nil
	}
	s.meshBridgeMu.Lock()
	defer s.meshBridgeMu.Unlock()
	return s.meshBridge
}
func (s *HTTPServer) closeDesktopMeshBridge() {
	if s == nil {
		return
	}
	s.meshBridgeMu.Lock()
	s.meshBridgeClosed = true
	b := s.meshBridge
	s.meshBridge = nil
	s.meshBridgeMu.Unlock()
	zzIf(b != nil, func() { b.Close() })
}
func (s *HTTPServer) meshStatus() hub.MeshStatus {
	if s == nil || s.hub == nil {
		return hub.MeshStatus{ListenAddrs: []string{}, ConnectedPeers: []string{}}
	}
	return s.hub.MeshStatus()
}
func (s *HTTPServer) handleMeshStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.meshStatus())
}
