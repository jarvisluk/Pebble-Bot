package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveTransportOnDirectUpgradeHook(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	directLink := mesh.FormatPeerLink(id.PeerID, "100.119.227.117:43237")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleDirectMesh, directLink)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	baseAddr := srv.Listener.Addr().String()
	baseDial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", baseAddr)
	}

	var hookFired atomic.Int32
	hookCh := make(chan struct{}, 1)

	tr := NewAdaptiveTransport(baseDial, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
		DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
			return baseDial, func() error { return nil }, nil
		},
		OnDirectUpgrade: func() {
			if hookFired.Add(1) == 1 {
				close(hookCh)
			}
		},
	})
	defer tr.Close()

	cli := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := cli.Get(srv.URL + "/ping")
	if err != nil {
		t.Fatalf("GET /ping: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case <-hookCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnDirectUpgrade callback")
	}
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected transport to be marked direct-upgraded")
	}
}
