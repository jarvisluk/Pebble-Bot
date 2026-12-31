package channel

import (
	"bot-hub/internal/cluster"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const meshEntryOfflineMaxAge = 15 * time.Minute

func isSyncPeerLongOffline(now time.Time, obs cluster.PeerObservation, hasObs bool, meshConnected bool, ep peerMeshEndpoint, hasEp bool) bool {
	if meshConnected || !hasObs || obs.Online {
		return false
	}
	if !obs.LastSeenAt.IsZero() {
		return now.Sub(obs.LastSeenAt) >= meshEntryOfflineMaxAge
	}
	if hasEp && !ep.UpdatedAt.IsZero() && now.Sub(ep.UpdatedAt) < meshEntryOfflineMaxAge {
		return false
	}
	return true
}

func (s *HTTPServer) invalidateMeshEntryLinksCache() {
	if s == nil {
		return
	}
	s.directMeshLinkMu.Lock()
	s.meshEntryLinksVal = nil
	s.meshEntryLinksExp = time.Time{}
	s.directMeshLinkMu.Unlock()
}

func newH2CServerProtocols() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return p
}
func (s *HTTPServer) shouldAdvertiseDirectMeshUpgrade(r *http.Request) bool {
	if r == nil {
		return false
	}
	if viaTailcat(r) || viaTailscale(r) {
		return true
	}
	if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok {
		return pm.TransportClass == tunnel.ClassRelay || pm.TransportClass == tunnel.ClassTailcat || pm.ViaUnderlay
	}
	return false
}
func (s *HTTPServer) cachedDirectMeshLink() string {
	if s == nil || s.hub == nil {
		return ""
	}
	now := time.Now()
	s.directMeshLinkMu.Lock()
	if now.Before(s.directMeshLinkExp) {
		val := s.directMeshLinkVal
		s.directMeshLinkMu.Unlock()
		return val
	}
	s.directMeshLinkMu.Unlock()
	mn := s.hub.MeshNode()
	var link string
	if mn != nil {
		if addrs := s.collectLocalAdvertisableMeshAddrs(); len(addrs) > 0 {
			link = mesh.FormatPeerLinkWithOptions(mn.PeerID(), addrs[0], mesh.PeerLinkOptions{ExtraAddrs: addrs[1:]})
		}
	}
	s.directMeshLinkMu.Lock()
	s.directMeshLinkVal = link
	s.directMeshLinkExp = now.Add(15 * time.Second)
	s.directMeshLinkMu.Unlock()
	return link
}
func (s *HTTPServer) cachedMeshEntryLinks() []string {
	if s == nil || s.hub == nil {
		return nil
	}
	now := time.Now()
	s.directMeshLinkMu.Lock()
	if now.Before(s.meshEntryLinksExp) {
		out := append([]string(nil), s.meshEntryLinksVal...)
		s.directMeshLinkMu.Unlock()
		return out
	}
	s.directMeshLinkMu.Unlock()

	const maxEntries = 8
	seenPeers := make(map[mesh.PeerID]struct{}, maxEntries)
	out := make([]string, 0, maxEntries)
	addPeerLink := func(pid mesh.PeerID, addrs []string, relay, tailcatAddr string) {
		if pid.IsZero() || len(out) >= maxEntries {
			return
		}
		if _, dup := seenPeers[pid]; dup {
			return
		}
		primaryAddr := ""
		var extras []string
		if len(addrs) > 0 {
			primaryAddr = addrs[0]
			if len(addrs) > 1 {
				extras = addrs[1:]
			}
		}
		if primaryAddr == "" && tailcatAddr == "" && relay == "" {
			return
		}
		formatted := formatMultiProtocolPeerLink(pid, primaryAddr, extras, relay, tailcatAddr)
		if formatted == "" {
			return
		}
		seenPeers[pid] = struct{}{}
		out = append(out, formatted)
	}

	connectedMeshPeers := make(map[mesh.PeerID]struct{})
	if mn := s.hub.MeshNode(); mn != nil {
		for _, pid := range mn.ConnectedPeers() {
			if !pid.IsZero() {
				connectedMeshPeers[pid] = struct{}{}
			}
		}
		addrs := s.collectLocalAdvertisableMeshAddrs()
		relay := ""
		if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil {
			relay = cfg.Mesh.EffectiveRelayAddr()
		}
		tcAddr, _ := s.effectiveTailcatMeshAddr(mn)
		addPeerLink(mn.PeerID(), addrs, relay, tcAddr)
	}

	s.peerMeshMu.Lock()
	discovered := make(map[string]peerMeshEndpoint, len(s.peerMeshEndpoints))
	for k, v := range s.peerMeshEndpoints {
		discovered[k] = v
	}
	s.peerMeshMu.Unlock()

	s.fleetObsMu.Lock()
	peerObsByKey := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		peerObsByKey[strings.ToLower(strings.TrimSpace(k))] = v
	}
	s.fleetObsMu.Unlock()

	if cfg := s.hub.Config(); cfg != nil && cfg.Sync != nil {
		for _, sp := range cfg.Sync.Peers {
			if len(out) >= maxEntries {
				break
			}
			key := strings.ToLower(strings.TrimSpace(sp.ID))
			var pid mesh.PeerID
			var addrs []string
			var relay, tcAddr string
			ep, hasEp := discovered[key]
			if hasEp && !ep.PeerID.IsZero() {
				pid = ep.PeerID
				addrs = append(addrs, ep.Addrs...)
				tcAddr = strings.TrimSpace(ep.TailcatAddr)
			}
			cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(sp.URL))
			cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/")
			if tunnel.IsMeshURL(cleanURL) {
				if parsed, perr := tunnel.ParseMeshLinkFull(cleanURL); perr == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
					if pid.IsZero() {
						pid = *parsed.Peer
					}
					if pid == *parsed.Peer {
						seenAddr := make(map[string]struct{}, len(addrs))
						for _, a := range addrs {
							seenAddr[a] = struct{}{}
						}
						for _, a := range parsed.AllAddrs() {
							if _, exists := seenAddr[a]; !exists {
								seenAddr[a] = struct{}{}
								addrs = append(addrs, a)
							}
						}
						if tcAddr == "" {
							tcAddr = strings.TrimSpace(parsed.TailcatAddr)
						}
						relay = strings.TrimSpace(parsed.Relay)
					}
				}
			}
			obs, hasObs := peerObsByKey[key]
			_, meshConnected := connectedMeshPeers[pid]
			if isSyncPeerLongOffline(now, obs, hasObs, meshConnected, ep, hasEp) {
				continue
			}
			addPeerLink(pid, addrs, relay, tcAddr)
		}
	}

	for key, ep := range discovered {
		if len(out) >= maxEntries {
			break
		}
		obs, hasObs := peerObsByKey[key]
		_, meshConnected := connectedMeshPeers[ep.PeerID]
		if isSyncPeerLongOffline(now, obs, hasObs, meshConnected, ep, true) {
			continue
		}
		addPeerLink(ep.PeerID, ep.Addrs, "", strings.TrimSpace(ep.TailcatAddr))
	}

	s.directMeshLinkMu.Lock()
	s.meshEntryLinksVal = append([]string(nil), out...)
	s.meshEntryLinksExp = now.Add(15 * time.Second)
	s.directMeshLinkMu.Unlock()
	return out
}

type meshHTTPServe struct {
	mu     sync.Mutex
	closed bool
	node   *mesh.Node
	tr     *tunnel.MeshTransport
	srv    *http.Server
	done   chan struct{}
}

func (m *meshHTTPServe) shutdown(ctx context.Context) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	m.mu.Lock()
	m.closed = true
	srv, tr, done := m.srv, m.tr, m.done
	m.srv, m.tr, m.node, m.done = nil, nil, nil, nil
	m.mu.Unlock()
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}
	zzIf(tr != nil, func() { _ = tr.Close() })
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
}
func (s *HTTPServer) attachMeshHTTPServer(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	s.meshHTTP.mu.Lock()
	if s.meshHTTP.closed || s.meshHTTP.node == mn {
		s.meshHTTP.mu.Unlock()
		return
	}
	s.meshHTTP.mu.Unlock()
	if s.srv == nil || s.srv.Handler == nil {
		return
	}
	tr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Node: mn, OwnsNode: false, StreamKind: mesh.StreamHTTP})
	if err != nil {
		log.Printf("[mesh-http] init transport failed: %v", err)
		return
	}
	ln, err := tr.Listen()
	if err != nil {
		_ = tr.Close()
		log.Printf("[mesh-http] listen failed: %v", err)
		return
	}
	srv := &http.Server{
		Handler: s.srv.Handler, ReadHeaderTimeout: 30 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			var pub ed25519.PublicKey
			zzIf(!pid.IsZero(), func() { pub = ed25519.PublicKey(pid[:]) })
			return tunnel.WithPeerMeta(ctx, tunnel.PeerMeta{Scheme: "mesh", PeerID: pid, PublicKey: pub, TransportClass: tunnel.ClassifyMeshRemoteAddrOnNode(mn, c.RemoteAddr()), ViaUnderlay: tunnel.IsMeshUnderlayAddr(c.RemoteAddr())})
		},
	}
	done := make(chan struct{})
	s.meshHTTP.mu.Lock()
	if s.meshHTTP.closed || s.meshHTTP.node == mn {
		wasClosed := s.meshHTTP.closed
		s.meshHTTP.mu.Unlock()
		_ = tr.Close()
		zzIf(!wasClosed, func() { _ = srv.Close() })
		return
	}
	prevSrv, prevTr, prevDone := s.meshHTTP.srv, s.meshHTTP.tr, s.meshHTTP.done
	s.meshHTTP.node, s.meshHTTP.tr, s.meshHTTP.srv, s.meshHTTP.done = mn, tr, srv, done
	s.meshHTTP.mu.Unlock()
	if prevSrv != nil {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := prevSrv.Shutdown(sctx); err != nil {
			_ = prevSrv.Close()
		}
		scancel()
	}
	zzIf(prevTr != nil, func() { _ = prevTr.Close() })
	zzIf(prevDone != nil, func() { <-prevDone })
	go func() {
		defer close(done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("[mesh-http] serve: %v", err)
		}
	}()
}


// formatMultiProtocolPeerLink formats a mesh:// peer link using mesh.FormatMeshEndpoints
// when multi-protocol endpoints are available while preserving relay, tailcat, and extra addr params.
func formatMultiProtocolPeerLink(pid mesh.PeerID, primaryAddr string, extras []string, relay, tailcatAddr string) string {
	base := mesh.FormatPeerLinkWithOptions(pid, primaryAddr, mesh.PeerLinkOptions{
		Relay:       relay,
		TailcatAddr: tailcatAddr,
		ExtraAddrs:  extras,
	})
	if primaryAddr == "" || pid.IsZero() {
		return base
	}
	eps := []mesh.EndpointRecord{
		{Proto: "quic", Addr: primaryAddr},
	}
	epOnly := mesh.FormatMeshEndpoints(pid, primaryAddr, eps)
	idx := strings.Index(epOnly, "?ep=")
	if idx < 0 {
		return base
	}
	epParam := epOnly[idx+1:]
	if strings.Contains(base, "?") {
		return base + "&" + epParam
	}
	return base + "?" + epParam
}
