package channel

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"bot-hub/internal/mesh"
	"bot-hub/internal/tunnel"
)

type meshHTTPServe struct {
	mu     sync.Mutex
	closed bool
	node   *mesh.Node
	tr     *tunnel.MeshTransport
	srv    *http.Server
	done   chan struct{}
}

func (m *meshHTTPServe) shutdown(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.closed = true
	srv := m.srv
	tr := m.tr
	done := m.done
	m.srv = nil
	m.tr = nil
	m.node = nil
	m.done = nil
	m.mu.Unlock()

	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}
	if tr != nil {
		_ = tr.Close()
	}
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

	tr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{
		Node:       mn,
		OwnsNode:   false,
		StreamKind: mesh.StreamHTTP,
	})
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
		Handler:           s.srv.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return s.serverBaseContext()
		},
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			var pub ed25519.PublicKey
			if !pid.IsZero() {
				pub = ed25519.PublicKey(pid[:])
			}
			return tunnel.WithPeerMeta(ctx, tunnel.PeerMeta{
				Scheme:         "mesh",
				PeerID:         pid,
				PublicKey:      pub,
				TransportClass: tunnel.ClassifyMeshRemoteAddr(c.RemoteAddr()),
			})
		},
	}

	done := make(chan struct{})

	s.meshHTTP.mu.Lock()
	if s.meshHTTP.closed || s.meshHTTP.node == mn {
		wasClosed := s.meshHTTP.closed
		s.meshHTTP.mu.Unlock()
		_ = tr.Close()
		if !wasClosed {
			_ = srv.Close()
		}
		return
	}
	prevSrv := s.meshHTTP.srv
	prevTr := s.meshHTTP.tr
	prevDone := s.meshHTTP.done
	s.meshHTTP.node = mn
	s.meshHTTP.tr = tr
	s.meshHTTP.srv = srv
	s.meshHTTP.done = done
	s.meshHTTP.mu.Unlock()

	if prevSrv != nil {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := prevSrv.Shutdown(sctx); err != nil {
			_ = prevSrv.Close()
		}
		scancel()
	}
	if prevTr != nil {
		_ = prevTr.Close()
	}
	if prevDone != nil {
		<-prevDone
	}

	go func() {
		defer close(done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("[mesh-http] serve: %v", err)
		}
	}()
}
