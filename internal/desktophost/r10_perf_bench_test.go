package desktophost

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR10ControlAuthorizeLoopback(b *testing.B) {
	h := New(b.TempDir(), Hooks{})
	cs := newControlServer(h, "secret-token-r10-0123456789abcdef")
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/control/status", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer secret-token-r10-0123456789abcdef")
	rec := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !cs.authorize(rec, req) {
			b.Fatal("authorize failed")
		}
	}
}

func BenchmarkR10IsLoopbackHost(b *testing.B) {
	hosts := []string{"127.0.0.1:8080", "localhost:3789", "[::1]:8080", "127.0.0.1", "LOCALHOST:9000"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !isLoopbackHost(hosts[i%len(hosts)]) {
			b.Fatal("expected loopback")
		}
	}
}

func BenchmarkR10ControlBroadcast4Clients(b *testing.B) {
	h := New(b.TempDir(), Hooks{})
	cs := newControlServer(h, "secret-token-r10")
	clients := make([]*sseClient, 4)
	for i := range clients {
		clients[i] = cs.addClient()
		defer cs.removeClient(clients[i])
	}
	payload := h.Snapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cs.broadcast("status", payload)
		for _, c := range clients {
			<-c.ch
		}
	}
}

func TestR10IsLoopbackHostParity(t *testing.T) {
	t.Parallel()
	good := []string{"127.0.0.1", "127.0.0.1:8080", "localhost", "LOCALHOST:3789", "::1", "[::1]", "[::1]:8080", " 127.0.0.1:9000 "}
	for _, h := range good {
		if !isLoopbackHost(h) {
			t.Fatalf("isLoopbackHost(%q) = false, want true", h)
		}
	}
	bad := []string{"", "example.com", "example.com:8080", "127.0.0.2:8080", "[::2]:8080", "[::1]evil", "[::1"}
	for _, h := range bad {
		if isLoopbackHost(h) {
			t.Fatalf("isLoopbackHost(%q) = true, want false", h)
		}
	}
}
