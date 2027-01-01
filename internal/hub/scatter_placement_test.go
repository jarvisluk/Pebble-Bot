package hub

import (
	"slices"
	"testing"

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
)

func TestResolveProjectEligiblePeers(t *testing.T) {
	h := newTestHubForDesktop(t)
	defer h.Close()

	// Register local workspace mounting proj-scatter.
	h.lanesMu.Lock()
	h.cfg.Node = &config.NodeConfig{
		ID:   "hub-local",
		Name: "Local",
		Workspaces: []config.NodeWorkspaceConfig{
			{ID: "ws-local", Name: "pebble", Path: t.TempDir(), ProjectID: "proj-scatter"},
		},
	}
	h.lanesMu.Unlock()

	// Register an online Mesh peer with PermAgent mounting proj-scatter.
	h.SetDeviceMeshCapability("peer-agent-online", execplane.PeerCapability{
		PeerID:       "peer-agent-online",
		Name:         "Peer Agent",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermAgent, node.PermFiles},
		PermsKnown:   true,
	})
	h.SetPeerProjectWorkspaces("peer-agent-online", "Peer Agent", true, []cluster.PeerWorkspace{
		{ID: "ws-peer-1", Name: "pebble", Path: "/tmp/pebble", ProjectID: "proj-scatter"},
	})

	// Register an online Mesh peer WITHOUT PermAgent (should be excluded).
	h.SetDeviceMeshCapability("peer-files-only", execplane.PeerCapability{
		PeerID:       "peer-files-only",
		Name:         "Peer Files Only",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermFiles},
		PermsKnown:   true,
	})
	h.SetPeerProjectWorkspaces("peer-files-only", "Peer Files Only", true, []cluster.PeerWorkspace{
		{ID: "ws-peer-2", Name: "pebble", Path: "/tmp/pebble", ProjectID: "proj-scatter"},
	})

	// Register an offline Mesh peer with PermAgent (should be excluded).
	h.SetDeviceMeshCapability("peer-offline", execplane.PeerCapability{
		PeerID:       "peer-offline",
		Name:         "Peer Offline",
		Online:       false,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermAgent},
		PermsKnown:   true,
	})
	h.SetPeerProjectWorkspaces("peer-offline", "Peer Offline", false, []cluster.PeerWorkspace{
		{ID: "ws-peer-3", Name: "pebble", Path: "/tmp/pebble", ProjectID: "proj-scatter"},
	})

	peers, err := h.resolveProjectEligiblePeers("proj-scatter")
	if err != nil {
		t.Fatalf("resolveProjectEligiblePeers error: %v", err)
	}
	want := []string{"local", "peer-agent-online"}
	if !slices.Equal(peers, want) {
		t.Fatalf("resolveProjectEligiblePeers = %v, want %v", peers, want)
	}
}

func TestResolveWorkerScatterPlacementAndRequires(t *testing.T) {
	h := newTestHubForDesktop(t)
	defer h.Close()

	h.SetDeviceMeshCapability("peer-darwin", execplane.PeerCapability{
		PeerID:       "peer-darwin",
		Name:         "Mac Studio",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermAgent},
		PermsKnown:   true,
		OS:           "darwin",
		Arch:         "arm64",
		SlotCap:      2,
	})
	h.SetPeerProjectWorkspaces("peer-darwin", "Mac Studio", true, []cluster.PeerWorkspace{
		{ID: "ws-mac", Name: "pebble", Path: "/tmp/pebble", ProjectID: "proj-s"},
	})

	// 1. Worker + projectId + worktree + empty deviceId -> scatter mode with AllowedPeers and Requires.
	req, scatter, err := h.buildTaskPlacementRequest(
		state.TaskKindWorker,
		state.TaskIsolationWorktree,
		"",
		"proj-s",
		"",
		"",
		"codex",
		"",
		execplane.TaskKindCoding,
		true,
		TaskSpawnRequest{Requires: []string{"darwin", "gpu"}},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(worktree) error: %v", err)
	}
	if !scatter || !req.ScatterMode {
		t.Fatalf("expected ScatterMode=true for worktree worker, got scatter=%v req=%+v", scatter, req)
	}
	if req.ExplicitDeviceID != "" {
		t.Fatalf("expected ExplicitDeviceID empty (no hard 'local' pin), got %q", req.ExplicitDeviceID)
	}
	if !slices.Equal(req.AllowedPeers, []string{"peer-darwin"}) {
		t.Fatalf("AllowedPeers = %v, want [peer-darwin]", req.AllowedPeers)
	}
	if !slices.Equal(req.RequiredCapabilities, []string{"darwin", "gpu"}) {
		t.Fatalf("RequiredCapabilities = %v, want [darwin gpu]", req.RequiredCapabilities)
	}

	// 2. Worker + projectId + temp_dir + deviceId="auto" -> scatter mode.
	req, scatter, err = h.buildTaskPlacementRequest(
		state.TaskKindWorker,
		state.TaskIsolationTempDir,
		"",
		"proj-s",
		"auto",
		"",
		"codex",
		"",
		execplane.TaskKindCoding,
		true,
		TaskSpawnRequest{},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(temp_dir, auto) error: %v", err)
	}
	if !scatter || !req.ScatterMode {
		t.Fatalf("expected ScatterMode=true for temp_dir worker with deviceId=auto, got %+v", req)
	}

	// 3. Worker + projectId + default isolation ("") + no replyToBotID -> scatter mode.
	req, scatter, err = h.buildTaskPlacementRequest(
		state.TaskKindWorker,
		"",
		"",
		"proj-s",
		"",
		"",
		"codex",
		"",
		execplane.TaskKindCoding,
		true,
		TaskSpawnRequest{},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(default isolation) error: %v", err)
	}
	if !scatter || !req.ScatterMode {
		t.Fatalf("expected ScatterMode=true for default isolation worker, got %+v", req)
	}

	// 4. Worker + isolation="current" -> sticky local (no scatter).
	req, scatter, err = h.buildTaskPlacementRequest(
		state.TaskKindWorker,
		state.TaskIsolationCurrent,
		"",
		"proj-s",
		"",
		"",
		"codex",
		"",
		execplane.TaskKindCoding,
		true,
		TaskSpawnRequest{},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(current) error: %v", err)
	}
	if scatter || req.ScatterMode || req.ExplicitDeviceID != "local" {
		t.Fatalf("expected sticky local for isolation=current, got scatter=%v req=%+v", scatter, req)
	}

	// 5. Worker + explicit deviceId -> explicit placement (no scatter).
	req, scatter, err = h.buildTaskPlacementRequest(
		state.TaskKindWorker,
		state.TaskIsolationWorktree,
		"",
		"proj-s",
		"peer-darwin",
		"",
		"codex",
		"",
		execplane.TaskKindCoding,
		true,
		TaskSpawnRequest{},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(explicit device) error: %v", err)
	}
	if scatter || req.ScatterMode || req.ExplicitDeviceID != "peer-darwin" {
		t.Fatalf("expected explicit placement for deviceId=peer-darwin, got scatter=%v req=%+v", scatter, req)
	}

	// 6. Desktop task -> no scatter.
	req, scatter, err = h.buildTaskPlacementRequest(
		state.TaskKindDesktop,
		"",
		"",
		"proj-s",
		"",
		"",
		"codex",
		"",
		execplane.TaskKindDesktop,
		false,
		TaskSpawnRequest{},
	)
	if err != nil {
		t.Fatalf("buildTaskPlacementRequest(desktop) error: %v", err)
	}
	if scatter || req.ScatterMode || req.ExplicitDeviceID != "local" {
		t.Fatalf("expected sticky local for desktop task, got scatter=%v req=%+v", scatter, req)
	}
}
