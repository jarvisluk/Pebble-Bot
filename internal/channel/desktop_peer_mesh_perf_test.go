package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestResolvePeerDesktopMeshTargetDoesNotBlockOnRelayOrPing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	relaySrv, err := mesh.StartUDPRelayServer("127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = relaySrv.Close() }()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)

	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	relayB, err := mesh.NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	tbMust(t, err)
	nodeB, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayB,
	})
	tbMust(t, err)
	defer func() { _ = nodeB.Close() }()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh: &config.MeshConfig{
			Enabled:   &enabled,
			RelayAddr: relaySrv.Addr().String(),
		},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{
					ID:  "mac-mini",
					URL: "mesh://" + idB.PeerID.String(),
				},
			},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	mn := h.MeshNode()
	tbFailNowIf(t, mn == nil, "expected hub mesh node to be initialized")

	// Give mn an unreachable private IP + relay so mn establishes a relay conn.
	time.Sleep(50 * time.Millisecond)
	mn.AddPeer(idB.PeerID, "10.255.255.1:4789")
	if _, err := mn.DialPeer(ctx, idB.PeerID); err != nil {
		t.Fatalf("establish initial relay conn: %v", err)
	}

	// Previously, resolvePeerDesktopMeshTarget synchronously blocked for
	// UpgradePeerToDirectLAN (1.2s) + probePeerClusterStatus (2s) + retry (1.2s) + Ping.
	// Now it must return in milliseconds without blocking.
	t0 := time.Now()
	bridge, gotMN, _, remotePeer, ok := srv.resolvePeerDesktopMeshTarget(ctx, "mac-mini")
	elapsed := time.Since(t0)
	if !ok || bridge == nil || gotMN == nil || remotePeer != idB.PeerID {
		t.Fatalf("resolvePeerDesktopMeshTarget failed: ok=%v peer=%v", ok, remotePeer)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("resolvePeerDesktopMeshTarget blocked for %v, want < 100ms", elapsed)
	}
}
