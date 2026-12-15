package mesh

import (
	"bufio"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// StreamKind identifies the logical protocol carried on a multiplexed QUIC stream
// via a single leading byte written by the stream initiator.
type StreamKind byte

const (
	// StreamControlRPC carries control plane RPCs and built-in mesh ping probes.
	StreamControlRPC StreamKind = 0x01
	// StreamEventSync carries local-first event log Negentropy reconciliation streams.
	StreamEventSync StreamKind = 0x02
	// StreamAgentTurn carries remote subagent turn execution streams.
	StreamAgentTurn StreamKind = 0x03
	// StreamBlobCAS carries content-addressed blob fetch/serve streams.
	StreamBlobCAS StreamKind = 0x04
	// StreamGitPack carries anonymous Git snapshot pack/bundle streams.
	StreamGitPack StreamKind = 0x05
	// StreamSSH carries embedded SSH/SFTP/persistent-shell sessions over QUIC.
	StreamSSH StreamKind = 0x06
	// StreamPTY carries raw interactive PTY streams.
	StreamPTY    StreamKind = 0x07
	StreamHTTP      StreamKind = 0x08
	StreamPQCAuth   StreamKind = 0x09
	StreamEmbedding StreamKind = 0x0A
	StreamPortProxy StreamKind = 0x0B
	StreamTaskTrace StreamKind = 0x0C

	streamHeaderReadTimeout = 5 * time.Second

	errCodeNodeClosing     quic.ApplicationErrorCode = 0x00
	errCodePQCAuthFailed   quic.ApplicationErrorCode = 0x401
	errCodePeerRevoked     quic.ApplicationErrorCode = 0x403
	errCodeUnsupportedKind quic.StreamErrorCode      = 0x404
	errCodeInvalidHeader   quic.StreamErrorCode      = 0x400

	pingRequestLine  = "PEBBLE-PING\n"
	pingResponseLine = "PEBBLE-PONG\n"
)

var (
	// ErrNodeClosed indicates the mesh node has been shut down.
	ErrNodeClosed = errors.New("mesh node closed")
	// ErrUnknownPeer indicates no direct UDP address or relay fallback is available for the peer.
	ErrUnknownPeer = errors.New("unknown mesh peer endpoint")
	// ErrInvalidStreamKind indicates an unrecognized StreamKind byte.
	ErrInvalidStreamKind = errors.New("invalid mesh stream kind")
)

// String returns a human-readable name for the StreamKind.
func (k StreamKind) String() string {
	switch k {
	case StreamControlRPC:
		return "control_rpc"
	case StreamEventSync:
		return "event_sync"
	case StreamAgentTurn:
		return "agent_turn"
	case StreamBlobCAS:
		return "blob_cas"
	case StreamGitPack:
		return "git_pack"
	case StreamSSH:
		return "ssh"
	case StreamPTY:
		return "pty"
	case StreamHTTP:
		return "http"
	case StreamPQCAuth:
		return "pqc_auth"
	case StreamEmbedding:
		return "embedding"
	case StreamPortProxy:
		return "port_proxy"
	case StreamTaskTrace:
		return "task_trace"
	default:
		return fmt.Sprintf("unknown(0x%02x)", byte(k))
	}
}

// IsValid reports whether k is a known mesh stream kind.
func (k StreamKind) IsValid() bool {
	return k >= StreamControlRPC && k <= StreamTaskTrace
}

// StreamHandler processes an accepted inbound QUIC stream from an authenticated PeerID.
type StreamHandler func(ctx context.Context, peer PeerID, stream io.ReadWriteCloser)

// DatagramHandler processes an inbound decoded QUIC datagram from an authenticated PeerID.
type DatagramHandler func(peer PeerID, hdr DatagramHeader, payload []byte)

// MeshPeerAddr implements net.Addr for a multiplexed MeshStream.
type MeshPeerAddr struct {
	Peer       PeerID
	Underlying net.Addr
}

// Network implements net.Addr.
func (a MeshPeerAddr) Network() string {
	return "pebble-mesh"
}

// String implements net.Addr.
func (a MeshPeerAddr) String() string {
	if a.Underlying == nil {
		return a.Peer.ShortString()
	}
	return a.Peer.ShortString() + "@" + a.Underlying.String()
}

// MeshStream wraps a QUIC bidirectional stream and implements both io.ReadWriteCloser
// and net.Conn (plus CloseWrite for half-close protocols).
type MeshStream struct {
	stream    *quic.Stream
	conn      *quic.Conn
	peer      PeerID
	kind      StreamKind
	closeOnce sync.Once
	closeErr  error
}

var (
	_ io.ReadWriteCloser = (*MeshStream)(nil)
	_ net.Conn           = (*MeshStream)(nil)
)

// PeerID returns the verified Ed25519 PeerID of the remote peer.
func (s *MeshStream) PeerID() PeerID { return s.peer }

// Kind returns the multiplexed StreamKind negotiated for this stream.
func (s *MeshStream) Kind() StreamKind { return s.kind }

// StreamID returns the underlying QUIC stream ID.
func (s *MeshStream) StreamID() quic.StreamID { return s.stream.StreamID() }

// QUICStream exposes the underlying quic.Stream for advanced callers.
func (s *MeshStream) QUICStream() *quic.Stream { return s.stream }

// Read implements io.Reader / net.Conn.
func (s *MeshStream) Read(p []byte) (int, error) {
	return s.stream.Read(p)
}

// Write implements io.Writer / net.Conn.
func (s *MeshStream) Write(p []byte) (int, error) {
	return s.stream.Write(p)
}

// CloseWrite sends a clean QUIC FIN on the write half while keeping the read half open.
func (s *MeshStream) CloseWrite() error {
	return s.stream.Close()
}

// Close closes the write side (sending FIN for buffered writes) and cancels pending reads
// so blocked net.Conn readers unblock immediately.
func (s *MeshStream) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.stream.Close()
		s.stream.CancelRead(0)
	})
	return s.closeErr
}

// LocalAddr implements net.Conn.
func (s *MeshStream) LocalAddr() net.Addr {
	return s.conn.LocalAddr()
}

// RemoteAddr implements net.Conn.
func (s *MeshStream) RemoteAddr() net.Addr {
	return MeshPeerAddr{Peer: s.peer, Underlying: s.conn.RemoteAddr()}
}

// SetDeadline implements net.Conn.
func (s *MeshStream) SetDeadline(t time.Time) error {
	return s.stream.SetDeadline(t)
}

// SetReadDeadline implements net.Conn.
func (s *MeshStream) SetReadDeadline(t time.Time) error {
	return s.stream.SetReadDeadline(t)
}

// SetWriteDeadline implements net.Conn.
func (s *MeshStream) SetWriteDeadline(t time.Time) error {
	return s.stream.SetWriteDeadline(t)
}

// NodeConfig configures a userland QUIC mesh Node.
type NodeConfig struct {
	Identity          *Identity
	StateDir          string
	ListenAddr        string
	PacketConn        net.PacketConn
	Relay             RelayTransport
	Manifest          *ClusterManifest
	IsRevoked         func(PeerID) bool
	QUICConfig        *quic.Config
	ALPN              []string
	DialTimeout       time.Duration
	DirectDialTimeout time.Duration
}

type UnderlayDialer func(ctx context.Context, node *Node, peer PeerID, kind, target string) (UnderlayAddr, error)

type peerUnderlayRef struct {
	kind   string
	target string
}

type dialCall struct {
	done chan struct{}
	conn *quic.Conn
	err  error
}

// Node is a symmetric P2P QUIC mesh endpoint supporting Ed25519 mutual TLS,
// direct UDP + relay fallback via MagicConn, multiplexed typed streams,
// unreliable QUIC datagrams, connection pooling, and automatic reconnect.
type Node struct {
	id                *Identity
	magic             *MagicConn
	transport         *quic.Transport
	listener          *quic.Listener
	quicCfg           *quic.Config
	alpn              []string
	manifest          *ClusterManifest
	isRevokedHook     func(PeerID) bool
	dialTimeout       time.Duration
	directDialTimeout time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once

	mu                    sync.RWMutex
	relayInitMu           sync.Mutex
	closed                bool
	peerAddrs             map[PeerID][]string
	peerUnderlays         map[PeerID][]peerUnderlayRef
	underlayDialers       map[string]UnderlayDialer
	advertisedTailcatAddr string
	peerPQKeys            map[PeerID]*mldsa.PublicKey
	connSecurity          map[PeerID]ConnSecurityInfo
	conns                 map[PeerID]*quic.Conn
	allConns              map[*quic.Conn]struct{}
	dialing               map[PeerID]*dialCall
	handlers              map[StreamKind]StreamHandler
	dgramHandler          map[DatagramKind]DatagramHandler
}

// NewNode creates and starts a listening QUIC mesh Node.
func NewNode(cfg NodeConfig) (*Node, error) {
	id := cfg.Identity
	if id == nil {
		var err error
		if strings.TrimSpace(cfg.StateDir) != "" {
			id, err = LoadOrCreateIdentity(cfg.StateDir)
		} else {
			id, err = GenerateIdentity()
		}
		if err != nil {
			return nil, err
		}
	}

	magic, err := NewMagicConn(cfg.ListenAddr, cfg.PacketConn, cfg.Relay)
	if err != nil {
		return nil, err
	}

	var qcfg *quic.Config
	if cfg.QUICConfig != nil {
		qcfg = cfg.QUICConfig.Clone()
	} else {
		qcfg = DefaultQUICConfig()
	}
	qcfg.EnableDatagrams = true

	alpn := cfg.ALPN
	if len(alpn) == 0 {
		alpn = []string{ALPNProtocol}
	}
	dialTimeout := cfg.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	directTimeout := cfg.DirectDialTimeout
	if directTimeout <= 0 {
		directTimeout = 3 * time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	n := &Node{
		id:                id,
		magic:             magic,
		quicCfg:           qcfg,
		alpn:              append([]string(nil), alpn...),
		manifest:          cfg.Manifest,
		isRevokedHook:     cfg.IsRevoked,
		dialTimeout:       dialTimeout,
		directDialTimeout: directTimeout,
		ctx:               ctx,
		cancel:            cancel,
		peerAddrs:         make(map[PeerID][]string),
		peerUnderlays:     make(map[PeerID][]peerUnderlayRef),
		underlayDialers:   make(map[string]UnderlayDialer),
		peerPQKeys:        make(map[PeerID]*mldsa.PublicKey),
		connSecurity:      make(map[PeerID]ConnSecurityInfo),
		conns:             make(map[PeerID]*quic.Conn),
		allConns:          make(map[*quic.Conn]struct{}),
		dialing:           make(map[PeerID]*dialCall),
		handlers:          make(map[StreamKind]StreamHandler),
		dgramHandler:      make(map[DatagramKind]DatagramHandler),
	}

	// Register default lightweight ping handler on StreamControlRPC.
	// Callers can override StreamControlRPC via HandleStream.
	n.handlers[StreamControlRPC] = defaultControlPingHandler

	serverTLS, err := ServerTLSConfig(TLSOptions{
		Identity:  id,
		IsRevoked: n.isPeerRevoked,
		ALPN:      n.alpn,
	})
	if err != nil {
		cancel()
		_ = magic.Close()
		return nil, err
	}

	listenQCfg := qcfg.Clone()
	listenQCfg.GetConfigForClient = func(info *quic.ClientInfo) (*quic.Config, error) {
		var raddr net.Addr
		if info != nil {
			raddr = info.RemoteAddr
		}
		return n.quicConfigForAddr(raddr), nil
	}

	tr := &quic.Transport{Conn: magic}
	ln, err := tr.Listen(serverTLS, listenQCfg)
	if err != nil {
		cancel()
		_ = tr.Close()
		_ = magic.Close()
		return nil, fmt.Errorf("listen mesh quic: %w", err)
	}
	n.transport = tr
	n.listener = ln

	n.wg.Add(1)
	go n.acceptConnsLoop()

	return n, nil
}

// Identity returns the node's Ed25519 identity.
func (n *Node) Identity() *Identity { return n.id }

// PeerID returns the node's Ed25519 PeerID.
func (n *Node) PeerID() PeerID { return n.id.PeerID }

// LocalAddr returns the local UDP address bound by MagicConn.
func (n *Node) LocalAddr() net.Addr { return n.magic.LocalAddr() }

// MagicConn returns the node's underlying MagicConn.
func (n *Node) MagicConn() *MagicConn { return n.magic }

func (n *Node) Link() string {
	relayURL := ""
	if r := n.magic.Relay(); r != nil {
		relayURL = strings.TrimSpace(r.URL())
	}
	return FormatPeerLinkWithOptions(n.id.PeerID, n.LocalAddr().String(), PeerLinkOptions{
		Relay:       relayURL,
		TailcatAddr: n.AdvertisedTailcatAddr(),
	})
}

func (n *Node) SetAdvertisedTailcatAddr(addr string) {
	n.mu.Lock()
	n.advertisedTailcatAddr = strings.TrimSpace(addr)
	n.mu.Unlock()
}

func (n *Node) AdvertisedTailcatAddr() string {
	n.mu.RLock()
	addr := n.advertisedTailcatAddr
	n.mu.RUnlock()
	return addr
}

func (n *Node) RegisterUnderlayDialer(kind string, fn UnderlayDialer) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return
	}
	n.mu.Lock()
	if fn == nil {
		delete(n.underlayDialers, k)
	} else {
		n.underlayDialers[k] = fn
	}
	n.mu.Unlock()
}

func (n *Node) AddPeerUnderlay(peer PeerID, kind, target string) {
	k := strings.ToLower(strings.TrimSpace(kind))
	t := strings.TrimSpace(target)
	if peer.IsZero() || k == "" || t == "" {
		return
	}
	ref := peerUnderlayRef{kind: k, target: t}
	n.mu.Lock()
	defer n.mu.Unlock()
	existing := n.peerUnderlays[peer]
	for _, item := range existing {
		if item == ref {
			return
		}
	}
	n.peerUnderlays[peer] = append(existing, ref)
}

func (n *Node) PinPeerPQPublicKey(peer PeerID, pub *mldsa.PublicKey) error {
	if peer.IsZero() {
		return ErrInvalidPeerID
	}
	if pub == nil {
		return fmt.Errorf("%w: nil ML-DSA-65 public key", ErrPQCAuthFailed)
	}
	n.mu.Lock()
	n.peerPQKeys[peer] = pub
	n.mu.Unlock()
	return nil
}

func (n *Node) PeerPQPublicKey(peer PeerID) (*mldsa.PublicKey, bool) {
	n.mu.RLock()
	pub, ok := n.peerPQKeys[peer]
	n.mu.RUnlock()
	return pub, ok
}

func (n *Node) PeerSecurityInfo(peer PeerID) (ConnSecurityInfo, bool) {
	n.mu.RLock()
	info, ok := n.connSecurity[peer]
	n.mu.RUnlock()
	return info, ok
}

func (n *Node) quicConfigForAddr(addr net.Addr) *quic.Config {
	maxPkt := n.magic.UnderlayMaxPacketSize(addr)
	if maxPkt > 0 && maxPkt < 1280 {
		cfg := n.quicCfg.Clone()
		cfg.InitialPacketSize = 1200
		cfg.DisablePathMTUDiscovery = true
		return cfg
	}
	return n.quicCfg
}

func (n *Node) isPeerRevoked(peer PeerID) bool {
	if n.manifest != nil && n.manifest.IsRevoked(peer) {
		return true
	}
	if n.isRevokedHook != nil && n.isRevokedHook(peer) {
		return true
	}
	return false
}

// HandleStream registers a handler for incoming QUIC streams of the given StreamKind.
// Passing fn == nil unregisters the handler for kind.
func (n *Node) HandleStream(kind StreamKind, fn StreamHandler) {
	n.mu.Lock()
	if fn == nil {
		delete(n.handlers, kind)
	} else {
		n.handlers[kind] = fn
	}
	n.mu.Unlock()
}

// HandleDatagram registers a handler for incoming decoded QUIC datagrams of the given DatagramKind.
// Passing fn == nil unregisters the handler for kind.
func (n *Node) HandleDatagram(kind DatagramKind, fn DatagramHandler) {
	n.mu.Lock()
	if fn == nil {
		delete(n.dgramHandler, kind)
	} else {
		n.dgramHandler[kind] = fn
	}
	n.mu.Unlock()
}

// AddPeer registers one or more direct UDP endpoints for peer.
func (n *Node) AddPeer(peer PeerID, addrs ...string) {
	if peer.IsZero() {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	existing := n.peerAddrs[peer]
	seen := make(map[string]struct{}, len(existing))
	for _, a := range existing {
		seen[a] = struct{}{}
	}
	for _, raw := range addrs {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		if _, ok := seen[a]; !ok {
			existing = append(existing, a)
			seen[a] = struct{}{}
		}
	}
	n.peerAddrs[peer] = existing
}

// RemovePeer removes registered endpoints for peer and closes any pooled connection.
func (n *Node) RemovePeer(peer PeerID) {
	n.mu.Lock()
	delete(n.peerAddrs, peer)
	delete(n.peerUnderlays, peer)
	n.mu.Unlock()
	n.DisconnectPeer(peer)
}

// PeerAddrs returns the known direct UDP addresses for peer.
func (n *Node) PeerAddrs(peer PeerID) []string {
	n.mu.RLock()
	addrs := append([]string(nil), n.peerAddrs[peer]...)
	n.mu.RUnlock()
	return addrs
}

// ConnectedPeers returns the PeerIDs currently in the active connection pool.
func (n *Node) ConnectedPeers() []PeerID {
	n.mu.RLock()
	defer n.mu.RUnlock()
	out := make([]PeerID, 0, len(n.conns))
	for p, c := range n.conns {
		if c != nil && c.Context().Err() == nil {
			out = append(out, p)
		}
	}
	return out
}

// DisconnectPeer closes and evicts the pooled connection to peer, if any.
func (n *Node) DisconnectPeer(peer PeerID) {
	n.mu.Lock()
	conn := n.conns[peer]
	delete(n.conns, peer)
	n.mu.Unlock()
	if conn != nil {
		_ = conn.CloseWithError(errCodeNodeClosing, "peer disconnected")
	}
}

func (n *Node) DialTarget(ctx context.Context, target string) (PeerID, error) {
	parsed, err := ParsePeerTargetFull(target)
	if err != nil {
		return ZeroPeerID, err
	}
	if parsed.Relay != "" && n.magic.Relay() == nil {
		n.relayInitMu.Lock()
		if n.magic.Relay() == nil && n.ctx.Err() == nil {
			rc, rerr := DialRelay(ctx, n.id.PeerID, parsed.Relay, "")
			if rerr == nil {
				if n.ctx.Err() != nil {
					_ = rc.Close()
				} else {
					n.magic.SetRelay(rc)
				}
			} else if parsed.Addr == "" {
				n.relayInitMu.Unlock()
				return ZeroPeerID, rerr
			}
		}
		n.relayInitMu.Unlock()
	}
	if parsed.Peer != nil && !parsed.Peer.IsZero() {
		if parsed.Addr != "" {
			n.AddPeer(*parsed.Peer, parsed.Addr)
		}
		if parsed.TailcatAddr != "" {
			n.AddPeerUnderlay(*parsed.Peer, "tailcat", parsed.TailcatAddr)
		}
		if _, err := n.DialPeer(ctx, *parsed.Peer); err != nil {
			return ZeroPeerID, err
		}
		return *parsed.Peer, nil
	}
	if parsed.Addr != "" {
		return n.DialAddr(ctx, parsed.Addr, nil)
	}
	return ZeroPeerID, ErrUnknownPeer
}

// DialAddr dials a remote peer at UDP address addr, optionally pinning expectedPeer,
// registers the verified PeerID in the pool, and returns it.
func (n *Node) DialAddr(ctx context.Context, addr string, expectedPeer *PeerID) (PeerID, error) {
	n.mu.RLock()
	closed := n.closed
	n.mu.RUnlock()
	if closed {
		return ZeroPeerID, ErrNodeClosed
	}
	if expectedPeer != nil && !expectedPeer.IsZero() {
		if n.isPeerRevoked(*expectedPeer) {
			return ZeroPeerID, fmt.Errorf("%w: %s", ErrPeerRevoked, expectedPeer.ShortString())
		}
		if existing := n.getPooledConn(*expectedPeer); existing != nil {
			n.AddPeer(*expectedPeer, addr)
			return *expectedPeer, nil
		}
	}

	udpAddr, err := net.ResolveUDPAddr("udp", strings.TrimSpace(addr))
	if err != nil {
		return ZeroPeerID, fmt.Errorf("resolve mesh peer addr %q: %w", addr, err)
	}
	clientTLS, err := ClientTLSConfig(TLSOptions{
		Identity:     n.id,
		ExpectedPeer: expectedPeer,
		IsRevoked:    n.isPeerRevoked,
		ALPN:         n.alpn,
	})
	if err != nil {
		return ZeroPeerID, err
	}

	dctx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dctx, cancel = context.WithTimeout(ctx, n.dialTimeout)
		defer cancel()
	}

	peerID, conn, err := n.dialAndAttest(dctx, udpAddr, clientTLS, expectedPeer)
	if err != nil {
		return ZeroPeerID, err
	}

	n.AddPeer(peerID, addr)
	n.registerConn(peerID, conn)
	return peerID, nil
}

// DialPeer returns an active pooled QUIC connection to peer, establishing one via
// direct UDP endpoints or falling back to the configured RelayTransport.
func (n *Node) DialPeer(ctx context.Context, peer PeerID) (*quic.Conn, error) {
	if peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	if n.isPeerRevoked(peer) {
		return nil, fmt.Errorf("%w: %s", ErrPeerRevoked, peer.ShortString())
	}

	for {
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			return nil, ErrNodeClosed
		}
		if existing := n.conns[peer]; existing != nil && existing.Context().Err() == nil {
			n.mu.Unlock()
			return existing, nil
		}
		if call, inFlight := n.dialing[peer]; inFlight {
			n.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil {
					return nil, call.err
				}
				if call.conn != nil && call.conn.Context().Err() == nil {
					return call.conn, nil
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &dialCall{done: make(chan struct{})}
		n.dialing[peer] = call
		addrs := append([]string(nil), n.peerAddrs[peer]...)
		underlays := append([]peerUnderlayRef(nil), n.peerUnderlays[peer]...)
		n.mu.Unlock()

		conn, err := n.dialPeerFresh(ctx, peer, addrs, underlays)

		n.mu.Lock()
		delete(n.dialing, peer)
		call.conn = conn
		call.err = err
		close(call.done)
		n.mu.Unlock()

		if err != nil {
			return nil, err
		}
		return conn, nil
	}
}

func isFatalSecurityDialErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrPeerRevoked) ||
		errors.Is(err, ErrPeerMismatch) ||
		errors.Is(err, ErrPQCKeyMismatch) ||
		errors.Is(err, ErrPostQuantumKEXRequired) ||
		strings.Contains(strings.ToLower(err.Error()), "bad certificate")
}

func (n *Node) verifyAndRecordPeerPQKey(peer PeerID, pub *mldsa.PublicKey, tlsState tls.ConnectionState) error {
	if peer.IsZero() {
		return ErrInvalidPeerID
	}
	if pub == nil {
		return fmt.Errorf("%w: missing peer ML-DSA-65 public key", ErrPQCAuthFailed)
	}
	n.mu.Lock()
	if existing := n.peerPQKeys[peer]; existing != nil && !existing.Equal(pub) {
		n.mu.Unlock()
		return fmt.Errorf("%w: peer %s", ErrPQCKeyMismatch, peer.ShortString())
	}
	n.peerPQKeys[peer] = pub
	n.connSecurity[peer] = ConnSecurityInfo{
		CurveID:           tlsState.CurveID,
		KEX:               CurveIDName(tlsState.CurveID),
		PostQuantumKEX:    IsPostQuantumCurveID(tlsState.CurveID),
		IdentityAuth:      "Ed25519+ML-DSA-65",
		HybridPQAuth:      true,
		PQAlgorithm:       PQSignatureAlgorithm,
		PeerPQFingerprint: pqPublicKeyFingerprint(pub),
	}
	n.mu.Unlock()
	return nil
}

func (n *Node) performClientPQCAttestation(ctx context.Context, peer PeerID, conn *quic.Conn) error {
	tlsState := conn.ConnectionState().TLS
	if err := VerifyPostQuantumTLSState(tlsState); err != nil {
		return err
	}
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	if err != nil {
		return fmt.Errorf("%w: export keying material: %v", ErrPQCAuthFailed, err)
	}
	cliMsg, err := buildPQCAttestMessage(n.id, "client", ekm, peer)
	if err != nil {
		return err
	}

	authCtx, cancel := context.WithTimeout(ctx, pqcAuthTimeout)
	defer cancel()

	st, err := conn.OpenStreamSync(authCtx)
	if err != nil {
		return fmt.Errorf("%w: open attestation stream: %v", ErrPQCAuthFailed, err)
	}
	if dl, ok := authCtx.Deadline(); ok {
		_ = st.SetDeadline(dl)
	}
	if _, err := st.Write([]byte{byte(StreamPQCAuth)}); err != nil {
		st.CancelRead(0)
		st.CancelWrite(0)
		return fmt.Errorf("%w: write stream kind: %v", ErrPQCAuthFailed, err)
	}
	if err := writePQCAttestMessage(st, cliMsg); err != nil {
		st.CancelRead(0)
		st.CancelWrite(0)
		return fmt.Errorf("%w: write attestation: %v", ErrPQCAuthFailed, err)
	}
	if err := st.Close(); err != nil {
		st.CancelRead(0)
		return fmt.Errorf("%w: close attestation stream: %v", ErrPQCAuthFailed, err)
	}
	srvMsg, err := readPQCAttestMessage(st)
	st.CancelRead(0)
	if err != nil {
		return err
	}
	srvPQPub, err := verifyPQCAttestMessage(srvMsg, "server", ekm, peer, n.id.PeerID)
	if err != nil {
		return err
	}
	return n.verifyAndRecordPeerPQKey(peer, srvPQPub, tlsState)
}

func (n *Node) dialAndAttest(ctx context.Context, addr net.Addr, tlsCfg *tls.Config, expected *PeerID) (PeerID, *quic.Conn, error) {
	conn, err := n.transport.Dial(ctx, addr, tlsCfg, n.quicConfigForAddr(addr))
	if err != nil {
		return ZeroPeerID, nil, err
	}
	peerID, err := PeerIDFromTLSState(conn.ConnectionState().TLS)
	if err != nil {
		_ = conn.CloseWithError(errCodePeerRevoked, "invalid peer certificate")
		return ZeroPeerID, nil, err
	}
	if expected != nil && !expected.IsZero() && peerID != *expected {
		_ = conn.CloseWithError(errCodePeerRevoked, "peer id mismatch")
		return ZeroPeerID, nil, fmt.Errorf("%w: got %s, expected %s", ErrPeerMismatch, peerID.ShortString(), expected.ShortString())
	}
	if n.isPeerRevoked(peerID) {
		_ = conn.CloseWithError(errCodePeerRevoked, "peer revoked")
		return ZeroPeerID, nil, fmt.Errorf("%w: %s", ErrPeerRevoked, peerID.ShortString())
	}
	if err := n.performClientPQCAttestation(ctx, peerID, conn); err != nil {
		_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation failed")
		return ZeroPeerID, nil, err
	}
	return peerID, conn, nil
}

func (n *Node) dialPeerFresh(ctx context.Context, peer PeerID, addrs []string, underlays []peerUnderlayRef) (*quic.Conn, error) {
	relay := n.magic.Relay()
	hasFallback := len(underlays) > 0 || relay != nil
	if len(addrs) == 0 && !hasFallback {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}

	clientTLS, err := ClientTLSConfig(TLSOptions{
		Identity:     n.id,
		ExpectedPeer: &peer,
		IsRevoked:    n.isPeerRevoked,
		ALPN:         n.alpn,
	})
	if err != nil {
		return nil, err
	}

	dctx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialTimeout := n.dialTimeout
		if len(underlays) > 0 && dialTimeout < 20*time.Second {
			dialTimeout = 20 * time.Second
		}
		dctx, cancel = context.WithTimeout(ctx, dialTimeout)
		defer cancel()
	}

	var lastErr error
	for _, rawAddr := range addrs {
		udpAddr, rerr := net.ResolveUDPAddr("udp", rawAddr)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		attemptCtx := dctx
		var attemptCancel context.CancelFunc
		if hasFallback {
			attemptCtx, attemptCancel = context.WithTimeout(dctx, n.directDialTimeout)
		}
		_, conn, derr := n.dialAndAttest(attemptCtx, udpAddr, clientTLS, &peer)
		if attemptCancel != nil {
			attemptCancel()
		}
		if derr == nil {
			n.registerConn(peer, conn)
			return conn, nil
		}
		lastErr = derr
		if isFatalSecurityDialErr(derr) || ctx.Err() != nil {
			return nil, derr
		}
	}

	for _, u := range underlays {
		n.mu.RLock()
		dialer := n.underlayDialers[u.kind]
		n.mu.RUnlock()
		if dialer == nil {
			lastErr = fmt.Errorf("no underlay dialer registered for %q", u.kind)
			continue
		}
		uaddr, uerr := dialer(dctx, n, peer, u.kind, u.target)
		if uerr != nil {
			lastErr = uerr
			if ctx.Err() != nil {
				return nil, uerr
			}
			continue
		}
		_, conn, derr := n.dialAndAttest(dctx, uaddr, clientTLS, &peer)
		if derr == nil {
			n.registerConn(peer, conn)
			return conn, nil
		}
		n.magic.ReleaseUnderlayAddr(uaddr)
		lastErr = derr
		if isFatalSecurityDialErr(derr) || ctx.Err() != nil {
			return nil, derr
		}
	}

	if relay != nil {
		raddr := RelayAddr{Peer: peer, RelayURL: relay.URL()}
		_, conn, derr := n.dialAndAttest(dctx, raddr, clientTLS, &peer)
		if derr == nil {
			n.registerConn(peer, conn)
			return conn, nil
		}
		lastErr = derr
	}

	if lastErr == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}
	return nil, lastErr
}

func (n *Node) getPooledConn(peer PeerID) *quic.Conn {
	n.mu.RLock()
	conn := n.conns[peer]
	n.mu.RUnlock()
	if conn != nil && conn.Context().Err() == nil {
		return conn
	}
	return nil
}

func (n *Node) registerConn(peer PeerID, conn *quic.Conn) {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		_ = conn.CloseWithError(errCodeNodeClosing, "node closing")
		return
	}
	n.conns[peer] = conn
	n.allConns[conn] = struct{}{}
	n.mu.Unlock()

	n.wg.Add(2)
	go n.acceptStreamsLoop(peer, conn)
	go n.acceptDatagramsLoop(peer, conn)
}

func (n *Node) evictConn(peer PeerID, conn *quic.Conn) {
	n.mu.Lock()
	if n.conns[peer] == conn {
		delete(n.conns, peer)
	}
	delete(n.allConns, conn)
	n.mu.Unlock()
}

func (n *Node) acceptConnsLoop() {
	defer n.wg.Done()
	for {
		conn, err := n.listener.Accept(n.ctx)
		if err != nil {
			return
		}
		tlsState := conn.ConnectionState().TLS
		peerID, perr := PeerIDFromTLSState(tlsState)
		if perr != nil || n.isPeerRevoked(peerID) {
			_ = conn.CloseWithError(errCodePeerRevoked, "unauthorized peer")
			continue
		}
		if qerr := VerifyPostQuantumTLSState(tlsState); qerr != nil {
			_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum key exchange required")
			continue
		}
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			_ = conn.CloseWithError(errCodeNodeClosing, "node closing")
			continue
		}
		n.allConns[conn] = struct{}{}
		n.mu.Unlock()

		n.wg.Add(1)
		go n.admitInboundConn(peerID, conn)
	}
}

func (n *Node) admitInboundConn(peer PeerID, conn *quic.Conn) {
	defer n.wg.Done()
	admitted := false
	defer func() {
		if !admitted {
			n.mu.Lock()
			delete(n.allConns, conn)
			n.mu.Unlock()
			_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation failed")
		}
	}()

	authCtx, cancel := context.WithTimeout(n.ctx, pqcAuthTimeout)
	defer cancel()

	st, err := conn.AcceptStream(authCtx)
	if err != nil {
		return
	}
	if dl, ok := authCtx.Deadline(); ok {
		_ = st.SetDeadline(dl)
	}
	var hdr [1]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil || StreamKind(hdr[0]) != StreamPQCAuth {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	cliMsg, err := readPQCAttestMessage(st)
	if err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	tlsState := conn.ConnectionState().TLS
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	if err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	cliPQPub, err := verifyPQCAttestMessage(cliMsg, "client", ekm, peer, n.id.PeerID)
	if err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	srvMsg, err := buildPQCAttestMessage(n.id, "server", ekm, peer)
	if err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	if err := n.verifyAndRecordPeerPQKey(peer, cliPQPub, tlsState); err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	if ua, ok := conn.RemoteAddr().(*net.UDPAddr); ok && ua != nil {
		n.AddPeer(peer, ua.String())
	}
	admitted = true
	n.registerConn(peer, conn)
	if err := writePQCAttestMessage(st, srvMsg); err != nil {
		n.evictConn(peer, conn)
		_ = conn.CloseWithError(errCodePQCAuthFailed, "write pqc attestation failed")
		return
	}
	_ = st.SetDeadline(time.Time{})
	_ = st.Close()
}

func (n *Node) acceptStreamsLoop(peer PeerID, conn *quic.Conn) {
	defer n.wg.Done()
	defer n.evictConn(peer, conn)

	connCtx := conn.Context()
	for {
		qstream, err := conn.AcceptStream(connCtx)
		if err != nil {
			return
		}
		if n.isPeerRevoked(peer) {
			_ = conn.CloseWithError(errCodePeerRevoked, "peer revoked")
			return
		}
		n.wg.Add(1)
		go func(st *quic.Stream) {
			defer n.wg.Done()
			n.dispatchInboundStream(connCtx, peer, conn, st)
		}(qstream)
	}
}

func (n *Node) dispatchInboundStream(connCtx context.Context, peer PeerID, conn *quic.Conn, st *quic.Stream) {
	_ = st.SetReadDeadline(time.Now().Add(streamHeaderReadTimeout))
	var hdr [1]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	_ = st.SetReadDeadline(time.Time{})

	kind := StreamKind(hdr[0])
	if !kind.IsValid() || kind == StreamPQCAuth {
		st.CancelRead(errCodeUnsupportedKind)
		st.CancelWrite(errCodeUnsupportedKind)
		return
	}
	if n.isPeerRevoked(peer) {
		st.CancelRead(quic.StreamErrorCode(errCodePeerRevoked))
		st.CancelWrite(quic.StreamErrorCode(errCodePeerRevoked))
		_ = conn.CloseWithError(errCodePeerRevoked, "peer revoked")
		return
	}

	n.mu.RLock()
	handler := n.handlers[kind]
	n.mu.RUnlock()
	if handler == nil {
		st.CancelRead(errCodeUnsupportedKind)
		st.CancelWrite(errCodeUnsupportedKind)
		return
	}

	ms := &MeshStream{
		stream: st,
		conn:   conn,
		peer:   peer,
		kind:   kind,
	}
	defer func() { _ = ms.Close() }()
	handler(connCtx, peer, ms)
}

func (n *Node) acceptDatagramsLoop(peer PeerID, conn *quic.Conn) {
	defer n.wg.Done()
	connCtx := conn.Context()
	for {
		raw, err := conn.ReceiveDatagram(connCtx)
		if err != nil {
			return
		}
		if n.isPeerRevoked(peer) {
			_ = conn.CloseWithError(errCodePeerRevoked, "peer revoked")
			return
		}
		hdr, payload, derr := DecodeDatagram(raw)
		if derr != nil {
			continue
		}
		n.mu.RLock()
		handler := n.dgramHandler[hdr.Kind]
		n.mu.RUnlock()
		if handler != nil {
			// Defensive copy so handler can retain payload safely.
			cp := make([]byte, len(payload))
			copy(cp, payload)
			handler(peer, hdr, cp)
		}
	}
}

// OpenStream opens a multiplexed QUIC stream of the given StreamKind to peer,
// reusing an existing pooled connection or automatically reconnecting once if stale.
func (n *Node) OpenStream(ctx context.Context, peer PeerID, kind StreamKind) (io.ReadWriteCloser, error) {
	if !kind.IsValid() || kind == StreamPQCAuth {
		return nil, fmt.Errorf("%w: 0x%02x", ErrInvalidStreamKind, byte(kind))
	}
	if peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	if n.isPeerRevoked(peer) {
		return nil, fmt.Errorf("%w: %s", ErrPeerRevoked, peer.ShortString())
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		conn, err := n.DialPeer(ctx, peer)
		if err != nil {
			return nil, err
		}
		st, err := conn.OpenStreamSync(ctx)
		if err == nil {
			if _, werr := st.Write([]byte{byte(kind)}); werr == nil {
				return &MeshStream{
					stream: st,
					conn:   conn,
					peer:   peer,
					kind:   kind,
				}, nil
			} else {
				st.CancelRead(0)
				st.CancelWrite(0)
				err = werr
			}
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, err
		}
		// Evict stale connection and attempt one clean reconnect.
		n.evictConn(peer, conn)
		_ = conn.CloseWithError(errCodeNodeClosing, "reconnecting stale connection")
	}
	return nil, lastErr
}

// SendDatagram transmits a pre-encoded wire datagram packet to peer over QUIC RFC 9221 datagrams.
func (n *Node) SendDatagram(ctx context.Context, peer PeerID, raw []byte) error {
	if len(raw) < DatagramHeaderSize || len(raw) > MaxDatagramSize {
		return fmt.Errorf("%w: size %d out of bounds [%d,%d]", ErrInvalidDatagram, len(raw), DatagramHeaderSize, MaxDatagramSize)
	}
	if n.isPeerRevoked(peer) {
		return fmt.Errorf("%w: %s", ErrPeerRevoked, peer.ShortString())
	}
	conn, err := n.DialPeer(ctx, peer)
	if err != nil {
		return err
	}
	if err := conn.SendDatagram(raw); err != nil {
		if ctx.Err() != nil {
			return err
		}
		// Retry once if the pooled connection died.
		if conn.Context().Err() != nil {
			n.evictConn(peer, conn)
			conn2, derr := n.DialPeer(ctx, peer)
			if derr != nil {
				return err
			}
			return conn2.SendDatagram(raw)
		}
		return err
	}
	return nil
}

// SendVideoNALU fragments a video NALU frame and sends each fragment as a QUIC datagram.
func (n *Node) SendVideoNALU(ctx context.Context, peer PeerID, displaySlot uint16, frameID uint32, keyframe bool, nalu []byte) error {
	var flags uint8
	if keyframe {
		flags |= DatagramFlagKeyframe
	}
	return n.sendFragmentedDatagram(ctx, peer, DatagramVideoNALU, frameID, flags, displaySlot, nalu)
}

// SendInputEvent fragments (if needed) and sends a remote HID input event over QUIC datagrams.
func (n *Node) SendInputEvent(ctx context.Context, peer PeerID, displaySlot uint16, seq uint32, payload []byte) error {
	return n.sendFragmentedDatagram(ctx, peer, DatagramInputEvent, seq, 0, displaySlot, payload)
}

func (n *Node) sendFragmentedDatagram(ctx context.Context, peer PeerID, kind DatagramKind, frameID uint32, flags uint8, displaySlot uint16, payload []byte) error {
	maxPayload := MaxDatagramPayload
	for attempt := 0; attempt < 2; attempt++ {
		pkts, err := FragmentDatagram(kind, frameID, flags, displaySlot, payload, maxPayload)
		if err != nil {
			return err
		}
		var tooLarge *quic.DatagramTooLargeError
		retry := false
		for _, pkt := range pkts {
			err := n.SendDatagram(ctx, peer, pkt)
			if err == nil {
				continue
			}
			if attempt == 0 && errors.As(err, &tooLarge) && tooLarge.MaxDatagramPayloadSize > DatagramHeaderSize {
				adapted := int(tooLarge.MaxDatagramPayloadSize) - DatagramHeaderSize
				if adapted < maxPayload {
					maxPayload = adapted
					retry = true
					break
				}
			}
			return err
		}
		if !retry {
			return nil
		}
	}
	return ErrDatagramTooLarge
}

// SendVideoPLI sends a Picture Loss Indication datagram requesting a keyframe for displaySlot.
func (n *Node) SendVideoPLI(ctx context.Context, peer PeerID, displaySlot uint16, lostFrameID uint32) error {
	pkt, err := EncodeDatagram(DatagramHeader{
		Kind:        DatagramVideoPLI,
		FrameID:     lostFrameID,
		FragIdx:     0,
		FragTotal:   1,
		Flags:       0,
		DisplaySlot: displaySlot,
	}, nil)
	if err != nil {
		return err
	}
	return n.SendDatagram(ctx, peer, pkt)
}

// Ping measures round-trip latency to peer over StreamControlRPC.
func (n *Node) Ping(ctx context.Context, peer PeerID) (time.Duration, error) {
	start := time.Now()
	stream, err := n.OpenStream(ctx, peer, StreamControlRPC)
	if err != nil {
		return 0, err
	}
	defer func() { _ = stream.Close() }()

	if dl, ok := ctx.Deadline(); ok {
		if dc, ok := stream.(interface{ SetDeadline(time.Time) error }); ok {
			_ = dc.SetDeadline(dl)
		}
	}
	if _, err := io.WriteString(stream, pingRequestLine); err != nil {
		return 0, fmt.Errorf("write mesh ping: %w", err)
	}
	line, err := bufio.NewReader(stream).ReadString('\n')
	if err != nil {
		return 0, fmt.Errorf("read mesh pong: %w", err)
	}
	if line != pingResponseLine {
		return 0, fmt.Errorf("unexpected mesh ping response %q", strings.TrimSpace(line))
	}
	return time.Since(start), nil
}

func defaultControlPingHandler(_ context.Context, _ PeerID, stream io.ReadWriteCloser) {
	r := bufio.NewReader(stream)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if line != pingRequestLine {
			return
		}
		if _, err := io.WriteString(stream, pingResponseLine); err != nil {
			return
		}
	}
}

// Close shuts down the QUIC listener, all active peer connections, the transport, and MagicConn.
func (n *Node) Close() error {
	var firstErr error
	n.closeOnce.Do(func() {
		n.mu.Lock()
		n.closed = true
		conns := make([]*quic.Conn, 0, len(n.allConns))
		for c := range n.allConns {
			conns = append(conns, c)
		}
		n.conns = make(map[PeerID]*quic.Conn)
		n.allConns = make(map[*quic.Conn]struct{})
		n.mu.Unlock()

		n.cancel()
		if n.listener != nil {
			if err := n.listener.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		for _, c := range conns {
			_ = c.CloseWithError(errCodeNodeClosing, "node closing")
		}
		if n.transport != nil {
			if err := n.transport.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if n.magic != nil {
			if err := n.magic.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		n.wg.Wait()
	})
	return firstErr
}
