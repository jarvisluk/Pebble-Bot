package mesh

import (
	"context"
	"testing"
	"time"
)

func TestParsePeerTargetFullSupportsCommaSeparatedAAndAddr(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	raw := "mesh://" + id.PeerID.String() + "@[2409:8a55::1]:55615?a=192.168.31.86:55615,%5B2409:8a55::2%5D:55615&addr=10.0.0.5:55615&tailcat=tc123"
	parsed, err := ParsePeerTargetFull(raw)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull: %v", err)
	}
	if parsed.Peer == nil || *parsed.Peer != id.PeerID {
		t.Fatalf("peer mismatch: got %v want %s", parsed.Peer, id.PeerID)
	}
	if parsed.Addr != "[2409:8a55::1]:55615" {
		t.Fatalf("primary addr = %q, want [2409:8a55::1]:55615", parsed.Addr)
	}
	if parsed.TailcatAddr != "tc123" {
		t.Fatalf("tailcat = %q, want tc123", parsed.TailcatAddr)
	}
	all := parsed.AllAddrs()
	if len(all) != 4 {
		t.Fatalf("AllAddrs len = %d (%v), want 4", len(all), all)
	}
}

func TestCollectPublicIPv6sCapsAtTwo(t *testing.T) {
	ips := CollectPublicIPv6s()
	if len(ips) > 2 {
		t.Fatalf("CollectPublicIPv6s returned %d addresses (%v), want <= 2", len(ips), ips)
	}
}

func TestDialTargetDoesNotBlockOnUnreachableRelayWhenDirectReachable(t *testing.T) {
	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode server: %v", err)
	}
	defer srv.Close()
	cli, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0", DialTimeout: 5 * time.Second, DirectDialTimeout: 1200 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewNode client: %v", err)
	}
	defer cli.Close()

	// Use a blackholed TEST-NET-1 relay URL alongside the reachable loopback direct addr.
	// Before the fix, DialTarget synchronously blocked on DialRelay before dialing direct UDP.
	target := FormatPeerLinkWithOptions(srv.PeerID(), srv.LocalAddr().String(), PeerLinkOptions{
		Relay: "wss://192.0.2.1:4443/relay",
	})
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pid, err := cli.DialTarget(ctx, target)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DialTarget failed: %v (elapsed %v)", err, elapsed)
	}
	if pid != srv.PeerID() {
		t.Fatalf("pid = %s, want %s", pid, srv.PeerID())
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("DialTarget took %v; expected fast direct connect without blocking on relay", elapsed)
	}
}
