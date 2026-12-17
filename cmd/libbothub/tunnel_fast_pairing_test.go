package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMeshJoinModifyResponseUpdatesProxyToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/mesh/join" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"bootstrap":{"meshLink":"mesh://peer","token":"joined-bootstrap-token"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}
	handler, tr, _ := newTunnelProxyHandler(dial, "")
	defer tr.CloseIdleConnections()

	// Pre-join POST /api/mesh/join is allowed without Bearer and locks in bootstrap.token.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/mesh/join", strings.NewReader(`{"enrollToken":"abc"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("join status = %d, want 200", rec.Code)
	}

	// Wrong token must now be rejected.
	reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bootstrap", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqBad)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}

	// Bootstrap token returned by /api/mesh/join must be accepted.
	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bootstrap", nil)
	reqOK.Header.Set("Authorization", "Bearer joined-bootstrap-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqOK)
	if rec.Code != http.StatusOK {
		t.Fatalf("joined token status = %d, want 200", rec.Code)
	}
}

func TestPreJoinMeshTunnelReuseAvoidsSecondDial(t *testing.T) {
	defer stopTunnelInternal()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	link := mesh.FormatPeerLink(id.PeerID, "127.0.0.1:4789")

	var dials atomic.Int32
	origMeshConnect := meshConnectFn
	meshConnectFn = func(ctx context.Context, rawLink string) (func(context.Context) (net.Conn, error), func() error, error) {
		dials.Add(1)
		return func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", upstream.Listener.Addr().String())
		}, func() error { return nil }, nil
	}
	defer func() { meshConnectFn = origMeshConnect }()

	// 1. Pre-join tunnel starts with empty token.
	url1, tok1, err := startTunnelInternal(link, "")
	if err != nil {
		t.Fatalf("pre-join startTunnelInternal: %v", err)
	}
	if tok1 != "" {
		t.Fatalf("pre-join tok = %q, want empty", tok1)
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials after pre-join = %d, want 1", got)
	}

	// 2. Post-join call for same peer with new token reuses the live tunnel without re-dialing.
	url2, tok2, err := startTunnelInternal(link, "new-post-join-token")
	if err != nil {
		t.Fatalf("post-join startTunnelInternal: %v", err)
	}
	if url2 != url1 || tok2 != "new-post-join-token" {
		t.Fatalf("expected reuse of %q with new token, got url=%q tok=%q", url1, url2, tok2)
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials after post-join reuse = %d, want 1 (no cold re-dial)", got)
	}

	// 3. Subsequent reconnect with token does NOT reuse (performs fresh dial).
	_, _, err = startTunnelInternal(link, "new-post-join-token")
	if err != nil {
		t.Fatalf("reconnect startTunnelInternal: %v", err)
	}
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials after explicit reconnect = %d, want 2", got)
	}
}

func TestSharedMeshIdentityIsCachedAcrossReconnects(t *testing.T) {
	id1 := sharedMeshIdentity()
	id2 := sharedMeshIdentity()
	if id1 == nil || id1.PeerID.IsZero() {
		t.Fatalf("expected non-nil sharedMeshIdentity, got %v", id1)
	}
	if id1 != id2 {
		t.Fatalf("expected sharedMeshIdentity to return cached identity pointer across calls")
	}
}
