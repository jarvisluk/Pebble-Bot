package tunnel

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR9AdaptiveTransportRoundTripDirectUpgraded(b *testing.B) {
	const directHeader = "mesh://pebble-peer-1111111111111111111111111111111111111111111111111111@192.168.1.50:41234"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleH2C, "1")
		w.Header().Set(HeaderPebbleDirectMesh, directHeader)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	baseDial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	tr := NewAdaptiveTransport(baseDial, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
		DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
			return baseDial, func() error { return nil }, nil
		},
	})
	defer func() { _ = tr.Close() }()

	// Pre-populate directLink state directly for steady-state benchmarking.
	sanitized := sanitizeDirectMeshLink(directHeader)
	tr.mu.Lock()
	tr.directDial = baseDial
	tr.directLink = sanitized
	tr.mu.Unlock()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/ping", nil)
	if err != nil {
		b.Fatal(err)
	}
	req.Header.Set("Connection", "keep-alive")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := tr.RoundTrip(req)
		if err != nil {
			b.Fatalf("RoundTrip failed: %v", err)
		}
		_ = resp.Body.Close()
	}
}

func BenchmarkR9IsUpgradeHTTPRequest(b *testing.B) {
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1/api", nil)
	req.Header.Add("Connection", "keep-alive, TE")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if isUpgradeHTTPRequest(req) {
			b.Fatal("unexpected upgrade")
		}
	}
}
