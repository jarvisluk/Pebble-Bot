package cluster

import (
	"fmt"
	"testing"
	"time"
)

func TestEvaluateOwnership_SmallAndLargeFleets(t *testing.T) {
	now := time.Now()
	// Small fleet (<=16): indirect higher-priority active host observed via lower-priority peer.
	smallPeers := []PeerObservation{
		{HostID: "host-a", Priority: 1, Online: false, LastSeenAt: now.Add(-60 * time.Second)},
		{HostID: "host-c", Priority: 3, Online: true, RoleState: RoleStandby, ActiveHostID: "host-a", ActiveHostOnline: true},
	}
	dec := EvaluateOwnership("host-b", 2, smallPeers, now, 25*time.Second)
	if dec.State != RoleStandby || dec.ActiveHostID != "host-a" {
		t.Fatalf("small fleet got %+v want standby/host-a", dec)
	}

	// Large fleet (>16): same indirect propagation using map path.
	largePeers := make([]PeerObservation, 0, 20)
	largePeers = append(largePeers, smallPeers...)
	for i := 0; i < 18; i++ {
		largePeers = append(largePeers, PeerObservation{
			HostID:   fmt.Sprintf("host-extra-%02d", i),
			Priority: 10 + i,
			Online:   true,
		})
	}
	decLarge := EvaluateOwnership("host-b", 2, largePeers, now, 25*time.Second)
	if decLarge.State != RoleStandby || decLarge.ActiveHostID != "host-a" {
		t.Fatalf("large fleet got %+v want standby/host-a", decLarge)
	}
}

func BenchmarkEvaluateOwnership_SmallFleet(b *testing.B) {
	now := time.Now()
	peers := []PeerObservation{
		{HostID: "mac-mini", Priority: 1, Online: true, RoleState: RoleActive, ActiveHostID: "mac-mini", LastSeenAt: now},
		{HostID: "macbook", Priority: 2, Online: true, RoleState: RoleStandby, ActiveHostID: "mac-mini", LastSeenAt: now},
		{HostID: "ubuntu", Priority: 3, Online: true, RoleState: RoleStandby, ActiveHostID: "mac-mini", LastSeenAt: now},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec := EvaluateOwnership("macbook", 2, peers, now, 25*time.Second)
		if dec.State != RoleStandby {
			b.Fatalf("unexpected decision: %+v", dec)
		}
	}
}

func BenchmarkClusterManifest_CanonicalBytes_Sorted(b *testing.B) {
	m := ClusterManifest{
		ClusterID:  "cluster-1",
		Epoch:      42,
		RootPubKey: "pub",
		UpdatedAt:  "2026-12-18T00:00:00Z",
		Hosts: []ManifestHost{
			{HostID: "a", Name: "Mac Mini", Priority: 1},
			{HostID: "b", Name: "MacBook", Priority: 2},
			{HostID: "c", Name: "Linux", Priority: 3},
		},
		RevokedHostIDs: []string{"old-1", "old-2"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := m.CanonicalBytes(); err != nil {
			b.Fatal(err)
		}
	}
}
