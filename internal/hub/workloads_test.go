package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"context"
	"os"
	"sync/atomic"
	"testing"
)

func TestWorkloadLeaseLifecycleAndPostExecSync(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "predator-a0c1", Name: "Predator"}
	})

	var syncFlushes atomic.Int32
	h.SetPostExecutionSyncHook(func(botID string) {
		if botID == "coder" {
			syncFlushes.Add(1)
		}
	})

	lease, err := h.ClaimWorkload(context.Background(), ClaimWorkloadRequest{
		Key:     "live-audio",
		BotID:   "coder",
		PID:     os.Getpid(),
		TTLSec:  120,
		Summary: "recording meeting",
	})
	if err != nil {
		t.Fatalf("ClaimWorkload failed: %v", err)
	}
	if lease.State != "active" || lease.OwnerHostID != h.selfCanonicalScheduleID() {
		t.Fatalf("unexpected lease: %+v", lease)
	}

	active := h.ListActiveWorkloads(context.Background(), "coder")
	if len(active) != 1 || active[0].Key != "live-audio" {
		t.Fatalf("expected 1 active workload, got %+v", active)
	}

	resolved, isLocal, isOnline := h.ResolveWorkloadOwner(context.Background(), "live-audio")
	if resolved == nil || !isLocal || !isOnline {
		t.Fatalf("expected local online workload owner, got lease=%+v local=%v online=%v", resolved, isLocal, isOnline)
	}

	hb, err := h.HeartbeatWorkload(context.Background(), "live-audio", "", 180, "recording 10m")
	if err != nil || hb.Summary != "recording 10m" {
		t.Fatalf("HeartbeatWorkload failed: %+v err=%v", hb, err)
	}

	rel, err := h.ReleaseWorkload(context.Background(), "live-audio")
	if err != nil || rel.State != "released" {
		t.Fatalf("ReleaseWorkload failed: %+v err=%v", rel, err)
	}
	if got := h.ListActiveWorkloads(context.Background(), "coder"); len(got) != 0 {
		t.Fatalf("expected 0 active workloads after release, got %+v", got)
	}
	if syncFlushes.Load() != 1 {
		t.Fatalf("expected post-execution sync flush on release, got %d", syncFlushes.Load())
	}
}

func TestIsMeshScheduleLeaderForCapabilityAwareBins(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "macbook-primary", Name: "MacBook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 900}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubA.SetLocalBatteryHook(func() bool { return false })

	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "predator-a0c1", Name: "Predator", PriorityTier: config.PeerPriorityStandard, PriorityWeight: 500}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB.SetLocalBatteryHook(func() bool { return false })

	mnB := hubB.MeshNode()
	if mnB == nil {
		t.Fatalf("expected hubB mesh node")
	}
	hubA.RegisterDeviceMeshPeer("predator-a0c1", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{
		PeerID:         "predator-a0c1",
		Name:           "Predator",
		Online:         true,
		PriorityTier:   execplane.PriorityStandard,
		PriorityWeight: 500,
		InstalledBins:  []string{"python3", "nonexistent-special-bin-999"},
	})

	isLeader, _, _ := hubA.IsMeshScheduleLeaderFor(context.Background(), ScheduleLeaderOptions{})
	if !isLeader {
		t.Fatalf("expected higher-weight primary local peer to lead when no bins required")
	}

	isLeader, winner, _ := hubA.IsMeshScheduleLeaderFor(context.Background(), ScheduleLeaderOptions{
		RequiresBins: []string{"nonexistent-special-bin-999"},
	})
	if isLeader || winner != "predator-a0c1" {
		t.Fatalf("expected primary peer missing required bin to yield to capable peer predator-a0c1, got isLeader=%v winner=%q", isLeader, winner)
	}
}
