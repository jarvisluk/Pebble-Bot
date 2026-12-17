package mesh

import (
	"bufio"
	"cmp"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/quic-go/quic-go"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type StreamKind byte

const StreamControlRPC, StreamEventSync, StreamAgentTurn, StreamBlobCAS, StreamGitPack, StreamSSH, StreamPTY, StreamHTTP, StreamPQCAuth, StreamEmbedding, StreamPortProxy, StreamTaskTrace, StreamDesktopVideo, StreamDiagLog, StreamProjectRPC StreamKind = 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F
const streamHeaderReadTimeout = 5 * time.Second
const maxPendingPrePQCStreams = 8
const errCodeNodeClosing, errCodePQCAuthFailed, errCodePeerRevoked quic.ApplicationErrorCode = 0x00, 0x401, 0x403
const errCodeUnsupportedKind, errCodeInvalidHeader quic.StreamErrorCode = 0x404, 0x400
const pingRequestLine, pingResponseLine = "PEBBLE-PING\n", "PEBBLE-PONG\n"

var ErrNodeClosed, ErrUnknownPeer, ErrInvalidStreamKind = errors.New("mesh node closed"), errors.New("unknown mesh peer endpoint"), errors.New("invalid mesh stream kind")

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
	case StreamDesktopVideo:
		return "desktop_video"
	case StreamDiagLog:
		return "diag_log"
	case StreamProjectRPC:
		return "project_rpc"
	default:
		return fmt.Sprintf("unknown(0x%02x)", byte(k))
	}
}
func (k StreamKind) IsValid() bool { return k >= StreamControlRPC && k <= StreamProjectRPC }

type StreamHandler func(ctx context.Context, peer PeerID, stream io.ReadWriteCloser)
type DatagramHandler func(peer PeerID, hdr DatagramHeader, payload []byte)
type MeshPeerAddr struct {
	Peer       PeerID
	Underlying net.Addr
}

func (a MeshPeerAddr) Network() string { return "pebble-mesh" }
func (a MeshPeerAddr) String() string {
	if a.Underlying == nil {
		return a.Peer.ShortString()
	}
	return a.Peer.ShortString() + "@" + a.Underlying.String()
}

var streamKindHeaderBytes = func() (tbl [256][1]byte) {
	for i := range tbl {
		tbl[i][0] = byte(i)
	}
	return tbl
}()

type connPQCState struct {
	done           chan struct{}
	once           sync.Once
	err            error
	passed         atomic.Bool
	inboundStarted atomic.Bool
	pendingStreams atomic.Int32
}

func newConnPQCState() *connPQCState {
	return &connPQCState{done: make(chan struct{})}
}

func (s *connPQCState) finish(err error) {
	s.once.Do(func() {
		s.err = err
		if err == nil {
			s.passed.Store(true)
		}
		close(s.done)
	})
}

func (s *connPQCState) wait(ctx context.Context) error {
	if s.passed.Load() {
		return nil
	}
	select {
	case <-s.done:
		return s.err
	default:
	}
	select {
	case <-s.done:
		return s.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type MeshStream struct {
	node            *Node
	stream          *quic.Stream
	conn            *quic.Conn
	peer            PeerID
	kind            StreamKind
	pqc             *connPQCState
	closedCh        chan struct{}
	lastSteerNano   atomic.Int64
	deadlineMu      sync.Mutex
	readDeadline    time.Time
	closeOnce       sync.Once
	closeErr        error
}

var _ io.ReadWriteCloser = (*MeshStream)(nil)
var _ net.Conn = (*MeshStream)(nil)

func (s *MeshStream) PeerID() PeerID           { return s.peer }
func (s *MeshStream) Kind() StreamKind         { return s.kind }
func (s *MeshStream) StreamID() quic.StreamID  { return s.stream.StreamID() }
func (s *MeshStream) QUICStream() *quic.Stream { return s.stream }
func (s *MeshStream) waitPQCRead() error {
	if s.pqc == nil || s.pqc.passed.Load() {
		return nil
	}
	select {
	case <-s.pqc.done:
		return s.pqc.err
	default:
	}
	s.deadlineMu.Lock()
	dl := s.readDeadline
	s.deadlineMu.Unlock()
	var timer *time.Timer
	var timerCh <-chan time.Time
	if !dl.IsZero() {
		rem := time.Until(dl)
		if rem <= 0 {
			return os.ErrDeadlineExceeded
		}
		timer = time.NewTimer(rem)
		defer timer.Stop()
		timerCh = timer.C
	}
	select {
	case <-s.pqc.done:
		return s.pqc.err
	case <-s.closedCh:
		return net.ErrClosed
	case <-timerCh:
		return os.ErrDeadlineExceeded
	case <-s.conn.Context().Done():
		grace := time.NewTimer(50 * time.Millisecond)
		defer grace.Stop()
		select {
		case <-s.pqc.done:
			if s.pqc.err != nil {
				return s.pqc.err
			}
		case <-grace.C:
		}
		return s.conn.Context().Err()
	}
}
func (s *MeshStream) Read(p []byte) (int, error) {
	if s.pqc != nil {
		if err := s.waitPQCRead(); err != nil {
			return 0, err
		}
	}
	return s.stream.Read(p)
}
func (s *MeshStream) Write(p []byte) (int, error) {
	if s.node != nil {
		now := time.Now().UnixNano()
		last := s.lastSteerNano.Load()
		if now-last >= int64(autoSteerMinInterval) && s.lastSteerNano.CompareAndSwap(last, now) {
			s.node.maybeTriggerBackgroundSteer(s.peer, s.conn)
		}
	}
	return s.stream.Write(p)
}
func (s *MeshStream) CloseWrite() error           { return s.stream.Close() }
func (s *MeshStream) Close() error {
	s.closeOnce.Do(func() {
		if s.closedCh != nil {
			close(s.closedCh)
		}
		s.closeErr = s.stream.Close()
		s.stream.CancelRead(0)
	})
	return s.closeErr
}
func (s *MeshStream) LocalAddr() net.Addr { return s.conn.LocalAddr() }
func (s *MeshStream) RemoteAddr() net.Addr {
	return MeshPeerAddr{Peer: s.peer, Underlying: s.conn.RemoteAddr()}
}
func (s *MeshStream) SetDeadline(t time.Time) error {
	s.deadlineMu.Lock()
	s.readDeadline = t
	s.deadlineMu.Unlock()
	return s.stream.SetDeadline(t)
}
func (s *MeshStream) SetReadDeadline(t time.Time) error {
	s.deadlineMu.Lock()
	s.readDeadline = t
	s.deadlineMu.Unlock()
	return s.stream.SetReadDeadline(t)
}
func (s *MeshStream) SetWriteDeadline(t time.Time) error { return s.stream.SetWriteDeadline(t) }

type NodeConfig struct {
	Identity                       *Identity
	StateDir, ListenAddr           string
	PacketConn                     net.PacketConn
	Relay                          RelayTransport
	Manifest                       *ClusterManifest
	IsRevoked                      func(PeerID) bool
	IsTrustedPeer                  func(PeerID) bool
	OnSlowStreamOpen               func(peer PeerID, kind StreamKind, dur time.Duration, err error)
	QUICConfig                     *quic.Config
	ClientSessionCache             tls.ClientSessionCache
	ALPN                           []string
	DialTimeout, DirectDialTimeout time.Duration
}
type UnderlayDialer func(ctx context.Context, node *Node, peer PeerID, kind, target string) (UnderlayAddr, error)
type peerUnderlayRef struct {
	kind, target string
}
type dialCall struct {
	done chan struct{}
	conn *quic.Conn
	err  error
}
type Node struct {
	id                             *Identity
	magic                          *MagicConn
	transport                      *quic.Transport
	listener                       *quic.Listener
	quicCfg                        *quic.Config
	clientSessionCache             tls.ClientSessionCache
	alpn                           []string
	manifest                       *ClusterManifest
	isRevokedHook                  func(PeerID) bool
	isTrustedHook                  func(PeerID) bool
	unsubRevoke                    func()
	onSlowStreamOpen               func(peer PeerID, kind StreamKind, dur time.Duration, err error)
	dialTimeout, directDialTimeout time.Duration
	ctx                            context.Context
	cancel                         context.CancelFunc
	wg                             sync.WaitGroup
	closeOnce                      sync.Once
	mu                             sync.RWMutex
	relayInitMu                    sync.Mutex
	closed                         bool
	peerAddrs                      map[PeerID][]string
	peerUnderlays                  map[PeerID][]peerUnderlayRef
	peerRelayHints                 map[PeerID]string
	underlayDialers                map[string]UnderlayDialer
	lastPathIndirect               map[PeerID]time.Time
	directThrottledUntil           map[PeerID]time.Time
	peerPathSamples                map[PeerID]*peerPathSample
	steeringPeers                  map[PeerID]bool
	advertisedTailcatAddr          string
	peerPQKeys                     map[PeerID]*mldsa.PublicKey
	connSecurity                   map[PeerID]ConnSecurityInfo
	conns                          map[PeerID]*quic.Conn
	allConns                       map[*quic.Conn]struct{}
	connPQC                        map[*quic.Conn]*connPQCState
	dialing                        map[PeerID]*dialCall
	handlers                       map[StreamKind]StreamHandler
	dgramHandler                   map[DatagramKind]DatagramHandler
	fastHandlers                   [256]atomic.Pointer[StreamHandler]
	fastDgramHandlers              [256]atomic.Pointer[DatagramHandler]
	onPeerConnected                func(PeerID, net.Addr)
}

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
	zzSet(len(alpn) == 0, &alpn, []string{ALPNProtocol})
	dialTimeout := cfg.DialTimeout
	zzSet(dialTimeout <= 0, &dialTimeout, 10*time.Second)
	directTimeout := cfg.DirectDialTimeout
	zzSet(directTimeout <= 0, &directTimeout, 1500*time.Millisecond)
	sessionCache := cfg.ClientSessionCache
	if sessionCache == nil {
		sessionCache = id.clientSessionCache()
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := &Node{id: id, magic: magic, quicCfg: qcfg, clientSessionCache: sessionCache, alpn: append([]string(nil), alpn...), manifest: cfg.Manifest, isRevokedHook: cfg.IsRevoked, isTrustedHook: cfg.IsTrustedPeer, onSlowStreamOpen: cfg.OnSlowStreamOpen, dialTimeout: dialTimeout, directDialTimeout: directTimeout, ctx: ctx, cancel: cancel, peerAddrs: make(map[PeerID][]string), peerUnderlays: make(map[PeerID][]peerUnderlayRef), peerRelayHints: make(map[PeerID]string), underlayDialers: make(map[string]UnderlayDialer), lastPathIndirect: make(map[PeerID]time.Time), directThrottledUntil: make(map[PeerID]time.Time), peerPathSamples: make(map[PeerID]*peerPathSample), steeringPeers: make(map[PeerID]bool), peerPQKeys: make(map[PeerID]*mldsa.PublicKey), connSecurity: make(map[PeerID]ConnSecurityInfo), conns: make(map[PeerID]*quic.Conn), allConns: make(map[*quic.Conn]struct{}), connPQC: make(map[*quic.Conn]*connPQCState), dialing: make(map[PeerID]*dialCall), handlers: make(map[StreamKind]StreamHandler), dgramHandler: make(map[DatagramKind]DatagramHandler)}
	defaultPing := StreamHandler(defaultControlPingHandler)
	n.handlers[StreamControlRPC] = defaultPing
	n.fastHandlers[StreamControlRPC].Store(&defaultPing)
	serverTLS, err := ServerTLSConfig(TLSOptions{Identity: id, IsRevoked: n.isPeerRevoked, IsTrustedPeer: n.isPeerTrusted, ALPN: n.alpn})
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
	n.transport, n.listener = tr, ln
	if n.manifest != nil {
		n.unsubRevoke = n.manifest.OnRevoke(func(p PeerID) {
			n.DisconnectPeer(p)
		})
	}
	n.wg.Add(1)
	go n.acceptConnsLoop()
	return n, nil
}
func (n *Node) Identity() *Identity   { return n.id }
func (n *Node) PeerID() PeerID        { return n.id.PeerID }
func (n *Node) LocalAddr() net.Addr   { return n.magic.LocalAddr() }
func (n *Node) MagicConn() *MagicConn { return n.magic }
func (n *Node) Link() string {
	relayURL := ""
	if r := n.magic.Relay(); r != nil {
		relayURL = strings.TrimSpace(r.URL())
	}
	return FormatPeerLinkWithOptions(n.id.PeerID, n.LocalAddr().String(), PeerLinkOptions{Relay: relayURL, TailcatAddr: n.AdvertisedTailcatAddr()})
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
	k, t := strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(target)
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
func (n *Node) clientTLSConfig(expected *PeerID) (*tls.Config, error) {
	return ClientTLSConfig(TLSOptions{
		Identity:           n.id,
		ExpectedPeer:       expected,
		IsRevoked:          n.isPeerRevoked,
		IsTrustedPeer:      n.isPeerTrusted,
		ALPN:               n.alpn,
		ClientSessionCache: n.clientSessionCache,
	})
}
func (n *Node) setConnPQC(conn *quic.Conn, state *connPQCState) {
	n.mu.Lock()
	n.connPQC[conn] = state
	n.mu.Unlock()
}
func (n *Node) getConnPQC(conn *quic.Conn) *connPQCState {
	n.mu.RLock()
	state := n.connPQC[conn]
	n.mu.RUnlock()
	return state
}
func (n *Node) WaitPeerPQC(ctx context.Context, peer PeerID) error {
	if n == nil || peer.IsZero() {
		return ErrInvalidPeerID
	}
	n.mu.RLock()
	conn := n.conns[peer]
	var state *connPQCState
	if conn != nil {
		state = n.connPQC[conn]
	}
	n.mu.RUnlock()
	if state == nil {
		return nil
	}
	return state.wait(ctx)
}
func (n *Node) quicConfigForAddr(addr net.Addr) *quic.Config {
	clampMTU := false
	if maxPkt := n.magic.UnderlayMaxPacketSize(addr); maxPkt > 0 && maxPkt < 1280 {
		clampMTU = true
	}
	switch addr.(type) {
	case RelayAddr, *RelayAddr:
		// Relay encapsulation adds header/WS overhead; clamp to safe 1200B and
		// disable PMTUD to prevent relay MTU blackhole stalls.
		clampMTU = true
	}
	if !clampMTU && n.magic.PathTracker().IsMTUClamped(addr) {
		clampMTU = true
	}
	if clampMTU {
		cfg := n.quicCfg.Clone()
		cfg.InitialPacketSize, cfg.DisablePathMTUDiscovery = safeEnterpriseMTU, true
		return cfg
	}
	return n.quicCfg
}
func (n *Node) isPeerRevoked(peer PeerID) bool {
	if n.manifest != nil && n.manifest.IsRevoked(peer) {
		return true
	}
	return n.isRevokedHook != nil && n.isRevokedHook(peer)
}
func (n *Node) isPeerTrusted(peer PeerID) bool {
	if n.isTrustedHook == nil {
		return true
	}
	return n.isTrustedHook(peer)
}
func (n *Node) checkPeerAccess(peer PeerID) error {
	if n.isPeerRevoked(peer) {
		return fmt.Errorf("%w: %s", ErrPeerRevoked, peer.ShortString())
	}
	if !n.isPeerTrusted(peer) {
		return fmt.Errorf("%w: %s", ErrPeerUntrusted, peer.ShortString())
	}
	return nil
}
func (n *Node) HandleStream(kind StreamKind, fn StreamHandler) {
	n.mu.Lock()
	if fn == nil {
		delete(n.handlers, kind)
		n.fastHandlers[kind].Store(nil)
	} else {
		n.handlers[kind] = fn
		h := fn
		n.fastHandlers[kind].Store(&h)
	}
	n.mu.Unlock()
}
func (n *Node) HandleDatagram(kind DatagramKind, fn DatagramHandler) {
	n.mu.Lock()
	if fn == nil {
		delete(n.dgramHandler, kind)
		n.fastDgramHandlers[kind].Store(nil)
	} else {
		n.dgramHandler[kind] = fn
		h := fn
		n.fastDgramHandlers[kind].Store(&h)
	}
	n.mu.Unlock()
}
func (n *Node) SetOnPeerConnected(fn func(PeerID, net.Addr)) {
	n.mu.Lock()
	n.onPeerConnected = fn
	n.mu.Unlock()
}
func (n *Node) notifyPeerConnected(peer PeerID, remote net.Addr) {
	n.mu.RLock()
	cb := n.onPeerConnected
	n.mu.RUnlock()
	if cb != nil {
		go cb(peer, remote)
	}
}
func (n *Node) AddPeer(peer PeerID, addrs ...string) {
	if peer.IsZero() {
		return
	}
	fresh := make([]string, 0, len(addrs))
	freshSeen := make(map[string]struct{}, len(addrs))
	freshHosts := make(map[string]struct{}, len(addrs))
	for _, raw := range addrs {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		if _, ok := freshSeen[a]; ok {
			continue
		}
		freshSeen[a] = struct{}{}
		fresh = append(fresh, a)
		if h, _, err := net.SplitHostPort(a); err == nil && h != "" {
			freshHosts[strings.ToLower(strings.Trim(h, "[]"))] = struct{}{}
		}
	}
	if len(fresh) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	existing := n.peerAddrs[peer]
	merged := make([]string, 0, len(fresh)+len(existing))
	merged = append(merged, fresh...)
	for _, old := range existing {
		if _, ok := freshSeen[old]; ok {
			continue
		}
		if h, _, err := net.SplitHostPort(old); err == nil && h != "" {
			if _, replaced := freshHosts[strings.ToLower(strings.Trim(h, "[]"))]; replaced {
				continue
			}
		}
		merged = append(merged, old)
	}
	n.peerAddrs[peer] = merged
}
func (n *Node) AddPeerHint(peer PeerID, addrs ...string) {
	if peer.IsZero() {
		return
	}
	hints := make([]string, 0, len(addrs))
	hintSeen := make(map[string]struct{}, len(addrs))
	for _, raw := range addrs {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		if _, ok := hintSeen[a]; ok {
			continue
		}
		hintSeen[a] = struct{}{}
		hints = append(hints, a)
	}
	if len(hints) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	existing := n.peerAddrs[peer]
	if len(existing) == 0 {
		n.peerAddrs[peer] = hints
		return
	}
	seen := make(map[string]struct{}, len(existing))
	for _, old := range existing {
		seen[old] = struct{}{}
	}
	merged := make([]string, 0, len(existing)+len(hints))
	merged = append(merged, existing...)
	for _, h := range hints {
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		merged = append(merged, h)
	}
	n.peerAddrs[peer] = merged
}
func (n *Node) PeerRemoteAddr(peer PeerID) net.Addr {
	if peer.IsZero() {
		return nil
	}
	n.mu.RLock()
	conn := n.conns[peer]
	n.mu.RUnlock()
	if conn == nil || conn.Context().Err() != nil {
		return nil
	}
	return conn.RemoteAddr()
}
func isDirectUDPAddr(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	ua, ok := addr.(*net.UDPAddr)
	return ok && ua != nil
}
func isDirectLANUDPAddr(addr net.Addr) bool {
	ua, ok := addr.(*net.UDPAddr)
	return ok && ua != nil && ua.IP != nil && IsLANIP(ua.IP)
}
func isIndirectMeshAddr(addr net.Addr) bool {
	if addr == nil {
		return true
	}
	switch addr.(type) {
	case RelayAddr, *RelayAddr, UnderlayAddr, *UnderlayAddr:
		return true
	default:
		return false
	}
}
func (n *Node) DialPeerDirect(ctx context.Context, peer PeerID) (*quic.Conn, error) {
	if n == nil || peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	if err := n.checkPeerAccess(peer); err != nil {
		return nil, err
	}
	n.mu.RLock()
	if n.closed {
		n.mu.RUnlock()
		return nil, ErrNodeClosed
	}
	if existing := n.conns[peer]; existing != nil && existing.Context().Err() == nil && isDirectUDPAddr(existing.RemoteAddr()) {
		n.mu.RUnlock()
		return existing, nil
	}
	addrs := append([]string(nil), n.peerAddrs[peer]...)
	n.mu.RUnlock()
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}
	clientTLS, err := n.clientTLSConfig(&peer)
	if err != nil {
		return nil, err
	}
	udpAddrs := make([]*net.UDPAddr, 0, len(addrs))
	var resolveErr error
	for _, rawAddr := range addrs {
		udpAddr, rerr := net.ResolveUDPAddr("udp", strings.TrimSpace(rawAddr))
		if rerr != nil || udpAddr == nil || udpAddr.IP == nil {
			resolveErr = rerr
			continue
		}
		udpAddrs = append(udpAddrs, udpAddr)
	}
	if len(udpAddrs) == 0 {
		if resolveErr != nil {
			return nil, resolveErr
		}
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}
	conn, derr := n.raceDirectUDPAddrs(ctx, peer, udpAddrs, clientTLS)
	if derr != nil {
		return nil, derr
	}
	n.registerConn(peer, conn)
	return conn, nil
}
func (n *Node) UpgradePeerToDirectLAN(ctx context.Context, peer PeerID) bool {
	if n == nil || peer.IsZero() || n.checkPeerAccess(peer) != nil {
		return false
	}
	n.mu.RLock()
	if n.closed {
		n.mu.RUnlock()
		return false
	}
	cur := n.conns[peer]
	if cur != nil && cur.Context().Err() == nil && isDirectLANUDPAddr(cur.RemoteAddr()) {
		n.mu.RUnlock()
		return true
	}
	addrs := append([]string(nil), n.peerAddrs[peer]...)
	n.mu.RUnlock()
	if len(addrs) == 0 {
		return false
	}
	clientTLS, err := n.clientTLSConfig(&peer)
	if err != nil {
		return false
	}
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = n.ctx
	}
	curIsIndirect := cur == nil || cur.Context().Err() != nil || isIndirectMeshAddr(cur.RemoteAddr())
	throttled := n.isDirectThrottled(peer)
	lanAddrs := make([]*net.UDPAddr, 0, len(addrs))
	publicAddrs := make([]*net.UDPAddr, 0, len(addrs))
	for _, rawAddr := range SortPeerAddrsLANFirst(addrs) {
		udpAddr, rerr := net.ResolveUDPAddr("udp", rawAddr)
		if rerr != nil || udpAddr == nil || udpAddr.IP == nil {
			continue
		}
		if IsLANIP(udpAddr.IP) {
			lanAddrs = append(lanAddrs, udpAddr)
		} else if curIsIndirect && !throttled {
			publicAddrs = append(publicAddrs, udpAddr)
		}
	}
	candidates := append(lanAddrs, publicAddrs...)
	if len(candidates) == 0 {
		return false
	}
	attemptCtx, cancel := context.WithTimeout(baseCtx, 1200*time.Millisecond)
	conn, derr := n.raceDirectUDPAddrs(attemptCtx, peer, candidates, clientTLS)
	cancel()
	if derr != nil || conn == nil {
		return false
	}
	n.clearDirectThrottled(peer)
	n.recordPeerPath(peer, false)
	n.registerConn(peer, conn)
	return true
}

const (
	directDialStagger           = 20 * time.Millisecond
	directLANHeadStart          = 25 * time.Millisecond
	lanIPv6Stagger              = 15 * time.Millisecond
	fallbackDelayLAN            = 120 * time.Millisecond
	fallbackDelayWAN            = 100 * time.Millisecond
	fallbackDelayRecentIndirect = 15 * time.Millisecond
	recentIndirectPathTTL       = 5 * time.Minute
)

func (n *Node) recordPeerPath(peer PeerID, indirect bool) {
	if n == nil || peer.IsZero() {
		return
	}
	n.mu.Lock()
	if indirect {
		n.lastPathIndirect[peer] = time.Now()
	} else {
		delete(n.lastPathIndirect, peer)
	}
	n.mu.Unlock()
}

func (n *Node) recentIndirectPath(peer PeerID) bool {
	if n == nil || peer.IsZero() {
		return false
	}
	n.mu.RLock()
	ts, ok := n.lastPathIndirect[peer]
	n.mu.RUnlock()
	return ok && time.Since(ts) < recentIndirectPathTTL
}
func (n *Node) raceDirectUDPAddrs(ctx context.Context, peer PeerID, udpAddrs []*net.UDPAddr, clientTLS *tls.Config) (*quic.Conn, error) {
	if len(udpAddrs) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}
	if len(udpAddrs) == 1 {
		_, conn, err := n.dialAndAttest(ctx, udpAddrs[0], clientTLS, &peer)
		return conn, err
	}
	ordered := append([]*net.UDPAddr(nil), udpAddrs...)
	slices.SortStableFunc(ordered, func(a, b *net.UDPAddr) int {
		var ipa, ipb net.IP
		if a != nil {
			ipa = a.IP
		}
		if b != nil {
			ipb = b.IP
		}
		return cmp.Compare(lanAddrTier(ipa), lanAddrTier(ipb))
	})
	hasLANIPv4 := false
	hasLAN := false
	for _, u := range ordered {
		if u == nil || u.IP == nil {
			continue
		}
		tier := lanAddrTier(u.IP)
		if tier <= 1 {
			hasLANIPv4 = true
			hasLAN = true
		} else if tier <= 2 {
			hasLAN = true
		}
	}
	raceCtx, raceCancel := context.WithCancel(ctx)
	type raceRes struct {
		conn *quic.Conn
		err  error
	}
	resCh := make(chan raceRes, len(ordered))
	for _, addr := range ordered {
		u := addr
		tier := 6
		if u != nil {
			tier = lanAddrTier(u.IP)
		}
		var stagger time.Duration
		if hasLANIPv4 && tier == 2 {
			stagger = lanIPv6Stagger
		} else if hasLAN && tier >= 3 {
			stagger = directLANHeadStart
		}
		go func(delay time.Duration) {
			if delay > 0 {
				t := time.NewTimer(delay)
				select {
				case <-t.C:
				case <-raceCtx.Done():
					t.Stop()
					resCh <- raceRes{err: raceCtx.Err()}
					return
				}
			}
			_, conn, err := n.dialAndAttest(raceCtx, u, clientTLS, &peer)
			if err == nil && conn != nil && raceCtx.Err() != nil {
				_ = conn.CloseWithError(errCodeNodeClosing, "superseded by faster direct path")
				resCh <- raceRes{err: raceCtx.Err()}
				return
			}
			resCh <- raceRes{conn: conn, err: err}
		}(stagger)
	}
	var lastErr error
	for i := 0; i < len(ordered); i++ {
		res := <-resCh
		if res.err == nil && res.conn != nil {
			raceCancel()
			if rem := len(ordered) - i - 1; rem > 0 {
				go func(remaining int) {
					for j := 0; j < remaining; j++ {
						extra := <-resCh
						if extra.conn != nil {
							_ = extra.conn.CloseWithError(errCodeNodeClosing, "superseded by faster direct path")
						}
					}
				}(rem)
			}
			return res.conn, nil
		}
		lastErr = res.err
		if isFatalSecurityDialErr(res.err) {
			raceCancel()
			if rem := len(ordered) - i - 1; rem > 0 {
				go func(remaining int) {
					for j := 0; j < remaining; j++ {
						extra := <-resCh
						if extra.conn != nil {
							_ = extra.conn.CloseWithError(errCodeNodeClosing, "superseded by faster direct path")
						}
					}
				}(rem)
			}
			return nil, lastErr
		}
	}
	raceCancel()
	return nil, lastErr
}
func (n *Node) PreferPeerAddr(peer PeerID, addrs ...string) {
	if peer.IsZero() || len(addrs) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	existing := n.peerAddrs[peer]
	next := make([]string, 0, len(addrs)+len(existing))
	seen := make(map[string]struct{}, len(addrs)+len(existing))
	for _, raw := range addrs {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		if _, ok := seen[a]; !ok {
			next, seen[a] = append(next, a), struct{}{}
		}
	}
	for _, a := range existing {
		if _, ok := seen[a]; !ok {
			next, seen[a] = append(next, a), struct{}{}
		}
	}
	n.peerAddrs[peer] = next
}
func (n *Node) RemovePeer(peer PeerID) {
	n.mu.Lock()
	delete(n.peerAddrs, peer)
	delete(n.peerUnderlays, peer)
	n.mu.Unlock()
	n.DisconnectPeer(peer)
}
func (n *Node) PeerAddrs(peer PeerID) []string {
	n.mu.RLock()
	addrs := append([]string(nil), n.peerAddrs[peer]...)
	n.mu.RUnlock()
	return addrs
}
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
func (n *Node) DisconnectPeer(peer PeerID) {
	n.mu.Lock()
	var toClose []*quic.Conn
	if conn := n.conns[peer]; conn != nil {
		toClose = append(toClose, conn)
		delete(n.conns, peer)
		delete(n.allConns, conn)
		delete(n.connPQC, conn)
	}
	for c := range n.allConns {
		if pid, err := PeerIDFromTLSState(c.ConnectionState().TLS); err == nil && pid == peer {
			toClose = append(toClose, c)
			delete(n.allConns, c)
			delete(n.connPQC, c)
		}
	}
	n.mu.Unlock()
	for _, conn := range toClose {
		_ = conn.CloseWithError(errCodePeerRevoked, "peer disconnected")
	}
}
func (n *Node) SetPeerRelayHint(peer PeerID, relaySpec string) {
	if n == nil || peer.IsZero() {
		return
	}
	relaySpec = strings.TrimSpace(relaySpec)
	if relaySpec == "" {
		return
	}
	n.mu.Lock()
	n.peerRelayHints[peer] = relaySpec
	n.mu.Unlock()
}
func (n *Node) ensureRelay(ctx context.Context, relaySpec string) (RelayTransport, error) {
	if rc := n.magic.Relay(); rc != nil {
		return rc, nil
	}
	relaySpec = strings.TrimSpace(relaySpec)
	if relaySpec == "" {
		return nil, nil
	}
	n.relayInitMu.Lock()
	defer n.relayInitMu.Unlock()
	if rc := n.magic.Relay(); rc != nil {
		return rc, nil
	}
	if n.ctx.Err() != nil {
		return nil, ErrNodeClosed
	}
	rc, err := DialRelayWithIdentity(ctx, n.id, relaySpec, "")
	if err != nil {
		return nil, err
	}
	if n.ctx.Err() != nil {
		_ = rc.Close()
		return nil, ErrNodeClosed
	}
	n.magic.SetRelay(rc)
	return rc, nil
}
func (n *Node) DialTarget(ctx context.Context, target string) (PeerID, error) {
	parsed, err := ParsePeerTargetFull(target)
	if err != nil {
		return ZeroPeerID, err
	}
	if parsed.Peer != nil && !parsed.Peer.IsZero() {
		if allAddrs := parsed.AllAddrs(); len(allAddrs) > 0 {
			n.AddPeerHint(*parsed.Peer, allAddrs...)
		}
		if parsed.TailcatAddr != "" {
			n.AddPeerUnderlay(*parsed.Peer, "tailcat", parsed.TailcatAddr)
		}
		if parsed.Relay != "" {
			n.SetPeerRelayHint(*parsed.Peer, parsed.Relay)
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
func (n *Node) DialAddr(ctx context.Context, addr string, expectedPeer *PeerID) (PeerID, error) {
	n.mu.RLock()
	closed := n.closed
	n.mu.RUnlock()
	if closed {
		return ZeroPeerID, ErrNodeClosed
	}
	if expectedPeer != nil && !expectedPeer.IsZero() {
		if err := n.checkPeerAccess(*expectedPeer); err != nil {
			return ZeroPeerID, err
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
	clientTLS, err := n.clientTLSConfig(expectedPeer)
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
	n.PreferPeerAddr(peerID, addr)
	n.registerConn(peerID, conn)
	return peerID, nil
}
func (n *Node) DialPeer(ctx context.Context, peer PeerID) (*quic.Conn, error) {
	if peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	if err := n.checkPeerAccess(peer); err != nil {
		return nil, err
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
		addrs, underlays, relayHint := append([]string(nil), n.peerAddrs[peer]...), append([]peerUnderlayRef(nil), n.peerUnderlays[peer]...), n.peerRelayHints[peer]
		n.mu.Unlock()
		conn, err := n.dialPeerFresh(ctx, peer, addrs, underlays, relayHint)
		n.mu.Lock()
		delete(n.dialing, peer)
		call.conn, call.err = conn, err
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
	return errors.Is(err, ErrPeerRevoked) || errors.Is(err, ErrPeerUntrusted) || errors.Is(err, ErrPeerMismatch) || errors.Is(err, ErrPQCKeyMismatch) || errors.Is(err, ErrPostQuantumKEXRequired) || strings.Contains(strings.ToLower(err.Error()), "bad certificate")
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
	n.connSecurity[peer] = ConnSecurityInfo{CurveID: tlsState.CurveID, KEX: CurveIDName(tlsState.CurveID), PostQuantumKEX: IsPostQuantumCurveID(tlsState.CurveID), IdentityAuth: "Ed25519+ML-DSA-65", HybridPQAuth: true, PQAlgorithm: PQSignatureAlgorithm, PeerPQFingerprint: pqPublicKeyFingerprint(pub)}
	n.mu.Unlock()
	return nil
}
func (n *Node) startClientPQCAttestation(ctx context.Context, peer PeerID, conn *quic.Conn) (*connPQCState, error) {
	tlsState := conn.ConnectionState().TLS
	if err := VerifyPostQuantumTLSState(tlsState); err != nil {
		return nil, err
	}
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	if err != nil {
		return nil, fmt.Errorf("%w: export keying material: %v", ErrPQCAuthFailed, err)
	}
	cliMsg, err := buildPQCAttestMessage(n.id, "client", ekm, peer)
	if err != nil {
		return nil, err
	}
	authCtx, cancel := context.WithTimeout(ctx, pqcAuthTimeout)
	defer cancel()
	st, err := conn.OpenStreamSync(authCtx)
	if err != nil {
		return nil, fmt.Errorf("%w: open attestation stream: %v", ErrPQCAuthFailed, err)
	}
	if dl, ok := authCtx.Deadline(); ok {
		_ = st.SetWriteDeadline(dl)
	}
	if err := writePQCStreamAttestMessage(st, StreamPQCAuth, cliMsg); err != nil {
		st.CancelRead(0)
		st.CancelWrite(0)
		return nil, fmt.Errorf("%w: write attestation: %v", ErrPQCAuthFailed, err)
	}
	if err := st.Close(); err != nil {
		st.CancelRead(0)
		return nil, fmt.Errorf("%w: close attestation stream: %v", ErrPQCAuthFailed, err)
	}
	pqcState := newConnPQCState()
	n.setConnPQC(conn, pqcState)
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		err := n.finishClientPQCAttestation(peer, st, ekm, tlsState)
		pqcState.finish(err)
		if err != nil {
			n.evictConn(peer, conn)
			_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation failed")
		}
	}()
	return pqcState, nil
}
func (n *Node) finishClientPQCAttestation(peer PeerID, st *quic.Stream, ekm []byte, tlsState tls.ConnectionState) error {
	_ = st.SetReadDeadline(time.Now().Add(pqcAuthTimeout))
	srvMsg, err := readPQCAttestMessage(st)
	st.CancelRead(0)
	if err != nil {
		return err
	}
	n.mu.RLock()
	pinned := n.peerPQKeys[peer]
	n.mu.RUnlock()
	srvPQPub, err := verifyPQCAttestMessageWithPinned(srvMsg, "server", ekm, peer, n.id.PeerID, pinned)
	if err != nil {
		return err
	}
	return n.verifyAndRecordPeerPQKey(peer, srvPQPub, tlsState)
}
func (n *Node) dialAndAttest(ctx context.Context, addr net.Addr, tlsCfg *tls.Config, expected *PeerID) (PeerID, *quic.Conn, error) {
	conn, err := n.transport.Dial(ctx, addr, tlsCfg.Clone(), n.quicConfigForAddr(addr))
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
	if err := n.checkPeerAccess(peerID); err != nil {
		_ = conn.CloseWithError(errCodePeerRevoked, "peer unauthorized")
		return ZeroPeerID, nil, err
	}
	if _, err := n.startClientPQCAttestation(ctx, peerID, conn); err != nil {
		_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation failed")
		return ZeroPeerID, nil, err
	}
	return peerID, conn, nil
}
func (n *Node) dialPeerFresh(ctx context.Context, peer PeerID, addrs []string, underlays []peerUnderlayRef, relayHint string) (*quic.Conn, error) {
	if n.ctx.Err() != nil {
		return nil, ErrNodeClosed
	}
	relay := n.magic.Relay()
	hasUnderlayFallback := len(underlays) > 0
	hasRelayFallback := relay != nil || strings.TrimSpace(relayHint) != ""
	hasFallback := hasUnderlayFallback || hasRelayFallback
	if len(addrs) == 0 && !hasFallback {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}
	clientTLS, err := n.clientTLSConfig(&peer)
	if err != nil {
		return nil, err
	}
	dctx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialTimeout := n.dialTimeout
		zzSet(len(underlays) > 0 && dialTimeout < 20*time.Second, &dialTimeout, 20*time.Second)
		dctx, cancel = context.WithTimeout(ctx, dialTimeout)
		defer cancel()
	}
	raceCtx, raceCancel := context.WithCancel(dctx)
	stopAfter := context.AfterFunc(n.ctx, raceCancel)
	defer func() {
		stopAfter()
		raceCancel()
	}()

	type dialOutcome struct {
		conn       *quic.Conn
		directAddr string
		underlay   *UnderlayAddr
		err        error
	}

	directTargets := make([]*net.UDPAddr, 0, len(addrs))
	directRaws := make([]string, 0, len(addrs))
	allDirectLAN := len(addrs) > 0
	hasLANTarget := false
	hasLANIPv4Target := false
	directThrottled := hasFallback && n.isDirectThrottled(peer)
	var resolveErr error
	for _, rawAddr := range SortPeerAddrsLANFirst(addrs) {
		udpAddr, rerr := net.ResolveUDPAddr("udp", rawAddr)
		if rerr != nil {
			resolveErr = rerr
			continue
		}
		isLAN := udpAddr != nil && udpAddr.IP != nil && IsLANIP(udpAddr.IP)
		if directThrottled && !isLAN {
			allDirectLAN = false
			continue
		}
		if isLAN {
			hasLANTarget = true
			if lanAddrTier(udpAddr.IP) <= 1 {
				hasLANIPv4Target = true
			}
		} else {
			allDirectLAN = false
		}
		directTargets = append(directTargets, udpAddr)
		directRaws = append(directRaws, rawAddr)
	}
	if len(directTargets) == 0 {
		allDirectLAN = false
	}

	totalWorkers := len(directTargets)
	if hasUnderlayFallback {
		totalWorkers++
	}
	if hasRelayFallback {
		totalWorkers++
	}
	if totalWorkers == 0 {
		if resolveErr != nil {
			return nil, resolveErr
		}
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.ShortString())
	}

	resCh := make(chan dialOutcome, totalWorkers)
	directDone := make(chan struct{})
	if len(directTargets) > 0 {
		var directRem sync.WaitGroup
		directRem.Add(len(directTargets))
		go func() {
			directRem.Wait()
			close(directDone)
		}()
		pubIdx := 0
		for i, udpAddr := range directTargets {
			target, rawAddr := udpAddr, directRaws[i]
			tier := 6
			if target != nil {
				tier = lanAddrTier(target.IP)
			}
			isLAN := target != nil && target.IP != nil && IsLANIP(target.IP)
			myPubIdx := 0
			if !isLAN {
				myPubIdx = pubIdx
				pubIdx++
			}
			go func() {
				defer directRem.Done()
				var stagger time.Duration
				if hasLANIPv4Target && tier == 2 {
					stagger = lanIPv6Stagger
				} else if !isLAN {
					if hasLANTarget {
						stagger = directLANHeadStart + time.Duration(myPubIdx)*directDialStagger
					} else if myPubIdx > 0 {
						stagger = time.Duration(myPubIdx) * directDialStagger
					}
				}
				if stagger > 0 {
					if n.directDialTimeout > 0 && stagger > n.directDialTimeout/2 {
						stagger = n.directDialTimeout / 2
					}
					t := time.NewTimer(stagger)
					select {
					case <-t.C:
					case <-raceCtx.Done():
						t.Stop()
						resCh <- dialOutcome{err: raceCtx.Err()}
						return
					}
				}
				attemptCtx := raceCtx
				var attemptCancel context.CancelFunc
				var attemptLimit time.Duration
				if hasFallback {
					attemptLimit = n.directDialTimeout
					if isLAN && attemptLimit > 1200*time.Millisecond {
						attemptLimit = 1200 * time.Millisecond
					}
				} else if allDirectLAN && len(directTargets) > 0 {
					attemptLimit = 2500 * time.Millisecond
					if n.directDialTimeout > 0 && n.directDialTimeout < attemptLimit {
						attemptLimit = n.directDialTimeout
					}
				}
				if attemptLimit > 0 {
					attemptCtx, attemptCancel = context.WithTimeout(raceCtx, attemptLimit)
				}
				_, conn, derr := n.dialAndAttest(attemptCtx, target, clientTLS, &peer)
				if attemptCancel != nil {
					attemptCancel()
				}
				if raceCtx.Err() == nil {
					n.magic.PathTracker().RecordDirectUDPDialResult(target, derr)
				}
				if derr == nil && raceCtx.Err() != nil {
					_ = conn.CloseWithError(errCodeNodeClosing, "superseded by faster path")
					resCh <- dialOutcome{err: raceCtx.Err()}
					return
				}
				resCh <- dialOutcome{conn: conn, directAddr: rawAddr, err: derr}
			}()
		}
	} else {
		close(directDone)
	}

	if hasFallback {
		udpBlocked := n.magic.PathTracker().IsUDPGloballyBlocked()
		recentIndirect := n.recentIndirectPath(peer)
		fallbackReady := make(chan struct{})
		if len(directTargets) == 0 || (udpBlocked && !hasLANTarget) || (directThrottled && !hasLANTarget) {
			close(fallbackReady)
		} else {
			go func() {
				delay := fallbackDelayLAN
				if !hasLANTarget {
					if recentIndirect {
						delay = fallbackDelayRecentIndirect
					} else {
						delay = fallbackDelayWAN
					}
				}
				if n.directDialTimeout > 0 && delay > n.directDialTimeout/2 {
					delay = n.directDialTimeout / 2
				}
				if delay < fallbackDelayRecentIndirect {
					delay = fallbackDelayRecentIndirect
				}
				t := time.NewTimer(delay)
				select {
				case <-t.C:
				case <-directDone:
					t.Stop()
				case <-raceCtx.Done():
					t.Stop()
				}
				close(fallbackReady)
			}()
		}
		// Pre-warm relay connection in parallel when direct UDP is known to be
		// indirect/blocked/throttled so relay is ready with zero extra latency.
		var prewarmRelayCh chan struct {
			rc  RelayTransport
			err error
		}
		if hasRelayFallback && relay == nil && (recentIndirect || udpBlocked || directThrottled) {
			prewarmRelayCh = make(chan struct {
				rc  RelayTransport
				err error
			}, 1)
			go func() {
				rc, rerr := n.ensureRelay(raceCtx, relayHint)
				prewarmRelayCh <- struct {
					rc  RelayTransport
					err error
				}{rc: rc, err: rerr}
			}()
		}
		if hasUnderlayFallback {
			go func() {
				<-fallbackReady
				var fbErr error
				for _, u := range underlays {
					if raceCtx.Err() != nil {
						resCh <- dialOutcome{err: raceCtx.Err()}
						return
					}
					n.mu.RLock()
					dialer := n.underlayDialers[u.kind]
					n.mu.RUnlock()
					if dialer == nil {
						fbErr = fmt.Errorf("no underlay dialer registered for %q", u.kind)
						continue
					}
					uaddr, uerr := dialer(raceCtx, n, peer, u.kind, u.target)
					if uerr != nil {
						fbErr = uerr
						if raceCtx.Err() != nil {
							resCh <- dialOutcome{err: uerr}
							return
						}
						continue
					}
					_, conn, derr := n.dialAndAttest(raceCtx, uaddr, clientTLS, &peer)
					if derr == nil {
						if raceCtx.Err() != nil {
							_ = conn.CloseWithError(errCodeNodeClosing, "superseded by faster path")
							n.magic.ReleaseUnderlayAddr(uaddr)
							resCh <- dialOutcome{err: raceCtx.Err()}
							return
						}
						uaCopy := uaddr
						resCh <- dialOutcome{conn: conn, underlay: &uaCopy}
						return
					}
					n.magic.ReleaseUnderlayAddr(uaddr)
					fbErr = derr
					if isFatalSecurityDialErr(derr) || raceCtx.Err() != nil {
						resCh <- dialOutcome{err: derr}
						return
					}
				}
				resCh <- dialOutcome{err: fbErr}
			}()
		}
		if hasRelayFallback {
			go func() {
				<-fallbackReady
				if raceCtx.Err() != nil {
					resCh <- dialOutcome{err: raceCtx.Err()}
					return
				}
				rc := relay
				if rc == nil {
					if prewarmRelayCh != nil {
						pw := <-prewarmRelayCh
						if pw.err != nil {
							resCh <- dialOutcome{err: pw.err}
							return
						}
						rc = pw.rc
					} else {
						var rerr error
						rc, rerr = n.ensureRelay(raceCtx, relayHint)
						if rerr != nil {
							resCh <- dialOutcome{err: rerr}
							return
						}
					}
				}
				if rc == nil || raceCtx.Err() != nil {
					rerr := raceCtx.Err()
					if rerr == nil {
						rerr = ErrUnknownPeer
					}
					resCh <- dialOutcome{err: rerr}
					return
				}
				raddr := RelayAddr{Peer: peer, RelayURL: rc.URL()}
				_, conn, derr := n.dialAndAttest(raceCtx, raddr, clientTLS, &peer)
				if derr != nil && raceCtx.Err() == nil && !isWSSRelayURL(rc.URL()) {
					if wssCand := extractWSSRelayCandidate(relayHint); wssCand != "" {
						if wssRT, werr := DialRelayWithIdentity(raceCtx, n.id, wssCand, ""); werr == nil && wssRT != nil {
							n.magic.SetRelay(wssRT)
							waddr := RelayAddr{Peer: peer, RelayURL: wssRT.URL()}
							_, conn, derr = n.dialAndAttest(raceCtx, waddr, clientTLS, &peer)
						}
					}
				}
				if derr == nil {
					if raceCtx.Err() != nil {
						_ = conn.CloseWithError(errCodeNodeClosing, "superseded by faster path")
						resCh <- dialOutcome{err: raceCtx.Err()}
						return
					}
					resCh <- dialOutcome{conn: conn}
					return
				}
				resCh <- dialOutcome{err: derr}
			}()
		}
	}

	var lastErr = resolveErr
	var fatalErr error
	for completed := 0; completed < totalWorkers; completed++ {
		out := <-resCh
		if out.err == nil && out.conn != nil {
			raceCancel()
			if out.directAddr != "" {
				n.AddPeer(peer, out.directAddr)
				n.clearDirectThrottled(peer)
				n.recordPeerPath(peer, false)
			} else {
				n.recordPeerPath(peer, true)
			}
			n.registerConn(peer, out.conn)
			remaining := totalWorkers - completed - 1
			if remaining > 0 {
				go func(rem int) {
					for i := 0; i < rem; i++ {
						extra := <-resCh
						if extra.conn != nil {
							_ = extra.conn.CloseWithError(errCodeNodeClosing, "superseded by faster path")
						}
						if extra.underlay != nil {
							n.magic.ReleaseUnderlayAddr(*extra.underlay)
						}
					}
				}(remaining)
			}
			return out.conn, nil
		}
		if out.err != nil {
			if isFatalSecurityDialErr(out.err) {
				fatalErr = out.err
				raceCancel()
				remaining := totalWorkers - completed - 1
				if remaining > 0 {
					go func(rem int) {
						for i := 0; i < rem; i++ {
							extra := <-resCh
							if extra.conn != nil {
								_ = extra.conn.CloseWithError(errCodeNodeClosing, "superseded by faster path")
							}
							if extra.underlay != nil {
								n.magic.ReleaseUnderlayAddr(*extra.underlay)
							}
						}
					}(remaining)
				}
				return nil, fatalErr
			}
			if lastErr == nil || (!errors.Is(out.err, context.Canceled) && !errors.Is(out.err, context.DeadlineExceeded)) {
				lastErr = out.err
			} else if lastErr == nil {
				lastErr = out.err
			}
		}
	}
	if fatalErr != nil {
		return nil, fatalErr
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
		delete(n.connPQC, conn)
		n.mu.Unlock()
		_ = conn.CloseWithError(errCodeNodeClosing, "node closing")
		return
	}
	existing := n.conns[peer]
	keepExisting := existing != nil && existing != conn && existing.Context().Err() == nil && isDirectLANUDPAddr(existing.RemoteAddr()) && !isDirectLANUDPAddr(conn.RemoteAddr()) && (!isIndirectMeshAddr(conn.RemoteAddr()) || !n.shouldPreferIncomingRelay(peer, existing, conn))
	if !keepExisting {
		n.conns[peer] = conn
	}
	n.allConns[conn] = struct{}{}
	pqcState := n.connPQC[conn]
	n.mu.Unlock()
	n.wg.Add(2)
	go n.acceptStreamsLoop(peer, conn, pqcState)
	go n.acceptDatagramsLoop(peer, conn, pqcState)
}
func (n *Node) EvictPeerConn(peer PeerID, stale *quic.Conn) bool {
	if n == nil || peer.IsZero() {
		return false
	}
	n.mu.Lock()
	cur := n.conns[peer]
	if cur == nil || (stale != nil && cur != stale) {
		n.mu.Unlock()
		return false
	}
	delete(n.conns, peer)
	delete(n.allConns, cur)
	delete(n.connPQC, cur)
	n.mu.Unlock()
	go func(c *quic.Conn) {
		_ = c.CloseWithError(errCodeNodeClosing, "evicted stale peer connection")
	}(cur)
	return true
}
func (n *Node) evictConn(peer PeerID, conn *quic.Conn) {
	n.mu.Lock()
	if n.conns[peer] == conn {
		delete(n.conns, peer)
	}
	delete(n.allConns, conn)
	delete(n.connPQC, conn)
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
		if perr != nil || n.checkPeerAccess(peerID) != nil {
			_ = conn.CloseWithError(errCodePeerRevoked, "unauthorized peer")
			continue
		}
		if qerr := VerifyPostQuantumTLSState(tlsState); qerr != nil {
			_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum key exchange required")
			continue
		}
		pqcState := newConnPQCState()
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			_ = conn.CloseWithError(errCodeNodeClosing, "node closing")
			continue
		}
		n.allConns[conn] = struct{}{}
		n.connPQC[conn] = pqcState
		n.mu.Unlock()
		n.wg.Add(1)
		go n.serveInboundConn(peerID, conn, pqcState)
	}
}
func (n *Node) serveInboundConn(peer PeerID, conn *quic.Conn, pqcState *connPQCState) {
	defer n.wg.Done()
	defer func() {
		pqcState.finish(fmt.Errorf("%w: connection closed before attestation", ErrPQCAuthFailed))
		n.evictConn(peer, conn)
	}()
	timer := time.AfterFunc(pqcAuthTimeout, func() {
		select {
		case <-pqcState.done:
			return
		default:
			pqcState.finish(fmt.Errorf("%w: attestation timeout", ErrPQCAuthFailed))
			_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation timeout")
		}
	})
	defer timer.Stop()
	connCtx := conn.Context()
	for {
		qstream, err := conn.AcceptStream(connCtx)
		if err != nil {
			return
		}
		if err := n.checkPeerAccess(peer); err != nil {
			pqcState.finish(err)
			_ = conn.CloseWithError(errCodePeerRevoked, "peer unauthorized")
			return
		}
		n.wg.Add(1)
		go func(st *quic.Stream) {
			defer n.wg.Done()
			n.dispatchInboundStream(connCtx, peer, conn, st, pqcState, true)
		}(qstream)
	}
}
func (n *Node) handleInboundPQCStream(peer PeerID, conn *quic.Conn, st *quic.Stream, pqcState *connPQCState) {
	fail := func(err error) {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		pqcState.finish(err)
		n.evictConn(peer, conn)
		_ = conn.CloseWithError(errCodePQCAuthFailed, "post-quantum attestation failed")
	}
	_ = st.SetDeadline(time.Now().Add(pqcAuthTimeout))
	cliMsg, err := readPQCAttestMessage(st)
	if err != nil {
		fail(err)
		return
	}
	tlsState := conn.ConnectionState().TLS
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	if err != nil {
		fail(fmt.Errorf("%w: export keying material: %v", ErrPQCAuthFailed, err))
		return
	}
	n.mu.RLock()
	pinned := n.peerPQKeys[peer]
	n.mu.RUnlock()
	cliPQPub, err := verifyPQCAttestMessageWithPinned(cliMsg, "client", ekm, peer, n.id.PeerID, pinned)
	if err != nil {
		fail(err)
		return
	}
	srvMsg, err := buildPQCAttestMessage(n.id, "server", ekm, peer)
	if err != nil {
		fail(err)
		return
	}
	if err := n.verifyAndRecordPeerPQKey(peer, cliPQPub, tlsState); err != nil {
		fail(err)
		return
	}
	if err := writePQCAttestMessage(st, srvMsg); err != nil {
		fail(err)
		return
	}
	_ = st.SetDeadline(time.Time{})
	_ = st.Close()
	if ua, ok := conn.RemoteAddr().(*net.UDPAddr); ok && ua != nil {
		n.PreferPeerAddr(peer, ua.String())
	}
	n.mu.Lock()
	if n.closed {
		delete(n.allConns, conn)
		delete(n.connPQC, conn)
		n.mu.Unlock()
		pqcState.finish(ErrNodeClosed)
		_ = conn.CloseWithError(errCodeNodeClosing, "node closing")
		return
	}
	existing := n.conns[peer]
	keepExisting := existing != nil && existing != conn && existing.Context().Err() == nil && isDirectLANUDPAddr(existing.RemoteAddr()) && !isDirectLANUDPAddr(conn.RemoteAddr()) && (!isIndirectMeshAddr(conn.RemoteAddr()) || !n.shouldPreferIncomingRelay(peer, existing, conn))
	if !keepExisting {
		n.conns[peer] = conn
	}
	n.allConns[conn] = struct{}{}
	n.mu.Unlock()
	pqcState.finish(nil)
	n.wg.Add(1)
	go n.acceptDatagramsLoop(peer, conn, pqcState)
	n.notifyPeerConnected(peer, conn.RemoteAddr())
}
func (n *Node) acceptStreamsLoop(peer PeerID, conn *quic.Conn, pqcState *connPQCState) {
	defer n.wg.Done()
	defer n.evictConn(peer, conn)
	connCtx := conn.Context()
	for {
		qstream, err := conn.AcceptStream(connCtx)
		if err != nil {
			return
		}
		if n.checkPeerAccess(peer) != nil {
			_ = conn.CloseWithError(errCodePeerRevoked, "peer unauthorized")
			return
		}
		n.wg.Add(1)
		go func(st *quic.Stream) {
			defer n.wg.Done()
			n.dispatchInboundStream(connCtx, peer, conn, st, pqcState, false)
		}(qstream)
	}
}
func (n *Node) dispatchInboundStream(connCtx context.Context, peer PeerID, conn *quic.Conn, st *quic.Stream, pqcState *connPQCState, allowPQC bool) {
	_ = st.SetReadDeadline(time.Now().Add(streamHeaderReadTimeout))
	var hdr [1]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		st.CancelRead(errCodeInvalidHeader)
		st.CancelWrite(errCodeInvalidHeader)
		return
	}
	_ = st.SetReadDeadline(time.Time{})
	kind := StreamKind(hdr[0])
	if kind == StreamPQCAuth {
		if !allowPQC || pqcState == nil || !pqcState.inboundStarted.CompareAndSwap(false, true) {
			st.CancelRead(errCodeUnsupportedKind)
			st.CancelWrite(errCodeUnsupportedKind)
			return
		}
		n.handleInboundPQCStream(peer, conn, st, pqcState)
		return
	}
	if !kind.IsValid() {
		st.CancelRead(errCodeUnsupportedKind)
		st.CancelWrite(errCodeUnsupportedKind)
		return
	}
	if pqcState != nil {
		select {
		case <-pqcState.done:
			if pqcState.err != nil {
				st.CancelRead(quic.StreamErrorCode(errCodePQCAuthFailed))
				st.CancelWrite(quic.StreamErrorCode(errCodePQCAuthFailed))
				return
			}
		default:
			if pqcState.pendingStreams.Add(1) > maxPendingPrePQCStreams {
				pqcState.pendingStreams.Add(-1)
				st.CancelRead(quic.StreamErrorCode(errCodePQCAuthFailed))
				st.CancelWrite(quic.StreamErrorCode(errCodePQCAuthFailed))
				pqcState.finish(fmt.Errorf("%w: too many unauthenticated streams", ErrPQCAuthFailed))
				_ = conn.CloseWithError(errCodePQCAuthFailed, "too many unauthenticated streams")
				return
			}
			waitCtx, waitCancel := context.WithTimeout(connCtx, pqcAuthTimeout)
			err := pqcState.wait(waitCtx)
			waitCancel()
			pqcState.pendingStreams.Add(-1)
			if err != nil {
				st.CancelRead(quic.StreamErrorCode(errCodePQCAuthFailed))
				st.CancelWrite(quic.StreamErrorCode(errCodePQCAuthFailed))
				return
			}
		}
	}
	if n.checkPeerAccess(peer) != nil {
		st.CancelRead(quic.StreamErrorCode(errCodePeerRevoked))
		st.CancelWrite(quic.StreamErrorCode(errCodePeerRevoked))
		_ = conn.CloseWithError(errCodePeerRevoked, "peer unauthorized")
		return
	}
	var handler StreamHandler
	if hp := n.fastHandlers[kind].Load(); hp != nil {
		handler = *hp
	}
	if handler == nil {
		st.CancelRead(errCodeUnsupportedKind)
		st.CancelWrite(errCodeUnsupportedKind)
		return
	}
	ms := &MeshStream{node: n, stream: st, conn: conn, peer: peer, kind: kind, closedCh: make(chan struct{})}
	defer func() { _ = ms.Close() }()
	handler(connCtx, peer, ms)
}
func (n *Node) acceptDatagramsLoop(peer PeerID, conn *quic.Conn, pqcState *connPQCState) {
	defer n.wg.Done()
	connCtx := conn.Context()
	if pqcState != nil {
		if err := pqcState.wait(connCtx); err != nil {
			return
		}
	}
	for {
		raw, err := conn.ReceiveDatagram(connCtx)
		if err != nil {
			return
		}
		if n.checkPeerAccess(peer) != nil {
			_ = conn.CloseWithError(errCodePeerRevoked, "peer unauthorized")
			return
		}
		hdr, payload, derr := DecodeDatagram(raw)
		if derr != nil {
			continue
		}
		var handler DatagramHandler
		if hp := n.fastDgramHandlers[hdr.Kind].Load(); hp != nil {
			handler = *hp
		}
		if handler != nil {
			cp := make([]byte, len(payload))
			copy(cp, payload)
			handler(peer, hdr, cp)
		}
	}
}
const slowMeshStreamOpenThreshold = 500 * time.Millisecond

func (n *Node) OpenStream(ctx context.Context, peer PeerID, kind StreamKind) (stRet io.ReadWriteCloser, errRet error) {
	openStart := time.Now()
	defer func() {
		if fn := n.onSlowStreamOpen; fn != nil {
			if dur := time.Since(openStart); dur >= slowMeshStreamOpenThreshold {
				fn(peer, kind, dur, errRet)
			}
		}
	}()
	if !kind.IsValid() || kind == StreamPQCAuth {
		return nil, fmt.Errorf("%w: 0x%02x", ErrInvalidStreamKind, byte(kind))
	}
	if peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	if err := n.checkPeerAccess(peer); err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		conn, err := n.DialPeer(ctx, peer)
		if err != nil {
			return nil, err
		}
		pqcState := n.getConnPQC(conn)
		if pqcState != nil {
			select {
			case <-pqcState.done:
				if pqcState.err != nil {
					n.evictConn(peer, conn)
					return nil, pqcState.err
				}
			default:
			}
		}
		st, err := conn.OpenStreamSync(ctx)
		if err == nil {
			if _, werr := st.Write(streamKindHeaderBytes[kind][:]); werr == nil {
				n.maybeTriggerBackgroundSteer(peer, conn)
				return &MeshStream{node: n, stream: st, conn: conn, peer: peer, kind: kind, pqc: pqcState, closedCh: make(chan struct{})}, nil
			} else {
				st.CancelRead(0)
				st.CancelWrite(0)
				err = werr
			}
		}
		if pqcState != nil {
			select {
			case <-pqcState.done:
				if pqcState.err != nil {
					n.evictConn(peer, conn)
					return nil, pqcState.err
				}
			default:
			}
		}
		if lastErr = err; ctx.Err() != nil || isFatalSecurityDialErr(err) || errors.Is(err, ErrPQCAuthFailed) {
			return nil, err
		}
		n.evictConn(peer, conn)
		_ = conn.CloseWithError(errCodeNodeClosing, "reconnecting stale connection")
	}
	return nil, lastErr
}
func (n *Node) SendDatagram(ctx context.Context, peer PeerID, raw []byte) error {
	if len(raw) < DatagramHeaderSize || len(raw) > MaxDatagramSize {
		return fmt.Errorf("%w: size %d out of bounds [%d,%d]", ErrInvalidDatagram, len(raw), DatagramHeaderSize, MaxDatagramSize)
	}
	if err := n.checkPeerAccess(peer); err != nil {
		return err
	}
	conn, err := n.DialPeer(ctx, peer)
	if err != nil {
		return err
	}
	if pqcState := n.getConnPQC(conn); pqcState != nil {
		if err := pqcState.wait(ctx); err != nil {
			return err
		}
	}
	if err := conn.SendDatagram(raw); err != nil {
		if ctx.Err() != nil {
			return err
		}
		if conn.Context().Err() != nil {
			n.evictConn(peer, conn)
			conn2, derr := n.DialPeer(ctx, peer)
			if derr != nil {
				return err
			}
			if pqcState := n.getConnPQC(conn2); pqcState != nil {
				if perr := pqcState.wait(ctx); perr != nil {
					return perr
				}
			}
			return conn2.SendDatagram(raw)
		}
		return err
	}
	return nil
}
const (
	videoPaceThresholdPackets = 12
	videoPaceBatchSize        = 6
	videoPaceBatchDelay       = 200 * time.Microsecond
	videoPaceMaxFrameDelay    = 2 * time.Millisecond
)

func (n *Node) isWSSRelayConn(conn *quic.Conn, peer PeerID) bool {
	if conn == nil {
		return false
	}
	var relayURL string
	switch a := conn.RemoteAddr().(type) {
	case RelayAddr:
		relayURL = a.RelayURL
	case *RelayAddr:
		if a != nil {
			relayURL = a.RelayURL
		}
	default:
		return false
	}
	if isWSSRelayURL(relayURL) {
		return true
	}
	if n != nil && n.magic != nil {
		if uc, ok := n.magic.Relay().(*UDPRelayClient); ok && uc.IsPeerWSS(peer) {
			return true
		}
	}
	return false
}

func (n *Node) shouldPreferIncomingRelay(peer PeerID, existing, incoming *quic.Conn) bool {
	if existing == nil || existing.Context().Err() != nil {
		return true
	}
	st := existing.ConnectionStats()
	if st.SmoothedRTT >= 250*time.Millisecond {
		return true
	}
	if st.PacketsSent >= 16 && float64(st.PacketsLost)/float64(st.PacketsSent) >= 0.05 {
		return true
	}
	if n.isWSSRelayConn(incoming, peer) && !isDirectLANUDPAddr(existing.RemoteAddr()) {
		return true
	}
	return false
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if ctx == nil {
		time.Sleep(d)
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (n *Node) SendVideoNALU(ctx context.Context, peer PeerID, displaySlot uint16, frameID uint32, keyframe bool, nalu []byte) error {
	var flags uint8
	if keyframe {
		flags |= DatagramFlagKeyframe
	}
	return n.sendFragmentedVideoNALU(ctx, peer, frameID, flags, displaySlot, nalu)
}
func (n *Node) resolveDatagramConn(ctx context.Context, peer PeerID) (*quic.Conn, error) {
	if err := n.checkPeerAccess(peer); err != nil {
		return nil, err
	}
	conn, err := n.DialPeer(ctx, peer)
	if err != nil {
		return nil, err
	}
	if pqcState := n.getConnPQC(conn); pqcState != nil {
		if err := pqcState.wait(ctx); err != nil {
			return nil, err
		}
	}
	return conn, nil
}
func (n *Node) sendDatagramOnConn(ctx context.Context, peer PeerID, conn **quic.Conn, raw []byte) error {
	if err := (*conn).SendDatagram(raw); err != nil {
		if ctx.Err() != nil {
			return err
		}
		if (*conn).Context().Err() != nil {
			n.evictConn(peer, *conn)
			conn2, derr := n.resolveDatagramConn(ctx, peer)
			if derr != nil {
				return err
			}
			*conn = conn2
			return conn2.SendDatagram(raw)
		}
		return err
	}
	return nil
}
func (n *Node) initialDatagramPayloadLimit(conn *quic.Conn) int {
	if conn != nil {
		raddr := conn.RemoteAddr()
		if isIndirectMeshAddr(raddr) || n.magic.PathTracker().IsMTUClamped(raddr) {
			return safeClampedDatagramPayload
		}
	}
	return MaxDatagramPayload
}
func (n *Node) sendFragmentedVideoNALU(ctx context.Context, peer PeerID, frameID uint32, flags uint8, displaySlot uint16, payload []byte) error {
	conn, err := n.resolveDatagramConn(ctx, peer)
	if err != nil {
		return err
	}
	lossRate := n.peerLossRate(peer, conn)
	n.maybeTriggerBackgroundSteer(peer, conn)
	wssConn := n.isWSSRelayConn(conn, peer)
	maxPayload := n.initialDatagramPayloadLimit(conn)
	for attempt := 0; attempt < 2; attempt++ {
		var (
			pkts [][]byte
			err  error
		)
		if wssConn {
			// Reliable TCP/WSS relay does not drop individual shards; skip FEC parity
			// overhead to reduce S2 bandwidth and TCP bufferbloat.
			pkts, err = FragmentDatagram(DatagramVideoNALU, frameID, flags, displaySlot, payload, maxPayload)
		} else {
			pkts, err = EncodeVideoNALUWithAdaptiveFEC(frameID, flags, displaySlot, payload, maxPayload, lossRate)
		}
		if err != nil {
			return err
		}
		var tooLarge *quic.DatagramTooLargeError
		retry := false
		pace := !wssConn && len(pkts) > videoPaceThresholdPackets
		var pacedDelay time.Duration
		for i, pkt := range pkts {
			if i > 0 && i%4 == 0 {
				n.maybeTriggerBackgroundSteer(peer, conn)
			}
			if pace && i > 0 && i%videoPaceBatchSize == 0 && pacedDelay < videoPaceMaxFrameDelay {
				delay := videoPaceBatchDelay
				if rem := videoPaceMaxFrameDelay - pacedDelay; delay > rem {
					delay = rem
				}
				pacedDelay += delay
				if serr := sleepWithContext(ctx, delay); serr != nil {
					return serr
				}
			}
			err := n.sendDatagramOnConn(ctx, peer, &conn, pkt)
			if err == nil {
				continue
			}
			if attempt == 0 && errors.As(err, &tooLarge) && tooLarge.MaxDatagramPayloadSize > DatagramHeaderSize {
				if adapted := int(tooLarge.MaxDatagramPayloadSize) - DatagramHeaderSize; adapted < maxPayload {
					maxPayload, retry = adapted, true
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
func (n *Node) SendInputEvent(ctx context.Context, peer PeerID, displaySlot uint16, seq uint32, payload []byte) error {
	return n.sendFragmentedDatagram(ctx, peer, DatagramInputEvent, seq, 0, displaySlot, payload)
}
func (n *Node) sendFragmentedDatagram(ctx context.Context, peer PeerID, kind DatagramKind, frameID uint32, flags uint8, displaySlot uint16, payload []byte) error {
	conn, err := n.resolveDatagramConn(ctx, peer)
	if err != nil {
		return err
	}
	maxPayload := n.initialDatagramPayloadLimit(conn)
	for attempt := 0; attempt < 2; attempt++ {
		pkts, err := FragmentDatagram(kind, frameID, flags, displaySlot, payload, maxPayload)
		if err != nil {
			return err
		}
		var tooLarge *quic.DatagramTooLargeError
		retry := false
		for _, pkt := range pkts {
			err := n.sendDatagramOnConn(ctx, peer, &conn, pkt)
			if err == nil {
				continue
			}
			if attempt == 0 && errors.As(err, &tooLarge) && tooLarge.MaxDatagramPayloadSize > DatagramHeaderSize {
				if adapted := int(tooLarge.MaxDatagramPayloadSize) - DatagramHeaderSize; adapted < maxPayload {
					maxPayload, retry = adapted, true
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
func (n *Node) SendVideoPLI(ctx context.Context, peer PeerID, displaySlot uint16, lostFrameID uint32) error {
	pkt, err := EncodeDatagram(DatagramHeader{Kind: DatagramVideoPLI, FrameID: lostFrameID, FragIdx: 0, FragTotal: 1, Flags: 0, DisplaySlot: displaySlot}, nil)
	if err != nil {
		return err
	}
	return n.SendDatagram(ctx, peer, pkt)
}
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
func (n *Node) Close() error {
	var firstErr error
	n.closeOnce.Do(func() {
		if n.unsubRevoke != nil {
			n.unsubRevoke()
		}
		n.mu.Lock()
		n.closed = true
		conns := make([]*quic.Conn, 0, len(n.allConns))
		for c := range n.allConns {
			conns = append(conns, c)
		}
		n.conns, n.allConns, n.connPQC = make(map[PeerID]*quic.Conn), make(map[*quic.Conn]struct{}), make(map[*quic.Conn]*connPQCState)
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
