package mesh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	defaultRecvQueueSize = 1024
	maxUDPPacketSize     = 65535

	relayTypeRegister     byte = 0x01
	relayTypeForward      byte = 0x02
	relayTypeRegisterAuth byte = 0x03
	relayTypeForwardAuth  byte = 0x04
	relayTypeRegisterAck  byte = 0x05

	relayHeaderRegisterSize = 1 + 32
	relayHeaderForwardSize  = 1 + 32 + 32
	relayHeaderDeliverSize  = 1 + 32
	relayAuthTimestampSize  = 8
	relayAuthMaxClockSkew   = 60 * time.Second
	relayAuthTagSize        = 16

	defaultRelayPeerTTL        = 2 * time.Minute
	defaultRelayMaxPeers       = 4096
	defaultRelayMaxPacketBytes = 16384
	defaultRelayMaxPPS         = 2000
)

// DefaultQUICConfig returns the standard Pebble mesh QUIC configuration with
// RFC 9221 unreliable datagrams enabled for desktop video and input channels.
func DefaultQUICConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams:                true,
		KeepAlivePeriod:                15 * time.Second,
		MaxIdleTimeout:                 60 * time.Second,
		HandshakeIdleTimeout:           10 * time.Second,
		MaxIncomingStreams:             512,
		MaxIncomingUniStreams:          128,
		InitialStreamReceiveWindow:     2 << 20,
		MaxStreamReceiveWindow:         16 << 20,
		InitialConnectionReceiveWindow: 4 << 20,
		MaxConnectionReceiveWindow:     32 << 20,
	}
}

// RelayAddr is a comparable net.Addr representing a peer reachable through a stateless relay.
// Using a value type allows quic-go connection tables to compare addresses directly.
type RelayAddr struct {
	Peer     PeerID
	RelayURL string
}

// Network implements net.Addr.
func (a RelayAddr) Network() string {
	return "mesh-relay"
}

// String implements net.Addr.
func (a RelayAddr) String() string {
	if a.RelayURL == "" {
		return "relay://" + a.Peer.String()
	}
	return "relay://" + a.Peer.String() + "@" + a.RelayURL
}

// RelayTransport is a pluggable stateless packet relay used as fallback when
// direct UDP hole-punching or LAN connectivity is unavailable.
// All payloads are opaque QUIC ciphertext; the relay cannot decrypt or spoof peers.
type RelayTransport interface {
	Send(ctx context.Context, dst PeerID, payload []byte) error
	Receive(ctx context.Context) (src PeerID, payload []byte, err error)
	URL() string
	Close() error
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

type inboundPacket struct {
	data   []byte
	addr   net.Addr
	pooled *[]byte
}

// MagicConn is a pure userland net.PacketConn multiplexing direct UDP traffic
// and an optional pluggable stateless relay fallback on a single quic.Transport.
// It never creates or touches OS TUN/TAP interfaces.
type MagicConn struct {
	udp   net.PacketConn
	ctx   context.Context
	canc  context.CancelFunc
	recv  chan inboundPacket
	wg    sync.WaitGroup
	close sync.Once

	mu              sync.Mutex
	relay           RelayTransport
	relayCancel     context.CancelFunc
	underlays       map[string]PacketUnderlay
	underlayCancels map[string]context.CancelFunc
	closed          bool
	readDeadline    time.Time
	writeDeadline   time.Time
	deadlineChanged chan struct{}
}

// NewMagicConn creates a MagicConn wrapping the provided userland UDP PacketConn
// and optional RelayTransport fallback. If udpConn is nil, a UDP socket is bound on listenAddr.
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

	ctx, cancel := context.WithCancel(context.Background())
	mc := &MagicConn{
		udp:             udpConn,
		ctx:             ctx,
		canc:            cancel,
		recv:            make(chan inboundPacket, defaultRecvQueueSize),
		underlays:       make(map[string]PacketUnderlay),
		underlayCancels: make(map[string]context.CancelFunc),
		deadlineChanged: make(chan struct{}),
	}

	mc.wg.Add(1)
	go mc.readUDPLoop()

	if relay != nil {
		mc.SetRelay(relay)
	}
	return mc, nil
}

// SetRelay attaches or replaces the stateless relay fallback transport.
func (m *MagicConn) SetRelay(relay RelayTransport) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.relayCancel != nil {
		m.relayCancel()
		m.relayCancel = nil
	}
	m.relay = relay
	if relay != nil {
		rctx, rcancel := context.WithCancel(m.ctx)
		m.relayCancel = rcancel
		m.wg.Add(1)
		go m.readRelayLoop(rctx, relay)
	}
	m.mu.Unlock()
}

// Relay returns the currently attached RelayTransport, if any.
func (m *MagicConn) Relay() RelayTransport {
	m.mu.Lock()
	r := m.relay
	m.mu.Unlock()
	return r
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
	if m.closed {
		m.mu.Unlock()
		return
	}
	prev := m.underlays[name]
	prevCancel := m.underlayCancels[name]
	uCtx, uCancel := context.WithCancel(m.ctx)
	m.underlays[name] = u
	m.underlayCancels[name] = uCancel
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
	name = strings.TrimSpace(name)
	if name == "" || create == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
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
	if m.closed {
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
	m.wg.Add(1)
	go m.readUnderlayLoop(uCtx, candidate)
	m.mu.Unlock()
	return candidate
}

func (m *MagicConn) RemoveUnderlay(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	m.mu.Lock()
	prev := m.underlays[name]
	prevCancel := m.underlayCancels[name]
	delete(m.underlays, name)
	delete(m.underlayCancels, name)
	m.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prev != nil {
		_ = prev.Close()
	}
}

func (m *MagicConn) Underlay(name string) PacketUnderlay {
	m.mu.Lock()
	u := m.underlays[strings.TrimSpace(name)]
	m.mu.Unlock()
	return u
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
	buf := make([]byte, maxUDPPacketSize)
	for {
		n, addr, err := m.udp.ReadFrom(buf)
		if err != nil {
			if m.isClosed() || errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			// Transient socket errors should not tear down the transport unless closed.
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
		var (
			pkt    []byte
			pooled *[]byte
		)
		if n <= maxUDPPacketSize {
			pooled = magicConnBufPool.Get().(*[]byte)
			pkt = (*pooled)[:n]
		} else {
			pkt = make([]byte, n)
		}
		copy(pkt, buf[:n])
		select {
		case m.recv <- inboundPacket{data: pkt, addr: addr, pooled: pooled}:
		case <-m.ctx.Done():
			if pooled != nil {
				magicConnBufPool.Put(pooled)
			}
			return
		default:
			if pooled != nil {
				magicConnBufPool.Put(pooled)
			}
			// Drop when inbound queue is saturated; QUIC handles loss recovery.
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
		pkt := make([]byte, len(payload))
		copy(pkt, payload)
		select {
		case m.recv <- inboundPacket{data: pkt, addr: addr}:
		case <-ctx.Done():
			return
		default:
		}
	}
}

func (m *MagicConn) isClosed() bool {
	m.mu.Lock()
	c := m.closed
	m.mu.Unlock()
	return c
}

// ReadFrom implements net.PacketConn.
func (m *MagicConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return 0, nil, net.ErrClosed
		}
		dl := m.readDeadline
		dlCh := m.deadlineChanged
		m.mu.Unlock()

		var timer *time.Timer
		var timerCh <-chan time.Time
		if !dl.IsZero() {
			rem := time.Until(dl)
			if rem <= 0 {
				return 0, nil, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(rem)
			timerCh = timer.C
		}

		select {
		case pkt := <-m.recv:
			if timer != nil {
				timer.Stop()
			}
			n := copy(p, pkt.data)
			if pkt.pooled != nil {
				magicConnBufPool.Put(pkt.pooled)
			}
			return n, pkt.addr, nil
		case <-dlCh:
			if timer != nil {
				timer.Stop()
			}
			continue
		case <-timerCh:
			return 0, nil, os.ErrDeadlineExceeded
		case <-m.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return 0, nil, net.ErrClosed
		}
	}
}

// WriteTo implements net.PacketConn, routing RelayAddr packets through the
// stateless relay and direct UDP addresses through the underlying UDP socket.
func (m *MagicConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, net.ErrClosed
	}
	relay := m.relay
	wdl := m.writeDeadline
	var underlay PacketUnderlay
	switch a := addr.(type) {
	case UnderlayAddr:
		underlay = m.underlays[a.Underlay]
	case *UnderlayAddr:
		if a != nil {
			underlay = m.underlays[a.Underlay]
		}
	}
	m.mu.Unlock()

	if !wdl.IsZero() && !time.Now().Before(wdl) {
		return 0, os.ErrDeadlineExceeded
	}

	switch a := addr.(type) {
	case RelayAddr:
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
		if !wdl.IsZero() {
			_ = m.udp.SetWriteDeadline(wdl)
		} else {
			_ = m.udp.SetWriteDeadline(time.Time{})
		}
		return m.udp.WriteTo(p, addr)
	}
}

// Close implements net.PacketConn.
func (m *MagicConn) Close() error {
	var firstErr error
	m.close.Do(func() {
		m.mu.Lock()
		m.closed = true
		relay := m.relay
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

// LocalAddr implements net.PacketConn.
func (m *MagicConn) LocalAddr() net.Addr {
	return m.udp.LocalAddr()
}

// SetDeadline implements net.PacketConn.
func (m *MagicConn) SetDeadline(t time.Time) error {
	if err := m.SetReadDeadline(t); err != nil {
		return err
	}
	return m.SetWriteDeadline(t)
}

// SetReadDeadline implements net.PacketConn.
func (m *MagicConn) SetReadDeadline(t time.Time) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return net.ErrClosed
	}
	m.readDeadline = t
	close(m.deadlineChanged)
	m.deadlineChanged = make(chan struct{})
	m.mu.Unlock()
	return nil
}

// SetWriteDeadline implements net.PacketConn.
func (m *MagicConn) SetWriteDeadline(t time.Time) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return net.ErrClosed
	}
	m.writeDeadline = t
	m.mu.Unlock()
	return nil
}

// SetReadBuffer forwards UDP socket receive buffer sizing to the underlying UDPConn.
func (m *MagicConn) SetReadBuffer(bytes int) error {
	if s, ok := m.udp.(interface{ SetReadBuffer(int) error }); ok {
		return s.SetReadBuffer(bytes)
	}
	return nil
}

// SetWriteBuffer forwards UDP socket send buffer sizing to the underlying UDPConn.
func (m *MagicConn) SetWriteBuffer(bytes int) error {
	if s, ok := m.udp.(interface{ SetWriteBuffer(int) error }); ok {
		return s.SetWriteBuffer(bytes)
	}
	return nil
}
