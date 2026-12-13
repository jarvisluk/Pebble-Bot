package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"testing"
	"time"
)

func TestMeshScheduleLeaderElectionAndThinNodeExclusion(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "host-a",
			Name:         "Host A",
			PriorityTier: config.PeerPriorityStandard,
		}
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})
	hubA.SetLocalBatteryHook(func() bool { return false })

	isLeader, _, _ := hubA.IsMeshScheduleLeader(context.Background())
	if !isLeader {
		t.Fatalf("standalone hub should be schedule leader")
	}

	wsSrv := startTestNodeWSServer(t, hubA, nil)
	thinAgent := node.NewAgent(node.AgentOptions{
		NodeID:         "thin-primary-node",
		Name:           "Thin Primary",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityPrimary,
		PriorityWeight: 950,
		Permissions:    []string{node.PermFiles, node.PermExec},
		Enabled:        true,
	})
	defer thinAgent.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := hubA.Nodes().Get("thin-primary-node"); ok && info.Connected {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	isLeader, _, reason := hubA.IsMeshScheduleLeader(context.Background())
	if !isLeader {
		t.Fatalf("hub must NOT yield schedule leadership to thin non-mesh WS node (reason=%s)", reason)
	}

	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "host-b",
			Name:         "Host B",
			PriorityTier: config.PeerPriorityPrimary,
		}
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})
	hubB.SetLocalBatteryHook(func() bool { return false })

	mnB := hubB.MeshNode()
	if mnB == nil {
		t.Fatalf("expected hubB mesh node")
	}

	hubA.RegisterDeviceMeshPeer("host-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("host-b", execplane.PeerCapability{
		PeerID:         "host-b",
		Name:           "Host B",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 900,
	})

	isLeader, leaderID, _ := hubA.IsMeshScheduleLeader(context.Background())
	if isLeader || leaderID != "host-b" {
		t.Fatalf("expected host-b (primary) to lead over host-a (standard), got leader=%v id=%q", isLeader, leaderID)
	}

	selfID := hubA.selfCanonicalScheduleID()
	if _, err := hubA.SetMeshDeviceSchedule([]string{selfID, "host-b"}, nil); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}
	isLeader, leaderID, _ = hubA.IsMeshScheduleLeader(context.Background())
	if !isLeader || leaderID != selfID {
		t.Fatalf("expected DeviceOrder to promote %q as leader, got leader=%v id=%q", selfID, isLeader, leaderID)
	}

	if _, err := hubA.SetMeshDeviceSchedule([]string{"host-b", selfID}, nil); err != nil {
		t.Fatalf("SetMeshDeviceSchedule flip: %v", err)
	}
	isLeader, leaderID, _ = hubA.IsMeshScheduleLeader(context.Background())
	if isLeader || leaderID != "host-b" {
		t.Fatalf("expected flipped DeviceOrder to elect host-b, got leader=%v id=%q", isLeader, leaderID)
	}
}

func TestMeshScheduleLeaderClientOnlyNeverLeads(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "phone-client",
			Name:         "Phone",
			PriorityTier: config.PeerPriorityClientOnly,
		}
	})
	isLeader, _, reason := h.IsMeshScheduleLeader(context.Background())
	if isLeader {
		t.Fatalf("client_only peer must never lead scheduled jobs (reason=%s)", reason)
	}
}

func TestMeshRoutineSlotRecordedInEventLog(t *testing.T) {
	meshEnabled := true
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})

	slotKey := "bot1:daily-digest:daily:2026-12-13T09:00"
	if h.HasMeshRoutineSlotKey(slotKey, false) {
		t.Fatalf("slotKey should not exist before recording")
	}

	_, err := h.RecordRoutineRun(state.RoutineRun{
		BotID:       "bot1",
		RoutineID:   "daily-digest",
		RoutineName: "Daily Digest",
		Trigger:     "schedule",
		Status:      "ok",
		SlotKey:     slotKey,
	})
	if err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}

	if !h.HasMeshRoutineSlotKey(slotKey, false) {
		t.Fatalf("expected HasMeshRoutineSlotKey(false) to return true")
	}
	if !h.HasMeshRoutineSlotKey(slotKey, true) {
		t.Fatalf("expected HasMeshRoutineSlotKey(true) to return true for ok status")
	}

	evLog := h.EventLog()
	if evLog == nil {
		t.Fatalf("expected event log on mesh hub")
	}
	count, err := evLog.CountEvents(context.Background())
	if err != nil || count == 0 {
		t.Fatalf("expected routine slot event persisted in eventlog, count=%d err=%v", count, err)
	}
}
