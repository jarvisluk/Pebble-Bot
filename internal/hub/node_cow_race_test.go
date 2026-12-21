package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestNodePriorityAndSettingsCopyOnWriteRace(t *testing.T) {
	wsDir := t.TempDir()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:             "node-race",
			Name:           "initial",
			PriorityTier:   protocol.PeerPriorityStandard,
			PriorityWeight: 50,
			Workspaces:     []config.NodeWorkspaceConfig{{ID: "ws-0", Name: "WS 0", Path: filepath.Join(wsDir, "ws-0")}},
		}
	})
	selfID := h.HostID()
	ctx := context.Background()

	const iterations = 60
	var wg sync.WaitGroup
	// Concurrent readers mirroring execplane_wiring.go:311-322 (releases lanesMu.RLock before calling EffectivePriorityTier/Weight and reading Name/ID).
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				_ = h.inspectLocalPeerCapability(ctx)
				_ = h.NodeSettings()
			}
		}()
	}
	// Concurrent SetNodePriority writer (settings.go:97-103).
	wg.Add(1)
	go func() {
		defer wg.Done()
		primary, standard := protocol.PeerPriorityPrimary, protocol.PeerPriorityStandard
		for i := 0; i < iterations; i++ {
			tier, weight := primary, 100+i
			if i%2 == 1 {
				tier, weight = standard, 40+i
			}
			if err := h.SetNodePriority(&tier, &weight); err != nil {
				t.Errorf("SetNodePriority: %v", err)
			}
		}
	}()
	// Concurrent SetNodeName writer (settings.go:125-130).
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			if err := h.SetNodeName(fmt.Sprintf("node-%d", i)); err != nil {
				t.Errorf("SetNodeName: %v", err)
			}
		}
	}()
	// Concurrent reconcileMeshScheduleConfig writer (mesh_schedule.go:315-322).
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			order := []string{selfID, "peer-a"}
			if i%2 == 1 {
				order = []string{"peer-a", selfID}
			}
			h.reconcileMeshScheduleConfig(MeshDeviceSchedule{DeviceOrder: order}, selfID, true)
		}
	}()
	// Concurrent SetMeshDeviceSchedule writer (mesh_schedule.go:426-434).
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			order := []string{"peer-b", selfID}
			if i%2 == 1 {
				order = []string{selfID, "peer-b"}
			}
			if _, err := h.SetMeshDeviceSchedule(order, nil); err != nil {
				t.Errorf("SetMeshDeviceSchedule: %v", err)
			}
		}
	}()
	// Concurrent upsertLocalProjectWorkspace writer (projects.go:1344-1438).
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			if _, err := h.upsertLocalProjectWorkspace(config.NodeWorkspaceConfig{
				ID:   "ws-0",
				Name: fmt.Sprintf("WS %d", i),
				Path: filepath.Join(wsDir, "ws-0"),
			}); err != nil {
				t.Errorf("upsertLocalProjectWorkspace: %v", err)
			}
		}
	}()
	wg.Wait()
}
