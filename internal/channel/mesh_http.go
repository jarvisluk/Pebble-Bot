package channel

import (
	"bot-hub/internal/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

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
		return pm.TransportClass == tunnel.ClassRelay || pm.ViaUnderlay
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
		Handler: s.srv.Handler, ReadHeaderTimeout: 10 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			var pub ed25519.PublicKey
			zzIf(!pid.IsZero(), func() { pub = ed25519.PublicKey(pid[:]) })
			return tunnel.WithPeerMeta(ctx, tunnel.PeerMeta{Scheme: "mesh", PeerID: pid, PublicKey: pub, TransportClass: tunnel.ClassifyMeshRemoteAddr(c.RemoteAddr()), ViaUnderlay: tunnel.IsMeshUnderlayAddr(c.RemoteAddr())})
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
