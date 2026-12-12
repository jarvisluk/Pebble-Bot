package cluster

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"
)

func TestManifestHashChainAndStolenHostRejection(t *testing.T) {
	t.Parallel()
	_, rootPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, stolenHostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	m1 := ClusterManifest{
		ClusterID: "cls_1",
		Epoch:     1,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Hosts: []ManifestHost{
			{HostID: "host_macbook", Name: "MacBook Pro", Priority: 10},
			{HostID: "host_macmini", Name: "Mac mini", Priority: 20},
		},
	}
	if err := m1.SignWithRoot(rootPriv); err != nil {
		t.Fatal(err)
	}
	if err := m1.VerifyRootSignature(""); err != nil {
		t.Fatalf("m1 signature verification failed: %v", err)
	}

	h1, err := m1.Hash()
	if err != nil {
		t.Fatal(err)
	}

	forged := ClusterManifest{
		ClusterID:      "cls_1",
		Epoch:          2,
		PrevHash:       h1,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		Hosts:          []ManifestHost{{HostID: "host_macbook", Name: "MacBook Pro", Priority: 10}},
		RevokedHostIDs: []string{"host_macmini"},
	}
	_ = forged.SignWithRoot(stolenHostPriv)
	if err := VerifyManifestUpdate(m1, forged); err == nil {
		t.Fatal("expected stolen-host forged manifest update to be rejected")
	}

	valid := ClusterManifest{
		ClusterID:      "cls_1",
		Epoch:          2,
		PrevHash:       h1,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		Hosts:          []ManifestHost{{HostID: "host_macmini", Name: "Mac mini", Priority: 10}},
		RevokedHostIDs: []string{"host_macbook"},
	}
	if err := valid.SignWithRoot(rootPriv); err != nil {
		t.Fatal(err)
	}
	if err := VerifyManifestUpdate(m1, valid); err != nil {
		t.Fatalf("expected valid root-signed revocation to pass, got %v", err)
	}
	if !valid.IsHostRevoked("host_macbook") {
		t.Fatal("expected host_macbook to be marked revoked")
	}
}

func TestEvaluateOwnershipPartialPartitionAndOfflineLocal(t *testing.T) {
	t.Parallel()
	now := time.Now()
	grace := 25 * time.Second

	if d := EvaluateOwnership("h1", 10, nil, now, grace); d.State != RoleStandalone {
		t.Fatalf("single host = %+v, want standalone", d)
	}

	d := EvaluateOwnership("h1", 10, []PeerObservation{
		{HostID: "h2", Priority: 20, Online: false, LastSeenAt: now.Add(-10 * time.Minute)},
	}, now, grace)
	if d.State != RoleOfflineLocal || d.ActiveHostID != "h1" {
		t.Fatalf("airplane mode = %+v, want offline_local", d)
	}

	d = EvaluateOwnership("h3", 30, []PeerObservation{
		{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-5 * time.Minute)},
		{HostID: "h2", Priority: 20, Online: true, RoleState: RoleStandby, ActiveHostID: "h1", ActiveHostOnline: true, LastSeenAt: now},
	}, now, grace)
	if d.State != RoleStandby || d.ActiveHostID != "h1" {
		t.Fatalf("partial partition = %+v, want standby respecting h1", d)
	}

	d = EvaluateOwnership("h2", 20, []PeerObservation{
		{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-10 * time.Second)},
		{HostID: "h3", Priority: 30, Online: true, ActiveHostID: "h2", LastSeenAt: now},
	}, now, grace)
	if d.State != RoleStandby || d.Reason != "failover_grace_wait" {
		t.Fatalf("within grace = %+v, want standby(failover_grace_wait)", d)
	}

	d = EvaluateOwnership("h2", 20, []PeerObservation{
		{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)},
		{HostID: "h3", Priority: 30, Online: true, ActiveHostID: "h2", LastSeenAt: now},
	}, now, grace)
	if d.State != RoleActive || d.ActiveHostID != "h2" {
		t.Fatalf("past grace = %+v, want active(h2)", d)
	}
}

func TestLoadOrCreateIdentityPersists(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "host-identity.key")
	id1, err := LoadOrCreateIdentity(p, "macbook")
	if err != nil {
		t.Fatal(err)
	}
	id2, err := LoadOrCreateIdentity(p, "macbook")
	if err != nil {
		t.Fatal(err)
	}
	if id1.PublicKeyBase64() == "" || id1.PublicKeyBase64() != id2.PublicKeyBase64() {
		t.Fatalf("expected persisted identity public key, got %q vs %q", id1.PublicKeyBase64(), id2.PublicKeyBase64())
	}
}

func TestEvaluateOwnershipBreaksThreeHostStandbyDeadlock(t *testing.T) {
	t.Parallel()
	now := time.Now()
	grace := 25 * time.Second

	dB := EvaluateOwnership("host-b", 20, []PeerObservation{
		{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)},
		{HostID: "host-c", Priority: 30, Online: true, RoleState: RoleStandby, ActiveHostID: "host-a", ActiveHostOnline: false, LastSeenAt: now},
	}, now, grace)
	if dB.State != RoleActive || dB.ActiveHostID != "host-b" {
		t.Fatalf("host-b deadlocked instead of promoting: got %+v, want active(host-b)", dB)
	}

	dC := EvaluateOwnership("host-c", 30, []PeerObservation{
		{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)},
		{HostID: "host-b", Priority: 20, Online: true, RoleState: RoleActive, ActiveHostID: "host-b", LastSeenAt: now},
	}, now, grace)
	if dC.State != RoleStandby || dC.ActiveHostID != "host-b" {
		t.Fatalf("host-c = %+v, want standby(host-b)", dC)
	}

	dBPartition := EvaluateOwnership("host-b", 20, []PeerObservation{
		{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)},
		{HostID: "host-c", Priority: 30, Online: true, RoleState: RoleStandby, ActiveHostID: "host-a", ActiveHostOnline: true, LastSeenAt: now},
	}, now, grace)
	if dBPartition.State != RoleStandby || dBPartition.ActiveHostID != "host-a" {
		t.Fatalf("partial partition guard failed: got %+v, want standby(host-a)", dBPartition)
	}
}

func TestEvaluateOwnershipEqualPriorityDeterminism(t *testing.T) {
	t.Parallel()
	now := time.Now()
	grace := 25 * time.Second

	orders := [][]PeerObservation{
		{
			{HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now},
			{HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now},
		},
		{
			{HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now},
			{HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now},
		},
	}
	for i, peers := range orders {
		dC := EvaluateOwnership("host-c", 10, peers, now, grace)
		if dC.State != RoleStandby || dC.ActiveHostID != "host-a" {
			t.Fatalf("order %d: host-c = %+v, want standby(host-a)", i, dC)
		}
	}

	dA := EvaluateOwnership("host-a", 10, []PeerObservation{
		{HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now},
		{HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now},
	}, now, grace)
	if dA.State != RoleActive || dA.ActiveHostID != "host-a" {
		t.Fatalf("host-a = %+v, want active(host-a)", dA)
	}

	dB := EvaluateOwnership("host-b", 10, []PeerObservation{
		{HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now},
		{HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now},
	}, now, grace)
	if dB.State != RoleStandby || dB.ActiveHostID != "host-a" {
		t.Fatalf("host-b = %+v, want standby(host-a)", dB)
	}

	dBGrace := EvaluateOwnership("host-b", 10, []PeerObservation{
		{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-5 * time.Second)},
		{HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now},
	}, now, grace)
	if dBGrace.State != RoleStandby || dBGrace.ActiveHostID != "host-a" || dBGrace.Reason != "failover_grace_wait" {
		t.Fatalf("equal-priority grace = %+v, want standby(host-a, failover_grace_wait)", dBGrace)
	}

	rt := NewFleetRuntime("host-a", true)
	rt.Yield(30*time.Second, now)
	peers := []PeerObservation{{HostID: "host-b", Priority: 20, Online: true, LastSeenAt: now}}
	if dec := rt.Evaluate("host-a", 10, peers, now.Add(10*time.Second), grace); dec.State != RoleHandingBack {
		t.Fatalf("expected handing_back during yield window, got %+v", dec)
	}
	if dec := rt.Evaluate("host-a", 10, peers, now.Add(35*time.Second), grace); dec.State != RoleActive {
		t.Fatalf("expected active after yield window expires, got %+v", dec)
	}
}
