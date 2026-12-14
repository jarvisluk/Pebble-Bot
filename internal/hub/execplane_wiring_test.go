package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHubExecPlaneBrainHandsSplitRemoteShellAndZeroProxyRefusal(t *testing.T) {
	t.Parallel()

	var (
		mu             sync.Mutex
		localSeenOpts  []harness.RunOptions
		remoteSeenOpts []harness.RunOptions
	)
	localCodex := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "local-brain-s1",
				Text:      "local-brain-ok",
			}, nil
		},
	}
	localClaude := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "local-claude-s1",
				Text:      "local-claude-ok",
			}, nil
		},
	}

	h, _ := newTaskTestHub(t, localCodex, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "local-laptop",
			Name:         "Local Laptop",
			PriorityTier: config.PeerPriorityStandard,
		}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})
	h.registry.Register(localClaude)
	h.SetLocalBatteryHook(func() bool { return false })

	srv := startTestNodeWSServer(t, h, nil)

	// 1. Primary remote desktop has codex ready.
	primaryReg := harness.NewRegistry()
	primaryReg.Register(&taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			remoteSeenOpts = append(remoteSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "primary-brain-s1",
				Text:      "primary-brain-ok",
			}, nil
		},
	})
	primaryAgent := node.NewAgent(node.AgentOptions{
		NodeID:          "desktop-primary",
		Name:            "Desktop Primary",
		PriorityTier:    protocol.PeerPriorityPrimary,
		OnBatteryFunc:   func() bool { return false },
		BaseURL:         srv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermFiles},
		HarnessRegistry: primaryReg,
		Enabled:         true,
	})
	defer primaryAgent.Close()

	// 2. Target Linux GPU node has shell & desktop permissions, but its codex auth is needs_login!
	gpuAgent := node.NewAgent(node.AgentOptions{
		NodeID:        "linux-gpu",
		Name:          "Linux GPU",
		PriorityTier:  protocol.PeerPriorityStandard,
		OnBatteryFunc: func() bool { return false },
		BaseURL:       srv.URL,
		Permissions:   []string{node.PermAgent, node.PermExec, node.PermFiles, node.PermDesktop},
		ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo {
			return []node.NodeHarnessInfo{
				{Kind: "codex", Installed: true, AuthStatus: "needs_login", AuthDetail: "expired token"},
			}
		},
		Enabled: true,
	})
	defer gpuAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		p1, ok1 := h.Nodes().Get("desktop-primary")
		p2, ok2 := h.Nodes().Get("linux-gpu")
		return ok1 && p1.Connected && ok2 && p2.Connected
	}, "desktop-primary and linux-gpu connected")
	time.Sleep(20 * time.Millisecond)

	// Target linux-gpu lacks ready codex -> Brain-Hands split routes Brain to primary desktop (weight 100 > local 60)!
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:            "ops",
		Prompt:           "run nvidia-smi on linux-gpu",
		DeviceID:         "linux-gpu",
		WorkspaceID:      "gpu-ws",
		Workdir:          "/srv/gpu-repo",
		Harness:          "codex",
		RequireTargetEnv: true,
		Delivery:         state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask split_remote_shell failed: %v", err)
	}
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil || doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "primary-brain-ok" {
		t.Fatalf("unexpected split task completion: %+v err=%v", doneTk, err)
	}

	decision, ok := h.GetTaskPlacement(tk.ID)
	if !ok {
		t.Fatal("expected recorded PlacementDecision for task")
	}
	if decision.Mode != execplane.ModeSplitRemoteShell || decision.BrainPeerID != "desktop-primary" || decision.HandsPeerID != "linux-gpu" {
		t.Fatalf("unexpected PlacementDecision: %+v", decision)
	}

	// Verify persisted TaskEventPlacement in SQLite events.
	evts, err := h.ListTaskEvents(tk.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var sawPlacementEvt bool
	for _, ev := range evts {
		if ev.EventType == TaskEventPlacement {
			raw, _ := json.Marshal(ev.Payload)
			s := string(raw)
			if strings.Contains(s, `"mode":"split_remote_shell"`) &&
				strings.Contains(s, `"brainPeerId":"desktop-primary"`) &&
				strings.Contains(s, `"handsPeerId":"linux-gpu"`) {
				sawPlacementEvt = true
			}
		}
	}
	if !sawPlacementEvt {
		t.Fatalf("expected persisted placement task event, got %+v", evts)
	}

	// Verify remote Brain received pinned target env vars & remote shell split instructions.
	mu.Lock()
	if len(remoteSeenOpts) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 remote Brain turn on desktop-primary, got %d", len(remoteSeenOpts))
	}
	ro := remoteSeenOpts[0]
	mu.Unlock()
	if ro.ExtraEnv["PEBBLE_PLACEMENT_MODE"] != string(execplane.ModeSplitRemoteShell) ||
		ro.ExtraEnv["PEBBLE_BRAIN_PEER_ID"] != "desktop-primary" ||
		ro.ExtraEnv["PEBBLE_HANDS_PEER_ID"] != "linux-gpu" ||
		ro.ExtraEnv["PEBBLE_TARGET_DEVICE_ID"] != "linux-gpu" ||
		ro.ExtraEnv["PEBBLE_TARGET_WORKSPACE_ID"] != "gpu-ws" ||
		ro.ExtraEnv["PEBBLE_TARGET_WORKDIR"] != "/srv/gpu-repo" {
		t.Fatalf("missing pinned target env on Brain: %+v", ro.ExtraEnv)
	}
	if !strings.Contains(ro.SystemPromptAppend, "Pebble Brain-Hands Split Execution (Pinned Remote Shell)") ||
		!strings.Contains(ro.SystemPromptAppend, "linux-gpu") {
		t.Fatalf("expected pinned remote shell instructions in SystemPromptAppend, got %q", ro.SystemPromptAppend)
	}

	// 3. Desktop split: TaskKindDesktop targeting linux-gpu routes Brain to desktop-primary with ModeSplitRemoteTools.
	deskTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindDesktop,
		Prompt:   "inspect GPU dashboard window",
		DeviceID: "linux-gpu",
		Harness:  "codex",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask split_remote_tools failed: %v", err)
	}
	doneDesk, err := h.WaitTask(context.Background(), deskTk.ID)
	if err != nil || doneDesk.Status != state.TaskStatusCompleted {
		t.Fatalf("split desktop task failed: %+v err=%v", doneDesk, err)
	}
	deskDecision, ok := h.GetTaskPlacement(deskTk.ID)
	if !ok || deskDecision.Mode != execplane.ModeSplitRemoteTools || deskDecision.BrainPeerID != "desktop-primary" || deskDecision.HandsPeerID != "linux-gpu" {
		t.Fatalf("unexpected desktop PlacementDecision: %+v ok=%v", deskDecision, ok)
	}
	if gotTarget := h.ResolveTaskDesktopTarget(deskTk.ID); gotTarget != "linux-gpu" {
		t.Fatalf("ResolveTaskDesktopTarget(%s) = %q, want linux-gpu (hands, not brain %q)", deskTk.ID, gotTarget, doneDesk.DeviceID)
	}

	// 4. Primary goes offline -> local (standard) seamlessly assumes Brain duty for linux-gpu split,
	//    running inside an isolated temp_dir so local disk cannot be accidentally mutated!
	primaryAgent.Close()
	h.Nodes().Disconnect("desktop-primary")
	waitForHubCondition(t, 5*time.Second, func() bool {
		p, ok := h.Nodes().Get("desktop-primary")
		return !ok || !p.Connected
	}, "desktop-primary offline")

	tkFailover, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:            "ops",
		Prompt:           "check logs on linux-gpu",
		DeviceID:         "linux-gpu",
		Harness:          "codex",
		RequireTargetEnv: true,
		Delivery:         state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failover split failed: %v", err)
	}
	doneFailover, err := h.WaitTask(context.Background(), tkFailover.ID)
	if err != nil || doneFailover.Status != state.TaskStatusCompleted || doneFailover.Output != "local-brain-ok" {
		t.Fatalf("failover task failed: %+v err=%v", doneFailover, err)
	}
	if doneFailover.Isolation != state.TaskIsolationTempDir {
		t.Fatalf("expected local split_remote_shell Brain isolated in temp_dir, got %q", doneFailover.Isolation)
	}
	foDecision, ok := h.GetTaskPlacement(tkFailover.ID)
	if !ok || foDecision.Mode != execplane.ModeSplitRemoteShell || foDecision.BrainPeerID != "local" || foDecision.HandsPeerID != "linux-gpu" {
		t.Fatalf("unexpected failover PlacementDecision: %+v", foDecision)
	}

	// 5. Zero-proxy refusal when NO peer has ready codex (local prober reports only claude ready,
	//    linux-gpu has codex needs_login, desktop-primary is offline).
	h.SetLocalHarnessProber(func(context.Context) []execplane.HarnessCap {
		return []execplane.HarnessCap{
			{Kind: "claude", Installed: true, AuthStatus: "ready"},
			{Kind: "codex", Installed: false, AuthStatus: "unknown"},
		}
	})
	_, err = h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "should refuse zero-proxy",
		DeviceID: "linux-gpu",
		Harness:  "codex",
		Delivery: state.TaskDeliverySilent,
	})
	if err == nil {
		t.Fatal("expected zero-proxy no_eligible_brain_peer error when no peer has codex ready")
	}
	var pe *execplane.PlacementError
	if !errors.As(err, &pe) || pe.Code != execplane.ErrCodeNoEligibleBrainPeer {
		t.Fatalf("expected *execplane.PlacementError(%q), got %T: %v", execplane.ErrCodeNoEligibleBrainPeer, err, err)
	}
	if !strings.Contains(pe.Message, "needs_login") {
		t.Fatalf("expected actionable diagnostics mentioning needs_login, got %q", pe.Message)
	}

	// Explicit AllowHarnessFallback falls back to ready claude on local Brain cleanly.
	fbTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:                "ops",
		Prompt:               "fallback allowed",
		DeviceID:             "linux-gpu",
		Harness:              "codex",
		AllowHarnessFallback: true,
		Delivery:             state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask with AllowHarnessFallback failed: %v", err)
	}
	doneFB, err := h.WaitTask(context.Background(), fbTk.ID)
	if err != nil || doneFB.Status != state.TaskStatusCompleted || doneFB.Output != "local-claude-ok" {
		t.Fatalf("fallback task failed: %+v err=%v", doneFB, err)
	}
	fbDec, _ := h.GetTaskPlacement(fbTk.ID)
	if !fbDec.HarnessFallback || fbDec.SelectedHarness != "claude" {
		t.Fatalf("expected HarnessFallback=true SelectedHarness=claude, got %+v", fbDec)
	}
}

func TestHubExecPlaneSplitGitSyncAndAutoPriorityFailover(t *testing.T) {
	t.Parallel()
	localRepo := initTestGitRepo(t)
	remoteRepo := initTestGitRepo(t)

	var (
		mu              sync.Mutex
		seenLocalDir    string
		seenStandardRun bool
	)
	localCodex := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenLocalDir = opts.Bot.Workspace
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sync-s1", Text: "git-sync-brain-ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, localCodex, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "local-primary",
			Name:         "Local Primary",
			PriorityTier: config.PeerPriorityPrimary,
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-local-app", Name: "sync-app", Path: localRepo, IsGit: true, ProjectID: "sync-app"},
			},
		}
		cfg.Projects = []project.ProjectConfig{
			{ID: "sync-app", Name: "Sync App"},
		}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})
	h.SetLocalBatteryHook(func() bool { return false })

	srv := startTestNodeWSServer(t, h, nil)

	// Remote laptop has the synced project mounted, but does NOT have codex installed!
	laptopNoCodex := node.NewAgent(node.AgentOptions{
		NodeID:        "laptop-no-codex",
		Name:          "Laptop",
		PriorityTier:  protocol.PeerPriorityStandard,
		OnBatteryFunc: func() bool { return true },
		BaseURL:       srv.URL,
		Permissions:   []string{node.PermAgent, node.PermExec, node.PermFiles},
		Workspaces: []node.NodeWorkspace{
			{ID: "ws-laptop-app", Name: "sync-app", Path: remoteRepo, IsGit: true, ProjectID: "sync-app"},
		},
		ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo {
			return nil // explicitly probed with zero installed harnesses
		},
		Enabled: true,
	})
	defer laptopNoCodex.Close()

	// Remote standard peer with codex ready, plus on_demand & client_only peers.
	stdReg := harness.NewRegistry()
	stdReg.Register(&taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenStandardRun = true
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "std-s1", Text: "std-peer-ok"}, nil
		},
	})
	stdPeer := node.NewAgent(node.AgentOptions{
		NodeID:          "workstation-std",
		Name:            "Workstation",
		PriorityTier:    protocol.PeerPriorityStandard,
		OnBatteryFunc:   func() bool { return false },
		BaseURL:         srv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec},
		HarnessRegistry: stdReg,
		Enabled:         true,
	})
	defer stdPeer.Close()

	vpsPeer := node.NewAgent(node.AgentOptions{
		NodeID:          "nas-ondemand",
		Name:            "NAS",
		PriorityTier:    protocol.PeerPriorityOnDemand,
		OnBatteryFunc:   func() bool { return false },
		BaseURL:         srv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec},
		HarnessRegistry: stdReg,
		Enabled:         true,
	})
	defer vpsPeer.Close()

	phonePeer := node.NewAgent(node.AgentOptions{
		NodeID:        "iphone-viewer",
		Name:          "iPhone",
		PriorityTier:  protocol.PeerPriorityClientOnly,
		OnBatteryFunc: func() bool { return true },
		BaseURL:       srv.URL,
		Permissions:   []string{node.PermFiles},
		Enabled:       true,
	})
	defer phonePeer.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		for _, id := range []string{"laptop-no-codex", "workstation-std", "nas-ondemand", "iphone-viewer"} {
			info, ok := h.Nodes().Get(id)
			if !ok || !info.Connected {
				return false
			}
		}
		return true
	}, "all test nodes connected")
	time.Sleep(20 * time.Millisecond)

	// 1. ModeSplitGitSync: targeting laptop-no-codex with synced project routes Brain to local-primary with a local worktree!
	tkSync, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:       "ops",
		Prompt:      "refactor handler in sync-app",
		DeviceID:    "laptop-no-codex",
		ProjectID:   "sync-app",
		WorkspaceID: "ws-laptop-app",
		Harness:     "codex",
		Delivery:    state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask split_git_sync failed: %v", err)
	}
	doneSync, err := h.WaitTask(context.Background(), tkSync.ID)
	if err != nil || doneSync.Status != state.TaskStatusCompleted || doneSync.Output != "git-sync-brain-ok" {
		t.Fatalf("split_git_sync task failed: %+v err=%v", doneSync, err)
	}
	syncDec, ok := h.GetTaskPlacement(tkSync.ID)
	if !ok || syncDec.Mode != execplane.ModeSplitGitSync || syncDec.BrainPeerID != "local" || syncDec.HandsPeerID != "laptop-no-codex" {
		t.Fatalf("unexpected split_git_sync PlacementDecision: %+v", syncDec)
	}
	if doneSync.Isolation != state.TaskIsolationWorktree || !strings.Contains(doneSync.WorktreePath, filepath.Join("worktrees", tkSync.ID)) {
		t.Fatalf("expected isolated worktree on Brain for split_git_sync, got %+v", doneSync)
	}
	mu.Lock()
	gotDir := seenLocalDir
	mu.Unlock()
	if gotDir == "" || evalCleanPath(gotDir) == evalCleanPath(localRepo) {
		t.Fatalf("expected Brain to run inside isolated worktree, not root repo %q (got %q)", localRepo, gotDir)
	}

	// 2. Auto placement with local lacking codex -> routes to workstation-std (standard 60 > nas-ondemand 20 > client_only 0).
	h.SetLocalHarnessProber(func(context.Context) []execplane.HarnessCap {
		return nil
	})
	autoTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "auto-routed task",
		DeviceID: "auto",
		Harness:  "codex",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask auto failed: %v", err)
	}
	doneAuto, err := h.WaitTask(context.Background(), autoTk.ID)
	if err != nil || doneAuto.Status != state.TaskStatusCompleted || doneAuto.Output != "std-peer-ok" {
		t.Fatalf("auto task failed: %+v err=%v", doneAuto, err)
	}
	autoDec, ok := h.GetTaskPlacement(autoTk.ID)
	if !ok || autoDec.Mode != execplane.ModeRemoteSamePeer || autoDec.BrainPeerID != "workstation-std" {
		t.Fatalf("expected auto placement to pick workstation-std, got %+v", autoDec)
	}
	mu.Lock()
	ranOnStd := seenStandardRun
	mu.Unlock()
	if !ranOnStd {
		t.Fatal("expected workstation-std harness to execute auto-placed task")
	}
}
