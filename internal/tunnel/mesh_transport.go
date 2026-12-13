package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"bot-hub/internal/mesh"
)

const defaultMeshAcceptQueue = 128

// MeshTransportOptions configures a QUIC P2P MeshTransport adapter for internal/tunnel.
type MeshTransportOptions struct {
	// Node wraps an existing *mesh.Node when non-nil (caller retains ownership on Close
	// unless OwnsNode is explicitly true).
	Node *mesh.Node
	// OwnsNode forces Close() to also close an externally provided Node.
	OwnsNode bool

	// Identity, StateDir, ListenAddr, Relay, Manifest, and IsRevoked are used when Node is nil.
	Identity   *mesh.Identity
	StateDir   string
	ListenAddr string
	Relay             mesh.RelayTransport
	Manifest          *mesh.ClusterManifest
	IsRevoked         func(mesh.PeerID) bool
	DirectDialTimeout time.Duration

	// StreamKind selects which multiplexed mesh stream kind carries tunnel connections.
	// Defaults to mesh.StreamControlRPC.
	StreamKind mesh.StreamKind
}

// MeshTransport adapts a userland QUIC mesh.Node into standard net.Listener and
// net.Conn dial primitives compatible with HTTP servers and tunnel.ServeForward.
type MeshTransport struct {
	node       *mesh.Node
	ownsNode   bool
	streamKind mesh.StreamKind

	mu       sync.Mutex
	listener *meshListener
	closed   bool
}

// NewMeshTransport constructs a MeshTransport backed by a userland QUIC mesh.Node.
func NewMeshTransport(opts MeshTransportOptions) (*MeshTransport, error) {
	kind := opts.StreamKind
	if kind == 0 {
		kind = mesh.StreamControlRPC
	}
	if !kind.IsValid() || kind == mesh.StreamPQCAuth {
		return nil, fmt.Errorf("invalid mesh transport stream kind: %s", kind)
	}

	node := opts.Node
	ownsNode := opts.OwnsNode
	if node == nil {
		var err error
		node, err = mesh.NewNode(mesh.NodeConfig{
			Identity:          opts.Identity,
			StateDir:          opts.StateDir,
			ListenAddr:        opts.ListenAddr,
			Relay:             opts.Relay,
			Manifest:          opts.Manifest,
			IsRevoked:         opts.IsRevoked,
			DirectDialTimeout: opts.DirectDialTimeout,
		})
		if err != nil {
			return nil, fmt.Errorf("start mesh transport node: %w", err)
		}
		ownsNode = true
	}
	RegisterTailcatUnderlayDialer(node)

	return &MeshTransport{
		node:       node,
		ownsNode:   ownsNode,
		streamKind: kind,
	}, nil
}

// Node returns the underlying *mesh.Node.
func (t *MeshTransport) Node() *mesh.Node { return t.node }

// PeerID returns this transport node's Ed25519 PeerID.
func (t *MeshTransport) PeerID() mesh.PeerID { return t.node.PeerID() }

// Addr returns the local UDP address bound by the mesh node.
func (t *MeshTransport) Addr() net.Addr { return t.node.LocalAddr() }

// Link returns the shareable mesh://<peerID>@<addr> link for this node.
func (t *MeshTransport) Link() string { return t.node.Link() }

// AddPeer registers one or more direct UDP endpoints for peer.
func (t *MeshTransport) AddPeer(peer mesh.PeerID, addrs ...string) {
	t.node.AddPeer(peer, addrs...)
}

func ParseMeshLink(raw string) (*mesh.PeerID, string, error) {
	return mesh.ParsePeerTarget(raw)
}

func ParseMeshLinkFull(raw string) (mesh.ParsedPeerTarget, error) {
	return mesh.ParsePeerTargetFull(raw)
}

func FormatMeshLink(peer mesh.PeerID, addr string) string {
	return mesh.FormatPeerLink(peer, addr)
}

func FormatMeshLinkWithRelay(peer mesh.PeerID, addr, relay string) string {
	return mesh.FormatPeerLinkWithRelay(peer, addr, relay)
}

func FormatMeshLinkWithOptions(peer mesh.PeerID, addr string, opts mesh.PeerLinkOptions) string {
	return mesh.FormatPeerLinkWithOptions(peer, addr, opts)
}

// Listen exposes incoming streams of the configured StreamKind as a standard net.Listener.
func (t *MeshTransport) Listen() (net.Listener, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, net.ErrClosed
	}
	if t.listener != nil {
		return nil, errors.New("mesh transport already listening")
	}

	ln := &meshListener{
		transport: t,
		addr:      t.node.LocalAddr(),
		acceptCh:  make(chan *meshAcceptedConn, defaultMeshAcceptQueue),
		closedCh:  make(chan struct{}),
	}
	t.listener = ln
	t.node.HandleStream(t.streamKind, ln.handleInboundStream)
	return ln, nil
}

// Dial connects to target (mesh://..., peerID@host:port, peerID, or host:port)
// and opens a multiplexed QUIC stream returned as a net.Conn.
func (t *MeshTransport) Dial(ctx context.Context, target string) (net.Conn, error) {
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
		return nil, net.ErrClosed
	}

	peer, err := t.node.DialTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	return t.DialPeer(ctx, peer)
}

// DialPeer opens a multiplexed QUIC stream to an authenticated peer and returns it as a net.Conn.
func (t *MeshTransport) DialPeer(ctx context.Context, peer mesh.PeerID) (net.Conn, error) {
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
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

// DialFunc returns a dial callback compatible with ServeForward and http.Transport.
func (t *MeshTransport) DialFunc(target string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		return t.Dial(ctx, target)
	}
}

// Close closes any active listener and (if owned) shuts down the underlying mesh.Node.
func (t *MeshTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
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
		return
	}
	wrapped := &meshAcceptedConn{
		Conn:   nc,
		peer:   peer,
		doneCh: make(chan struct{}),
	}
	select {
	case l.acceptCh <- wrapped:
	case <-l.closedCh:
		_ = wrapped.Close()
		return
	case <-ctx.Done():
		_ = wrapped.Close()
		return
	}

	// Keep the stream handler alive until the caller closes the accepted net.Conn
	// so Node.dispatchInboundStream does not prematurely close the stream.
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
		if l.transport.listener == l {
			l.transport.listener = nil
		}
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

func (l *meshListener) Addr() net.Addr {
	return l.addr
}
