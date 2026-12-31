package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
)

func TestMeshPeerCapabilitiesUnifiedDiscoveryAndWorktreeValidation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "predator", Name: "Predator"}
	})

	// 1. Outdated / unadvertised Mesh peer with no capabilities MUST fail worktree validation
	// with UpgradeError (same semantics as legacy WS nodes without CapNodeWorktrees).
	peerCardID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	hubA.RegisterDeviceMeshPeer("mac-peer-card", peerCardID.PeerID)

	infoBefore, supportedBefore, err := hubA.remoteNodeSupportsWorktrees(ctx, "mac-peer-card")
	tbMust(t, err)
	tbFailIf(t, supportedBefore || len(infoBefore.Capabilities) != 0, "expected unadvertised mesh peer to have no capabilities, got supported=%v caps=%v", supportedBefore, infoBefore.Capabilities)

	legacyTask := state.BotTask{ID: "tsk_legacy_mesh", BotID: "ops", DeviceID: "mac-peer-card", Isolation: state.TaskIsolationWorktree}
	prepErr := hubA.prepareRemoteTaskIsolation(ctx, &legacyTask, false, false, "", "", "", "")
	var upgErr *protocol.UpgradeError
	tbFailIf(t, !errors.As(prepErr, &upgErr) || upgErr.RequiredCapability != protocol.CapNodeWorktrees,
		"expected UpgradeError requiring CapNodeWorktrees for legacy mesh peer, got %v", prepErr)

	// 2. Applying a signed PeerCard populates capabilities into synthesized NodeInfo.
	card, err := upgrade.BuildPeerCardFromIdentity(peerCardID, upgrade.PeerCardBuildOptions{
		DeviceName:      "Mac Peer Card",
		CardSeq:         1,
		ProtocolVersion: protocol.CurrentProtocol,
		Capabilities: []string{
			protocol.CapNodeWorktrees,
			protocol.CapNodeMeshTurnReattach,
			protocol.CapNodeRemoteEnv,
			protocol.CapNodeRemoteSetup,
		},
		ListenPort: 19400,
		Endpoints:  []string{"127.0.0.1:19400"},
	})
	tbMust(t, err)
	updated, _, _, err := hubA.ApplyPeerCard(card)
	tbMust(t, err)
	tbFailIf(t, !updated, "expected ApplyPeerCard to apply trusted PeerCard")

	infoAfterCard, supportedAfterCard, err := hubA.remoteNodeSupportsWorktrees(ctx, "mac-peer-card")
	tbMust(t, err)
	tbFailIf(t, !supportedAfterCard, "expected PeerCard capabilities to enable worktrees, got caps=%v", infoAfterCard.Capabilities)
	for _, want := range []string{protocol.CapNodeWorktrees, protocol.CapNodeMeshTurnReattach, protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup} {
		tbFailIf(t, !infoAfterCard.HasCapability(want), "missing capability %q after PeerCard apply: %v", want, infoAfterCard.Capabilities)
	}

	// 3. Cluster-status SetDeviceMeshCapability populates capabilities + enforces client_only/PermAgent symmetrically.
	peerClusterID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	hubA.RegisterDeviceMeshPeer("mac-cluster", peerClusterID.PeerID)
	hubA.SetDeviceMeshCapability("mac-cluster", execplane.PeerCapability{
		PeerID:       "mac-cluster",
		Name:         "Mac Mini Cluster",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermAgent, node.PermExec, node.PermFiles},
		PermsKnown:   true,
		HasAgent:     true,
		Capabilities: hubA.LocalNodeCapabilities(),
	})
	infoCluster, supportedCluster, err := hubA.remoteNodeSupportsWorktrees(ctx, "mac-cluster")
	tbMust(t, err)
	tbFailIf(t, !supportedCluster || infoCluster.Name != "Mac Mini Cluster", "unexpected cluster mesh node info: supported=%v info=%+v", supportedCluster, infoCluster)
	tbFailIf(t, !infoCluster.HasCapability(protocol.CapNodeMeshTurnReattach), "expected CapNodeMeshTurnReattach in cluster capabilities: %v", infoCluster.Capabilities)

	// Verify client_only and missing PermAgent are rejected on pure Mesh peers just like WS nodes.
	hubA.SetDeviceMeshCapability("mac-cluster", execplane.PeerCapability{
		PeerID:       "mac-cluster",
		Online:       true,
		PriorityTier: protocol.PeerPriorityClientOnly,
		Capabilities: hubA.LocalNodeCapabilities(),
	})
	if _, err := hubA.validateRemoteAgentNode("mac-cluster"); err == nil || !strings.Contains(err.Error(), protocol.PeerPriorityClientOnly) {
		t.Fatalf("expected client_only rejection for pure mesh peer, got %v", err)
	}
	hubA.SetDeviceMeshCapability("mac-cluster", execplane.PeerCapability{
		PeerID:       "mac-cluster",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermFiles},
		PermsKnown:   true,
		Capabilities: hubA.LocalNodeCapabilities(),
	})
	if _, err := hubA.validateRemoteAgentNode("mac-cluster"); err == nil || !strings.Contains(err.Error(), "permission enabled") {
		t.Fatalf("expected PermAgent rejection for pure mesh peer, got %v", err)
	}

	// Restore valid capability and verify concurrent reads/updates under -race.
	hubA.SetDeviceMeshCapability("mac-cluster", execplane.PeerCapability{
		PeerID:       "mac-cluster",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermAgent, node.PermExec, node.PermFiles},
		PermsKnown:   true,
		HasAgent:     true,
		Capabilities: hubA.LocalNodeCapabilities(),
	})
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			for j := 0; j < 20; j++ {
				if idx%2 == 0 {
					hubA.SetDeviceMeshCapability("mac-cluster", execplane.PeerCapability{
						PeerID:       "mac-cluster",
						Online:       true,
						PriorityTier: protocol.PeerPriorityStandard,
						Permissions:  []string{node.PermAgent, node.PermExec, node.PermFiles},
						PermsKnown:   true,
						HasAgent:     true,
						Capabilities: hubA.LocalNodeCapabilities(),
					})
				} else {
					info, ok, rerr := hubA.remoteNodeSupportsWorktrees(ctx, "mac-cluster")
					if rerr != nil || !ok || !info.HasCapability(protocol.CapNodeWorktrees) {
						t.Errorf("concurrent remoteNodeSupportsWorktrees failed: ok=%v err=%v caps=%v", ok, rerr, info.Capabilities)
						return
					}
				}
			}
		}(i)
	}
	close(startCh)
	wg.Wait()
}

func TestPureMeshPeerIsolatedWorktreeEndToEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	remoteRepo := t.TempDir()
	initHubTestGitRepo(t, remoteRepo)

	var mu sync.Mutex
	var observedWorkdirs []string
	var observedEnv []string

	remoteHarness := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			observedWorkdirs = append(observedWorkdirs, opts.Bot.Workspace)
			observedEnv = append(observedEnv, opts.Bot.Env["MESH_WT_FLAG"])
			turnNum := len(observedWorkdirs)
			mu.Unlock()
			target := filepath.Join(opts.Bot.Workspace, "mesh_wt.txt")
			prev, _ := os.ReadFile(target)
			if err := os.WriteFile(target, append(prev, []byte("turn-"+string(rune('0'+turnNum))+"\n")...), 0o644); err != nil {
				return nil, err
			}
			sid := opts.SessionID
			if sid == "" {
				sid = "mesh-wt-sess-1"
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "mesh-wt-ok"}, nil
		},
	}

	meshEnabled := true
	hubB, _ := newTaskTestHub(t, remoteHarness, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "mac-mini-mesh",
			Name:        "Mac Mini Mesh",
			Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles},
			Workspaces:  []config.NodeWorkspaceConfig{{ID: "repo-b", Name: "Repo B", Path: remoteRepo}},
		}
	})
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "predator-mesh", Name: "Predator Mesh"}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
		cfg.Bots[0].Env = map[string]string{"MESH_WT_FLAG": "enabled-over-mesh"}
	})

	// Pure Mesh connection ONLY (no WS node in hubA.Nodes()).
	hubA.RegisterDeviceMeshPeer("mac-mini-mesh", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("predator-mesh", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("mac-mini-mesh", execplane.PeerCapability{
		PeerID:    "mac-mini-mesh",
		Name:      "Mac Mini Mesh",
		Online:    true,
		HasAgent:  true,
		HasShell:  true,
		Harnesses: []execplane.HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}},
		// Deliberately leave Capabilities empty here to also verify live Mesh node_capabilities probe!
	})

	tk, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:        "ops",
		Title:        "Pure mesh isolated worktree",
		Prompt:       "edit file in worktree",
		DeviceID:     "mac-mini-mesh",
		WorkspaceID:  "repo-b",
		Isolation:    state.TaskIsolationWorktree,
		Harness:      "claude",
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	tbMust(t, err)
	done1, err := hubA.WaitTask(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, done1.Status != state.TaskStatusCompleted, "expected completed mesh worktree task, got status=%s err=%q", done1.Status, done1.Error)
	tbFailIf(t, strings.TrimSpace(done1.WorktreePath) == "" || strings.TrimSpace(done1.WorktreeBranch) == "", "expected remote worktree path & branch, got %+v", done1)

	// Follow-up message must also pass unified worktree capability check and reuse the same worktree.
	_, _, err = hubA.SendToTaskWithReceipt(ctx, tk.ID, "second edit", TaskSendOptions{Mode: DeliveryModeAuto})
	tbMust(t, err)
	done2, err := hubA.WaitTask(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, done2.Status != state.TaskStatusCompleted, "expected follow-up completed, got status=%s err=%q", done2.Status, done2.Error)

	mu.Lock()
	dirs := append([]string(nil), observedWorkdirs...)
	envs := append([]string(nil), observedEnv...)
	mu.Unlock()
	tbFailIf(t, len(dirs) != 2 || dirs[0] != dirs[1] || dirs[0] == remoteRepo, "expected both turns in isolated worktree (not main repo), got %v", dirs)
	tbFailIf(t, len(envs) != 2 || envs[0] != "enabled-over-mesh" || envs[1] != "enabled-over-mesh", "expected remote env over pure mesh, got %v", envs)

	// Remote diff and land must succeed over pure Mesh RPC.
	diffRes, err := hubA.GetTaskDiff(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, diffRes == nil || len(diffRes.Files) == 0, "expected non-empty remote worktree diff over mesh, got %+v", diffRes)

	landRes, err := hubA.LandTaskWithOptions(ctx, tk.ID, TaskLandOptions{CommitMessage: "land mesh worktree", RemoveWorktree: true, LandToMain: true})
	tbMust(t, err)
	tbFailIf(t, landRes == nil || !landRes.Landed, "expected remote mesh worktree land to succeed, got %+v", landRes)
	rawLanded, err := os.ReadFile(filepath.Join(remoteRepo, "mesh_wt.txt"))
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(rawLanded), "turn-1") || !strings.Contains(string(rawLanded), "turn-2"), "unexpected landed file content: %q", string(rawLanded))
}
