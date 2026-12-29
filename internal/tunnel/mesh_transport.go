package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMeshAcceptQueue = 128

	// defaultMeshQUICKeepAlive matches pebble-kit's 5s QUIC PING cadence to keep
	// NAT pinholes and WAN P2P links warm.
	defaultMeshQUICKeepAlive = 5 * time.Second
	// defaultMeshQUICMaxIdleTimeout raises the QUIC idle window above pebble-kit's
	// 20s default so long-lived streams (StreamAgentTurn, StreamSSH) survive
	// transient WAN P2P packet loss, Wi-Fi hiccups, or heavy remote build bursts
	// (e.g. xcodebuild) without tearing down the entire multiplexed connection.
	// Short RPCs enforce their own context deadlines independently.
	defaultMeshQUICMaxIdleTimeout = 60 * time.Second
)

// ApplyDefaultMeshQUICConfig populates cfg.QUICConfig with Pebble's WAN-resilient
// QUIC keepalive and idle-timeout defaults when cfg.QUICConfig is unset.
func ApplyDefaultMeshQUICConfig(cfg *mesh.NodeConfig) {
	if cfg == nil || cfg.QUICConfig != nil {
		return
	}
	qcfg := mesh.DefaultQUICConfig()
	qcfg.KeepAlivePeriod = defaultMeshQUICKeepAlive
	qcfg.MaxIdleTimeout = defaultMeshQUICMaxIdleTimeout
	cfg.QUICConfig = qcfg
}

// IsDirectWANMeshAddr reports whether addr (after unwrapping MeshPeerAddr)
// represents a direct public WAN UDP endpoint (excluding loopback, LAN, CGNAT,
// Relay, and Underlay addresses).
func IsDirectWANMeshAddr(addr net.Addr) bool {
	for addr != nil {
		if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
			addr = mpa.Underlying
			continue
		}
		if mpa, ok := addr.(*mesh.MeshPeerAddr); ok && mpa != nil {
			addr = mpa.Underlying
			continue
		}
		break
	}
	ua, ok := addr.(*net.UDPAddr)
	if !ok || ua == nil || ua.IP == nil {
		return false
	}
	return !ua.IP.IsLoopback() && !mesh.IsLANIP(ua.IP) && !mesh.IsCGNATIP(ua.IP)
}

type MeshTransportOptions struct {
	Node                 *mesh.Node
	OwnsNode             bool
	Identity             *mesh.Identity
	StateDir, ListenAddr string
	Relay                mesh.RelayTransport
	Manifest             *mesh.ClusterManifest
	IsRevoked            func(mesh.PeerID) bool
	IsTrustedPeer        func(mesh.PeerID) bool
	OuterTLSConfig       *tls.Config
	ClientSessionCache   tls.ClientSessionCache
	DirectDialTimeout    time.Duration
	StreamKind           mesh.StreamKind
}
type MeshTransport struct {
	node       *mesh.Node
	ownsNode   bool
	streamKind mesh.StreamKind
	mu         sync.Mutex
	listener   *meshListener
	closed     atomic.Bool
}

func NewMeshTransport(opts MeshTransportOptions) (*MeshTransport, error) {
	kind := opts.StreamKind
	zzIf(kind == 0, func() { kind = mesh.StreamControlRPC })
	if !kind.IsValid() || kind == mesh.StreamPQCAuth {
		return nil, fmt.Errorf("invalid mesh transport stream kind: %s", kind)
	}
	node, ownsNode := opts.Node, opts.OwnsNode
	if node == nil {
		var err error
		nodeCfg := mesh.NodeConfig{Identity: opts.Identity, StateDir: opts.StateDir, ListenAddr: opts.ListenAddr, Relay: opts.Relay, Manifest: opts.Manifest, IsRevoked: opts.IsRevoked, DirectDialTimeout: opts.DirectDialTimeout}
		ApplyDefaultMeshQUICConfig(&nodeCfg)
		if node, err = mesh.NewNode(nodeCfg); err != nil {
			return nil, fmt.Errorf("start mesh transport node: %w", err)
		}
		ownsNode = true
	}
	RegisterTailcatUnderlayDialer(node)
	return &MeshTransport{node: node, ownsNode: ownsNode, streamKind: kind}, nil
}
func (t *MeshTransport) Node() *mesh.Node                          { return t.node }
func (t *MeshTransport) PeerID() mesh.PeerID                       { return t.node.PeerID() }
func (t *MeshTransport) Addr() net.Addr                            { return t.node.LocalAddr() }
func (t *MeshTransport) Link() string                              { return t.node.Link() }
func (t *MeshTransport) AddPeer(peer mesh.PeerID, addrs ...string) { t.node.AddPeer(peer, addrs...) }
func ParseMeshLink(raw string) (*mesh.PeerID, string, error)       { return mesh.ParsePeerTarget(raw) }
func IsMeshURL(raw string) bool                                    { return mesh.IsMeshURL(raw) }
func IsLegacyMeshURL(raw string) bool                              { return mesh.IsLegacyMeshURL(raw) }
func CanonicalizeMeshURL(raw string) string                        { return mesh.CanonicalizeMeshURL(raw) }
func ParseMeshLinkFull(raw string) (mesh.ParsedPeerTarget, error) {
	return mesh.ParsePeerTargetFull(raw)
}
func FormatMeshLink(peer mesh.PeerID, addr string) string { return mesh.FormatPeerLink(peer, addr) }
func FormatMeshLinkWithRelay(peer mesh.PeerID, addr, relay string) string {
	return mesh.FormatPeerLinkWithRelay(peer, addr, relay)
}
func FormatMeshLinkWithOptions(peer mesh.PeerID, addr string, opts mesh.PeerLinkOptions) string {
	return mesh.FormatPeerLinkWithOptions(peer, addr, opts)
}
func (t *MeshTransport) Listen() (net.Listener, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed.Load() {
		return nil, net.ErrClosed
	}
	if t.listener != nil {
		return nil, errors.New("mesh transport already listening")
	}
	ln := &meshListener{transport: t, addr: t.node.LocalAddr(), acceptCh: make(chan *meshAcceptedConn, defaultMeshAcceptQueue), closedCh: make(chan struct{})}
	t.listener = ln
	t.node.HandleStream(t.streamKind, ln.handleInboundStream)
	return ln, nil
}
func (t *MeshTransport) Dial(ctx context.Context, target string) (net.Conn, error) {
	if t.closed.Load() {
		return nil, net.ErrClosed
	}
	peer, err := t.node.DialTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	return t.DialPeer(ctx, peer)
}
func (t *MeshTransport) DialPeer(ctx context.Context, peer mesh.PeerID) (net.Conn, error) {
	if t.closed.Load() {
		return nil, net.ErrClosed
	}
	stream, err := t.node.OpenStream(ctx, peer, t.streamKind)
	if err != nil {
		return nil, err
	}
	conn, ok := stream.(net.Conn)
	if !ok {
		_ = stream.Close()
		return nil, errors.New("mesh stream does not implement net.Conn")
	}
	return conn, nil
}
func (t *MeshTransport) DialFunc(target string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) { return t.Dial(ctx, target) }
}
func (t *MeshTransport) Close() error {
	t.mu.Lock()
	if t.closed.Load() {
		t.mu.Unlock()
		return nil
	}
	t.closed.Store(true)
	ln := t.listener
	t.listener = nil
	t.mu.Unlock()
	var firstErr error
	if ln != nil {
		if err := ln.Close(); err != nil {
			firstErr = err
		}
	}
	if t.ownsNode && t.node != nil {
		if err := t.node.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

type meshAcceptedConn struct {
	net.Conn
	peer      mesh.PeerID
	doneCh    chan struct{}
	closeOnce sync.Once
}

func (c *meshAcceptedConn) PeerID() mesh.PeerID { return c.peer }
func (c *meshAcceptedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
func (c *meshAcceptedConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.Conn.Close()
		close(c.doneCh)
	})
	return err
}

type meshListener struct {
	transport *MeshTransport
	addr      net.Addr
	acceptCh  chan *meshAcceptedConn
	closedCh  chan struct{}
	closeOnce sync.Once
}

func (l *meshListener) handleInboundStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	nc, ok := stream.(net.Conn)
	if !ok {
		_ = stream.Close()
		return
	}
	wrapped := &meshAcceptedConn{Conn: nc, peer: peer, doneCh: make(chan struct{})}
	select {
	case l.acceptCh <- wrapped:
	case <-l.closedCh:
		_ = wrapped.Close()
		return
	case <-ctx.Done():
		_ = wrapped.Close()
		return
	}
	select {
	case <-wrapped.doneCh:
	case <-l.closedCh:
		_ = wrapped.Close()
	case <-ctx.Done():
		_ = wrapped.Close()
	}
}
func (l *meshListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.closedCh:
		return nil, net.ErrClosed
	}
}
func (l *meshListener) Close() error {
	l.closeOnce.Do(func() {
		l.transport.mu.Lock()
		zzIf(l.transport.listener == l, func() { l.transport.listener = nil })
		l.transport.mu.Unlock()
		l.transport.node.HandleStream(l.transport.streamKind, nil)
		close(l.closedCh)
		for {
			select {
			case c := <-l.acceptCh:
				_ = c.Close()
			default:
				return
			}
		}
	})
	return nil
}
func (l *meshListener) Addr() net.Addr { return l.addr }
