package channel

import (
	"testing"
	"time"
)

func TestSSEKeepaliveIntervalSupportsFastMobileFailover(t *testing.T) {
	t.Parallel()
	// Mobile silent power-off failover target is <= 15-20s, with mobile SSE idle timeout = 10s.
	// Server keepalive MUST be <= 8s so healthy connections never false-timeout while dead ones trip promptly.
	if sseKeepaliveInterval <= 0 || sseKeepaliveInterval > 8*time.Second {
		t.Fatalf("sseKeepaliveInterval = %v, expected in (0, 8s] for fast mobile failover", sseKeepaliveInterval)
	}
}

func TestBuildLANPeerWebURLAndTokenStripping(t *testing.T) {
	t.Parallel()
	// Prefers non-loopback IPv4, ignores loopback/link-local, joins with HTTP port.
	got := buildLANPeerWebURL([]string{"127.0.0.1:4199", "169.254.1.2:4199", "192.168.1.42:4199"}, 3789)
	if got != "http://192.168.1.42:3789" {
		t.Fatalf("buildLANPeerWebURL = %q, want http://192.168.1.42:3789", got)
	}
	// Invalid port returns empty.
	if u := buildLANPeerWebURL([]string{"192.168.1.42"}, 0); u != "" {
		t.Fatalf("expected empty URL for port 0, got %q", u)
	}
	// resolvePeerWebURL strips token/query/path from HTTP URLs and falls back to LAN cache for mesh URLs.
	srv := &HTTPServer{
		peerLANWebURLs: map[string]string{
			"peer-mesh": "http://10.0.0.8:3789",
		},
	}
	if u := srv.resolvePeerWebURL("peer-http", "https://mini.local:3789/foo?token=secret123#frag"); u != "https://mini.local:3789" {
		t.Fatalf("resolvePeerWebURL(http) = %q, want clean origin without token", u)
	}
	if u := srv.resolvePeerWebURL("peer-mesh", "pebble://mesh/abc123?token=secret"); u != "http://10.0.0.8:3789" {
		t.Fatalf("resolvePeerWebURL(mesh) = %q, want LAN fallback URL", u)
	}
}
