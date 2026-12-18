package tunnel

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR11ViaTunnel(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/status", nil)
	req = req.WithContext(WithPeerMeta(req.Context(), PeerMeta{Scheme: "mesh", HostID: "host-1"}))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !ViaTunnel(req) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkR11IsPrivateNonLoopbackAddr(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !isPrivateNonLoopbackAddr("192.168.1.42:3789") {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkR11AdaptiveTransport_DialParallel(b *testing.B) {
	tr := NewAdaptiveTransport(func(context.Context) (net.Conn, error) {
		return nil, nil
	}, AdaptiveTransportOptions{})
	defer tr.Close()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, err := tr.dial(ctx)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}
