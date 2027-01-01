package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"github.com/jarvisluk/pebble-kit/mesh"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func (s *HTTPServer) selfHostID() string {
	if s.hub != nil {
		return s.hub.HostID()
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	return cmp.Or(host, "pebble")
}
func (s *HTTPServer) peerDesktopViewAllowed() bool {
	if s.hub == nil || s.hub.Config() == nil {
		return true
	}
	return s.hub.Config().Desktop.ShouldAllowPeerView()
}
func (s *HTTPServer) peerDesktopControlAllowed() bool {
	if s.hub == nil || s.hub.Config() == nil {
		return true
	}
	return s.hub.Config().Desktop.ShouldAllowPeerControl()
}
func (s *HTTPServer) configuredPeerHosts() []config.SyncPeerConfig {
	if s.hub == nil {
		return nil
	}
	_, peers, peerURL, peerToken := s.hub.ClusterSyncSnapshot()
	out, seen := make([]config.SyncPeerConfig, 0, len(peers)+1), make(map[string]bool)
	for _, p := range peers {
		u := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if u == "" {
			continue
		}
		id := strings.TrimSpace(p.ID)
		zzIf(id == "", func() { id = strings.TrimSpace(p.Label) })
		if id = cmp.Or(id, u); seen[id] {
			continue
		}
		seen[id], p.ID, p.URL = true, id, u
		zzIf(p.Priority <= 0, func() { p.Priority = 20 })
		out = append(out, p)
	}
	if len(out) == 0 && strings.TrimSpace(peerURL) != "" {
		u := strings.TrimRight(strings.TrimSpace(peerURL), "/")
		out = append(out, config.SyncPeerConfig{ID: "peer", Label: "Peer Host", URL: u, Token: peerToken, Priority: 20})
	}
	return out
}

// liveSyncPeerHosts returns static sync.peers plus any currently connected,
// trusted (and non-revoked) same-mesh peers not already represented in static
// config. This guarantees live SSE events (bot_status, turn_chunk, tool_use,
// task_*) still reach peers even when sync.peers is temporarily asymmetric.
func (s *HTTPServer) liveSyncPeerHosts() []config.SyncPeerConfig {
	out := s.configuredPeerHosts()
	if s == nil || s.hub == nil {
		return out
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		return out
	}
	connPeers := mn.ConnectedPeers()
	if len(connPeers) == 0 {
		return out
	}
	selfPID := mn.PeerID()
	seenMesh := make(map[mesh.PeerID]bool, len(out))
	for _, p := range out {
		if pid, ok := s.resolveKnownPeerMeshID(p); ok && !pid.IsZero() {
			seenMesh[pid] = true
		}
	}
	for _, pid := range connPeers {
		if pid.IsZero() || pid == selfPID || seenMesh[pid] {
			continue
		}
		if !s.isMeshPeerTrusted(pid) {
			continue
		}
		seenMesh[pid] = true
		pidStr := pid.String()
		out = append(out, config.SyncPeerConfig{
			ID:       pidStr,
			Label:    pidStr[:min(12, len(pidStr))],
			URL:      "pebble://mesh/" + pidStr,
			Priority: 20,
		})
	}
	return out
}
func (s *HTTPServer) findPeerHost(hostID string) (config.SyncPeerConfig, bool) {
	want := strings.TrimSpace(hostID)
	if want == "" || s.hub == nil {
		return config.SyncPeerConfig{}, false
	}
	_, peers, peerURL, peerToken := s.hub.ClusterSyncSnapshot()
	hasAny := false
	for _, p := range peers {
		u := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if u == "" {
			continue
		}
		hasAny = true
		id := strings.TrimSpace(p.ID)
		zzIf(id == "", func() { id = strings.TrimSpace(p.Label) })
		id = cmp.Or(id, u)
		if id == want || strings.EqualFold(id, want) {
			p.ID, p.URL = id, u
			zzIf(p.Priority <= 0, func() { p.Priority = 20 })
			return p, true
		}
		if pid, ok := s.resolveKnownPeerMeshID(p); ok && strings.EqualFold(pid.String(), want) {
			p.ID, p.URL = id, u
			zzIf(p.Priority <= 0, func() { p.Priority = 20 })
			return p, true
		}
	}
	if !hasAny && strings.TrimSpace(peerURL) != "" && strings.EqualFold("peer", want) {
		u := strings.TrimRight(strings.TrimSpace(peerURL), "/")
		return config.SyncPeerConfig{ID: "peer", Label: "Peer Host", URL: u, Token: peerToken, Priority: 20}, true
	}
	// Fallback to connected trusted pure-Mesh peers not statically listed in sync.peers.
	livePeers := s.liveSyncPeerHosts()
	for _, p := range livePeers {
		id := strings.TrimSpace(p.ID)
		if id == want || strings.EqualFold(id, want) {
			return p, true
		}
		if pid, ok := s.resolveKnownPeerMeshID(p); ok && strings.EqualFold(pid.String(), want) {
			return p, true
		}
	}
	// Resolve logical hostID/nodeName advertised via PeerCapabilities to its live Mesh peer.
	if s.hub != nil {
		for _, c := range s.hub.PeerCapabilities(context.Background()) {
			capPeerID := strings.TrimSpace(c.PeerID)
			if capPeerID == "" {
				continue
			}
			if strings.EqualFold(capPeerID, want) || strings.EqualFold(strings.TrimSpace(c.DisplayName()), want) {
				for _, p := range livePeers {
					if strings.EqualFold(strings.TrimSpace(p.ID), capPeerID) {
						return p, true
					}
					if pid, ok := s.resolveKnownPeerMeshID(p); ok && strings.EqualFold(pid.String(), capPeerID) {
						return p, true
					}
				}
			}
		}
	}
	log.Printf("[peer-lookup] no peer host matched target=%q (configured=%d, live=%d)", want, len(peers), len(livePeers))
	return config.SyncPeerConfig{}, false
}

const defaultPeerPoolIdleTTL, defaultPeerPoolSweepInterval, defaultPeerPoolDialTimeout = 2 * time.Minute, 30 * time.Second, 4 * time.Second

type peerTailcatConnectFunc func(ctx context.Context, link string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error)
type peerTunnelPoolOptions struct {
	baseCtx                             context.Context
	idleTTL, sweepInterval, dialTimeout time.Duration
	tailcatConnect                      peerTailcatConnectFunc
	tailscaleDial                       func(ctx context.Context, addr string) (net.Conn, error)
	meshNode                            func() *mesh.Node
	onDirectUpgrade                     func()
	now                                 func() time.Time
}
type peerHTTPTransport interface {
	http.RoundTripper
	CloseIdleConnections()
}
type peerTunnelEntry struct {
	key, baseURL        string
	meshPeerID          mesh.PeerID
	transport           peerHTTPTransport
	rt                  *peerRoundTripper
	closeFn             func() error
	active              int
	lastUsed            time.Time
	evicted, closed     bool
	consecutiveTimeouts atomic.Int32
}

const maxPeerEntryConsecutiveTimeouts = 3

func isTransientPeerTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func shouldEvictPeerEntry(entry *peerTunnelEntry, err error) bool {
	if err == nil {
		if entry != nil {
			entry.consecutiveTimeouts.Store(0)
		}
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if isTransientPeerTimeoutErr(err) {
		if entry == nil {
			return false
		}
		return entry.consecutiveTimeouts.Add(1) >= maxPeerEntryConsecutiveTimeouts
	}
	return true
}

func (s *HTTPServer) connectedMeshPeerSet() map[mesh.PeerID]bool {
	if s == nil || s.hub == nil {
		return nil
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		return nil
	}
	peers := mn.ConnectedPeers()
	if len(peers) == 0 {
		return nil
	}
	set := make(map[mesh.PeerID]bool, len(peers))
	for _, pid := range peers {
		set[pid] = true
	}
	return set
}

func (s *HTTPServer) isPeerTargetOnline(peer config.SyncPeerConfig, obs cluster.PeerObservation, hasObs bool, connectedMeshPeers map[mesh.PeerID]bool) bool {
	if hasObs && obs.Online {
		return true
	}
	if len(connectedMeshPeers) == 0 {
		return false
	}
	cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(peer.URL))
	if cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/"); tunnel.IsMeshURL(cleanURL) {
		if parsed, err := tunnel.ParseMeshLinkFull(cleanURL); err == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
			if connectedMeshPeers[*parsed.Peer] {
				return true
			}
		}
	}
	if key := strings.ToLower(strings.TrimSpace(peer.ID)); key != "" {
		s.peerMeshMu.Lock()
		ep, ok := s.peerMeshEndpoints[key]
		s.peerMeshMu.Unlock()
		if ok && !ep.PeerID.IsZero() && connectedMeshPeers[ep.PeerID] {
			return true
		}
	}
	return false
}

func (e *peerTunnelEntry) closeNow() {
	if e == nil {
		return
	}
	zzIf(e.transport != nil, func() { e.transport.CloseIdleConnections() })
	zzIf(e.closeFn != nil, func() { _ = e.closeFn() })
}

type peerDialCall struct {
	done       chan struct{}
	entry      *peerTunnelEntry
	err        error
	meshPeerID mesh.PeerID
	cancel     context.CancelFunc
}
type peerTunnelPool struct {
	ctx                                 context.Context
	cancel                              context.CancelFunc
	idleTTL, sweepInterval, dialTimeout time.Duration
	tailcatConnect                      peerTailcatConnectFunc
	tailscaleDial                       func(ctx context.Context, addr string) (net.Conn, error)
	meshNode                            func() *mesh.Node
	onDirectUpgrade                     func()
	now                                 func() time.Time
	mu                                  sync.Mutex
	closed                              bool
	entries                             map[string]*peerTunnelEntry
	inflight                            map[string]*peerDialCall
	sweepTimer                          *time.Timer
}

func newPeerTunnelPool(opts peerTunnelPoolOptions) *peerTunnelPool {
	baseCtx := opts.baseCtx
	zzIf(baseCtx == nil, func() { baseCtx = context.Background() })
	ctx, cancel := context.WithCancel(baseCtx)
	idleTTL := opts.idleTTL
	zzIf(idleTTL <= 0, func() { idleTTL = defaultPeerPoolIdleTTL })
	sweepInterval := opts.sweepInterval
	zzIf(sweepInterval <= 0, func() { sweepInterval = defaultPeerPoolSweepInterval })
	sweepInterval = min(sweepInterval, idleTTL)
	dialTimeout := opts.dialTimeout
	zzIf(dialTimeout <= 0, func() { dialTimeout = defaultPeerPoolDialTimeout })
	tailcatConnect := opts.tailcatConnect
	zzIf(tailcatConnect == nil, func() { tailcatConnect = tunnel.Connect })
	nowFn := opts.now
	zzIf(nowFn == nil, func() { nowFn = time.Now })
	return &peerTunnelPool{ctx: ctx, cancel: cancel, idleTTL: idleTTL, sweepInterval: sweepInterval, dialTimeout: dialTimeout, tailcatConnect: tailcatConnect, tailscaleDial: opts.tailscaleDial, meshNode: opts.meshNode, onDirectUpgrade: opts.onDirectUpgrade, now: nowFn, entries: make(map[string]*peerTunnelEntry), inflight: make(map[string]*peerDialCall)}
}
func normalizePeerTarget(peer config.SyncPeerConfig) (key, kind, dialTarget, baseURL, token string, meshPeerID mesh.PeerID, err error) {
	rawURL := strings.TrimSpace(peer.URL)
	if rawURL == "" {
		return "", "", "", "", "", mesh.ZeroPeerID, errors.New("peer url is empty")
	}
	cleanLink, linkTok := tunnel.ExtractTokenFromLink(rawURL)
	cleanLink, token = strings.TrimRight(strings.TrimSpace(cleanLink), "/"), strings.TrimSpace(peer.Token)
	zzIf(token == "", func() { token = strings.TrimSpace(linkTok) })
	lower := strings.ToLower(cleanLink)
	if tunnel.IsMeshURL(cleanLink) {
		pid, _, merr := tunnel.ParseMeshLink(cleanLink)
		if merr != nil {
			return "", "", "", "", "", mesh.ZeroPeerID, merr
		}
		var parsedPID mesh.PeerID
		if pid != nil {
			parsedPID = *pid
		}
		return cleanLink, "mesh", cleanLink, "http://mesh.local", token, parsedPID, nil
	}
	if strings.HasPrefix(lower, "tailcat://") {
		return cleanLink, "tailcat", cleanLink, "http://tailcat.local", token, mesh.ZeroPeerID, nil
	}
	if strings.HasPrefix(lower, "tailscale://") {
		addr, perr := tunnel.ParseTailscaleLink(cleanLink)
		if perr != nil {
			return "", "", "", "", "", mesh.ZeroPeerID, perr
		}
		return "tailscale://" + strings.ToLower(addr), "tailscale", addr, "http://" + addr, token, mesh.ZeroPeerID, nil
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		u, uerr := url.Parse(cleanLink)
		if uerr != nil || u.Host == "" {
			return "", "", "", "", "", mesh.ZeroPeerID, fmt.Errorf("invalid peer url: %s", cleanLink)
		}
		canon := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.Path, "/")
		return canon, "http", "", cleanLink, token, mesh.ZeroPeerID, nil
	}
	return cleanLink, "http", "", cleanLink, token, mesh.ZeroPeerID, nil
}
func (p *peerTunnelPool) ensureSweepTimerLocked() {
	if p.closed || len(p.entries) == 0 || p.sweepTimer != nil {
		return
	}
	p.sweepTimer = time.AfterFunc(p.sweepInterval, p.sweepIdle)
}
func (p *peerTunnelPool) collectExpiredLocked() []*peerTunnelEntry {
	now := p.now()
	var expired []*peerTunnelEntry
	for k, e := range p.entries {
		if e.active == 0 && !e.lastUsed.IsZero() && now.Sub(e.lastUsed) >= p.idleTTL {
			delete(p.entries, k)
			e.evicted = true
			zzIf(!e.closed, func() { e.closed = true; expired = append(expired, e) })
		}
	}
	return expired
}
func (p *peerTunnelPool) sweepIdle() {
	p.mu.Lock()
	if p.sweepTimer = nil; p.closed {
		p.mu.Unlock()
		return
	}
	expired := p.collectExpiredLocked()
	zzIf(len(p.entries) > 0, func() { p.ensureSweepTimerLocked() })
	p.mu.Unlock()
	for _, e := range expired {
		e.closeNow()
	}
}
func (p *peerTunnelPool) dialEntry(parentCtx context.Context, kind, key, dialTarget, baseURL string, meshPeerID mesh.PeerID) (*peerTunnelEntry, error) {
	if parentCtx == nil {
		parentCtx = p.ctx
	}
	dialCtx, cancel := context.WithTimeout(parentCtx, p.dialTimeout)
	defer cancel()
	switch kind {
	case "mesh":
		var dial func(context.Context) (net.Conn, error)
		var closeFn func() error
		var err error
		if p.meshNode != nil {
			if mn := p.meshNode(); mn != nil {
				var mtr *tunnel.MeshTransport
				if mtr, err = tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Node: mn, OwnsNode: false, StreamKind: mesh.StreamHTTP}); err == nil {
					if pid, derr := mtr.Node().DialTarget(dialCtx, dialTarget); derr != nil {
						_ = mtr.Close()
						err = derr
					} else {
						if meshPeerID.IsZero() {
							meshPeerID = pid
						}
						dial = mtr.DialFunc(dialTarget)
						closeFn = mtr.Close
					}
				}
			}
		}
		if dial == nil && err == nil {
			dial, closeFn, err = tunnel.ConnectMesh(dialCtx, dialTarget, tunnel.MeshTransportOptions{StreamKind: mesh.StreamHTTP})
		}
		if err != nil {
			return nil, err
		}
		tr := tunnel.NewAdaptiveTransport(dial, tunnel.AdaptiveTransportOptions{MaxIdleConnsPerHost: 32, IdleConnTimeout: 40 * time.Second, DisableH2C: true, AllowDirectMeshUpgrade: true, MeshNode: p.meshNode, OnDirectUpgrade: p.onDirectUpgrade})
		origClose := closeFn
		combinedClose := func() error {
			err1 := tr.Close()
			var err2 error
			if origClose != nil {
				err2 = origClose()
			}
			if err1 != nil {
				return err1
			}
			return err2
		}
		return &peerTunnelEntry{key: key, baseURL: baseURL, meshPeerID: meshPeerID, transport: tr, closeFn: combinedClose, lastUsed: p.now()}, nil
	case "tailcat":
		dial, closeFn, err := p.tailcatConnect(dialCtx, dialTarget)
		if err != nil {
			return nil, err
		}
		tr := tunnel.NewAdaptiveTransport(dial, tunnel.AdaptiveTransportOptions{MaxIdleConnsPerHost: 32, IdleConnTimeout: 40 * time.Second, DisableH2C: true, AllowDirectMeshUpgrade: true, MeshNode: p.meshNode, OnDirectUpgrade: p.onDirectUpgrade})
		origClose := closeFn
		combinedClose := func() error {
			err1 := tr.Close()
			var err2 error
			if origClose != nil {
				err2 = origClose()
			}
			if err1 != nil {
				return err1
			}
			return err2
		}
		return &peerTunnelEntry{key: key, baseURL: baseURL, transport: tr, closeFn: combinedClose, lastUsed: p.now()}, nil
	case "tailscale":
		if p.tailscaleDial != nil {
			targetAddr, dialFn := dialTarget, p.tailscaleDial
			tr := tunnel.NewAdaptiveTransport(func(dctx context.Context) (net.Conn, error) { return dialFn(dctx, targetAddr) }, tunnel.AdaptiveTransportOptions{MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, AllowDirectMeshUpgrade: true, MeshNode: p.meshNode, OnDirectUpgrade: p.onDirectUpgrade})
			return &peerTunnelEntry{key: key, baseURL: baseURL, transport: tr, closeFn: tr.Close, lastUsed: p.now()}, nil
		}
		tr := &http.Transport{MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, ReadBufferSize: 256 * 1024, WriteBufferSize: 256 * 1024}
		return &peerTunnelEntry{key: key, baseURL: baseURL, transport: tr, lastUsed: p.now()}, nil
	default:
		tr := &http.Transport{MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, ReadBufferSize: 256 * 1024, WriteBufferSize: 256 * 1024}
		return &peerTunnelEntry{key: key, baseURL: baseURL, transport: tr, lastUsed: p.now()}, nil
	}
}

var errPeerTunnelPoolDialInvalidated = errors.New("peer tunnel pool dial invalidated")

func (p *peerTunnelPool) acquire(ctx context.Context, peer config.SyncPeerConfig) (*peerTunnelEntry, string, error) {
	key, kind, dialTarget, baseURL, token, meshPeerID, err := normalizePeerTarget(peer)
	if err != nil {
		return nil, "", err
	}
	retriedInvalidated := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, "", errors.New("peer tunnel pool is closed")
		}
		var expiredEntry *peerTunnelEntry
		now := p.now()
		if e := p.entries[key]; e != nil && !e.evicted {
			if e.active == 0 && !e.lastUsed.IsZero() && now.Sub(e.lastUsed) >= p.idleTTL {
				delete(p.entries, key)
				e.evicted = true
				if !e.closed {
					e.closed = true
					expiredEntry = e
				}
			} else {
				e.active++
				e.lastUsed = now
				p.mu.Unlock()
				return e, token, nil
			}
		}
		call, leader := p.inflight[key], false
		var dialCtx context.Context
		if call == nil {
			var dialCancel context.CancelFunc
			dialCtx, dialCancel = context.WithCancel(p.ctx)
			call = &peerDialCall{done: make(chan struct{}), meshPeerID: meshPeerID, cancel: dialCancel}
			p.inflight[key], leader = call, true
		}
		p.mu.Unlock()
		if expiredEntry != nil {
			expiredEntry.closeNow()
		}
		if leader {
			go func() {
				defer call.cancel()
				entry, derr := p.dialEntry(dialCtx, kind, key, dialTarget, baseURL, meshPeerID)
				var closeAfterUnlock *peerTunnelEntry
				p.mu.Lock()
				if p.inflight[key] == call {
					delete(p.inflight, key)
				}
				if derr != nil {
					call.err = derr
				} else if p.closed || dialCtx.Err() != nil {
					entry.evicted = true
					entry.closed = true
					closeAfterUnlock = entry
					call.err = errPeerTunnelPoolDialInvalidated
				} else {
					entry.rt = &peerRoundTripper{pool: p, entry: entry}
					entry.lastUsed = p.now()
					p.entries[key] = entry
					p.ensureSweepTimerLocked()
					call.entry = entry
				}
				close(call.done)
				p.mu.Unlock()
				zzIf(closeAfterUnlock != nil, func() { closeAfterUnlock.closeNow() })
			}()
		}
		select {
		case <-call.done:
			if errors.Is(call.err, errPeerTunnelPoolDialInvalidated) && ctx.Err() == nil && p.ctx.Err() == nil && !retriedInvalidated {
				retriedInvalidated = true
				continue
			}
			if call.err != nil {
				return nil, "", call.err
			}
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-p.ctx.Done():
			return nil, "", errors.New("peer tunnel pool is closed")
		}
	}
}
func (p *peerTunnelPool) release(entry *peerTunnelEntry) {
	if p == nil || entry == nil {
		return
	}
	var shouldClose bool
	p.mu.Lock()
	zzIf(entry.active > 0, func() { entry.active-- })
	entry.lastUsed = p.now()
	zzIf(entry.evicted && entry.active == 0 && !entry.closed, func() { entry.closed, shouldClose = true, true })
	p.mu.Unlock()
	zzIf(shouldClose, func() { entry.closeNow() })
}
func (p *peerTunnelPool) evict(entry *peerTunnelEntry) {
	if p == nil || entry == nil {
		return
	}
	var shouldClose bool
	p.mu.Lock()
	zzIf(p.entries[entry.key] == entry, func() { delete(p.entries, entry.key) })
	entry.evicted = true
	zzIf(entry.active == 0 && !entry.closed, func() { entry.closed, shouldClose = true, true })
	if len(p.entries) == 0 && p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	p.mu.Unlock()
	zzIf(shouldClose, func() { entry.closeNow() })
}
func (p *peerTunnelPool) evictPeer(peer config.SyncPeerConfig) {
	if p == nil {
		return
	}
	key, _, _, _, _, _, err := normalizePeerTarget(peer)
	if err != nil || key == "" {
		return
	}
	var (
		shouldClose bool
		entry       *peerTunnelEntry
	)
	p.mu.Lock()
	if e := p.entries[key]; e != nil {
		delete(p.entries, key)
		e.evicted = true
		if e.active == 0 && !e.closed {
			e.closed = true
			shouldClose = true
			entry = e
		}
	}
	if len(p.entries) == 0 && p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	p.mu.Unlock()
	if shouldClose && entry != nil {
		entry.closeNow()
	}
}
func (p *peerTunnelPool) evictMeshPeer(pid mesh.PeerID) {
	if p == nil || pid.IsZero() {
		return
	}
	var toClose []*peerTunnelEntry
	var toCancel []context.CancelFunc
	p.mu.Lock()
	for k, e := range p.entries {
		if e != nil && e.meshPeerID == pid {
			delete(p.entries, k)
			e.evicted = true
			if e.active == 0 && !e.closed {
				e.closed = true
				toClose = append(toClose, e)
			}
		}
	}
	for k, call := range p.inflight {
		if call != nil && call.meshPeerID == pid {
			delete(p.inflight, k)
			if call.cancel != nil {
				toCancel = append(toCancel, call.cancel)
			}
		}
	}
	if len(p.entries) == 0 && p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	p.mu.Unlock()
	for _, cancelFn := range toCancel {
		cancelFn()
	}
	for _, e := range toClose {
		e.closeNow()
	}
}
func (p *peerTunnelPool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	if p.closed = true; p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	toClose := make([]*peerTunnelEntry, 0, len(p.entries))
	for k, e := range p.entries {
		delete(p.entries, k)
		e.evicted = true
		zzIf(!e.closed, func() { e.closed = true; toClose = append(toClose, e) })
	}
	p.mu.Unlock()
	p.cancel()
	for _, e := range toClose {
		e.closeNow()
	}
}
func (p *peerTunnelPool) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

var currentProtocolHeaderVal = strconv.Itoa(protocol.CurrentProtocol)

type peerRoundTripper struct {
	pool  *peerTunnelPool
	entry *peerTunnelEntry
}

func isDirectMeshTransportFailure(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no recent network activity") ||
		strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "host is unreachable") ||
		strings.Contains(msg, "host is down") ||
		strings.Contains(msg, "network is down")
}

func setPeerProtocolHeaders(h http.Header) {
	if h == nil {
		return
	}
	h[canonicalHeaderProtocol] = headerValProtocol
	h[canonicalHeaderVersion] = headerValVersion
}

func hasPeerHeader(h http.Header, key string) bool {
	if len(h) == 0 {
		return false
	}
	vals := h[key]
	return len(vals) > 0 && vals[0] != ""
}

func (rt *peerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && (!hasPeerHeader(req.Header, canonicalHeaderProtocol) || !hasPeerHeader(req.Header, canonicalHeaderVersion)) {
		clone := req.Clone(req.Context())
		if !hasPeerHeader(clone.Header, canonicalHeaderProtocol) {
			clone.Header[canonicalHeaderProtocol] = headerValProtocol
		}
		if !hasPeerHeader(clone.Header, canonicalHeaderVersion) {
			clone.Header[canonicalHeaderVersion] = headerValVersion
		}
		req = clone
	}
	var preAddr net.Addr
	var mn *mesh.Node
	if rt.pool != nil && rt.pool.meshNode != nil && rt.entry != nil && !rt.entry.meshPeerID.IsZero() {
		mn = rt.pool.meshNode()
		if mn != nil {
			preAddr = mn.PeerRemoteAddr(rt.entry.meshPeerID)
		}
	}
	resp, err := rt.entry.transport.RoundTrip(req)
	if mn != nil {
		if err == nil {
			if tunnel.IsDirectWANMeshAddr(mn.PeerRemoteAddr(rt.entry.meshPeerID)) {
				mn.ReportDirectPathSuccess(rt.entry.meshPeerID)
			}
		} else if req == nil || req.Context().Err() == nil {
			if isDirectMeshTransportFailure(err) {
				addr := preAddr
				if addr == nil {
					addr = mn.PeerRemoteAddr(rt.entry.meshPeerID)
				}
				if tunnel.IsDirectWANMeshAddr(addr) {
					mn.ReportDirectPathFailure(rt.entry.meshPeerID, err)
				}
			}
		}
	}
	if shouldEvictPeerEntry(rt.entry, err) {
		rt.pool.evict(rt.entry)
	}
	return resp, err
}

var serverPeerPoolsMu sync.RWMutex
var serverPeerPools = make(map[*HTTPServer]*peerTunnelPool)

func (s *HTTPServer) peerPool() *peerTunnelPool {
	serverPeerPoolsMu.RLock()
	if p := serverPeerPools[s]; p != nil {
		serverPeerPoolsMu.RUnlock()
		return p
	}
	serverPeerPoolsMu.RUnlock()
	serverPeerPoolsMu.Lock()
	if p := serverPeerPools[s]; p != nil {
		serverPeerPoolsMu.Unlock()
		return p
	}
	baseCtx := s.serverBaseContext()
	p := newPeerTunnelPool(peerTunnelPoolOptions{
		baseCtx: baseCtx,
		tailscaleDial: func(ctx context.Context, addr string) (net.Conn, error) {
			s.tailscale.mu.Lock()
			n := s.tailscale.node
			s.tailscale.mu.Unlock()
			if n != nil {
				return n.Dial(ctx, addr)
			}
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		},
		meshNode: func() *mesh.Node {
			if s.hub == nil {
				return nil
			}
			return s.hub.MeshNode()
		},
		onDirectUpgrade: func() {
			s.scheduleFastPeerSync("eventlog", "")
		},
	})
	serverPeerPools[s] = p
	serverPeerPoolsMu.Unlock()
	go func() {
		<-baseCtx.Done()
		p.Close()
		serverPeerPoolsMu.Lock()
		zzIf(serverPeerPools[s] == p, func() { delete(serverPeerPools, s) })
		serverPeerPoolsMu.Unlock()
	}()
	return p
}
func (s *HTTPServer) setPeerPoolForTest(p *peerTunnelPool) func() {
	serverPeerPoolsMu.Lock()
	prev := serverPeerPools[s]
	serverPeerPools[s] = p
	serverPeerPoolsMu.Unlock()
	return func() {
		p.Close()
		serverPeerPoolsMu.Lock()
		if serverPeerPools[s] == p {
			if prev != nil {
				serverPeerPools[s] = prev
			} else {
				delete(serverPeerPools, s)
			}
		}
		serverPeerPoolsMu.Unlock()
	}
}
func (s *HTTPServer) dialPeerHTTP(ctx context.Context, peer config.SyncPeerConfig, timeout time.Duration) (*http.Client, string, string, func(), error) {
	zzIf(timeout <= 0, func() { timeout = 6 * time.Second })
	pool := s.peerPool()
	entry, peerToken, err := pool.acquire(ctx, peer)
	if err != nil {
		return nil, "", "", func() {}, err
	}
	rt := entry.rt
	if rt == nil {
		rt = &peerRoundTripper{pool: pool, entry: entry}
	}
	cli := &http.Client{Timeout: timeout, Transport: rt}
	var releaseOnce sync.Once
	cleanup := func() { releaseOnce.Do(func() { pool.release(entry) }) }
	return cli, entry.baseURL, peerToken, cleanup, nil
}
func (s *HTTPServer) evictPeerHTTP(peer config.SyncPeerConfig) {
	if s == nil {
		return
	}
	s.peerPool().evictPeer(peer)
}
func (s *HTTPServer) dialPeerWebSocket(ctx context.Context, hostID, endpointPath string, extraHeaders http.Header) (*websocket.Conn, *http.Response, func(), error) {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return nil, nil, func() {}, fmt.Errorf("peer host %q not configured", hostID)
	}
	return s.dialPeerWebSocketConfig(ctx, peer, endpointPath, extraHeaders)
}
func (s *HTTPServer) dialPeerWebSocketConfig(ctx context.Context, peer config.SyncPeerConfig, endpointPath string, extraHeaders http.Header) (*websocket.Conn, *http.Response, func(), error) {
	pool := s.peerPool()
	entry, peerToken, err := pool.acquire(ctx, peer)
	if err != nil {
		return nil, nil, func() {}, err
	}
	hdr := make(http.Header, len(extraHeaders)+2)
	for k, vals := range extraHeaders {
		hdr[k] = append([]string(nil), vals...)
	}
	zzIf(hdr.Get(protocol.HeaderProtocol) == "", func() { hdr.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol)) })
	zzIf(peerToken != "" && hdr.Get("Authorization") == "", func() { hdr.Set("Authorization", "Bearer "+peerToken) })
	zzIf(endpointPath != "" && !strings.HasPrefix(endpointPath, "/"), func() { endpointPath = "/" + endpointPath })
	wsClient := &http.Client{Transport: entry.transport}
	dialCtx, dialCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	conn, resp, err := websocket.Dial(dialCtx, entry.baseURL+endpointPath, &websocket.DialOptions{HTTPClient: wsClient, HTTPHeader: hdr})
	dialCancel()
	if err != nil {
		if resp == nil && shouldEvictPeerEntry(entry, err) {
			pool.evict(entry)
		}
		pool.release(entry)
		return nil, resp, func() {}, err
	}
	entry.consecutiveTimeouts.Store(0)
	var releaseOnce sync.Once
	cleanup := func() { releaseOnce.Do(func() { pool.release(entry) }) }
	return conn, resp, cleanup, nil
}
func splicePeerWebSockets(ctx context.Context, clientConn, peerConn *websocket.Conn, clientReadLimit, peerReadLimit int64) error {
	zzIf(clientReadLimit > 0, func() { clientConn.SetReadLimit(clientReadLimit) })
	zzIf(peerReadLimit > 0, func() { peerConn.SetReadLimit(peerReadLimit) })
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type pumpResult struct {
		err      error
		fromPeer bool
	}
	resCh := make(chan pumpResult, 2)
	pump := func(src, dst *websocket.Conn, fromPeer bool) {
		for {
			typ, data, err := src.Read(sctx)
			if err != nil {
				resCh <- pumpResult{err: err, fromPeer: fromPeer}
				return
			}
			if werr := dst.Write(sctx, typ, data); werr != nil {
				resCh <- pumpResult{err: werr, fromPeer: fromPeer}
				return
			}
		}
	}
	go pump(peerConn, clientConn, true)
	go pump(clientConn, peerConn, false)
	first := <-resCh
	if code := websocket.CloseStatus(first.err); isValidWireCloseCode(code) {
		var dst *websocket.Conn
		dst = zzPick(first.fromPeer, clientConn, peerConn)
		doneClose := make(chan struct{})
		go func() {
			defer close(doneClose)
			_ = dst.Close(code, "")
		}()
		select {
		case <-doneClose:
		case <-time.After(300 * time.Millisecond):
			_ = dst.CloseNow()
			<-doneClose
		}
	}
	cancel()
	_ = clientConn.CloseNow()
	_ = peerConn.CloseNow()
	<-resCh
	if ctx.Err() != nil {
		return nil
	}
	if code := websocket.CloseStatus(first.err); code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		return nil
	}
	return first.err
}

type peerVideoFrame struct {
	typ  websocket.MessageType
	data []byte
}

func splicePeerV2VideoWebSockets(ctx context.Context, clientConn, peerConn *websocket.Conn, clientReadLimit, peerReadLimit int64, writeTimeout time.Duration) error {
	zzIf(clientReadLimit > 0, func() { clientConn.SetReadLimit(clientReadLimit) })
	zzIf(peerReadLimit > 0, func() { peerConn.SetReadLimit(peerReadLimit) })
	zzIf(writeTimeout <= 0, func() { writeTimeout = v2VideoWriteTimeout })
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type pumpResult struct {
		err      error
		fromPeer bool
	}
	resCh := make(chan pumpResult, 2)
	var qMu sync.Mutex
	var ctrlQueue []peerVideoFrame
	var cfgFrame, keyFrame, stillFrame *peerVideoFrame
	var deltaQueue []peerVideoFrame
	var needKey, peerDone bool
	var peerErr error
	var peerWriteMu sync.Mutex
	var lastKeyReqAt time.Time
	var lastQoSFeedbackAt time.Time
	streamStartAt := time.Now()
	var qNotify = make(chan struct{}, 1)
	var readerWG sync.WaitGroup
	const maxPeerSpliceDeltas = 6
	const minSyntheticQoSFeedbackInterval = 250 * time.Millisecond
	notifyWriter := func() {
		select {
		case qNotify <- struct{}{}:
		default:
		}
	}
	writeToPeer := func(typ websocket.MessageType, data []byte) error {
		peerWriteMu.Lock()
		defer peerWriteMu.Unlock()
		wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
		defer wcancel()
		return peerConn.Write(wctx, typ, data)
	}
	allowSyntheticQoS := func(now time.Time) bool {
		qMu.Lock()
		defer qMu.Unlock()
		if !lastQoSFeedbackAt.IsZero() && now.Sub(lastQoSFeedbackAt) < minSyntheticQoSFeedbackInterval {
			return false
		}
		lastQoSFeedbackAt = now
		return true
	}
	requestPeerKeyframe := func(dropped int) {
		now := time.Now()
		qMu.Lock()
		if !lastKeyReqAt.IsZero() && now.Sub(lastKeyReqAt) < 150*time.Millisecond {
			qMu.Unlock()
			return
		}
		lastKeyReqAt = now
		qMu.Unlock()
		sendBackpressure := dropped > 0 && now.Sub(streamStartAt) >= 1500*time.Millisecond && allowSyntheticQoS(now)
		go func() {
			_ = writeToPeer(websocket.MessageText, v2wire.PLIRequestJSON)
			if sendBackpressure {
				if raw, merr := json.Marshal(V2VideoClientMsg{Type: "qos_feedback", DecodedFPS: 30, DroppedFrames: 3, QueueDepth: 4}); merr == nil {
					_ = writeToPeer(websocket.MessageText, raw)
				}
			}
		}()
	}
	popNext := func() (peerVideoFrame, bool, bool, error) {
		qMu.Lock()
		defer qMu.Unlock()
		if len(ctrlQueue) > 0 {
			f := ctrlQueue[0]
			ctrlQueue = ctrlQueue[1:]
			return f, true, false, nil
		}
		if cfgFrame != nil {
			f := *cfgFrame
			cfgFrame = nil
			return f, true, false, nil
		}
		if keyFrame != nil {
			f := *keyFrame
			keyFrame = nil
			return f, true, false, nil
		}
		if stillFrame != nil {
			f := *stillFrame
			stillFrame = nil
			return f, true, false, nil
		}
		if len(deltaQueue) > 0 {
			f := deltaQueue[0]
			deltaQueue = deltaQueue[1:]
			return f, true, false, nil
		}
		return peerVideoFrame{}, false, peerDone, peerErr
	}
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			typ, data, err := peerConn.Read(sctx)
			if err != nil {
				qMu.Lock()
				peerDone, peerErr = true, err
				qMu.Unlock()
				notifyWriter()
				return
			}
			f := peerVideoFrame{typ: typ, data: data}
			if typ == websocket.MessageText {
				qMu.Lock()
				ctrlQueue = append(ctrlQueue, f)
				qMu.Unlock()
				notifyWriter()
				continue
			}
			hdr, perr := DecodeV2FrameHeader(data)
			if perr != nil {
				qMu.Lock()
				ctrlQueue = append(ctrlQueue, f)
				qMu.Unlock()
				notifyWriter()
				continue
			}
			var droppedCount int
			qMu.Lock()
			switch hdr.MsgType {
			case V2MsgCodecConfig:
				cp := f
				cfgFrame, deltaQueue = &cp, deltaQueue[:0]
			case V2MsgStillJPEG:
				cp := f
				stillFrame = &cp
			case V2MsgVideoFrame:
				if hdr.Flags&V2FlagKey != 0 {
					cp := f
					keyFrame, deltaQueue, needKey = &cp, deltaQueue[:0], false
				} else if !needKey {
					if len(deltaQueue) < maxPeerSpliceDeltas {
						deltaQueue = append(deltaQueue, f)
					} else {
						droppedCount = len(deltaQueue) + 1
						deltaQueue, needKey = deltaQueue[:0], true
					}
				}
			default:
				ctrlQueue = append(ctrlQueue, f)
			}
			qMu.Unlock()
			if droppedCount > 0 {
				requestPeerKeyframe(droppedCount)
			}
			notifyWriter()
		}
	}()
	go func() {
		var slowWrites int
		for {
			for {
				f, ok, done, perr := popNext()
				if !ok {
					if done {
						resCh <- pumpResult{err: perr, fromPeer: true}
						return
					}
					break
				}
				wStart := time.Now()
				wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
				werr := clientConn.Write(wctx, f.typ, f.data)
				wcancel()
				if werr != nil {
					resCh <- pumpResult{err: werr, fromPeer: false}
					return
				}
				if f.typ == websocket.MessageBinary {
					wDur := time.Since(wStart)
					now := time.Now()
					if wDur >= 800*time.Millisecond {
						slowWrites = 0
						if allowSyntheticQoS(now) {
							rttMs := float64(wDur.Milliseconds())
							go func() {
								if raw, merr := json.Marshal(V2VideoClientMsg{Type: "qos_feedback", RTTMs: rttMs, DecodedFPS: 15, DroppedFrames: 8, QueueDepth: 6}); merr == nil {
									_ = writeToPeer(websocket.MessageText, raw)
								}
							}()
						}
					} else if wDur >= 150*time.Millisecond {
						slowWrites++
						if slowWrites >= 3 && allowSyntheticQoS(now) {
							slowWrites = 0
							go func() {
								if raw, merr := json.Marshal(V2VideoClientMsg{Type: "qos_feedback", DecodedFPS: 30, DroppedFrames: 3, QueueDepth: 4}); merr == nil {
									_ = writeToPeer(websocket.MessageText, raw)
								}
							}()
						}
					} else if wDur <= 60*time.Millisecond {
						slowWrites = 0
					}
				}
			}
			select {
			case <-sctx.Done():
				resCh <- pumpResult{err: sctx.Err(), fromPeer: false}
				return
			case <-qNotify:
			}
		}
	}()
	go func() {
		for {
			typ, data, err := clientConn.Read(sctx)
			if err != nil {
				resCh <- pumpResult{err: err, fromPeer: false}
				return
			}
			if werr := writeToPeer(typ, data); werr != nil {
				resCh <- pumpResult{err: werr, fromPeer: false}
				return
			}
		}
	}()
	first := <-resCh
	if code := websocket.CloseStatus(first.err); isValidWireCloseCode(code) {
		var dst *websocket.Conn
		dst = zzPick(first.fromPeer, clientConn, peerConn)
		doneClose := make(chan struct{})
		go func() {
			defer close(doneClose)
			_ = dst.Close(code, "")
		}()
		select {
		case <-doneClose:
		case <-time.After(300 * time.Millisecond):
			_ = dst.CloseNow()
			<-doneClose
		}
	}
	cancel()
	_ = clientConn.CloseNow()
	_ = peerConn.CloseNow()
	<-resCh
	readerWG.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if code := websocket.CloseStatus(first.err); code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		return nil
	}
	return first.err
}
func isValidWireCloseCode(code websocket.StatusCode) bool {
	switch code {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway, websocket.StatusProtocolError, websocket.StatusUnsupportedData, websocket.StatusPolicyViolation, websocket.StatusMessageTooBig, websocket.StatusInternalError:
		return true
	default:
		return code >= 3000 && code <= 4999
	}
}

const ErrCodePeerUnauthorized = ErrCodePeerTokenMismatch

func isUpstreamAuthStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusProxyAuthRequired
}

// mapUpstreamStatusForClient rewrites upstream 401/407 statuses to 502 Bad
// Gateway so clients never mistake a hub-to-peer or local-fallback auth error
// for expiry of their own hub session.
func mapUpstreamStatusForClient(status int) int {
	if isUpstreamAuthStatus(status) {
		return http.StatusBadGateway
	}
	return status
}

func writePeerUnauthorizedJSON(w http.ResponseWriter, detail string) {
	msg := "remote peer authentication failed"
	if detail = strings.TrimSpace(detail); detail != "" {
		msg = fmt.Sprintf("remote peer authentication failed: %s", detail)
	}
	w.Header().Set(HeaderPebbleErrorCode, ErrCodePeerTokenMismatch)
	writeJSON(w, http.StatusBadGateway, map[string]any{
		"error":     msg,
		"code":      ErrCodePeerTokenMismatch,
		"retryable": true,
	})
}

func writePeerHTTPError(w http.ResponseWriter, pe *peerHTTPError) {
	if pe == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "peer request failed"})
		return
	}
	if isUpstreamAuthStatus(pe.Status) {
		writePeerUnauthorizedJSON(w, pe.Msg)
		return
	}
	status := mapUpstreamStatusForClient(pe.Status)
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	payload := map[string]any{"error": pe.Error()}
	if code := strings.TrimSpace(pe.Code); code != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}

type peerHTTPError struct {
	Status    int
	Code, Msg string
}

func (e *peerHTTPError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("peer desktop request failed (http %d)", e.Status)
}

const maxPooledPeerJSONBufCap = 2 << 20

var peerJSONBodyBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(16 * 1024)
		return b
	},
}

func (s *HTTPServer) callPeerDesktopJSON(ctx context.Context, hostID, method, endpointPath string, body, out any) error {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return fmt.Errorf("peer host %q not configured", hostID)
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 8*time.Second)
	if err != nil {
		return err
	}
	defer cleanup()
	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			return merr
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+endpointPath, reader)
	if err != nil {
		return err
	}
	req.Header.Set(protocol.HeaderProtocol, currentProtocolHeaderVal)
	req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
	zzIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
	zzIf(tok != "", func() { req.Header.Set("Authorization", "Bearer "+tok) })
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	buf := peerJSONBodyBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if resp.ContentLength > 0 && resp.ContentLength <= 8<<20 {
		buf.Grow(int(resp.ContentLength))
	}
	_, rerr := io.Copy(buf, io.LimitReader(resp.Body, 8<<20))
	raw := buf.Bytes()
	defer func() {
		if buf.Cap() <= maxPooledPeerJSONBufCap {
			buf.Reset()
			peerJSONBodyBufPool.Put(buf)
		}
	}()
	if rerr != nil {
		return rerr
	}
	if resp.StatusCode >= 400 {
		var errPayload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		return &peerHTTPError{Status: resp.StatusCode, Code: errPayload.Code, Msg: strings.TrimSpace(errPayload.Error)}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// callPeerDesktopFrameRaw fetches a peer desktop frame as raw image/jpeg via
// ?raw=1, avoiding Base64 encoding on the peer, 33% wire overhead, JSON
// unmarshaling, and Base64 decoding on the local host. Falls back transparently
// if an older peer returns application/json.
func (s *HTTPServer) callPeerDesktopFrameRaw(ctx context.Context, hostID, slot, winID string, maxDim, quality int) (*cachedDesktopFrame, error) {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return nil, fmt.Errorf("peer host %q not configured", hostID)
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 8*time.Second)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var qb strings.Builder
	qb.Grow(64)
	qb.WriteString(base)
	qb.WriteString("/api/peer/desktop/frame?raw=1")
	if slot != "" {
		qb.WriteString("&slot=")
		qb.WriteString(url.QueryEscape(slot))
	}
	if winID != "" {
		qb.WriteString("&windowId=")
		qb.WriteString(url.QueryEscape(winID))
	}
	if maxDim > 0 {
		qb.WriteString("&maxDim=")
		qb.WriteString(strconv.Itoa(maxDim))
	}
	if quality > 0 {
		qb.WriteString("&quality=")
		qb.WriteString(strconv.Itoa(quality))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, qb.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(protocol.HeaderProtocol, currentProtocolHeaderVal)
	req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
	req.Header.Set("Accept", "image/jpeg")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	buf := peerJSONBodyBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if resp.ContentLength > 0 && resp.ContentLength <= 8<<20 {
		buf.Grow(int(resp.ContentLength))
	}
	_, rerr := io.Copy(buf, io.LimitReader(resp.Body, 8<<20))
	raw := buf.Bytes()
	defer func() {
		if buf.Cap() <= maxPooledPeerJSONBufCap {
			buf.Reset()
			peerJSONBodyBufPool.Put(buf)
		}
	}()
	if rerr != nil {
		return nil, rerr
	}
	if resp.StatusCode >= 400 {
		var errPayload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		return nil, &peerHTTPError{Status: resp.StatusCode, Code: errPayload.Code, Msg: strings.TrimSpace(errPayload.Error)}
	}
	now := time.Now().UnixNano()
	if containsASCIIFold(resp.Header.Get("Content-Type"), "image/jpeg") {
		jpegCopy := make([]byte, len(raw))
		copy(jpegCopy, raw)
		frame := newCachedDesktopFrameFromRawJPEG(jpegCopy, now)
		if w, err := strconv.Atoi(resp.Header.Get("X-Frame-Width")); err == nil && w > 0 {
			frame.result.ImageWidth = w
		}
		if h, err := strconv.Atoi(resp.Header.Get("X-Frame-Height")); err == nil && h > 0 {
			frame.result.ImageHeight = h
		}
		return frame, nil
	}
	var fr desktop.FrameResult
	if err := json.Unmarshal(raw, &fr); err != nil {
		return nil, err
	}
	return newCachedDesktopFrameFromResult(fr, now), nil
}
func (s *HTTPServer) fetchPeerGridThumb(ctx context.Context, hostID, slot string, maxDim, quality int, ifNoneMatchHash string) (jpegBytes []byte, hash string, stateStr string, unchanged bool, err error) {
	q := url.Values{}
	zzIf(slot != "", func() { q.Set("slot", slot) })
	zzIf(maxDim > 0, func() { q.Set("maxDim", strconv.Itoa(maxDim)) })
	zzIf(quality > 0, func() { q.Set("quality", strconv.Itoa(quality)) })
	zzIf(ifNoneMatchHash != "", func() { q.Set("ifNoneMatchHash", ifNoneMatchHash) })
	var resp struct {
		Locked     bool   `json:"locked"`
		Asleep     bool   `json:"asleep"`
		Unchanged  bool   `json:"unchanged"`
		PowerState string `json:"powerState"`
		Code       string `json:"code"`
		Error      string `json:"error"`
		Hash       string `json:"hash"`
		JPEGBase64 string `json:"jpegBase64"`
	}
	if err = s.callPeerDesktopJSON(ctx, hostID, http.MethodGet, "/api/peer/desktop/thumb?"+q.Encode(), nil, &resp); err != nil {
		var pe *peerHTTPError
		if errors.As(err, &pe) {
			switch pe.Code {
			case "peer_view_disabled", "screen_recording_denied":
				return nil, "", "permission_denied", false, err
			case ErrCodeScreenLocked:
				return nil, "", "locked", false, err
			case ErrCodeDisplayAsleep:
				return nil, "", "asleep", false, err
			}
		}
		if desktop.IsScreenLockedError(err) {
			return nil, "", "locked", false, err
		}
		if desktop.IsDisplayAsleepError(err) {
			return nil, "", "asleep", false, err
		}
		return nil, "", "offline", false, err
	}
	if resp.Locked || resp.Code == ErrCodeScreenLocked {
		return nil, "", "locked", false, nil
	}
	if resp.Code == ErrCodeDisplayAsleep {
		return nil, "", "asleep", false, nil
	}
	if resp.Asleep {
		st := resp.PowerState
		st = cmp.Or(st, "frozen")
		return nil, "", st, false, nil
	}
	if resp.Unchanged || resp.JPEGBase64 == "" {
		return nil, resp.Hash, "live", true, nil
	}
	raw, derr := base64.StdEncoding.DecodeString(resp.JPEGBase64)
	if derr != nil {
		return nil, "", "live", false, derr
	}
	h := resp.Hash
	zzIf(h == "", func() { h = desktop.FrameBytesHash(raw) })
	return raw, h, "live", false, nil
}
func (s *HTTPServer) handlePeerDesktopThumb(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": "peer_view_disabled"})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	maxDim, _ := strconv.Atoi(r.URL.Query().Get("maxDim"))
	quality, _ := strconv.Atoi(r.URL.Query().Get("quality"))
	ifNone := strings.TrimSpace(r.URL.Query().Get("ifNoneMatchHash"))
	zzIf(maxDim <= 0, func() { maxDim = 640 })
	zzIf(quality <= 0, func() { quality = 62 })
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	fr, hash, pState, err := eng.FrameIfAwake(ctx, maxDim, quality)
	if errors.Is(err, desktop.ErrVirtualScreenAsleep) {
		writeJSON(w, http.StatusOK, map[string]any{"asleep": true, "powerState": string(pState)})
		return
	}
	if desktop.IsScreenLockedError(err) {
		writeJSON(w, http.StatusOK, map[string]any{"locked": true, "asleep": false, "code": ErrCodeScreenLocked, "error": err.Error()})
		return
	}
	if desktop.IsDisplayAsleepError(err) {
		writeJSON(w, http.StatusOK, map[string]any{"asleep": true, "powerState": "asleep", "code": ErrCodeDisplayAsleep, "error": err.Error()})
		return
	}
	if err != nil {
		writeDesktopFrameError(w, err)
		return
	}
	if ifNone != "" && hash == ifNone {
		writeJSON(w, http.StatusOK, map[string]any{"unchanged": true, "hash": hash, "powerState": string(pState)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jpegBase64": fr.JPEGBase64, "imageWidth": fr.ImageWidth, "imageHeight": fr.ImageHeight, "logicalX": fr.LogicalX, "logicalY": fr.LogicalY, "logicalWidth": fr.LogicalWidth, "logicalHeight": fr.LogicalHeight, "hash": hash, "powerState": string(pState), "timestamp": fr.Timestamp})
}

const (
	peerDesktopStateFreshTTL        = 2 * time.Second
	peerDesktopStateStaleTTL        = 15 * time.Second
	maxPeerDesktopStateCacheEntries = 32
)

type peerDesktopStateSnap struct {
	status          *desktop.HostStatus
	meshEnabled     bool
	meshDisplaySlot uint16
}

type peerDesktopStateCacheEntry struct {
	snap       peerDesktopStateSnap
	updatedAt  time.Time
	gen        uint64
	refreshing bool
	waitCh     chan struct{}
}

func clonePeerHostStatus(in *desktop.HostStatus) *desktop.HostStatus {
	if in == nil {
		return nil
	}
	cp := *in
	if len(in.MissingDeps) > 0 {
		cp.MissingDeps = append([]string(nil), in.MissingDeps...)
	}
	return &cp
}

func (s *HTTPServer) invalidatePeerDesktopStateCache(slot string) {
	if s == nil {
		return
	}
	slot = strings.TrimSpace(slot)
	s.peerDesktopStateMu.Lock()
	defer s.peerDesktopStateMu.Unlock()
	if s.peerDesktopStateCache == nil {
		return
	}
	if slot == "" {
		for _, ent := range s.peerDesktopStateCache {
			ent.gen++
			ent.updatedAt = time.Time{}
		}
		return
	}
	if ent := s.peerDesktopStateCache[slot]; ent != nil {
		ent.gen++
		ent.updatedAt = time.Time{}
	}
}

// getOrCreatePeerDesktopStateEntryLocked returns the cached entry for slot,
// enforcing maxPeerDesktopStateCacheEntries by evicting the oldest idle entry.
// If every entry is actively refreshing, it returns an uncached transient entry.
func (s *HTTPServer) getOrCreatePeerDesktopStateEntryLocked(slot string) (*peerDesktopStateCacheEntry, bool) {
	if s.peerDesktopStateCache == nil {
		s.peerDesktopStateCache = make(map[string]*peerDesktopStateCacheEntry)
	}
	if ent := s.peerDesktopStateCache[slot]; ent != nil {
		return ent, true
	}
	if len(s.peerDesktopStateCache) >= maxPeerDesktopStateCacheEntries {
		var victimKey string
		var victimTime time.Time
		foundVictim := false
		for k, e := range s.peerDesktopStateCache {
			if e.refreshing {
				continue
			}
			if !foundVictim || e.updatedAt.Before(victimTime) {
				victimKey, victimTime, foundVictim = k, e.updatedAt, true
			}
		}
		if !foundVictim {
			return &peerDesktopStateCacheEntry{}, false
		}
		delete(s.peerDesktopStateCache, victimKey)
	}
	ent := &peerDesktopStateCacheEntry{}
	s.peerDesktopStateCache[slot] = ent
	return ent, true
}

func (s *HTTPServer) computePeerDesktopState(ctx context.Context, slot string) (peerDesktopStateSnap, error) {
	if cleanSlot := strings.TrimSpace(slot); cleanSlot != "" {
		if err := config.ValidateVirtualSlot(cleanSlot); err != nil {
			return peerDesktopStateSnap{}, err
		}
		pool := s.peekLocalDeskPool()
		if pool == nil || pool.PeekSlot(cleanSlot) == nil {
			statusEng := s.localDeskStatusEngine()
			st := &desktop.HostStatus{
				Platform:   runtime.GOOS,
				Supported:  statusEng != nil && statusEng.VirtualSupported(),
				Virtual:    true,
				PowerState: string(desktop.PowerStopped),
			}
			snap := peerDesktopStateSnap{status: st}
			if bridge := s.DesktopMeshBridge(); bridge != nil {
				snap.meshEnabled = true
				snap.meshDisplaySlot = bridge.ResolveOrAssignDisplaySlot(cleanSlot)
			}
			return snap, nil
		}
	}
	eng, err := s.localDeskEngineForRead(slot)
	if err != nil {
		return peerDesktopStateSnap{}, err
	}
	stCtx, stCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	st, err := eng.Status(stCtx)
	stCancel()
	if err != nil {
		return peerDesktopStateSnap{}, err
	}
	if hooks := s.v2LocalHooks; hooks != nil && hooks.displayMetrics != nil && st != nil {
		m := hooks.displayMetrics(ctx, slot)
		st.LogicalX, st.LogicalY, st.LogicalWidth, st.LogicalHeight = m.LogicalX, m.LogicalY, m.LogicalWidth, m.LogicalHeight
	}
	snap := peerDesktopStateSnap{status: clonePeerHostStatus(st)}
	if bridge := s.DesktopMeshBridge(); bridge != nil {
		snap.meshEnabled = true
		snap.meshDisplaySlot = bridge.ResolveOrAssignDisplaySlot(slot)
	}
	return snap, nil
}

func (s *HTTPServer) loadPeerDesktopState(ctx context.Context, slot string, fresh bool) (peerDesktopStateSnap, error) {
	slot = strings.TrimSpace(slot)
	// Reject invalid/arbitrary slots before touching the cache so unbounded
	// caller-supplied keys can never grow peerDesktopStateCache.
	if slot != "" {
		if err := config.ValidateVirtualSlot(slot); err != nil {
			return peerDesktopStateSnap{}, err
		}
		pool := s.peekLocalDeskPool()
		if pool == nil || pool.PeekSlot(slot) == nil {
			return s.computePeerDesktopState(ctx, slot)
		}
	}
	if _, err := s.localDeskEngineForRead(slot); err != nil {
		return peerDesktopStateSnap{}, err
	}
	if fresh {
		s.peerDesktopStateMu.Lock()
		ent, stored := s.getOrCreatePeerDesktopStateEntryLocked(slot)
		ent.gen++
		ent.updatedAt = time.Time{}
		gen := ent.gen
		s.peerDesktopStateMu.Unlock()

		snap, err := s.computePeerDesktopState(ctx, slot)
		if err != nil {
			if stored {
				s.peerDesktopStateMu.Lock()
				if s.peerDesktopStateCache[slot] == ent && ent.updatedAt.IsZero() && !ent.refreshing {
					delete(s.peerDesktopStateCache, slot)
				}
				s.peerDesktopStateMu.Unlock()
			}
			return peerDesktopStateSnap{}, err
		}
		if stored {
			s.peerDesktopStateMu.Lock()
			if s.peerDesktopStateCache[slot] == ent && ent.gen == gen {
				ent.snap = peerDesktopStateSnap{status: clonePeerHostStatus(snap.status), meshEnabled: snap.meshEnabled, meshDisplaySlot: snap.meshDisplaySlot}
				ent.updatedAt = time.Now()
			}
			s.peerDesktopStateMu.Unlock()
		}
		return snap, nil
	}
	for {
		now := time.Now()
		s.peerDesktopStateMu.Lock()
		ent, stored := s.getOrCreatePeerDesktopStateEntryLocked(slot)
		if !stored {
			s.peerDesktopStateMu.Unlock()
			return s.computePeerDesktopState(ctx, slot)
		}
		if !ent.updatedAt.IsZero() && now.Sub(ent.updatedAt) < peerDesktopStateStaleTTL {
			hit := peerDesktopStateSnap{
				status:          clonePeerHostStatus(ent.snap.status),
				meshEnabled:     ent.snap.meshEnabled,
				meshDisplaySlot: ent.snap.meshDisplaySlot,
			}
			if now.Sub(ent.updatedAt) >= peerDesktopStateFreshTTL && !ent.refreshing {
				ent.refreshing = true
				gen := ent.gen
				s.peerDesktopStateMu.Unlock()
				go func() {
					bgCtx, bgCancel := context.WithTimeout(s.serverBaseContext(), 6*time.Second)
					defer bgCancel()
					refreshed, err := s.computePeerDesktopState(bgCtx, slot)
					s.peerDesktopStateMu.Lock()
					if err == nil && s.peerDesktopStateCache[slot] == ent && ent.gen == gen {
						ent.snap = peerDesktopStateSnap{
							status:          clonePeerHostStatus(refreshed.status),
							meshEnabled:     refreshed.meshEnabled,
							meshDisplaySlot: refreshed.meshDisplaySlot,
						}
						ent.updatedAt = time.Now()
					}
					ent.refreshing = false
					if ent.waitCh != nil {
						close(ent.waitCh)
						ent.waitCh = nil
					}
					s.peerDesktopStateMu.Unlock()
				}()
				return hit, nil
			}
			s.peerDesktopStateMu.Unlock()
			return hit, nil
		}
		if ent.refreshing {
			if ent.waitCh == nil {
				ent.waitCh = make(chan struct{})
			}
			waitCh := ent.waitCh
			s.peerDesktopStateMu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return peerDesktopStateSnap{}, ctx.Err()
			}
		}
		ent.refreshing = true
		waitCh := make(chan struct{})
		ent.waitCh = waitCh
		gen := ent.gen
		s.peerDesktopStateMu.Unlock()

		snap, err := s.computePeerDesktopState(ctx, slot)
		s.peerDesktopStateMu.Lock()
		if err == nil && s.peerDesktopStateCache[slot] == ent && ent.gen == gen {
			ent.snap = peerDesktopStateSnap{
				status:          clonePeerHostStatus(snap.status),
				meshEnabled:     snap.meshEnabled,
				meshDisplaySlot: snap.meshDisplaySlot,
			}
			ent.updatedAt = time.Now()
		}
		ent.refreshing = false
		if ent.waitCh == waitCh {
			close(waitCh)
			ent.waitCh = nil
		}
		if err != nil && s.peerDesktopStateCache[slot] == ent && ent.updatedAt.IsZero() {
			delete(s.peerDesktopStateCache, slot)
		}
		s.peerDesktopStateMu.Unlock()
		return snap, err
	}
}

func (s *HTTPServer) handlePeerDesktopState(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": "peer_view_disabled"})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	fresh := r.URL.Query().Get("fresh") == "1"
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	snap, err := s.loadPeerDesktopState(ctx, slot, fresh)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	respPayload := map[string]any{"status": snap.status, "allowPeerView": s.peerDesktopViewAllowed(), "allowPeerControl": s.peerDesktopControlAllowed(), "virtualScreens": s.activeLocalPeerVirtualScreens()}
	if snap.meshEnabled {
		respPayload["meshEnabled"] = true
		respPayload["meshDisplaySlot"] = snap.meshDisplaySlot
	}
	writeJSON(w, http.StatusOK, respPayload)
}
func (s *HTTPServer) handlePeerDesktopFrame(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": "peer_view_disabled"})
		return
	}
	rawQ := r.URL.RawQuery
	slot, winID := strings.TrimSpace(queryParamFast(rawQ, "slot")), strings.TrimSpace(queryParamFast(rawQ, "windowId"))
	maxDim, _ := strconv.Atoi(queryParamFast(rawQ, "maxDim"))
	quality, _ := strconv.Atoi(queryParamFast(rawQ, "quality"))
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	target := "local"
	if slot != "" {
		target = "virtual:" + slot
	}
	cacheKey := desktopFrameCacheKey{
		target:   target,
		windowID: winID,
		maxDim:   maxDim,
		quality:  quality,
	}
	policy := s.frameThrottlePolicyForTarget(target, true)
	hasHop := hasDesktopHopHeader(r)
	frame, throttled, err := s.frameCache().getOrFetchWithPolicy(ctx, cacheKey, policy, func(fctx context.Context) (*cachedDesktopFrame, error) {
		triedFallbackFirst := false
		if slot == "" && !hasHop && winID == "" && s.shouldFallbackToRemoteDesktop(fctx, true, false) {
			triedFallbackFirst = true
			raw, ok, ferr := s.tryFallbackRemoteDesktopFrameRawWithHop(fctx, hasHop, maxDim, quality)
			if ferr != nil {
				return nil, ferr
			}
			if ok {
				return newCachedDesktopFrameFromRawJPEG(raw, time.Now().UnixNano()), nil
			}
		}
		fr, ferr := eng.Frame(fctx, winID, maxDim, quality)
		if ferr != nil {
			if !desktop.IsDisplayAsleepOrLockedError(ferr) && slot == "" && !triedFallbackFirst && winID == "" {
				raw, ok, fallbackErr := s.tryFallbackRemoteDesktopFrameRawWithHop(fctx, hasHop, maxDim, quality)
				if fallbackErr != nil {
					return nil, fallbackErr
				}
				if ok {
					return newCachedDesktopFrameFromRawJPEG(raw, time.Now().UnixNano()), nil
				}
			}
			return nil, ferr
		}
		if fr == nil {
			return newCachedDesktopFrameFromResult(desktop.FrameResult{}, time.Now().UnixNano()), nil
		}
		return newCachedDesktopFrameFromResult(*fr, time.Now().UnixNano()), nil
	})
	if err != nil {
		writeDesktopFrameError(w, err)
		return
	}
	if throttled != "" {
		w.Header().Set(headerPebbleFrameThrottled, throttled)
	}
	writeDesktopFrameResponse(w, r, frame)
}
func (s *HTTPServer) handlePeerDesktopWindows(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": "peer_view_disabled"})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	wins, err := eng.Windows(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	zzIf(wins == nil, func() { wins = []desktop.WindowInfo{} })
	writeJSON(w, http.StatusOK, map[string]any{"windows": wins})
}
func (s *HTTPServer) handlePeerDesktopFocus(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer desktop control is disabled on this host", "code": "peer_control_disabled"})
		return
	}
	var body struct {
		Slot     string `json:"slot"`
		App      string `json:"app"`
		WindowID string `json:"windowId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := eng.Focus(ctx, body.App, body.WindowID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.invalidatePeerDesktopStateCache(body.Slot)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handlePeerDesktopInput(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer desktop control is disabled on this host", "code": "peer_control_disabled"})
		return
	}
	var body struct {
		Slot string `json:"slot"`
		desktop.UnifiedInput
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := eng.SendInput(ctx, body.UnifiedInput); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handlePeerDesktopPermissions(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer screen viewing is disabled on this host", "code": "peer_view_disabled"})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	eng, err := s.localDeskEngineForRead(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	pCtx, pCancel := context.WithTimeout(ctx, 2*time.Second)
	lp, err := eng.Permissions(pCtx)
	pCancel()
	if err != nil {
		if isDesktopPeerTimeoutErr(err) {
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "timed out checking desktop permissions on target device", "code": "peer_timeout"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var resp desktop.PermissionsResponse
	zzIf(lp != nil, func() { resp = *lp })
	normalizeDesktopPermissionsResponse(&resp)
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handlePeerDesktopPermissionRequest(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer desktop control is disabled on this host", "code": "peer_control_disabled"})
		return
	}
	var body struct {
		Slot         string `json:"slot"`
		Permission   string `json:"permission"`
		OpenSettings bool   `json:"openSettings"`
		Reset        bool   `json:"reset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Permission) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "permission is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rp, err := eng.RequestPermissionWithOptions(ctx, desktop.PermissionRequestOptions{ID: body.Permission, OpenSettings: body.OpenSettings, Reset: body.Reset})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var res desktop.PermissionRequestResult
	zzIf(rp != nil, func() { res = *rp })
	zzIf(res.Items == nil, func() { res.Items = []desktop.PermissionItem{} })
	writeJSON(w, http.StatusOK, res)
}
