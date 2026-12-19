package cluster

import (
	"bot-hub/internal/protocol"
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"
)

func TestManifestHashChainAndStolenHostRejection(t *testing.T) {
	t.Parallel()
	_, rootPriv := tbVal2(ed25519.GenerateKey(rand.Reader))(t)
	_, stolenHostPriv := tbVal2(ed25519.GenerateKey(rand.Reader))(t)
	m1 := ClusterManifest{ClusterID: "cls_1", Epoch: 1, UpdatedAt: time.Now().UTC().Format(time.RFC3339), Hosts: []ManifestHost{{HostID: "host_macbook", Name: "MacBook Pro", Priority: 10}, {HostID: "host_macmini", Name: "Mac mini", Priority: 20}}}
	tbMust(t, m1.SignWithRoot(rootPriv))
	tbMustf(t, m1.VerifyRootSignature(""), "m1 signature verification failed: %v")
	h1 := tbVal(m1.Hash())(t)
	forged := ClusterManifest{ClusterID: "cls_1", Epoch: 2, PrevHash: h1, UpdatedAt: time.Now().UTC().Format(time.RFC3339), Hosts: []ManifestHost{{HostID: "host_macbook", Name: "MacBook Pro", Priority: 10}}, RevokedHostIDs: []string{"host_macmini"}}
	_ = forged.SignWithRoot(stolenHostPriv)
	tbFailNowIf(t, VerifyManifestUpdate(m1, forged) == nil, "expected stolen-host forged manifest update to be rejected")
	valid := ClusterManifest{ClusterID: "cls_1", Epoch: 2, PrevHash: h1, UpdatedAt: time.Now().UTC().Format(time.RFC3339), Hosts: []ManifestHost{{HostID: "host_macmini", Name: "Mac mini", Priority: 10}}, RevokedHostIDs: []string{"host_macbook"}}
	tbMust(t, valid.SignWithRoot(rootPriv))
	tbMustf(t, VerifyManifestUpdate(m1, valid), "expected valid root-signed revocation to pass, got %v")
	tbFailNowIf(t, !valid.IsHostRevoked("host_macbook"), "expected host_macbook to be marked revoked")
}
func TestEvaluateOwnershipPartialPartitionAndOfflineLocal(t *testing.T) {
	t.Parallel()
	now, grace := time.Now(), 25*time.Second
	if d := EvaluateOwnership("h1", 10, nil, now, grace); d.State != RoleStandalone {
		t.Fatalf("single host = %+v, want standalone", d)
	}
	d := EvaluateOwnership("h1", 10, []PeerObservation{{HostID: "h2", Priority: 20, Online: false, LastSeenAt: now.Add(-10 * time.Minute)}}, now, grace)
	tbFailIf(t, d.State != RoleOfflineLocal || d.ActiveHostID != "h1", "airplane mode = %+v, want offline_local", d)
	d = EvaluateOwnership("h3", 30, []PeerObservation{{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-5 * time.Minute)}, {HostID: "h2", Priority: 20, Online: true, RoleState: RoleStandby, ActiveHostID: "h1", ActiveHostOnline: true, LastSeenAt: now}}, now, grace)
	tbFailIf(t, d.State != RoleStandby || d.ActiveHostID != "h1", "partial partition = %+v, want standby respecting h1", d)
	d = EvaluateOwnership("h2", 20, []PeerObservation{{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-10 * time.Second)}, {HostID: "h3", Priority: 30, Online: true, ActiveHostID: "h2", LastSeenAt: now}}, now, grace)
	tbFailIf(t, d.State != RoleStandby || d.Reason != "failover_grace_wait", "within grace = %+v, want standby(failover_grace_wait)", d)
	d = EvaluateOwnership("h2", 20, []PeerObservation{{HostID: "h1", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)}, {HostID: "h3", Priority: 30, Online: true, ActiveHostID: "h2", LastSeenAt: now}}, now, grace)
	tbFailIf(t, d.State != RoleActive || d.ActiveHostID != "h2", "past grace = %+v, want active(h2)", d)
}
func TestLoadOrCreateIdentityPersists(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "host-identity.key")
	id1 := tbVal(LoadOrCreateIdentity(p, "macbook"))(t)
	if id2 := tbVal(LoadOrCreateIdentity(p, "macbook"))(t); id1.PublicKeyBase64() == "" || id1.PublicKeyBase64() != id2.PublicKeyBase64() {
		t.Fatalf("expected persisted identity public key, got %q vs %q", id1.PublicKeyBase64(), id2.PublicKeyBase64())
	}
}
func TestEvaluateOwnershipBreaksThreeHostStandbyDeadlock(t *testing.T) {
	t.Parallel()
	now, grace := time.Now(), 25*time.Second
	dB := EvaluateOwnership("host-b", 20, []PeerObservation{{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)}, {HostID: "host-c", Priority: 30, Online: true, RoleState: RoleStandby, ActiveHostID: "host-a", ActiveHostOnline: false, LastSeenAt: now}}, now, grace)
	tbFailIf(t, dB.State != RoleActive || dB.ActiveHostID != "host-b", "host-b deadlocked instead of promoting: got %+v, want active(host-b)", dB)
	dC := EvaluateOwnership("host-c", 30, []PeerObservation{{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)}, {HostID: "host-b", Priority: 20, Online: true, RoleState: RoleActive, ActiveHostID: "host-b", LastSeenAt: now}}, now, grace)
	tbFailIf(t, dC.State != RoleStandby || dC.ActiveHostID != "host-b", "host-c = %+v, want standby(host-b)", dC)
	dBPartition := EvaluateOwnership("host-b", 20, []PeerObservation{{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-60 * time.Second)}, {HostID: "host-c", Priority: 30, Online: true, RoleState: RoleStandby, ActiveHostID: "host-a", ActiveHostOnline: true, LastSeenAt: now}}, now, grace)
	tbFailIf(t, dBPartition.State != RoleStandby || dBPartition.ActiveHostID != "host-a", "partial partition guard failed: got %+v, want standby(host-a)", dBPartition)
}
func TestEvaluateOwnershipEqualPriorityDeterminism(t *testing.T) {
	t.Parallel()
	now, grace := time.Now(), 25*time.Second
	orders := [][]PeerObservation{{{HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now}, {HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now}}, {{HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now}, {HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now}}}
	for i, peers := range orders {
		dC := EvaluateOwnership("host-c", 10, peers, now, grace)
		tbFailIf(t, dC.State != RoleStandby || dC.ActiveHostID != "host-a", "order %d: host-c = %+v, want standby(host-a)", i, dC)
	}
	dA := EvaluateOwnership("host-a", 10, []PeerObservation{{HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now}, {HostID: "host-b", Priority: 10, Online: true, LastSeenAt: now}}, now, grace)
	tbFailIf(t, dA.State != RoleActive || dA.ActiveHostID != "host-a", "host-a = %+v, want active(host-a)", dA)
	dB := EvaluateOwnership("host-b", 10, []PeerObservation{{HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now}, {HostID: "host-a", Priority: 10, Online: true, LastSeenAt: now}}, now, grace)
	tbFailIf(t, dB.State != RoleStandby || dB.ActiveHostID != "host-a", "host-b = %+v, want standby(host-a)", dB)
	dBGrace := EvaluateOwnership("host-b", 10, []PeerObservation{{HostID: "host-a", Priority: 10, Online: false, LastSeenAt: now.Add(-5 * time.Second)}, {HostID: "host-c", Priority: 10, Online: true, LastSeenAt: now}}, now, grace)
	tbFailIf(t, dBGrace.State != RoleStandby || dBGrace.ActiveHostID != "host-a" || dBGrace.Reason != "failover_grace_wait", "equal-priority grace = %+v, want standby(host-a, failover_grace_wait)", dBGrace)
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

func TestEvaluateOwnershipDemotesOnNewerHigherPriorityPeer(t *testing.T) {
	t.Parallel()
	now, grace := time.Now(), 25*time.Second
	cases := []struct {
		name string
		peer PeerObservation
	}{
		{
			name: "newer protocolVersion",
			peer: PeerObservation{HostID: "predator", Priority: 10, Online: true, ProtocolVersion: protocol.CurrentProtocol + 1, LastSeenAt: now},
		},
		{
			name: "newer minSupportedVersion",
			peer: PeerObservation{HostID: "predator", Priority: 10, Online: true, MinSupportedVersion: "9.9.9", LastSeenAt: now},
		},
		{
			name: "newer app version",
			peer: PeerObservation{HostID: "predator", Priority: 10, Online: true, Version: "9.9.9", LastSeenAt: now},
		},
		{
			name: "incompatible local_version_too_old",
			peer: PeerObservation{HostID: "predator", Priority: 10, Online: true, Incompatible: true, CompatReason: protocol.ErrCodeLocalVersionTooOld, LastSeenAt: now},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := EvaluateOwnership("macbook", 20, []PeerObservation{tc.peer}, now, grace)
			tbFailIf(t, d.State != RoleStandby || d.ActiveHostID != "predator" || d.Reason != "upgrade_required_newer_higher_priority_peer", "got %+v, want standby(predator, upgrade_required_newer_higher_priority_peer)", d)
		})
	}
}

func TestClusterFingerprintAndSplitBrainVeto(t *testing.T) {
	t.Parallel()
	mA := ClusterManifest{ClusterID: "cls-1", Epoch: 1, RootPubKey: "root-key-A"}
	mB := ClusterManifest{ClusterID: "cls-1", Epoch: 1, RootPubKey: "root-key-B"}
	fpA, fpB := mA.ClusterFingerprint(), mB.ClusterFingerprint()
	if fpA == "" || fpB == "" || fpA == fpB {
		t.Fatalf("expected distinct non-empty cluster fingerprints, got %q vs %q", fpA, fpB)
	}
	now, grace := time.Now(), 25*time.Second
	d := EvaluateOwnershipWithCluster("macbook", 10, fpA, 1, []PeerObservation{
		{HostID: "predator", Priority: 20, Online: true, ClusterFingerprint: fpB, ManifestEpoch: 1, LastSeenAt: now},
	}, now, grace)
	tbFailIf(t, d.State != RoleStandby || d.Reason != "split_brain_cluster_fingerprint_mismatch", "expected split-brain veto, got %+v", d)

	dEpoch := EvaluateOwnershipWithCluster("macbook", 20, fpA, 1, []PeerObservation{
		{HostID: "predator", Priority: 10, Online: true, ClusterFingerprint: fpA, ManifestEpoch: 2, LastSeenAt: now},
	}, now, grace)
	tbFailIf(t, dEpoch.State != RoleStandby || dEpoch.Reason != "split_brain_manifest_epoch_behind", "expected manifest epoch veto, got %+v", dEpoch)
}
