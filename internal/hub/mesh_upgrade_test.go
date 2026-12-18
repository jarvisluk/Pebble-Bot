package hub

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
)

func TestHubMeshUpgradeMigrationAndPeerCardAutoUpgrade(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(tmp, "bots.json")
	peerIDObj, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	legacyURL := "mesh://" + peerIDObj.PeerID.String() + "@192.168.31.6:63223"
	if err := os.WriteFile(cfgPath, []byte(`{"sync":{"peers":[{"id":"macbook","url":"`+legacyURL+`"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	enabled := true
	store, err := state.NewStore(filepath.Join(stateDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(&config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(stateDir, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "macbook", URL: legacyURL},
			},
		},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	// 1. Startup migration already ran to CurrentSchemaVersion and detected the legacy peer URL.
	rep, err := h.MeshUpgradeStatus()
	if err != nil {
		t.Fatalf("MeshUpgradeStatus failed: %v", err)
	}
	if rep.SchemaVersion != upgrade.CurrentSchemaVersion || rep.NeedsMigration {
		t.Fatalf("expected migrated schema v%d, got %+v", upgrade.CurrentSchemaVersion, rep)
	}
	if rep.LegacyPeerCount != 1 {
		t.Fatalf("expected LegacyPeerCount=1 before PeerCard refresh, got %d (%+v)", rep.LegacyPeerCount, rep.PeerURLAudits)
	}

	// 2. Untrusted stranger card is rejected.
	strangerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	strangerCard, err := upgrade.BuildPeerCardFromIdentity(strangerID, upgrade.PeerCardBuildOptions{
		DeviceName: "stranger",
		CardSeq:    1,
		Endpoints:  []string{"192.168.31.99:63223"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := h.ApplyPeerCard(strangerCard); !errors.Is(err, upgrade.ErrUntrustedPeerCard) {
		t.Fatalf("expected ErrUntrustedPeerCard for stranger, got %v", err)
	}

	// 3. Trusted peer card upgrades legacy sync.peers[].url in-place to modern ?tailcat= URL!
	peerCard, err := upgrade.BuildPeerCardFromIdentity(peerIDObj, upgrade.PeerCardBuildOptions{
		DeviceName:  "macbook",
		CardSeq:     1,
		ListenPort:  63223,
		Endpoints:   []string{"192.168.31.6:63223"},
		TailcatAddr: "fd7a:115c:a1e0::6",
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, canonicalURL, upgradedPeers, err := h.ApplyPeerCard(peerCard)
	if err != nil || !updated {
		t.Fatalf("expected trusted PeerCard apply success, updated=%v err=%v", updated, err)
	}
	if !strings.Contains(canonicalURL, "tailcat=") {
		t.Fatalf("expected canonicalURL with tailcat, got %q", canonicalURL)
	}
	if len(upgradedPeers) != 1 || upgradedPeers[0] != "macbook" {
		t.Fatalf("expected upgradedPeers=[macbook], got %v", upgradedPeers)
	}

	// 4. Subsequent MeshUpgradeStatus now reports LegacyPeerCount == 0!
	rep2, err := h.MeshUpgradeStatus()
	if err != nil {
		t.Fatalf("MeshUpgradeStatus after upgrade failed: %v", err)
	}
	if rep2.LegacyPeerCount != 0 {
		t.Fatalf("expected LegacyPeerCount=0 after PeerCard upgrade, got %d (%+v)", rep2.LegacyPeerCount, rep2.PeerURLAudits)
	}
}
