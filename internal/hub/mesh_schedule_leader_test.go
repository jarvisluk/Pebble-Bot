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
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", Name: "Host A", PriorityTier: config.PeerPriorityStandard}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubA.SetLocalBatteryHook(func() bool { return false })
	isLeader, _, _ := hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader, "standalone hub should be schedule leader")
	wsSrv := startTestNodeWSServer(t, hubA, nil)
	thinAgent := node.NewAgent(node.AgentOptions{NodeID: "thin-primary-node", Name: "Thin Primary", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 950, Permissions: []string{node.PermFiles, node.PermExec}, Enabled: true})
	defer thinAgent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := hubA.Nodes().Get("thin-primary-node"); ok && info.Connected {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	isLeader, _, reason := hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader, "hub must NOT yield schedule leadership to thin non-mesh WS node (reason=%s)", reason)
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-b", Name: "Host B", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB.SetLocalBatteryHook(func() bool { return false })
	mnB := hubB.MeshNode()
	tbFailIf(t, mnB == nil, "expected hubB mesh node")
	hubA.RegisterDeviceMeshPeer("host-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("host-b", execplane.PeerCapability{PeerID: "host-b", Name: "Host B", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 900})
	isLeader, leaderID, _ := hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, isLeader || leaderID != "host-b", "expected host-b (primary) to lead over host-a (standard), got leader=%v id=%q", isLeader, leaderID)
	selfID := hubA.selfCanonicalScheduleID()
	tbMustf(t, tbDrop1(hubA.SetMeshDeviceSchedule([]string{selfID, "host-b"}, nil)), "SetMeshDeviceSchedule: %v")
	isLeader, leaderID, _ = hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader || leaderID != selfID, "expected DeviceOrder to promote %q as leader, got leader=%v id=%q", selfID, isLeader, leaderID)
	tbMustf(t, tbDrop1(hubA.SetMeshDeviceSchedule([]string{"host-b", selfID}, nil)), "SetMeshDeviceSchedule flip: %v")
	isLeader, leaderID, _ = hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, isLeader || leaderID != "host-b", "expected flipped DeviceOrder to elect host-b, got leader=%v id=%q", isLeader, leaderID)
}
func TestMeshScheduleLeaderClientOnlyNeverLeads(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "phone-client", Name: "Phone", PriorityTier: config.PeerPriorityClientOnly}
	})
	isLeader, _, reason := h.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, isLeader, "client_only peer must never lead scheduled jobs (reason=%s)", reason)
}
func TestMeshRoutineSlotRecordedInEventLog(t *testing.T) {
	meshEnabled := true
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	slotKey := "bot1:daily-digest:daily:2026-12-13T09:00"
	tbFailIf(t, h.HasMeshRoutineSlotKey(slotKey, false), "slotKey should not exist before recording")
	_, err := h.RecordRoutineRun(state.RoutineRun{BotID: "bot1", RoutineID: "daily-digest", RoutineName: "Daily Digest", Trigger: "schedule", Status: "ok", SlotKey: slotKey})
	tbFailIf(t, err != nil, "RecordRoutineRun: %v", err)
	tbFailIf(t, !h.HasMeshRoutineSlotKey(slotKey, false), "expected HasMeshRoutineSlotKey(false) to return true")
	tbFailIf(t, !h.HasMeshRoutineSlotKey(slotKey, true), "expected HasMeshRoutineSlotKey(true) to return true for ok status")
	evLog := h.EventLog()
	tbFailIf(t, evLog == nil, "expected event log on mesh hub")
	count, err := evLog.CountEvents(context.Background())
	tbFailIf(t, err != nil || count == 0, "expected routine slot event persisted in eventlog, count=%d err=%v", count, err)
}

func TestMeshScheduleLeaderIsolatedStandbyVsStandaloneReason(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "standby-mini", Name: "Mac mini", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	isLeader, _, reason := h.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader || reason != "standalone", "standalone node should report reason=standalone, got leader=%v reason=%q", isLeader, reason)

	selfID := h.selfCanonicalScheduleID()
	tbMustf(t, tbDrop1(h.SetMeshDeviceSchedule([]string{"predator-a0c1", selfID}, nil)), "SetMeshDeviceSchedule: %v")
	isLeader, _, reason = h.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader || reason != MeshLeaderReasonIsolatedStandby, "standby with 0 online mesh peers should report %q, got leader=%v reason=%q", MeshLeaderReasonIsolatedStandby, isLeader, reason)
}

func TestMeshScheduleLeaderStaleCapsCacheNotTrusted(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a", Name: "Host A", PriorityTier: config.PeerPriorityStandard}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubA.SetLocalBatteryHook(func() bool { return false })

	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b", Name: "Host B", PriorityTier: config.PeerPriorityPrimary}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	mnB := hubB.MeshNode()
	tbFailIf(t, mnB == nil, "expected hubB mesh node")

	// Register peer without live connection in ConnectedPeers().
	hubA.RegisterDeviceMeshPeer("host-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("host-b", execplane.PeerCapability{
		PeerID:         "host-b",
		Name:           "Host B",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 900,
	})

	// Fresh cache within TTL should be treated as online.
	tbFailIf(t, !hubA.isFullMeshPeerOnline("host-b"), "expected fresh cached peer cap to be treated as online")

	// Expired cache beyond MeshDeviceCapsOnlineTTL must NOT be trusted as online.
	st := hubA.execPlaneState()
	st.mu.Lock()
	st.meshDeviceCapsLastSeen["host-b"] = time.Now().Add(-(MeshDeviceCapsOnlineTTL + time.Second))
	st.mu.Unlock()
	tbFailIf(t, hubA.isFullMeshPeerOnline("host-b"), "expected expired cached peer cap to be treated as offline")

	isLeader, _, reason := hubA.IsMeshScheduleLeader(context.Background())
	tbFailIf(t, !isLeader, "hubA must NOT yield leadership to stale offline peer (reason=%s)", reason)

	// Missing/zero lastSeen timestamp must NOT be trusted as online either.
	st.mu.Lock()
	delete(st.meshDeviceCapsLastSeen, "host-b")
	st.mu.Unlock()
	tbFailIf(t, hubA.isFullMeshPeerOnline("host-b"), "expected cached peer cap without lastSeen to be treated as offline")
}
