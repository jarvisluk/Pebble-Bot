package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/pathmgr"
)

// MultiProtocolOptions configures MultiProtocolDialer and ConnectMultiProtocol.
type MultiProtocolOptions struct {
	MeshTransportOptions

	// Registry overrides the default DriverRegistry (T2 TCP/TLS, T3 WSS, T4 L7).
	Registry *mesh.DriverRegistry

	// PathManager optionally provides a shared PathManager for 5-stage Happy Eyeballs racing.
	PathManager *pathmgr.PathManager

	// RacerConfig optionally customizes Happy Eyeballs stage delays when PathManager is nil.
	RacerConfig *pathmgr.RacerConfig

	// Lane selects LaneBulk (default) or LaneMedia.
	Lane pathmgr.Lane

	// OuterTLSConfig optionally overrides outer TLS config for WSS/H2/Poll drivers.
	OuterTLSConfig *tls.Config

	// USBOptions optionally appends Stage 0 usb_direct / Thunderbolt candidates.
	USBOptions *pathmgr.USBBuildOptions

	// QUICDialFunc optionally overrides QUIC/UDP candidate dialing (useful in tests).
	QUICDialFunc func(ctx context.Context, addr string, peer mesh.PeerID) (mesh.TransportSession, error)
}

// MultiProtocolDialer races multi-transport mesh:// endpoints across QUIC/UDP,
// T2 TCP/TLS 443 + Yamux, T3 WSS + Inner TLS + Yamux, and T4 H2/Poll fallbacks
// using pebble-kit's PathManager and DriverRegistry.
type MultiProtocolDialer struct {
	opts       MultiProtocolOptions
	registry   *mesh.DriverRegistry
	pathMgr    *pathmgr.PathManager
	identity   *mesh.Identity
	streamKind mesh.StreamKind
	lane       pathmgr.Lane

	mu       sync.Mutex
	node     *mesh.Node
	ownsNode bool
	closed   bool
}

// NewMultiProtocolDialer creates a MultiProtocolDialer with sensible defaults.
func NewMultiProtocolDialer(opts MultiProtocolOptions) (*MultiProtocolDialer, error) {
	kind := opts.StreamKind
	if kind == 0 {
		kind = mesh.StreamHTTP
	}
	if !kind.IsValid() || kind == mesh.StreamPQCAuth {
		return nil, fmt.Errorf("invalid mesh transport stream kind: %s", kind)
	}

	id := opts.Identity
	if id == nil && opts.Node != nil {
		id = opts.Node.Identity()
	}
	if id == nil {
		var err error
		if opts.StateDir != "" {
			id, err = mesh.LoadOrCreateIdentity(opts.StateDir)
		} else {
			id, err = mesh.GenerateIdentity()
		}
		if err != nil {
			return nil, fmt.Errorf("init multi-protocol identity: %w", err)
		}
	}

	reg := opts.Registry
	if reg == nil {
		reg = mesh.NewDefaultDriverRegistry()
	}

	lane := opts.Lane
	if lane == "" {
		lane = pathmgr.LaneBulk
	}

	pm := opts.PathManager
	if pm == nil {
		var rcfg pathmgr.RacerConfig
		if opts.RacerConfig != nil {
			rcfg = *opts.RacerConfig
		} else {
			rcfg = pathmgr.DefaultRacerConfig()
		}
		pm = pathmgr.NewPathManager(pathmgr.ManagerConfig{
			Racer:     rcfg,
			CloseConn: closeTransportSession,
		})
	}

	return &MultiProtocolDialer{
		opts:       opts,
		registry:   reg,
		pathMgr:    pm,
		identity:   id,
		streamKind: kind,
		lane:       lane,
		node:       opts.Node,
		ownsNode:   opts.OwnsNode,
	}, nil
}

// PathManager returns the underlying PathManager.
func (d *MultiProtocolDialer) PathManager() *pathmgr.PathManager { return d.pathMgr }

// Registry returns the underlying DriverRegistry.
func (d *MultiProtocolDialer) Registry() *mesh.DriverRegistry { return d.registry }

// Identity returns the client identity used for mTLS handshakes.
func (d *MultiProtocolDialer) Identity() *mesh.Identity { return d.identity }

// Close releases any lazily created mesh.Node owned by the dialer.
func (d *MultiProtocolDialer) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	node := d.node
	owns := d.ownsNode
	d.node = nil
	d.ownsNode = false
	d.mu.Unlock()

	if owns && node != nil {
		return node.Close()
	}
	return nil
}

func (d *MultiProtocolDialer) ensureNode() (*mesh.Node, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, net.ErrClosed
	}
	if d.node != nil {
		return d.node, nil
	}
	nodeCfg := mesh.NodeConfig{
		Identity:          d.identity,
		StateDir:          d.opts.StateDir,
		ListenAddr:        d.opts.ListenAddr,
		Relay:             d.opts.Relay,
		Manifest:          d.opts.Manifest,
		IsRevoked:         d.opts.IsRevoked,
		DirectDialTimeout: d.opts.DirectDialTimeout,
	}
	ApplyDefaultMeshQUICConfig(&nodeCfg)
	node, err := mesh.NewNode(nodeCfg)
	if err != nil {
		return nil, err
	}
	RegisterTailcatUnderlayDialer(node)
	d.node = node
	d.ownsNode = true
	return node, nil
}

// BuildMultiProtocolCandidates converts parsed mesh:// endpoints into
// PathManager candidates for 5-stage Happy Eyeballs racing.
func BuildMultiProtocolCandidates(parsed mesh.ParsedMeshEndpoints, lane pathmgr.Lane) []pathmgr.Candidate {
	if lane == "" {
		lane = pathmgr.LaneBulk
	}
	capHint := 1 + len(parsed.ExtraAddrs) + len(parsed.Endpoints) + 2
	out := make([]pathmgr.Candidate, 0, capHint)
	seen := make(map[string]struct{}, capHint)

	add := func(c pathmgr.Candidate) {
		if c.Addr == "" {
			return
		}
		key := string(c.Class) + "|" + c.Metadata["proto"] + "|" + c.Addr
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, c)
	}

	if addr := strings.TrimSpace(parsed.PrimaryAddr); addr != "" {
		add(pathmgr.Candidate{
			ID:       "quic-primary-" + addr,
			Addr:     addr,
			Class:    classifyQUICCandidateClass(addr),
			IsIPv6:   isIPv6HostPort(addr),
			Priority: 1000 - mesh.DefaultEndpointPriority("quic"),
			Lane:     lane,
			Metadata: map[string]string{"proto": "quic"},
		})
	}
	for i, extra := range parsed.ExtraAddrs {
		addr := strings.TrimSpace(extra)
		if addr == "" {
			continue
		}
		add(pathmgr.Candidate{
			ID:       "quic-extra-" + strconv.Itoa(i) + "-" + addr,
			Addr:     addr,
			Class:    classifyQUICCandidateClass(addr),
			IsIPv6:   isIPv6HostPort(addr),
			Priority: 990 - mesh.DefaultEndpointPriority("quic"),
			Lane:     lane,
			Metadata: map[string]string{"proto": "quic"},
		})
	}

	for i, ep := range mesh.SortEndpoints(parsed.Endpoints) {
		proto := strings.ToLower(strings.TrimSpace(ep.Proto))
		addr := strings.TrimSpace(ep.Addr)
		if addr == "" {
			continue
		}
		effPrio := ep.Priority
		if effPrio <= 0 {
			effPrio = mesh.DefaultEndpointPriority(proto)
		}
		scorePrio := 1000 - effPrio
		idxStr := strconv.Itoa(i)
		metaCap := 2
		if ep.SNI != "" {
			metaCap++
		}
		if ep.ALPN != "" {
			metaCap++
		}
		if ep.Path != "" {
			metaCap++
		}
		meta := make(map[string]string, metaCap)
		meta["raw_addr"] = addr
		if ep.SNI != "" {
			meta["sni"] = ep.SNI
		}
		if ep.ALPN != "" {
			meta["alpn"] = ep.ALPN
		}
		if ep.Path != "" {
			meta["path"] = ep.Path
		}

		switch proto {
		case "quic":
			meta["proto"] = "quic"
			add(pathmgr.Candidate{
				ID:       "ep-" + idxStr + "-quic-" + addr,
				Addr:     addr,
				Class:    classifyQUICCandidateClass(addr),
				IsIPv6:   isIPv6HostPort(addr),
				Priority: scorePrio,
				Lane:     lane,
				Metadata: meta,
			})
		case "tcp":
			meta["proto"] = "tcp-tls"
			add(pathmgr.Candidate{
				ID:       "ep-" + idxStr + "-tcp-" + addr,
				Addr:     addr,
				Class:    pathmgr.TransportTCPTLS443,
				IsIPv6:   isIPv6HostPort(addr),
				Priority: scorePrio,
				Lane:     lane,
				Metadata: meta,
			})
		case "wss":
			meta["proto"] = "wss"
			add(pathmgr.Candidate{
				ID:       "ep-" + idxStr + "-wss-" + addr,
				Addr:     formatHTTPBasedEndpointURL("wss", addr, ep.Path, mesh.DefaultWSSMeshPath),
				Class:    pathmgr.TransportRelayWSS,
				IsIPv6:   isIPv6HostPort(addr),
				Priority: scorePrio,
				Lane:     lane,
				Metadata: meta,
			})
		case "h2":
			meta["proto"] = "h2stream"
			add(pathmgr.Candidate{
				ID:       "ep-" + idxStr + "-h2-" + addr,
				Addr:     formatHTTPBasedEndpointURL("https", addr, ep.Path, mesh.DefaultH2StreamPath),
				Class:    pathmgr.TransportRelayWSS,
				IsIPv6:   isIPv6HostPort(addr),
				Priority: scorePrio,
				Lane:     lane,
				Metadata: meta,
			})
		case "poll":
			meta["proto"] = "poll"
			add(pathmgr.Candidate{
				ID:       "ep-" + idxStr + "-poll-" + addr,
				Addr:     formatHTTPBasedEndpointURL("https", addr, ep.Path, mesh.DefaultPollPath),
				Class:    pathmgr.TransportRelayWSS,
				IsIPv6:   isIPv6HostPort(addr),
				Priority: scorePrio,
				Lane:     lane,
				Metadata: meta,
			})
		}
	}

	if tc := strings.TrimSpace(parsed.TailcatAddr); tc != "" {
		add(pathmgr.Candidate{
			ID:       "tailcat-" + tc,
			Addr:     tc,
			Class:    pathmgr.TransportWANP2P,
			Priority: 150,
			Lane:     lane,
			Metadata: map[string]string{"proto": "quic", "tailcat": tc},
		})
	}
	if relay := strings.TrimSpace(parsed.Relay); relay != "" {
		add(pathmgr.Candidate{
			ID:       "relay-" + relay,
			Addr:     relay,
			Class:    pathmgr.TransportRelayWSS,
			Priority: 100,
			Lane:     lane,
			Metadata: map[string]string{"proto": "quic", "relay": relay},
		})
	}
	return out
}

// DialSession parses rawLink, races all candidate endpoints via PathManager, and
// returns the winning TransportSession along with the DialResult.
func (d *MultiProtocolDialer) DialSession(ctx context.Context, rawLink string) (mesh.TransportSession, pathmgr.DialResult, error) {
	cleanLink, _ := ExtractTokenFromLink(rawLink)
	cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
	parsed, err := mesh.ParseMeshEndpoints(cleanLink)
	if err != nil {
		return nil, pathmgr.DialResult{}, err
	}
	if parsed.Peer == nil || parsed.Peer.IsZero() {
		return nil, pathmgr.DialResult{}, errors.New("mesh link missing peer id")
	}

	candidates := BuildMultiProtocolCandidates(parsed, d.lane)
	if d.opts.USBOptions != nil {
		if usbCands := d.pathMgr.USBBuilder().BuildAll(*d.opts.USBOptions); len(usbCands) > 0 {
			candidates = append(usbCands, candidates...)
		}
	}
	if len(candidates) == 0 {
		return nil, pathmgr.DialResult{}, pathmgr.ErrNoCandidates
	}

	peer := *parsed.Peer
	meshLane := mesh.LaneBulk
	if d.lane == pathmgr.LaneMedia {
		meshLane = mesh.LaneMedia
	}

	res, err := d.pathMgr.DialPeer(ctx, peer.String(), d.lane, candidates, func(dctx context.Context, c pathmgr.Candidate) (any, error) {
		proto := ""
		if c.Metadata != nil {
			proto = c.Metadata["proto"]
		}
		if proto == "quic" {
			if d.opts.QUICDialFunc != nil {
				return d.opts.QUICDialFunc(dctx, c.Addr, peer)
			}
			node, nerr := d.ensureNode()
			if nerr != nil {
				return nil, nerr
			}
			node.AddPeer(peer, c.Addr)
			qconn, qerr := node.DialPeer(dctx, peer)
			if qerr != nil {
				return nil, qerr
			}
			return mesh.NewQUICSessionAdapter(qconn, peer, meshLane, mesh.DefaultQUICCapabilities(mesh.TransportClass(c.Class))), nil
		}

		peerCopy := peer
		auth := mesh.SessionAuthConfig{
			Identity:           d.identity,
			ExpectedPeer:       &peerCopy,
			IsRevoked:          d.opts.IsRevoked,
			IsTrustedPeer:      d.opts.IsTrustedPeer,
			TLSConfig:          d.opts.OuterTLSConfig,
			ClientSessionCache: d.opts.ClientSessionCache,
		}
		if c.Metadata != nil {
			if alpn := strings.TrimSpace(c.Metadata["alpn"]); alpn != "" {
				auth.ALPN = []string{alpn}
			}
		}

		dc := mesh.DialCandidate{
			PeerID:         peer,
			Address:        c.Addr,
			TransportClass: mesh.TransportClass(c.Class),
			Protocol:       proto,
			Priority:       c.Priority,
			Lane:           meshLane,
			Metadata:       c.Metadata,
		}
		if proto == "wss" || proto == "h2stream" || proto == "poll" {
			dc.RelayURL = c.Addr
		}
		return d.registry.Dial(dctx, dc, auth)
	})
	if err != nil {
		return nil, res, err
	}

	sess, ok := res.Conn.(mesh.TransportSession)
	if !ok || sess == nil {
		return nil, res, errors.New("multi-protocol dial did not return a TransportSession")
	}
	return sess, res, nil
}

// ConnectMultiProtocol establishes a multi-protocol TransportSession for rawLink
// and returns a stream dialer compatible with ConnectMesh along with a cleanup func.
func ConnectMultiProtocol(ctx context.Context, rawLink string, opts MultiProtocolOptions) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error) {
	dialer, err := NewMultiProtocolDialer(opts)
	if err != nil {
		return nil, nil, err
	}
	sess, _, err := dialer.DialSession(ctx, rawLink)
	if err != nil {
		_ = dialer.Close()
		return nil, nil, err
	}
	kind := dialer.streamKind
	dial = func(dctx context.Context) (net.Conn, error) {
		return sess.OpenStream(dctx, kind)
	}
	var closeOnce sync.Once
	closeFn = func() error {
		var firstErr error
		closeOnce.Do(func() {
			if cerr := sess.CloseWithError(0, "closed"); cerr != nil {
				firstErr = cerr
			}
			if derr := dialer.Close(); derr != nil && firstErr == nil {
				firstErr = derr
			}
		})
		return firstErr
	}
	return dial, closeFn, nil
}

func closeTransportSession(c any) {
	if s, ok := c.(mesh.TransportSession); ok && s != nil {
		_ = s.CloseWithError(0, "racer-loser")
	}
}

func classifyQUICCandidateClass(hostPort string) pathmgr.TransportClass {
	h, _, err := net.SplitHostPort(strings.TrimSpace(hostPort))
	if err != nil {
		return pathmgr.TransportWANP2P
	}
	addr, err := netip.ParseAddr(strings.Trim(h, "[]"))
	if err != nil {
		return pathmgr.TransportWANP2P
	}
	if addr.IsLoopback() {
		return pathmgr.TransportLoopback
	}
	ip := net.IP(addr.AsSlice())
	if addr.IsPrivate() || addr.IsLinkLocalUnicast() || mesh.IsCGNATIP(ip) || mesh.IsLocalSubnetIP(ip) {
		return pathmgr.TransportLAN
	}
	return pathmgr.TransportWANP2P
}

func isIPv6HostPort(hostPort string) bool {
	h, _, err := net.SplitHostPort(strings.TrimSpace(hostPort))
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(strings.Trim(h, "[]"))
	return err == nil && addr.Is6() && !addr.Is4In6()
}

func formatHTTPBasedEndpointURL(scheme, hostPort, path, defaultPath string) string {
	p := strings.TrimSpace(path)
	if p == "" || p == "/" {
		p = defaultPath
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return scheme + "://" + strings.TrimSpace(hostPort) + p
}
