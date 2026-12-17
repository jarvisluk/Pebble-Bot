package fetchutil

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestWrapSafeTransport_ReusesPooledTransport(t *testing.T) {
	base := &http.Transport{}
	rt1 := WrapSafeTransport(base, false)
	rt2 := WrapSafeTransport(base, false)
	if rt1 != rt2 {
		t.Fatalf("expected WrapSafeTransport to return cached RoundTripper for same *http.Transport")
	}
	// Re-wrapping an already wrapped safeRoundTripper must be a no-op.
	rt3 := WrapSafeTransport(rt1, false)
	if rt3 != rt1 {
		t.Fatalf("expected re-wrapping safeRoundTripper to return identical instance")
	}
}

func TestSafeDialContext_HappyEyeballsFailover(t *testing.T) {
	// IP #1 hangs until ctx is canceled (blackhole); IP #2 succeeds immediately.
	slowIP := net.ParseIP("93.184.216.34")
	fastIP := net.ParseIP("93.184.216.35")

	baseDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if host == slowIP.String() {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	lookup := func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: slowIP}, {IP: fastIP}}, nil
	}

	dial := safeDialContextWithLookup(baseDial, lookup)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", "example.com:443")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected Happy Eyeballs failover to succeed, got %v", err)
	}
	_ = conn.Close()
	if elapsed > 600*time.Millisecond {
		t.Fatalf("Happy Eyeballs failover took %v, expected < 600ms", elapsed)
	}
}

func BenchmarkWrapSafeTransport(b *testing.B) {
	base := &http.Transport{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rt := WrapSafeTransport(base, false)
		if rt == nil {
			b.Fatal("nil transport")
		}
	}
}
