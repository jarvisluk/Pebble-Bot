package channel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
)

// MeshDesktopInputEnvelope is the JSON payload carried inside mesh.DatagramInputEvent
// datagrams for low-latency QUIC desktop control. Callers may either wrap a V2InputEvent
// in this envelope or send a raw V2InputEvent JSON object directly.
type MeshDesktopInputEnvelope struct {
	ClientID string                `json:"clientId,omitempty"`
	Event    *V2InputEvent         `json:"event,omitempty"`
	Unified  *desktop.UnifiedInput `json:"unified,omitempty"`
}

// DesktopMeshBridgeStats exposes lightweight runtime counters for the Desktop QUIC Datagram bridge.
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

const (
	meshVideoSendTimeout              = 750 * time.Millisecond
	meshVideoPeerWatchInterval        = 200 * time.Millisecond
	meshVideoPeerDisconnectTicks      = 2
	meshVideoInitialConnectGrace      = 5 * time.Second
	maxConsecutiveMeshVideoSendErrors = 3
)

type meshVideoStreamSession struct {
	key        meshPeerSlotKey
	slotName   string
	preset     string
	cancel     context.CancelFunc
	release    func()
	ctrlMu     sync.Mutex
	ctrl       desktop.StreamControl
	qos        *desktop.QoSController
	lastActive atomic.Int64
}

func (s *meshVideoStreamSession) setControl(ctrl desktop.StreamControl) {
	s.ctrlMu.Lock()
	s.ctrl = ctrl
	s.ctrlMu.Unlock()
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
	dispatcher *inputDispatcher
	eng        *desktop.Engine
	slotName   string
	target     string
	coordKey   string
	clientMu   sync.RWMutex
	clientID   string
	metrics    V2DisplayMetrics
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

// DesktopMeshBridge connects a live QUIC mesh.Node's unreliable datagrams
// (DatagramVideoNALU, DatagramInputEvent, DatagramVideoPLI) directly to
// HTTPServer's Desktop v2 capture/control pipeline without touching existing WS routes.
type DesktopMeshBridge struct {
	srv  *HTTPServer
	node *mesh.Node

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu           sync.Mutex
	closed       bool
	slotNames    map[uint16]string
	videoStreams map[meshPeerSlotKey]*meshVideoStreamSession
	videoReasm   map[mesh.PeerID]*mesh.DatagramReassembler
	inputReasm   map[mesh.PeerID]*mesh.DatagramReassembler
	inputSess    map[meshPeerSlotKey]*meshInputSession
	videoSubs    map[meshPeerSlotKey]map[uint64]chan mesh.ReassembledFrame
	nextSubID    uint64
	onVideoFrame func(peer mesh.PeerID, frame mesh.ReassembledFrame)

	framesSent   atomic.Uint64
	framesRecv   atomic.Uint64
	pliRecv      atomic.Uint64
	inputHandled atomic.Uint64
	inputDenied  atomic.Uint64
}

// NewDesktopMeshBridge mounts QUIC Datagram desktop video/input/PLI handlers on node.
func NewDesktopMeshBridge(srv *HTTPServer, node *mesh.Node) *DesktopMeshBridge {
	if srv == nil || node == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(srv.serverBaseContext())
	b := &DesktopMeshBridge{
		srv:          srv,
		node:         node,
		ctx:          ctx,
		cancel:       cancel,
		slotNames:    make(map[uint16]string),
		videoStreams: make(map[meshPeerSlotKey]*meshVideoStreamSession),
		videoReasm:   make(map[mesh.PeerID]*mesh.DatagramReassembler),
		inputReasm:   make(map[mesh.PeerID]*mesh.DatagramReassembler),
		inputSess:    make(map[meshPeerSlotKey]*meshInputSession),
		videoSubs:    make(map[meshPeerSlotKey]map[uint64]chan mesh.ReassembledFrame),
	}
	node.HandleDatagram(mesh.DatagramVideoNALU, b.handleInboundVideoNALU)
	node.HandleDatagram(mesh.DatagramInputEvent, b.handleInboundInputEvent)
	node.HandleDatagram(mesh.DatagramVideoPLI, b.handleInboundVideoPLI)
	return b
}

// SetOnVideoFrame registers an optional callback invoked when a complete
// DatagramVideoNALU frame is reassembled from a remote mesh peer.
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
	ch := make(chan mesh.ReassembledFrame, 64)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	if b.videoSubs == nil {
		b.videoSubs = make(map[meshPeerSlotKey]map[uint64]chan mesh.ReassembledFrame)
	}
	b.nextSubID++
	subID := b.nextSubID
	if b.videoSubs[key] == nil {
		b.videoSubs[key] = make(map[uint64]chan mesh.ReassembledFrame)
	}
	b.videoSubs[key][subID] = ch
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			if m := b.videoSubs[key]; m != nil {
				delete(m, subID)
				if len(m) == 0 {
					delete(b.videoSubs, key)
				}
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
	if b.slotNames == nil {
		b.slotNames = make(map[uint16]string)
	}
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
	if strings.TrimSpace(slot) != "" {
		target = "virtual:" + strings.TrimSpace(slot)
	}
	canonical = desktop.CanonicalTarget(target, b.srv.selfHostID())
	coordTarget = b.srv.normalizeCoordTarget(target)
	return target, canonical, coordTarget
}

// Stats returns live bridge counters.
func (b *DesktopMeshBridge) Stats() DesktopMeshBridgeStats {
	if b == nil {
		return DesktopMeshBridgeStats{}
	}
	b.mu.Lock()
	active := len(b.videoStreams)
	b.mu.Unlock()
	return DesktopMeshBridgeStats{
		ActiveVideoStreams: active,
		VideoFramesSent:    b.framesSent.Load(),
		VideoFramesRecv:    b.framesRecv.Load(),
		PLIReceived:        b.pliRecv.Load(),
		InputEventsHandled: b.inputHandled.Load(),
		InputEventsDenied:  b.inputDenied.Load(),
	}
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

// StartVideoStream subscribes to Desktop v2 video capture for displaySlot and
// streams encoded H.264/HEVC frames directly to peer over QUIC DatagramVideoNALU.
type MeshVideoStreamOptions struct {
	MaxW           int
	MaxH           int
	TransportClass desktop.TransportClass
}

func (b *DesktopMeshBridge) StartVideoStream(peer mesh.PeerID, displaySlot uint16, rawCodec, rawPreset string, opts ...MeshVideoStreamOptions) error {
	var opt MeshVideoStreamOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	return b.StartVideoStreamWithOptions(peer, displaySlot, rawCodec, rawPreset, opt.MaxW, opt.MaxH, opt.TransportClass)
}

func (b *DesktopMeshBridge) StartVideoStreamWithOptions(
	peer mesh.PeerID,
	displaySlot uint16,
	rawCodec, rawPreset string,
	maxW, maxH int,
	transportClass desktop.TransportClass,
) error {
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

	if transportClass == "" {
		transportClass = desktop.TransportWAN
	}
	cleanReqPreset := strings.ToLower(strings.TrimSpace(rawPreset))
	if cleanReqPreset == "balanced" {
		cleanReqPreset = ""
	}
	qos := desktop.NewQoSController(desktop.QoSOptions{
		RequestedPreset: cleanReqPreset,
		Transport:       transportClass,
		MaxViewportDim:  max(maxW, maxH),
	})
	preset := qos.CurrentPreset()

	var restartOld *meshVideoStreamSession
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return mesh.ErrNodeClosed
	}
	if existing, ok := b.videoStreams[key]; ok {
		if existing.preset == preset {
			b.mu.Unlock()
			existing.lastActive.Store(time.Now().UnixNano())
			if existing.qos != nil {
				action := existing.qos.SetProfile(cleanReqPreset, max(maxW, maxH))
				if action.BitrateChanged {
					existing.ctrlMu.Lock()
					ctrl := existing.ctrl
					existing.ctrlMu.Unlock()
					if ctrl != nil {
						ctrl.SetBitrate(action.NewBitrateKbps)
					}
				}
			}
			existing.forceKeyframe()
			return nil
		}
		delete(b.videoStreams, key)
		restartOld = existing
	}
	b.mu.Unlock()
	if restartOld != nil {
		restartOld.cancel()
	}

	eng, err := b.srv.localDeskPool().ForSlot(slot)
	if err != nil {
		return err
	}

	releaseViewer, ok := b.srv.acquireDesktopV2Viewer(canonical)
	if !ok {
		return errors.New(ErrCodeTooManyViewers)
	}

	reqCodec := b.srv.resolveRequestedV2VideoCodec(rawCodec)
	if reqCodec == "jpeg" {
		reqCodec = "h264"
	}

	sctx, scancel := context.WithCancel(b.ctx)
	sess := &meshVideoStreamSession{
		key:      key,
		slotName: slot,
		preset:   preset,
		cancel:   scancel,
		release:  releaseViewer,
		qos:      qos,
	}
	sess.lastActive.Store(time.Now().UnixNano())

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		scancel()
		releaseViewer()
		return mesh.ErrNodeClosed
	}
	if existing, exists := b.videoStreams[key]; exists {
		b.mu.Unlock()
		scancel()
		releaseViewer()
		existing.forceKeyframe()
		return nil
	}
	b.videoStreams[key] = sess
	b.wg.Add(1)
	b.mu.Unlock()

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

		watchDone := make(chan struct{})
		watchStopped := make(chan struct{})
		startedAt := time.Now()
		wasConnected := b.isPeerConnected(peer)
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
						wasConnected = true
						missed = 0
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

		var (
			metaMu            sync.Mutex
			lastMeta          desktop.H264Meta
			frameSeq          atomic.Uint32
			consecutiveErrors int
		)

		subscribeV2 := func(
			subCtx context.Context,
			onMeta func(desktop.H264Meta) error,
			onReady func(desktop.StreamControl),
			onPacket func(desktop.VideoPacketV2) error,
		) error {
			if hooks := b.srv.v2LocalHooks; hooks != nil && hooks.streamHub != nil {
				return hooks.streamHub.SubscribeV2(subCtx, preset, reqCodec, onMeta, onReady, onPacket)
			}
			return eng.SubscribeVideoStreamV2(subCtx, preset, reqCodec, onMeta, onReady, onPacket)
		}

		_ = subscribeV2(
			sctx,
			func(meta desktop.H264Meta) error {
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
				if sctx.Err() != nil {
					return sctx.Err()
				}
				metaMu.Lock()
				meta := lastMeta
				metaMu.Unlock()

				ep := pkt.Epoch
				if ep == 0 {
					ep = 1
				}
				wireBytes, encErr := encodeVideoPacketV2ToWire(pkt, ep, meta)
				if encErr != nil {
					return encErr
				}
				fid := frameSeq.Add(1)
				isKey := pkt.Kind == desktop.PacketCodecConfig || pkt.Flags&desktop.FlagIDR != 0
				t0 := time.Now()
				sendCtx, sendCancel := context.WithTimeout(sctx, meshVideoSendTimeout)
				sendErr := b.node.SendVideoNALU(sendCtx, peer, displaySlot, fid, isKey, wireBytes)
				sendCancel()
				sendDur := time.Since(t0)
				if sendErr != nil {
					if sctx.Err() != nil ||
						errors.Is(sendErr, mesh.ErrPeerRevoked) ||
						errors.Is(sendErr, mesh.ErrNodeClosed) ||
						errors.Is(sendErr, mesh.ErrUnknownPeer) ||
						!b.isPeerConnected(peer) {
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
					action := qos.OnFrameWrite(sendDur, pkt.Flags&desktop.FlagIDR != 0, len(wireBytes))
					if action.BitrateChanged {
						sess.ctrlMu.Lock()
						ctrl := sess.ctrl
						sess.ctrlMu.Unlock()
						if ctrl != nil {
							ctrl.SetBitrate(action.NewBitrateKbps)
						}
					}
				}
				return nil
			},
		)
	}()

	return nil
}

// StopVideoStream cancels an active QUIC Desktop v2 video stream for (peer, displaySlot).
func (b *DesktopMeshBridge) StopVideoStream(peer mesh.PeerID, displaySlot uint16) {
	if b == nil {
		return
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: displaySlot}
	b.mu.Lock()
	sess := b.videoStreams[key]
	if sess != nil {
		delete(b.videoStreams, key)
	}
	b.mu.Unlock()
	if sess != nil {
		sess.cancel()
	}
}

func (b *DesktopMeshBridge) handleInboundVideoPLI(peer mesh.PeerID, hdr mesh.DatagramHeader, _ []byte) {
	if b == nil || peer.IsZero() {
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

	// No active stream yet: if peer viewing is enabled, start streaming for this display slot.
	if !b.srv.peerDesktopViewAllowed() {
		return
	}
	_ = b.StartVideoStream(peer, hdr.DisplaySlot, "", "")
}

func (b *DesktopMeshBridge) handleInboundVideoNALU(peer mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
	if b == nil || peer.IsZero() {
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
				if b.ctx.Err() != nil {
					return
				}
				pctx, pcancel := context.WithTimeout(b.ctx, time.Second)
				_ = b.node.SendVideoPLI(pctx, p, displaySlot, lostFrameID)
				pcancel()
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
	if cb != nil {
		cb(peer, *frame)
	}
	key := meshPeerSlotKey{peer: peer, displaySlot: frame.DisplaySlot}
	var subChs []chan mesh.ReassembledFrame
	b.mu.Lock()
	if !b.closed && b.videoSubs != nil {
		if m := b.videoSubs[key]; len(m) > 0 {
			subChs = make([]chan mesh.ReassembledFrame, 0, len(m))
			for _, ch := range m {
				subChs = append(subChs, ch)
			}
		}
	}
	b.mu.Unlock()
	if len(subChs) > 0 {
		dropped := false
		for _, ch := range subChs {
			select {
			case ch <- *frame:
			default:
				dropped = true
			}
		}
		if dropped && b.ctx.Err() == nil && b.node != nil {
			slot := frame.DisplaySlot
			fid := frame.FrameID
			p := peer
			go func() {
				pctx, pcancel := context.WithTimeout(b.ctx, time.Second)
				_ = b.node.SendVideoPLI(pctx, p, slot, fid)
				pcancel()
			}()
		}
	}
}

func (b *DesktopMeshBridge) getOrCreateInputSession(peer mesh.PeerID, displaySlot uint16, clientID string) (*meshInputSession, error) {
	slot, ok := b.resolveSlotName(displaySlot)
	if !ok {
		return nil, errors.New(ErrCodeUnsupportedSlot)
	}
	effClient := strings.TrimSpace(clientID)
	if effClient == "" {
		effClient = "mesh:" + peer.ShortString()
	}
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

	sess := &meshInputSession{
		eng:      eng,
		slotName: slot,
		target:   target,
		coordKey: coordTarget,
		clientID: effClient,
		metrics:  metrics,
	}
	disp := newInputDispatcher(
		b.ctx,
		func(ictx context.Context, ev desktop.UnifiedInput) error {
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
		if json.Unmarshal(frame.Payload, &direct) == nil && strings.TrimSpace(direct.Kind) != "" {
			env.Event = &direct
		}
	}
	if env.Event == nil && env.Unified == nil {
		return
	}

	clientID := strings.TrimSpace(env.ClientID)
	if clientID == "" {
		clientID = "mesh:" + peer.ShortString()
	}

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

// Close detaches datagram handlers from mesh.Node, cancels all active video
// streams, releases held input keys, and waits for all background goroutines.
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
	b.inputSess = make(map[meshPeerSlotKey]*meshInputSession)
	b.videoSubs = make(map[meshPeerSlotKey]map[uint64]chan mesh.ReassembledFrame)
	b.videoReasm = make(map[mesh.PeerID]*mesh.DatagramReassembler)
	b.inputReasm = make(map[mesh.PeerID]*mesh.DatagramReassembler)
	b.mu.Unlock()

	if b.node != nil {
		b.node.HandleDatagram(mesh.DatagramVideoNALU, nil)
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
	prev := s.meshBridge
	next := NewDesktopMeshBridge(s, mn)
	s.meshBridge = next
	s.meshBridgeMu.Unlock()
	if prev != nil {
		prev.Close()
	}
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
	if b != nil {
		b.Close()
	}
}

func (s *HTTPServer) meshStatus() hub.MeshStatus {
	if s == nil || s.hub == nil {
		return hub.MeshStatus{
			ListenAddrs:    []string{},
			ConnectedPeers: []string{},
		}
	}
	return s.hub.MeshStatus()
}

func (s *HTTPServer) handleMeshStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.meshStatus())
}
