package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestAdaptiveTransport_DirectDemoteH2CFailureFallsBackToH1(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok-h1"))
	}))
	defer srv.Close()

	srvAddr := srv.Listener.Addr().String()
	var h1Dials atomic.Int32
	baseDial := func(ctx context.Context) (net.Conn, error) {
		n := h1Dials.Add(1)
		// First fallback dial (h2c attempt) fails immediately; second (h1 fallback) succeeds.
		if n == 1 {
			return nil, errors.New("h2c transport rejected")
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srvAddr)
	}

	tr := NewAdaptiveTransport(baseDial, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
	})
	defer tr.Close()

	// Simulate an active direct mesh link and previously negotiated h2c on the base tunnel.
	directDial := func(ctx context.Context) (net.Conn, error) {
		return nil, errors.New("direct mesh dropped")
	}
	tr.h2cState.Store(h2cStateEnabled)
	tr.directDial = directDial
	tr.directLink = "mesh://fake-direct"
	tr.directState.Store(&adaptiveDirectState{dial: directDial, link: "mesh://fake-direct"})
	tr.directUpgraded.Store(true)

	req, err := http.NewRequest(http.MethodGet, "http://peer.local/ping", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("expected fallback to h1 to succeed, got err=%v (h2cState=%d dials=%d)", err, tr.h2cState.Load(), h1Dials.Load())
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok-h1" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, body)
	}
	if tr.h2cState.Load() != h2cStateDisabled {
		t.Fatalf("expected h2cState=disabled after h2c fallback failure, got %d", tr.h2cState.Load())
	}
	if tr.IsDirectUpgraded() {
		t.Fatalf("expected direct mesh to be demoted")
	}
}
