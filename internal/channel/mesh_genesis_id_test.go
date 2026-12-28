package channel

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestGenesisMeshIDPersistenceAndPropagation(t *testing.T) {
	t.Parallel()
	srvA, hubA := newMeshOnboardingTestServer(t, "tok-gen-a")
	srvB, hubB := newMeshOnboardingTestServer(t, "tok-gen-b")
	srvOther, hubOther := newMeshOnboardingTestServer(t, "tok-gen-other")

	// Node A generates a persistent genesis meshId and persists it to state meta.
	genesisA := srvA.meshFingerprint()
	if genesisA == "" {
		t.Fatal("expected non-empty genesis meshId on node A")
	}
	if stored := hubA.Store().GetMeta(hub.GenesisMeshIDMetaKey); stored != genesisA {
		t.Fatalf("expected state meta %s=%q, got %q", hub.GenesisMeshIDMetaKey, genesisA, stored)
	}
	if st := hubA.MeshStatus(); st.MeshID != genesisA {
		t.Fatalf("expected MeshStatus.MeshID=%q, got %q", genesisA, st.MeshID)
	}

	// Distinct standalone nodes start with distinct genesis meshIds.
	if genesisB := srvB.meshFingerprint(); genesisB == genesisA {
		t.Fatalf("distinct standalone nodes must not share genesis meshId=%q", genesisA)
	}

	// Bootstrap payload propagates node A's genesis meshId to joining node B.
	bs := srvA.buildMeshBootstrapPayload("peer", "pbd_test")
	if bs.MeshID != genesisA {
		t.Fatalf("expected bootstrap MeshID=%q, got %q", genesisA, bs.MeshID)
	}
	if _, err := hubB.SetGenesisMeshID(bs.MeshID); err != nil {
		t.Fatalf("SetGenesisMeshID on node B failed: %v", err)
	}
	if got := srvB.meshFingerprint(); got != genesisA {
		t.Fatalf("expected joined node B meshId=%q to match node A genesis=%q", got, genesisA)
	}
	if got := hubB.Config().Mesh.EffectiveMeshID(); got != genesisA {
		t.Fatalf("expected node B config.Mesh.MeshID=%q, got %q", genesisA, got)
	}
	if got := hubB.Store().GetMeta(hub.GenesisMeshIDMetaKey); got != genesisA {
		t.Fatalf("expected node B state meta %s=%q, got %q", hub.GenesisMeshIDMetaKey, genesisA, got)
	}

	// A different cluster retains its own distinct genesis meshId.
	if gotOther := srvOther.meshFingerprint(); gotOther == "" || gotOther == genesisA {
		t.Fatalf("expected distinct meshId for other cluster, got %q (vs %q)", gotOther, genesisA)
	}
	_ = hubOther
}

func TestGenesisMeshIDImmutableAcrossPeerAddRemove(t *testing.T) {
	srvA, hubA := newMeshOnboardingTestServer(t, "tok-imm-a")
	srvB, hubB := newMeshOnboardingTestServer(t, "tok-imm-b")

	genesisID := srvA.meshFingerprint()
	if _, err := hubB.SetGenesisMeshID(genesisID); err != nil {
		t.Fatalf("SetGenesisMeshID on node B failed: %v", err)
	}

	manifestBefore, err := srvA.syncClusterManifest("", nil, "")
	if err != nil {
		t.Fatalf("initial syncClusterManifest failed: %v", err)
	}
	fpBefore := manifestBefore.ClusterFingerprint()
	if fpBefore == "" {
		t.Fatal("expected non-empty clusterFingerprint")
	}

	// Add peer C and peer D to node A in different orders.
	peerB := hubB.MeshNode().PeerID().String()
	peerC := strings.Repeat("5", 64)
	cfgA := hubA.Config()
	if cfgA.Sync == nil {
		cfgA.Sync = &config.SyncConfig{}
	}
	cfgA.Sync.Peers = []config.SyncPeerConfig{
		{ID: "macbook-pro", URL: fmt.Sprintf("mesh://%s@192.168.31.6:4433", peerB)},
		{ID: "predator", URL: fmt.Sprintf("mesh://%s@100.119.227.117:4433", peerC)},
	}
	manifestAfterAdd, err := srvA.syncClusterManifest("", nil, "")
	if err != nil {
		t.Fatalf("syncClusterManifest after add failed: %v", err)
	}
	if manifestAfterAdd.Epoch <= manifestBefore.Epoch {
		t.Fatalf("expected cluster manifest epoch to advance on peer add: before=%d after=%d", manifestBefore.Epoch, manifestAfterAdd.Epoch)
	}
	if got := srvA.meshFingerprint(); got != genesisID {
		t.Fatalf("adding peers must NOT mutate meshId: got %q, want %q", got, genesisID)
	}
	if got := srvB.meshFingerprint(); got != genesisID {
		t.Fatalf("peer B meshId must stay %q, got %q", genesisID, got)
	}

	// Remove peer C.
	cfgA.Sync.Peers = cfgA.Sync.Peers[:1]
	manifestAfterRemove, err := srvA.syncClusterManifest("", nil, "predator")
	if err != nil {
		t.Fatalf("syncClusterManifest after remove failed: %v", err)
	}
	if manifestAfterRemove.Epoch <= manifestAfterAdd.Epoch {
		t.Fatalf("expected cluster manifest epoch to advance on peer remove: before=%d after=%d", manifestAfterAdd.Epoch, manifestAfterRemove.Epoch)
	}
	if got := srvA.meshFingerprint(); got != genesisID {
		t.Fatalf("removing a peer must NOT mutate meshId: got %q, want %q", got, genesisID)
	}
	if got := manifestAfterRemove.ClusterFingerprint(); got != fpBefore {
		t.Fatalf("clusterFingerprint changed unexpectedly for same root key: got %q, want %q", got, fpBefore)
	}
}

func TestLegacyClusterLazilyPersistsExistingMeshIDAndProfileBackup(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "tok-legacy")

	// Simulate a legacy node: no config.Mesh.MeshID and no state meta `mesh_id`.
	if h.Config().Mesh != nil {
		h.Config().Mesh.MeshID = ""
	}
	_ = h.Store().SetMeta(hub.GenesisMeshIDMetaKey, "")

	legacyID := mesh.MeshIDFromSeed(h.MeshNode().PeerID().String())
	stateDir := srv.meshProfileStateDir()
	legacyVault := filepath.Join(stateDir, meshProfilesDirName, legacyID, "vault", "pre-pull.json")
	if err := os.MkdirAll(filepath.Dir(legacyVault), 0o700); err != nil {
		t.Fatalf("mkdir legacy profile vault: %v", err)
	}
	if err := os.WriteFile(legacyVault, []byte(`{"legacy":true}`), 0o600); err != nil {
		t.Fatalf("write legacy pre-pull.json: %v", err)
	}

	// First read resolves the legacy ID and lazily persists it to state meta.
	got := srv.meshFingerprint()
	if got != legacyID {
		t.Fatalf("legacy cluster meshId=%q, want existing %q", got, legacyID)
	}
	if stored := h.Store().GetMeta(hub.GenesisMeshIDMetaKey); stored != legacyID {
		t.Fatalf("expected legacy meshId to be lazily persisted in state meta: got %q, want %q", stored, legacyID)
	}

	// Existing mesh-profiles/<oldMeshId>/vault/pre-pull.json remains intact & readable.
	raw, err := os.ReadFile(filepath.Join(stateDir, meshProfilesDirName, got, "vault", "pre-pull.json"))
	if err != nil {
		t.Fatalf("expected legacy pre-pull.json lookup under %s to succeed: %v", got, err)
	}
	if string(raw) != `{"legacy":true}` {
		t.Fatalf("unexpected legacy pre-pull.json content: %q", string(raw))
	}
}

func TestClusterFingerprintAfterManifestSync(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "tok-fp-sync")

	// Freshly synced manifest is persisted under canonical key cluster_manifest_v1.
	manifest, err := srv.syncClusterManifest("", nil, "")
	if err != nil {
		t.Fatalf("syncClusterManifest failed: %v", err)
	}
	wantFP := manifest.ClusterFingerprint()
	if wantFP == "" {
		t.Fatal("expected non-empty manifest.ClusterFingerprint()")
	}
	if raw := strings.TrimSpace(h.Store().GetMeta(cluster.ManifestMetaKey)); raw == "" {
		t.Fatalf("expected manifest persisted under %q", cluster.ManifestMetaKey)
	}
	if raw := strings.TrimSpace(h.Store().GetMeta(cluster.LegacyManifestMetaKey)); raw != "" {
		t.Fatalf("did not expect fresh sync to write legacy key %q", cluster.LegacyManifestMetaKey)
	}
	if got := srv.clusterFingerprint(); got != wantFP {
		t.Fatalf("srv.clusterFingerprint() after sync = %q, want %q", got, wantFP)
	}

	// Fallback read of legacy cluster_manifest remains supported when v1 is absent.
	savedV1 := h.Store().GetMeta(cluster.ManifestMetaKey)
	if err := h.Store().SetMeta(cluster.ManifestMetaKey, ""); err != nil {
		t.Fatalf("clear v1 manifest: %v", err)
	}
	if err := h.Store().SetMeta(cluster.LegacyManifestMetaKey, savedV1); err != nil {
		t.Fatalf("write legacy manifest: %v", err)
	}
	if got := srv.clusterFingerprint(); got != wantFP {
		t.Fatalf("srv.clusterFingerprint() from legacy key = %q, want %q", got, wantFP)
	}
}
