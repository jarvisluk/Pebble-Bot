package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func BenchmarkR28fProxyConns(b *testing.B) {
	payload := bytes.Repeat([]byte("pebble-mesh-tunnel-data-"), 64) // 1.5 KiB
	readBuf := make([]byte, len(payload))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a1, a2 := net.Pipe()
		b1, b2 := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			ProxyConns(a2, b1)
		}()
		go func() {
			_, _ = a1.Write(payload)
			_ = a1.Close()
		}()
		n, err := io.ReadFull(b2, readBuf)
		_ = b2.Close()
		<-done
		if err != nil || n != len(payload) {
			b.Fatalf("proxy mismatch: len=%d err=%v", n, err)
		}
	}
}

func TestAdaptiveTransportCallerCancelDoesNotDegradeDirect(t *testing.T) {
	var relayHits atomic.Int32
	advertised := "mesh://12D3KooWTestPeerCancelCheck?addr=203.0.113.9:51234"
	// Use a real generated peer ID so sanitizeDirectMeshLink accepts it.
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("relay"))
	}))
	defer relaySrv.Close()
	_ = advertised

	blockCh := make(chan struct{})
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-blockCh:
		}
	}))
	defer func() {
		close(blockCh)
		directSrv.Close()
	}()

	dialer := &net.Dialer{}
	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", relaySrv.Listener.Addr().String())
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			DirectFailureThreshold: 1,
		},
	)
	defer func() { _ = tr.Close() }()

	// Directly install active direct state to test RoundTrip caller cancellation deterministically.
	const directLink = "mesh://test-peer?addr=203.0.113.9:51234"
	directDial := func(ctx context.Context) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", directSrv.Listener.Addr().String())
	}
	tr.mu.Lock()
	tr.directDial = directDial
	tr.directLink = directLink
	tr.directState.Store(&adaptiveDirectState{dial: directDial, link: directLink})
	tr.directUpgraded.Store(true)
	tr.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://pebble.local/cancel-test", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if _, err := tr.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("RoundTrip err = %v, want context.Canceled", err)
	}
	if !tr.IsDirectUpgraded() || tr.IsDirectDegraded() {
		t.Fatalf("caller cancellation must not demote or degrade direct mesh path (upgraded=%v degraded=%v)", tr.IsDirectUpgraded(), tr.IsDirectDegraded())
	}
	if relayHits.Load() != 0 {
		t.Fatalf("unexpected fallback to relay on caller cancel: relayHits=%d", relayHits.Load())
	}
}
