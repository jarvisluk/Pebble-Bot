package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func BenchmarkMeshPeerTrusted_Parallel(b *testing.B) {
	tmp := b.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		b.Fatalf("open store: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	const numDevices = 64
	trustedPeers := make([]mesh.PeerID, numDevices)
	deviceTokens := make([]config.DeviceTokenConfig, numDevices)
	for i := 0; i < numDevices; i++ {
		id, err := mesh.GenerateIdentity()
		if err != nil {
			b.Fatalf("generate identity %d: %v", i, err)
		}
		trustedPeers[i] = id.PeerID
		rawTok := fmt.Sprintf("pbd_bench_token_%04d", i)
		sum := sha256.Sum256([]byte(rawTok))
		deviceTokens[i] = config.DeviceTokenConfig{
			ID:         fmt.Sprintf("dev_%04d", i),
			PeerID:     id.PeerID.String(),
			Name:       fmt.Sprintf("Device %d", i),
			DeviceName: fmt.Sprintf("Device %d", i),
			TokenHash:  "sha256:" + hex.EncodeToString(sum[:]),
			Scopes:     []string{"api"},
		}
	}

	clusterHostID, err := mesh.GenerateIdentity()
	if err != nil {
		b.Fatalf("generate cluster host identity: %v", err)
	}
	revokedID, err := mesh.GenerateIdentity()
	if err != nil {
		b.Fatalf("generate revoked identity: %v", err)
	}
	untrustedID, err := mesh.GenerateIdentity()
	if err != nil {
		b.Fatalf("generate untrusted identity: %v", err)
	}

	manifest := cluster.ClusterManifest{
		ClusterID: "bench-cluster",
		Hosts: []cluster.ManifestHost{
			{HostID: "host-1", PubKey: base64.StdEncoding.EncodeToString(clusterHostID.PeerID[:])},
			{HostID: "host-revoked", PubKey: base64.StdEncoding.EncodeToString(revokedID.PeerID[:])},
		},
		RevokedHostIDs: []string{"host-revoked"},
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		b.Fatalf("marshal manifest: %v", err)
	}
	if err := st.SetMeta(hubClusterManifestMetaKey, string(manifestBytes)); err != nil {
		b.Fatalf("set cluster manifest meta: %v", err)
	}

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP: config.HTTPConfig{
			Host:         "127.0.0.1",
			Port:         3789,
			APIToken:     "bench-admin-token",
			DeviceTokens: deviceTokens,
		},
	}
	h := New(cfg, st, nil, harness.NewRegistry())
	b.Cleanup(func() { h.Close() })

	// Sanity-check security invariants before benchmarking.
	if !h.IsMeshPeerTrusted(trustedPeers[numDevices-1]) {
		b.Fatal("expected paired device peer to be trusted")
	}
	if !h.IsMeshPeerTrusted(clusterHostID.PeerID) {
		b.Fatal("expected cluster manifest host peer to be trusted")
	}
	if h.IsMeshPeerTrusted(revokedID.PeerID) {
		b.Fatal("expected revoked peer to be untrusted")
	}
	if h.IsMeshPeerTrusted(untrustedID.PeerID) {
		b.Fatal("expected unknown peer to be untrusted")
	}

	b.Run("Trusted", func(b *testing.B) {
		b.SetParallelism(16)
		b.ReportAllocs()
		var seq atomic.Uint64
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			idx := int(seq.Add(1))
			for pb.Next() {
				p := trustedPeers[idx&(numDevices-1)]
				idx++
				if !h.IsMeshPeerTrusted(p) {
					b.Errorf("peer unexpectedly untrusted")
				}
			}
		})
	})

	b.Run("Untrusted", func(b *testing.B) {
		b.SetParallelism(16)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if h.IsMeshPeerTrusted(untrustedID.PeerID) {
					b.Errorf("untrusted peer unexpectedly trusted")
				}
			}
		})
	})
}
