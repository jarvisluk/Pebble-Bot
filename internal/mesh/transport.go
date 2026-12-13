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

	relayTypeRegister byte = 0x01
	relayTypeForward  byte = 0x02

	relayHeaderRegisterSize = 1 + 32
	relayHeaderForwardSize  = 1 + 32 + 32
	relayHeaderDeliverSize  = 1 + 32
)

// DefaultQUICConfig returns the standard Pebble mesh QUIC configuration with
// RFC 9221 unreliable datagrams enabled for desktop video and input channels.
func DefaultQUICConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams:       true,
		KeepAlivePeriod:       15 * time.Second,
		MaxIdleTimeout:        60 * time.Second,
		HandshakeIdleTimeout:  10 * time.Second,
		MaxIncomingStreams:    512,
		MaxIncomingUniStreams: 128,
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

type inboundPacket struct {
	data []byte
	addr net.Addr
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
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		select {
		case m.recv <- inboundPacket{data: pkt, addr: addr}:
		case <-m.ctx.Done():
			return
		default:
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
		pkt := make([]byte, len(payload))
		copy(pkt, payload)
		addr := RelayAddr{Peer: src, RelayURL: relayURL}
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
		close(m.deadlineChanged)
		m.mu.Unlock()

		if relayCancel != nil {
			relayCancel()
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

// UDPRelayServer is a lightweight, stateless userland UDP packet forwarder.
// It routes opaque encrypted QUIC datagrams between peers identified by PeerID
// without inspecting or terminating TLS.
type UDPRelayServer struct {
	pc   net.PacketConn
	ctx  context.Context
	canc context.CancelFunc
	wg   sync.WaitGroup

	mu    sync.RWMutex
	peers map[PeerID]net.Addr
}

// StartUDPRelayServer starts a stateless UDP relay listening on listenAddr.
func StartUDPRelayServer(listenAddr string) (*UDPRelayServer, error) {
	if strings.TrimSpace(listenAddr) == "" {
		listenAddr = "127.0.0.1:0"
	}
	pc, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen udp relay %q: %w", listenAddr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &UDPRelayServer{
		pc:    pc,
		ctx:   ctx,
		canc:  cancel,
		peers: make(map[PeerID]net.Addr),
	}
	s.wg.Add(1)
	go s.serveLoop()
	return s, nil
}

// Addr returns the UDP address the relay server is bound to.
func (s *UDPRelayServer) Addr() net.Addr {
	return s.pc.LocalAddr()
}

// Close shuts down the relay server.
func (s *UDPRelayServer) Close() error {
	s.canc()
	err := s.pc.Close()
	s.wg.Wait()
	return err
}

func (s *UDPRelayServer) serveLoop() {
	defer s.wg.Done()
	buf := make([]byte, maxUDPPacketSize)
	for {
		n, addr, err := s.pc.ReadFrom(buf)
		if err != nil {
			if s.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if n < relayHeaderRegisterSize {
			continue
		}
		pktType := buf[0]
		var src PeerID
		copy(src[:], buf[1:33])
		if src.IsZero() {
			continue
		}
		s.mu.Lock()
		s.peers[src] = addr
		s.mu.Unlock()

		if pktType != relayTypeForward || n <= relayHeaderForwardSize {
			continue
		}
		var dst PeerID
		copy(dst[:], buf[33:65])
		s.mu.RLock()
		dstAddr := s.peers[dst]
		s.mu.RUnlock()
		if dstAddr == nil {
			continue
		}
		payload := buf[relayHeaderForwardSize:n]
		out := make([]byte, relayHeaderDeliverSize+len(payload))
		out[0] = relayTypeForward
		copy(out[1:33], src[:])
		copy(out[33:], payload)
		_, _ = s.pc.WriteTo(out, dstAddr)
	}
}

// UDPRelayClient connects a peer's MagicConn to a UDPRelayServer.
type UDPRelayClient struct {
	localPeer PeerID
	relayAddr *net.UDPAddr
	relayURL  string
	pc        net.PacketConn
	ctx       context.Context
	canc      context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewUDPRelayClient creates a stateless UDP relay client for localPeer targeting relayAddr.
func NewUDPRelayClient(localPeer PeerID, relayAddr string) (*UDPRelayClient, error) {
	if localPeer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	raddr, err := net.ResolveUDPAddr("udp", strings.TrimSpace(relayAddr))
	if err != nil {
		return nil, fmt.Errorf("resolve relay addr %q: %w", relayAddr, err)
	}
	bindAddr := ":0"
	if raddr.IP != nil && raddr.IP.IsLoopback() {
		if raddr.IP.To4() != nil {
			bindAddr = "127.0.0.1:0"
		} else {
			bindAddr = "[::1]:0"
		}
	}
	pc, err := net.ListenPacket("udp", bindAddr)
	if err != nil {
		return nil, fmt.Errorf("listen relay client socket: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &UDPRelayClient{
		localPeer: localPeer,
		relayAddr: raddr,
		relayURL:  raddr.String(),
		pc:        pc,
		ctx:       ctx,
		canc:      cancel,
	}
	if err := c.register(); err != nil {
		cancel()
		_ = pc.Close()
		return nil, fmt.Errorf("register with udp relay: %w", err)
	}
	c.wg.Add(1)
	go c.keepaliveLoop()
	return c, nil
}

func (c *UDPRelayClient) register() error {
	var pkt [relayHeaderRegisterSize]byte
	pkt[0] = relayTypeRegister
	copy(pkt[1:33], c.localPeer[:])
	_, err := c.pc.WriteTo(pkt[:], c.relayAddr)
	return err
}

func (c *UDPRelayClient) keepaliveLoop() {
	defer c.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
			_ = c.register()
		}
	}
}

// URL implements RelayTransport.
func (c *UDPRelayClient) URL() string {
	return c.relayURL
}

// Send implements RelayTransport.
func (c *UDPRelayClient) Send(ctx context.Context, dst PeerID, payload []byte) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if dst.IsZero() {
		return ErrInvalidPeerID
	}
	out := make([]byte, relayHeaderForwardSize+len(payload))
	out[0] = relayTypeForward
	copy(out[1:33], c.localPeer[:])
	copy(out[33:65], dst[:])
	copy(out[65:], payload)
	if dl, ok := ctx.Deadline(); ok {
		_ = c.pc.SetWriteDeadline(dl)
		defer func() { _ = c.pc.SetWriteDeadline(time.Time{}) }()
	}
	_, err := c.pc.WriteTo(out, c.relayAddr)
	return err
}

// Receive implements RelayTransport.
func (c *UDPRelayClient) Receive(ctx context.Context) (PeerID, []byte, error) {
	buf := make([]byte, maxUDPPacketSize)
	for {
		if ctx.Err() != nil {
			return ZeroPeerID, nil, ctx.Err()
		}
		_ = c.pc.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, _, err := c.pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return ZeroPeerID, nil, ctx.Err()
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return ZeroPeerID, nil, err
		}
		if n <= relayHeaderDeliverSize || buf[0] != relayTypeForward {
			continue
		}
		var src PeerID
		copy(src[:], buf[1:33])
		if src.IsZero() {
			continue
		}
		payload := make([]byte, n-relayHeaderDeliverSize)
		copy(payload, buf[relayHeaderDeliverSize:n])
		return src, payload, nil
	}
}

// Close implements RelayTransport.
func (c *UDPRelayClient) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.canc()
		err = c.pc.Close()
		c.wg.Wait()
	})
	return err
}
