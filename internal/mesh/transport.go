package mesh

import (
	"context"
	"errors"
	"fmt"
	"github.com/quic-go/quic-go"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultRecvQueueSize            = 8192
	maxUDPPacketSize                = 65535
	smallPacketBufSize              = 2048
	relayTypeRegister           byte = 0x01
	relayTypeForward            byte = 0x02
	relayTypeRegisterAuth       byte = 0x03
	relayTypeForwardAuth        byte = 0x04
	relayTypeRegisterAck        byte = 0x05
	relayTypeRegisterSigned     byte = 0x06
	relayTypeRegisterAuthSigned byte = 0x07
	relayHeaderRegisterSize         = 1 + 32
	relayHeaderForwardSize          = 1 + 32 + 32
	relayHeaderDeliverSize          = 1 + 32
	relayAuthTimestampSize          = 8
	relayAuthMaxClockSkew           = 60 * time.Second
	relayAuthTagSize                = 16
	defaultRelayPeerTTL             = 2 * time.Minute
	defaultRelayMaxPeers            = 4096
	defaultRelayMaxPacketBytes      = 16384
	defaultRelayMaxPPS              = 10000
)

func DefaultQUICConfig() *quic.Config {
	return &quic.Config{
		Allow0RTT:                      true,
		EnableDatagrams:                true,
		KeepAlivePeriod:                5 * time.Second,
		MaxIdleTimeout:                 20 * time.Second,
		HandshakeIdleTimeout:           6 * time.Second,
		InitialPacketSize:              safeEnterpriseMTU,
		MaxIncomingStreams:             1024,
		MaxIncomingUniStreams:          256,
		InitialStreamReceiveWindow:     4 << 20,
		MaxStreamReceiveWindow:         32 << 20,
		InitialConnectionReceiveWindow: 8 << 20,
		MaxConnectionReceiveWindow:     64 << 20,
		TokenStore:                     quic.NewLRUTokenStore(128, 4),
	}
}

type RelayAddr struct {
	Peer     PeerID
	RelayURL string
}

func (a RelayAddr) Network() string {
	return "mesh-relay"
}
func (a RelayAddr) String() string {
	if a.RelayURL == "" {
		return "relay://" + a.Peer.String()
	}
	return "relay://" + a.Peer.String() + "@" + a.RelayURL
}

type RelayTransport interface {
	Send(ctx context.Context, dst PeerID, payload []byte) error
	Receive(ctx context.Context) (src PeerID, payload []byte, err error)
	URL() string
	Close() error
}

// RelayPathQuality is an optional interface that a RelayTransport may
// implement to report its underlying transport kind (e.g. "wss", "udp") and
// estimated RTT for enterprise path-steering decisions.
type RelayPathQuality interface {
	TransportKind() string
	EstimatedRTT() time.Duration
}
type UnderlayAddr struct {
	Underlay string
	Key      string
}

func (a UnderlayAddr) Network() string {
	if a.Underlay == "" {
		return "mesh-underlay"
	}
	return "mesh-" + a.Underlay
}
func (a UnderlayAddr) String() string {
	return a.Network() + "://" + a.Key
}

type PacketUnderlay interface {
	Name() string
	MaxPacketSize() int
	Send(ctx context.Context, addr UnderlayAddr, payload []byte) error
	Receive(ctx context.Context) (UnderlayAddr, []byte, error)
	Close() error
}
type UnderlayReleaser interface {
	Release(addr UnderlayAddr)
}

var magicConnBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, maxUDPPacketSize)
		return &b
	},
}

var smallPacketBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, smallPacketBufSize)
		return &b
	},
}

type relayHolder struct {
	relay RelayTransport
}

type inboundPacket struct {
	data      []byte
	addr      net.Addr
	pooled    *[]byte
	poolSmall bool
}
type MagicConn struct {
	udp                      net.PacketConn
	pktInfo                  *udpPktInfoTracker
	pathTracker              *magicPathTracker
	ctx                      context.Context
	canc                     context.CancelFunc
	recv                     chan inboundPacket
	wg                       sync.WaitGroup
	close                    sync.Once
	mu                       sync.Mutex
	relay                    RelayTransport
	relayPtr                 atomic.Pointer[relayHolder]
	relayCancel              context.CancelFunc
	underlays                map[string]PacketUnderlay
	underlaysSnap            atomic.Pointer[map[string]PacketUnderlay]
	underlayCancels          map[string]context.CancelFunc
	closed                   atomic.Bool
	readDeadlineNano         atomic.Int64
	writeDeadlineNano        atomic.Int64
	lastUDPWriteDeadlineNano atomic.Int64
	deadlineChanged          chan struct{}
	deadlineChangedPtr       atomic.Pointer[chan struct{}]
}

func tuneUDPSocketBuffers(pc net.PacketConn) {
	if pc == nil {
		return
	}
	if sr, ok := pc.(interface{ SetReadBuffer(int) error }); ok {
		for _, sz := range []int{8 << 20, 4 << 20, 2 << 20, 1 << 20} {
			if sr.SetReadBuffer(sz) == nil {
				break
			}
		}
	}
	if sw, ok := pc.(interface{ SetWriteBuffer(int) error }); ok {
		for _, sz := range []int{8 << 20, 4 << 20, 2 << 20, 1 << 20} {
			if sw.SetWriteBuffer(sz) == nil {
				break
			}
		}
	}
}
func NewMagicConn(listenAddr string, udpConn net.PacketConn, relay RelayTransport) (*MagicConn, error) {
	if udpConn == nil {
		if strings.TrimSpace(listenAddr) == "" {
			listenAddr = ":0"
		}
		pc, err := net.ListenPacket("udp", listenAddr)
		if err != nil {
			return nil, fmt.Errorf("listen mesh udp %q: %w", listenAddr, err)
		}
		udpConn = pc
	}
	tuneUDPSocketBuffers(udpConn)
	ctx, cancel := context.WithCancel(context.Background())
	dlCh := make(chan struct{})
	emptyUnderlays := make(map[string]PacketUnderlay)
	mc := &MagicConn{
		udp:             udpConn,
		pktInfo:         newUDPPktInfoTracker(udpConn),
		pathTracker:     newMagicPathTracker(),
		ctx:             ctx,
		canc:            cancel,
		recv:            make(chan inboundPacket, defaultRecvQueueSize),
		underlays:       make(map[string]PacketUnderlay),
		underlayCancels: make(map[string]context.CancelFunc),
		deadlineChanged: dlCh,
	}
	mc.deadlineChangedPtr.Store(&dlCh)
	mc.underlaysSnap.Store(&emptyUnderlays)
	mc.wg.Add(1)
	go mc.readUDPLoop()
	if relay != nil {
		mc.SetRelay(relay)
	}
	return mc, nil
}
func (m *MagicConn) PathTracker() *magicPathTracker {
	if m == nil {
		return nil
	}
	return m.pathTracker
}
func (m *MagicConn) publishUnderlaysLocked() {
	snap := make(map[string]PacketUnderlay, len(m.underlays))
	for k, v := range m.underlays {
		snap[k] = v
	}
	m.underlaysSnap.Store(&snap)
}
func (m *MagicConn) SetRelay(relay RelayTransport) {
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return
	}
	if m.relayCancel != nil {
		m.relayCancel()
		m.relayCancel = nil
	}
	m.relay = relay
	if relay != nil {
		m.relayPtr.Store(&relayHolder{relay: relay})
		rctx, rcancel := context.WithCancel(m.ctx)
		m.relayCancel = rcancel
		m.wg.Add(1)
		go m.readRelayLoop(rctx, relay)
	} else {
		m.relayPtr.Store(nil)
	}
	m.mu.Unlock()
}
func (m *MagicConn) Relay() RelayTransport {
	if h := m.relayPtr.Load(); h != nil {
		return h.relay
	}
	return nil
}
func (m *MagicConn) SetUnderlay(u PacketUnderlay) {
	if u == nil {
		return
	}
	name := strings.TrimSpace(u.Name())
	if name == "" {
		return
	}
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return
	}
	prev := m.underlays[name]
	prevCancel := m.underlayCancels[name]
	uCtx, uCancel := context.WithCancel(m.ctx)
	m.underlays[name] = u
	m.underlayCancels[name] = uCancel
	m.publishUnderlaysLocked()
	m.wg.Add(1)
	go m.readUnderlayLoop(uCtx, u)
	m.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	if prev != nil && prev != u {
		_ = prev.Close()
	}
}
func (m *MagicConn) EnsureUnderlay(name string, create func() PacketUnderlay) PacketUnderlay {
	if name = strings.TrimSpace(name); name == "" || create == nil {
		return nil
	}
	if m.closed.Load() {
		return nil
	}
	if snap := m.underlaysSnap.Load(); snap != nil {
		if existing := (*snap)[name]; existing != nil {
			return existing
		}
	}
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return nil
	}
	if existing := m.underlays[name]; existing != nil {
		m.mu.Unlock()
		return existing
	}
	m.mu.Unlock()
	candidate := create()
	if candidate == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		_ = candidate.Close()
		return nil
	}
	if existing := m.underlays[name]; existing != nil {
		m.mu.Unlock()
		_ = candidate.Close()
		return existing
	}
	uCtx, uCancel := context.WithCancel(m.ctx)
	m.underlays[name] = candidate
	m.underlayCancels[name] = uCancel
	m.publishUnderlaysLocked()
	m.wg.Add(1)
	go m.readUnderlayLoop(uCtx, candidate)
	m.mu.Unlock()
	return candidate
}
func (m *MagicConn) RemoveUnderlay(name string) {
	if name = strings.TrimSpace(name); name == "" {
		return
	}
	m.mu.Lock()
	prev := m.underlays[name]
	prevCancel := m.underlayCancels[name]
	delete(m.underlays, name)
	delete(m.underlayCancels, name)
	m.publishUnderlaysLocked()
	m.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	if prev != nil {
		_ = prev.Close()
	}
}
func (m *MagicConn) Underlay(name string) PacketUnderlay {
	if snap := m.underlaysSnap.Load(); snap != nil {
		return (*snap)[strings.TrimSpace(name)]
	}
	return nil
}
func (m *MagicConn) UnderlayMaxPacketSize(addr net.Addr) int {
	var uName string
	switch a := addr.(type) {
	case UnderlayAddr:
		uName = a.Underlay
	case *UnderlayAddr:
		if a != nil {
			uName = a.Underlay
		}
	default:
		return 0
	}
	u := m.Underlay(uName)
	if u == nil {
		return 0
	}
	return u.MaxPacketSize()
}
func (m *MagicConn) ReleaseUnderlayAddr(addr UnderlayAddr) {
	u := m.Underlay(addr.Underlay)
	if u == nil {
		return
	}
	if r, ok := u.(UnderlayReleaser); ok {
		r.Release(addr)
	}
}
func (m *MagicConn) readUDPLoop() {
	defer m.wg.Done()
	uc, hasUDPConn := m.udp.(*net.UDPConn)
	useOOB := hasUDPConn && m.pktInfo != nil && m.pktInfo.enabled
	var oob []byte
	if useOOB {
		oob = make([]byte, udpPktInfoOOBSize)
	}
	var pooled *[]byte
	defer func() {
		if pooled != nil {
			magicConnBufPool.Put(pooled)
		}
	}()
	for {
		if pooled == nil {
			pooled = magicConnBufPool.Get().(*[]byte)
		}
		buf := *pooled
		var (
			n    int
			addr net.Addr
			err  error
		)
		if useOOB {
			var oobn int
			var raddr *net.UDPAddr
			n, oobn, _, raddr, err = uc.ReadMsgUDP(buf, oob)
			if err == nil && raddr != nil {
				addr = raddr
				if oobn > 0 {
					m.pktInfo.record(raddr, oob[:oobn])
				}
			}
		} else {
			n, addr, err = m.udp.ReadFrom(buf)
		}
		if err != nil {
			if m.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			select {
			case <-m.ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
				continue
			}
		}
		if n <= 0 {
			continue
		}
		m.pathTracker.recordRX(addr, n)
		pkt := buf[:n]
		handed := pooled
		select {
		case m.recv <- inboundPacket{data: pkt, addr: addr, pooled: handed}:
			pooled = nil
		case <-m.ctx.Done():
			return
		default:
			// Queue full: reuse pooled buffer on next iteration without extra alloc.
		}
	}
}
func (m *MagicConn) readRelayLoop(ctx context.Context, relay RelayTransport) {
	defer m.wg.Done()
	relayURL := relay.URL()
	for {
		src, payload, err := relay.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil || m.isClosed() || errors.Is(err, net.ErrClosed) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
				continue
			}
		}
		if len(payload) == 0 {
			continue
		}
		addr := RelayAddr{Peer: src, RelayURL: relayURL}
		select {
		case m.recv <- inboundPacket{data: payload, addr: addr}:
		case <-ctx.Done():
			return
		default:
		}
	}
}
func (m *MagicConn) readUnderlayLoop(ctx context.Context, u PacketUnderlay) {
	defer m.wg.Done()
	for {
		addr, payload, err := u.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil || m.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
				continue
			}
		}
		if len(payload) == 0 {
			continue
		}
		var (
			pkt       []byte
			pooled    *[]byte
			poolSmall bool
		)
		if len(payload) <= smallPacketBufSize {
			pooled = smallPacketBufPool.Get().(*[]byte)
			pkt = (*pooled)[:len(payload)]
			poolSmall = true
		} else if len(payload) <= maxUDPPacketSize {
			pooled = magicConnBufPool.Get().(*[]byte)
			pkt = (*pooled)[:len(payload)]
		} else {
			pkt = make([]byte, len(payload))
		}
		copy(pkt, payload)
		select {
		case m.recv <- inboundPacket{data: pkt, addr: addr, pooled: pooled, poolSmall: poolSmall}:
		case <-ctx.Done():
			putInboundBuf(pooled, poolSmall)
			return
		default:
			putInboundBuf(pooled, poolSmall)
		}
	}
}
func putInboundBuf(pooled *[]byte, poolSmall bool) {
	if pooled == nil {
		return
	}
	if poolSmall {
		smallPacketBufPool.Put(pooled)
	} else {
		magicConnBufPool.Put(pooled)
	}
}
func (m *MagicConn) isClosed() bool {
	return m.closed.Load()
}
func (m *MagicConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		if m.closed.Load() {
			return 0, nil, net.ErrClosed
		}
		dlNano := m.readDeadlineNano.Load()
		if dlNano == 0 {
			// Lock-free fast path when no read deadline is set (99.9% of QUIC reads).
			select {
			case pkt := <-m.recv:
				n := copy(p, pkt.data)
				putInboundBuf(pkt.pooled, pkt.poolSmall)
				return n, pkt.addr, nil
			default:
			}
			dlChPtr := m.deadlineChangedPtr.Load()
			var dlCh chan struct{}
			if dlChPtr != nil {
				dlCh = *dlChPtr
			}
			select {
			case pkt := <-m.recv:
				n := copy(p, pkt.data)
				putInboundBuf(pkt.pooled, pkt.poolSmall)
				return n, pkt.addr, nil
			case <-dlCh:
				continue
			case <-m.ctx.Done():
				return 0, nil, net.ErrClosed
			}
		}
		rem := time.Until(time.Unix(0, dlNano))
		if rem <= 0 {
			return 0, nil, os.ErrDeadlineExceeded
		}
		dlChPtr := m.deadlineChangedPtr.Load()
		var dlCh chan struct{}
		if dlChPtr != nil {
			dlCh = *dlChPtr
		}
		timer := time.NewTimer(rem)
		select {
		case pkt := <-m.recv:
			timer.Stop()
			n := copy(p, pkt.data)
			putInboundBuf(pkt.pooled, pkt.poolSmall)
			return n, pkt.addr, nil
		case <-dlCh:
			timer.Stop()
			continue
		case <-timer.C:
			return 0, nil, os.ErrDeadlineExceeded
		case <-m.ctx.Done():
			timer.Stop()
			return 0, nil, net.ErrClosed
		}
	}
}
func (m *MagicConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if m.closed.Load() {
		return 0, net.ErrClosed
	}
	wdlNano := m.writeDeadlineNano.Load()
	var wdl time.Time
	if wdlNano != 0 {
		wdl = time.Unix(0, wdlNano)
		if !time.Now().Before(wdl) {
			return 0, os.ErrDeadlineExceeded
		}
	}
	switch a := addr.(type) {
	case RelayAddr:
		relay := m.Relay()
		if relay == nil {
			return 0, errors.New("mesh relay not configured")
		}
		wctx := m.ctx
		var cancel context.CancelFunc
		if !wdl.IsZero() {
			wctx, cancel = context.WithDeadline(m.ctx, wdl)
			defer cancel()
		}
		if err := relay.Send(wctx, a.Peer, p); err != nil {
			return 0, err
		}
		return len(p), nil
	case *RelayAddr:
		if a == nil {
			return 0, errors.New("nil relay address")
		}
		relay := m.Relay()
		if relay == nil {
			return 0, errors.New("mesh relay not configured")
		}
		wctx := m.ctx
		var cancel context.CancelFunc
		if !wdl.IsZero() {
			wctx, cancel = context.WithDeadline(m.ctx, wdl)
			defer cancel()
		}
		if err := relay.Send(wctx, a.Peer, p); err != nil {
			return 0, err
		}
		return len(p), nil
	case UnderlayAddr:
		var underlay PacketUnderlay
		if snap := m.underlaysSnap.Load(); snap != nil {
			underlay = (*snap)[a.Underlay]
		}
		if underlay == nil {
			return 0, fmt.Errorf("mesh underlay %q not configured", a.Underlay)
		}
		wctx := m.ctx
		var cancel context.CancelFunc
		if !wdl.IsZero() {
			wctx, cancel = context.WithDeadline(m.ctx, wdl)
			defer cancel()
		}
		if err := underlay.Send(wctx, a, p); err != nil {
			return 0, err
		}
		return len(p), nil
	case *UnderlayAddr:
		if a == nil {
			return 0, errors.New("nil underlay address")
		}
		var underlay PacketUnderlay
		if snap := m.underlaysSnap.Load(); snap != nil {
			underlay = (*snap)[a.Underlay]
		}
		if underlay == nil {
			return 0, fmt.Errorf("mesh underlay %q not configured", a.Underlay)
		}
		wctx := m.ctx
		var cancel context.CancelFunc
		if !wdl.IsZero() {
			wctx, cancel = context.WithDeadline(m.ctx, wdl)
			defer cancel()
		}
		if err := underlay.Send(wctx, *a, p); err != nil {
			return 0, err
		}
		return len(p), nil
	default:
		if wdlNano != m.lastUDPWriteDeadlineNano.Load() {
			m.mu.Lock()
			if wdlNano != m.lastUDPWriteDeadlineNano.Load() {
				_ = m.udp.SetWriteDeadline(wdl)
				m.lastUDPWriteDeadlineNano.Store(wdlNano)
			}
			m.mu.Unlock()
		}
		m.pathTracker.recordTX(addr, len(p))
		if uc, ok := m.udp.(*net.UDPConn); ok && m.pktInfo != nil && m.pktInfo.enabled {
			if ua, ok := addr.(*net.UDPAddr); ok {
				if oob, ap, found := m.pktInfo.lookupOOB(ua); found {
					n, _, err := uc.WriteMsgUDP(p, oob, ua)
					if err == nil {
						return n, nil
					}
					m.pktInfo.delete(ap)
				}
			}
		}
		return m.udp.WriteTo(p, addr)
	}
}
func (m *MagicConn) Close() error {
	var firstErr error
	m.close.Do(func() {
		m.mu.Lock()
		m.closed.Store(true)
		relay := m.relay
		m.relay = nil
		m.relayPtr.Store(nil)
		relayCancel := m.relayCancel
		m.relayCancel = nil
		underlays := make([]PacketUnderlay, 0, len(m.underlays))
		for _, u := range m.underlays {
			underlays = append(underlays, u)
		}
		underlayCancels := make([]context.CancelFunc, 0, len(m.underlayCancels))
		for _, c := range m.underlayCancels {
			underlayCancels = append(underlayCancels, c)
		}
		m.underlays = make(map[string]PacketUnderlay)
		m.underlayCancels = make(map[string]context.CancelFunc)
		m.publishUnderlaysLocked()
		close(m.deadlineChanged)
		m.mu.Unlock()
		if relayCancel != nil {
			relayCancel()
		}
		for _, c := range underlayCancels {
			c()
		}
		m.canc()
		if err := m.udp.Close(); err != nil {
			firstErr = err
		}
		if relay != nil {
			if err := relay.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		for _, u := range underlays {
			if err := u.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		m.wg.Wait()
	})
	return firstErr
}
func (m *MagicConn) LocalAddr() net.Addr {
	return m.udp.LocalAddr()
}
func (m *MagicConn) SetDeadline(t time.Time) error {
	if err := m.SetReadDeadline(t); err != nil {
		return err
	}
	return m.SetWriteDeadline(t)
}
func (m *MagicConn) SetReadDeadline(t time.Time) error {
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return net.ErrClosed
	}
	if t.IsZero() {
		m.readDeadlineNano.Store(0)
	} else {
		m.readDeadlineNano.Store(t.UnixNano())
	}
	nextCh := make(chan struct{})
	prevCh := m.deadlineChanged
	m.deadlineChanged = nextCh
	m.deadlineChangedPtr.Store(&nextCh)
	close(prevCh)
	m.mu.Unlock()
	return nil
}
func (m *MagicConn) SetWriteDeadline(t time.Time) error {
	if m.closed.Load() {
		return net.ErrClosed
	}
	if t.IsZero() {
		m.writeDeadlineNano.Store(0)
	} else {
		m.writeDeadlineNano.Store(t.UnixNano())
	}
	return nil
}
func (m *MagicConn) SetReadBuffer(bytes int) error {
	if s, ok := m.udp.(interface{ SetReadBuffer(int) error }); ok {
		return s.SetReadBuffer(bytes)
	}
	return nil
}
func (m *MagicConn) SetWriteBuffer(bytes int) error {
	if s, ok := m.udp.(interface{ SetWriteBuffer(int) error }); ok {
		return s.SetWriteBuffer(bytes)
	}
	return nil
}
