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
	var mu sync.Mutex
	var localSeenOpts, remoteSeenOpts []harness.RunOptions
	localCodex := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "local-brain-s1", Text: "local-brain-ok"}, nil
		},
	}
	localClaude := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "local-claude-s1", Text: "local-claude-ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localCodex, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "local-laptop", Name: "Local Laptop", PriorityTier: config.PeerPriorityStandard}, config.PermissionModeAuto
	})
	h.registry.Register(localClaude)
	h.SetLocalBatteryHook(func() bool { return false })
	srv, primaryReg := startTestNodeWSServer(t, h, nil), harness.NewRegistry()
	primaryReg.Register(&taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			remoteSeenOpts = append(remoteSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "primary-brain-s1", Text: "primary-brain-ok"}, nil
		},
	})
	primaryAgent := node.NewAgent(node.AgentOptions{NodeID: "desktop-primary", Name: "Desktop Primary", PriorityTier: protocol.PeerPriorityPrimary, OnBatteryFunc: func() bool { return false }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles}, HarnessRegistry: primaryReg, Enabled: true})
	defer primaryAgent.Close()
	gpuAgent := node.NewAgent(node.AgentOptions{
		NodeID: "linux-gpu", Name: "Linux GPU", PriorityTier: protocol.PeerPriorityStandard, OnBatteryFunc: func() bool { return false }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles, node.PermDesktop},
		ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo {
			return []node.NodeHarnessInfo{{Kind: "codex", Installed: true, AuthStatus: "needs_login", AuthDetail: "expired token"}}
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
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "run nvidia-smi on linux-gpu", DeviceID: "linux-gpu", WorkspaceID: "gpu-ws", Workdir: "/srv/gpu-repo", Harness: "codex", RequireTargetEnv: true, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask split_remote_shell failed: %v", err)
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "primary-brain-ok", "unexpected split task completion: %+v err=%v", doneTk, err)
	decision, ok := h.GetTaskPlacement(tk.ID)
	tbFailNowIf(t, !ok, "expected recorded PlacementDecision for task")
	tbFailIf(t, decision.Mode != execplane.ModeSplitRemoteShell || decision.BrainPeerID != "desktop-primary" || decision.HandsPeerID != "linux-gpu", "unexpected PlacementDecision: %+v", decision)
	evts, err := h.ListTaskEvents(tk.ID, 0, 50)
	tbMust(t, err)
	var sawPlacementEvt bool
	for _, ev := range evts {
		if ev.EventType == TaskEventPlacement {
			raw, _ := json.Marshal(ev.Payload)
			s := string(raw)
			tbIf(strings.Contains(s, `"mode":"split_remote_shell"`) && strings.Contains(s, `"brainPeerId":"desktop-primary"`) && strings.Contains(s, `"handsPeerId":"linux-gpu"`), func() { sawPlacementEvt = true })
		}
	}
	tbFailIf(t, !sawPlacementEvt, "expected persisted placement task event, got %+v", evts)
	mu.Lock()
	if len(remoteSeenOpts) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 remote Brain turn on desktop-primary, got %d", len(remoteSeenOpts))
	}
	ro := remoteSeenOpts[0]
	mu.Unlock()
	tbFailIf(t, ro.ExtraEnv["PEBBLE_PLACEMENT_MODE"] != string(execplane.ModeSplitRemoteShell) || ro.ExtraEnv["PEBBLE_BRAIN_PEER_ID"] != "desktop-primary" || ro.ExtraEnv["PEBBLE_HANDS_PEER_ID"] != "linux-gpu" || ro.ExtraEnv["PEBBLE_TARGET_DEVICE_ID"] != "linux-gpu" || ro.ExtraEnv["PEBBLE_TARGET_WORKSPACE_ID"] != "gpu-ws" || ro.ExtraEnv["PEBBLE_TARGET_WORKDIR"] != "/srv/gpu-repo", "missing pinned target env on Brain: %+v", ro.ExtraEnv)
	tbLazyF(t, !strings.Contains(ro.SystemPromptAppend, "Pebble Brain-Hands Split Execution (Pinned Remote Shell)") || !strings.Contains(ro.SystemPromptAppend, "linux-gpu"), "expected pinned remote shell instructions in SystemPromptAppend, got %q", func() []any { return []any{ro.SystemPromptAppend} })
	deskTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Prompt: "inspect GPU dashboard window", DeviceID: "linux-gpu", Harness: "codex", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask split_remote_tools failed: %v", err)
	doneDesk, err := h.WaitTask(context.Background(), deskTk.ID)
	tbFailIf(t, err != nil || doneDesk.Status != state.TaskStatusCompleted, "split desktop task failed: %+v err=%v", doneDesk, err)
	deskDecision, ok := h.GetTaskPlacement(deskTk.ID)
	tbFailIf(t, !ok || deskDecision.Mode != execplane.ModeSplitRemoteTools || deskDecision.BrainPeerID != "desktop-primary" || deskDecision.HandsPeerID != "linux-gpu", "unexpected desktop PlacementDecision: %+v ok=%v", deskDecision, ok)
	if gotTarget := h.ResolveTaskDesktopTarget(deskTk.ID); gotTarget != "linux-gpu" {
		t.Fatalf("ResolveTaskDesktopTarget(%s) = %q, want linux-gpu (hands, not brain %q)", deskTk.ID, gotTarget, doneDesk.DeviceID)
	}
	primaryAgent.Close()
	h.Nodes().Disconnect("desktop-primary")
	waitForHubCondition(t, 5*time.Second, func() bool {
		p, ok := h.Nodes().Get("desktop-primary")
		return !ok || !p.Connected
	}, "desktop-primary offline")
	tkFailover, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "check logs on linux-gpu", DeviceID: "linux-gpu", Harness: "codex", RequireTargetEnv: true, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask failover split failed: %v", err)
	doneFailover, err := h.WaitTask(context.Background(), tkFailover.ID)
	tbFailIf(t, err != nil || doneFailover.Status != state.TaskStatusCompleted || doneFailover.Output != "local-brain-ok", "failover task failed: %+v err=%v", doneFailover, err)
	tbFailIf(t, doneFailover.Isolation != state.TaskIsolationTempDir, "expected local split_remote_shell Brain isolated in temp_dir, got %q", doneFailover.Isolation)
	foDecision, ok := h.GetTaskPlacement(tkFailover.ID)
	tbFailIf(t, !ok || foDecision.Mode != execplane.ModeSplitRemoteShell || foDecision.BrainPeerID != "local" || foDecision.HandsPeerID != "linux-gpu", "unexpected failover PlacementDecision: %+v", foDecision)
	h.SetLocalHarnessProber(func(context.Context) []execplane.HarnessCap {
		return []execplane.HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}, {Kind: "codex", Installed: false, AuthStatus: "unknown"}}
	})
	_, err = h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "should refuse zero-proxy", DeviceID: "linux-gpu", Harness: "codex", Delivery: state.TaskDeliverySilent})
	tbFailNowIf(t, err == nil, "expected zero-proxy no_eligible_brain_peer error when no peer has codex ready")
	var pe *execplane.PlacementError
	tbLazyF(t, !errors.As(err, &pe) || pe.Code != execplane.ErrCodeNoEligibleBrainPeer, "expected *execplane.PlacementError(%q), got %T: %v", func() []any { return []any{execplane.ErrCodeNoEligibleBrainPeer, err, err} })
	tbLazyF(t, !strings.Contains(pe.Message, "needs_login"), "expected actionable diagnostics mentioning needs_login, got %q", func() []any { return []any{pe.Message} })
	h.cfg.DefaultModels = map[string]string{"claude": "sonnet"}
	fbTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "fallback allowed", DeviceID: "linux-gpu", Harness: "codex", Model: "gpt-5.4-codex", AllowHarnessFallback: true, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask with AllowHarnessFallback failed: %v", err)
	doneFB, err := h.WaitTask(context.Background(), fbTk.ID)
	tbFailIf(t, err != nil || doneFB.Status != state.TaskStatusCompleted || doneFB.Output != "local-claude-ok", "fallback task failed: %+v err=%v", doneFB, err)
	fbDec, _ := h.GetTaskPlacement(fbTk.ID)
	tbFailIf(t, !fbDec.HarnessFallback || fbDec.SelectedHarness != "claude", "expected HarnessFallback=true SelectedHarness=claude, got %+v", fbDec)
	tbFailIf(t, fbTk.Model != "sonnet", "expected HarnessFallback to reset model to claude default \"sonnet\", got %q", fbTk.Model)
}
func TestHubExecPlaneSplitGitSyncAndAutoPriorityFailover(t *testing.T) {
	t.Parallel()
	localRepo, remoteRepo := initTestGitRepo(t), initTestGitRepo(t)
	var mu sync.Mutex
	var seenLocalDir string
	var seenStandardRun bool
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
		cfg.Node, cfg.Projects, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "local-primary", Name: "Local Primary", PriorityTier: config.PeerPriorityPrimary, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-local-app", Name: "sync-app", Path: localRepo, IsGit: true, ProjectID: "sync-app"}}}, []project.ProjectConfig{{ID: "sync-app", Name: "Sync App"}}, config.PermissionModeAuto
	})
	h.SetLocalBatteryHook(func() bool { return false })
	srv := startTestNodeWSServer(t, h, nil)
	laptopNoCodex := node.NewAgent(node.AgentOptions{NodeID: "laptop-no-codex", Name: "Laptop", PriorityTier: protocol.PeerPriorityStandard, OnBatteryFunc: func() bool { return true }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles}, Workspaces: []node.NodeWorkspace{{ID: "ws-laptop-app", Name: "sync-app", Path: remoteRepo, IsGit: true, ProjectID: "sync-app"}}, ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo { return nil }, Enabled: true})
	defer laptopNoCodex.Close()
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
	stdPeer := node.NewAgent(node.AgentOptions{NodeID: "workstation-std", Name: "Workstation", PriorityTier: protocol.PeerPriorityStandard, OnBatteryFunc: func() bool { return false }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec}, HarnessRegistry: stdReg, Enabled: true})
	defer stdPeer.Close()
	vpsPeer := node.NewAgent(node.AgentOptions{NodeID: "nas-ondemand", Name: "NAS", PriorityTier: protocol.PeerPriorityOnDemand, OnBatteryFunc: func() bool { return false }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec}, HarnessRegistry: stdReg, Enabled: true})
	defer vpsPeer.Close()
	phonePeer := node.NewAgent(node.AgentOptions{NodeID: "iphone-viewer", Name: "iPhone", PriorityTier: protocol.PeerPriorityClientOnly, OnBatteryFunc: func() bool { return true }, BaseURL: srv.URL, Permissions: []string{node.PermFiles}, Enabled: true})
	defer phonePeer.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		for _, id := range []string{"laptop-no-codex", "workstation-std", "nas-ondemand", "iphone-viewer"} {
			if info, ok := h.Nodes().Get(id); !ok || !info.Connected {
				return false
			}
		}
		return true
	},
		"all test nodes connected",
	)
	time.Sleep(20 * time.Millisecond)
	tkSync, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "refactor handler in sync-app", DeviceID: "laptop-no-codex", ProjectID: "sync-app", WorkspaceID: "ws-laptop-app", Harness: "codex", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask split_git_sync failed: %v", err)
	doneSync, err := h.WaitTask(context.Background(), tkSync.ID)
	tbFailIf(t, err != nil || doneSync.Status != state.TaskStatusCompleted || doneSync.Output != "git-sync-brain-ok", "split_git_sync task failed: %+v err=%v", doneSync, err)
	syncDec, ok := h.GetTaskPlacement(tkSync.ID)
	tbFailIf(t, !ok || syncDec.Mode != execplane.ModeSplitGitSync || syncDec.BrainPeerID != "local" || syncDec.HandsPeerID != "laptop-no-codex", "unexpected split_git_sync PlacementDecision: %+v", syncDec)
	tbFailIf(t, doneSync.Isolation != state.TaskIsolationWorktree || !strings.Contains(doneSync.WorktreePath, filepath.Join("worktrees", tkSync.ID)), "expected isolated worktree on Brain for split_git_sync, got %+v", doneSync)
	mu.Lock()
	gotDir := seenLocalDir
	mu.Unlock()
	tbFailIf(t, gotDir == "" || evalCleanPath(gotDir) == evalCleanPath(localRepo), "expected Brain to run inside isolated worktree, not root repo %q (got %q)", localRepo, gotDir)
	h.SetLocalHarnessProber(func(context.Context) []execplane.HarnessCap { return nil })
	autoTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "auto-routed task", DeviceID: "auto", Harness: "codex", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask auto failed: %v", err)
	doneAuto, err := h.WaitTask(context.Background(), autoTk.ID)
	tbFailIf(t, err != nil || doneAuto.Status != state.TaskStatusCompleted || doneAuto.Output != "std-peer-ok", "auto task failed: %+v err=%v", doneAuto, err)
	if autoDec, ok := h.GetTaskPlacement(autoTk.ID); !ok || autoDec.Mode != execplane.ModeRemoteSamePeer || autoDec.BrainPeerID != "workstation-std" {
		t.Fatalf("expected auto placement to pick workstation-std, got %+v", autoDec)
	}
	mu.Lock()
	ranOnStd := seenStandardRun
	mu.Unlock()
	tbFailNowIf(t, !ranOnStd, "expected workstation-std harness to execute auto-placed task")
}
