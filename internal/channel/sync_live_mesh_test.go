package channel

import (
	"bot-hub/internal/config"
	"context"
	"strings"
	"testing"
	"time"
)

func TestLiveSyncPeerHostsIncludesTrustedConnectedMeshPeersAndExcludesUntrustedOrRevoked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hubA, srvA := newTestMeshHTTPServer(t, "host-a-tok")
	hubTrusted, _ := newTestMeshHTTPServer(t, "host-trusted-tok")
	hubUntrusted, _ := newTestMeshHTTPServer(t, "host-untrusted-tok")
	hubStatic, _ := newTestMeshHTTPServer(t, "host-static-tok")

	mnA := hubA.MeshNode()
	mnTrusted := hubTrusted.MeshNode()
	mnUntrusted := hubUntrusted.MeshNode()
	mnStatic := hubStatic.MeshNode()

	// Trust node-trusted and node-static on A; leave node-untrusted untrusted.
	hubA.RegisterDeviceMeshPeer("node-trusted", mnTrusted.PeerID(), mnTrusted.LocalAddr().String())
	hubA.RegisterDeviceMeshPeer("node-static", mnStatic.PeerID(), mnStatic.LocalAddr().String())
	if err := hubA.UpsertClusterPeer(config.SyncPeerConfig{
		ID:       "node-static",
		Label:    "node-static",
		URL:      "pebble://mesh/" + mnStatic.PeerID().String(),
		Priority: 20,
	}); err != nil {
		t.Fatalf("UpsertClusterPeer: %v", err)
	}

	// Establish mesh connections from A to all three peers.
	// Note: for untrusted, initiate the connection from untrusted->A so A never registers it as trusted.
	hubUntrusted.RegisterDeviceMeshPeer("node-a", mnA.PeerID(), mnA.LocalAddr().String())
	if _, err := mnA.Ping(ctx, mnTrusted.PeerID()); err != nil {
		t.Fatalf("Ping trusted: %v", err)
	}
	if _, err := mnA.Ping(ctx, mnStatic.PeerID()); err != nil {
		t.Fatalf("Ping static: %v", err)
	}
	if _, err := mnUntrusted.Ping(ctx, mnA.PeerID()); err != nil {
		// Untrusted peer may be rejected at handshake; if rejected, liveSyncPeerHosts will also exclude it.
		t.Logf("Ping from untrusted->A returned err (expected if strict handshake): %v", err)
	}

	got := srvA.liveSyncPeerHosts()
	var (
		hasStatic    bool
		hasTrusted   bool
		hasUntrusted bool
		staticCount  int
	)
	for _, p := range got {
		switch {
		case p.ID == "node-static" || strings.Contains(p.URL, mnStatic.PeerID().String()):
			hasStatic = true
			staticCount++
		case strings.Contains(p.URL, mnTrusted.PeerID().String()):
			hasTrusted = true
		case strings.Contains(p.URL, mnUntrusted.PeerID().String()):
			hasUntrusted = true
		}
	}
	if !hasStatic || staticCount != 1 {
		t.Fatalf("expected exactly 1 entry for static peer, got hasStatic=%v count=%d peers=%+v", hasStatic, staticCount, got)
	}
	if !hasTrusted {
		t.Fatalf("expected connected trusted mesh peer to be included in liveSyncPeerHosts, got %+v", got)
	}
	if hasUntrusted {
		t.Fatalf("expected connected untrusted mesh peer to be excluded from liveSyncPeerHosts, got %+v", got)
	}

	// Verify static configuredPeerHosts() still only returns the static entry.
	if staticOnly := srvA.configuredPeerHosts(); len(staticOnly) != 1 || staticOnly[0].ID != "node-static" {
		t.Fatalf("expected configuredPeerHosts() to stay static-only, got %+v", staticOnly)
	}

	// Revoke node-trusted and verify it is immediately excluded from liveSyncPeerHosts().
	hubA.RevokeMeshPeer(mnTrusted.PeerID())
	afterRevoke := srvA.liveSyncPeerHosts()
	for _, p := range afterRevoke {
		if strings.Contains(p.URL, mnTrusted.PeerID().String()) {
			t.Fatalf("expected revoked peer to be excluded from liveSyncPeerHosts, got %+v", afterRevoke)
		}
	}
}
