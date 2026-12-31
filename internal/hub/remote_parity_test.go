package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func initHubTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	tbMust(t, os.WriteFile(filepath.Join(dir, "app.txt"), []byte("base\n"), 0o644))
	run("add", ".")
	run("commit", "-m", "initial")
}

func collectTaskNoticeCodes(t *testing.T, store *state.Store, taskID string) ([]string, []state.BotTaskEvent) {
	t.Helper()
	events, err := store.ListBotTaskEvents(taskID, 0, 200)
	tbMust(t, err)
	var codes []string
	for _, ev := range events {
		if ev.EventType != state.TaskEventNotice {
			continue
		}
		if m, ok := ev.Payload.(map[string]any); ok {
			if c, ok := m["code"].(string); ok {
				codes = append(codes, c)
			}
		}
	}
	return codes, events
}

func TestRemoteEnvVaultSetupRedactionAndLegacyNodeDegradation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	remoteWS := t.TempDir()
	setupMarker := filepath.Join(remoteWS, "remote-boot.txt")

	localFake := &taskTestHarness{
		kind: "custom-acp-test",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "loc-1", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, localFake, func(cfg *config.HubConfig) {
		cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", Port: 3799}
		cfg.CustomHarnesses = []config.CustomHarnessConfig{
			{
				ID:      "custom-acp-test",
				Label:   "Custom ACP",
				Command: "echo",
				EnvRefs: []string{"CUSTOM_HARNESS_VAULT_KEY"},
			},
		}
		cfg.Bots[0].Harness = "custom-acp-test"
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
		cfg.Bots[0].Env = map[string]string{
			"BOT_PLAIN_FLAG": "from-bot",
			"LD_PRELOAD":     "/tmp/evil.so",
		}
		cfg.Bots[0].EnvRefs = []string{"REMOTE_TARGET_KEY", "MISSING_KEY_REF"}
		cfg.Bots[0].SetupCommand = fmt.Sprintf(`printf "booted:%%s:%%s\n" "$REMOTE_TARGET_KEY" "$BOT_PLAIN_FLAG" >> %q`, setupMarker)
	})

	// Seed Vault items: one scoped to remote node "node-new", one global for custom harness.
	svc, err := h.EnsureVault()
	tbMust(t, err)
	const remoteSecret = "sk-remote-node-secret-7777"
	const customSecret = "sk-custom-harness-secret-8888"
	_, err = svc.UpsertItem(vault.UpsertInput{
		Kind:         vault.KindSystemKey,
		Subkind:      vault.SubkindAPIEnv,
		Title:        "Remote Node Key",
		TargetNodeID: "node-new",
		Env:          map[string]string{"REMOTE_TARGET_KEY": remoteSecret},
	})
	tbMust(t, err)
	_, err = svc.UpsertItem(vault.UpsertInput{
		Kind:    vault.KindSystemKey,
		Subkind: vault.SubkindAPIEnv,
		Title:   "Custom Harness Key",
		Env:     map[string]string{"CUSTOM_HARNESS_VAULT_KEY": customSecret},
	})
	tbMust(t, err)

	srv := startTestNodeWSServer(t, h, nil)

	// 1. Modern WS remote node: receives Vault (scoped to brainNodeID) + CustomHarness EnvRefs + Bot.Env + SetupCommand, redacts secrets everywhere.
	var mu sync.Mutex
	var gotEnv map[string]string
	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "custom-acp-test",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			gotEnv = make(map[string]string, len(opts.Bot.Env))
			for k, v := range opts.Bot.Env {
				gotEnv[k] = v
			}
			mu.Unlock()
			if opts.OnText != nil {
				opts.OnText("stream-" + remoteSecret + "-" + customSecret)
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rem-env-1",
				Text:      "done-" + remoteSecret + "-" + customSecret,
			}, nil
		},
	})
	agent := node.NewAgent(node.AgentOptions{
		NodeID:          "node-new",
		Name:            "New Node",
		BaseURL:         srv.URL,
		StateDir:        t.TempDir(),
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermFiles},
		Enabled:         true,
		Workspaces:      []node.NodeWorkspace{{ID: "ws1", Name: "WS1", Path: remoteWS}},
		HarnessRegistry: remoteReg,
	})
	defer agent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("node-new")
		return ok && info.Connected && info.Transport == "ws"
	}, "node-new connected")

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:        "ops",
		Prompt:       "check env",
		DeviceID:     "node-new",
		WorkspaceID:  "ws1",
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	tbMust(t, err)
	doneTk, err := h.WaitTask(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, doneTk.Status != state.TaskStatusCompleted, "expected completed, got %+v", doneTk)

	mu.Lock()
	envSnap := gotEnv
	mu.Unlock()
	if envSnap["REMOTE_TARGET_KEY"] != remoteSecret || envSnap["CUSTOM_HARNESS_VAULT_KEY"] != customSecret || envSnap["BOT_PLAIN_FLAG"] != "from-bot" {
		t.Fatalf("remote harness missing expected env/vault vars: %+v", envSnap)
	}
	if _, leaked := envSnap["LD_PRELOAD"]; leaked {
		t.Fatalf("blocked key LD_PRELOAD leaked to remote harness: %+v", envSnap)
	}
	rawBoot, err := os.ReadFile(setupMarker)
	tbMust(t, err)
	if strings.TrimSpace(string(rawBoot)) != "booted:"+remoteSecret+":from-bot" {
		t.Fatalf("unexpected remote setup output: %q", string(rawBoot))
	}

	// Verify zero secret leakage in final output, task events, and in_flight_runs.
	if strings.Contains(doneTk.Output, remoteSecret) || strings.Contains(doneTk.Output, customSecret) {
		t.Fatalf("vault secret leaked into task output: %q", doneTk.Output)
	}
	codes, events := collectTaskNoticeCodes(t, store, tk.ID)
	rawEvJSON, _ := json.Marshal(events)
	if strings.Contains(string(rawEvJSON), remoteSecret) || strings.Contains(string(rawEvJSON), customSecret) {
		t.Fatalf("vault secret leaked into bot_task_events: %s", string(rawEvJSON))
	}
	hasMissing := false
	hasBlocked := false
	for _, c := range codes {
		if c == protocol.NoticeVaultEnvRefMissing {
			hasMissing = true
		}
		if c == protocol.NoticeRemoteEnvKeysBlocked {
			hasBlocked = true
		}
	}
	if !hasMissing || !hasBlocked {
		t.Fatalf("expected missing-ref and blocked-key notices, got %v", codes)
	}

	// 2. Old WS node without CapNodeRemoteEnv/CapNodeRemoteSetup: must NOT transmit secrets and MUST emit unsupported notices!
	oldConn, oldCleanup := dialFakeHubNodeWS(t, srv.URL, "node-legacy-old")
	defer oldCleanup()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("node-legacy-old")
		return ok && info.Connected && info.Transport == "ws"
	}, "node-legacy-old connected")

	oldTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "old node check",
		DeviceID: "node-legacy-old",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	frame := readFakeNodeFrame(t, oldConn)
	tbFailIf(t, frame.Type != node.FrameAgentStart, "expected FrameAgentStart, got %+v", frame)
	var startReq node.AgentStartRequest
	tbMust(t, json.Unmarshal(frame.Payload, &startReq))
	if len(startReq.UserEnv) != 0 || len(startReq.SensitiveEnvKeys) != 0 || startReq.SetupCommand != "" {
		t.Fatalf("must NOT send UserEnv/SensitiveEnvKeys/SetupCommand to legacy node without capabilities: %+v", startReq)
	}
	writeFakeNodeFrame(t, oldConn, node.FrameAgentEvent, node.AgentEvent{
		TaskID: oldTk.ID, DispatchSeq: startReq.DispatchSeq, Type: node.AgentEventDone, Text: "legacy ok",
	})
	oldDone, err := h.WaitTask(ctx, oldTk.ID)
	tbMust(t, err)
	tbFailIf(t, oldDone.Status != state.TaskStatusCompleted, "expected legacy task completed, got %+v", oldDone)
	oldCodes, _ := collectTaskNoticeCodes(t, store, oldTk.ID)
	hasEnvUnsup, hasSetupUnsup := false, false
	for _, c := range oldCodes {
		if c == protocol.NoticeRemoteNodeEnvUnsupported {
			hasEnvUnsup = true
		}
		if c == protocol.NoticeRemoteSetupSkippedUnsupported {
			hasSetupUnsup = true
		}
	}
	if !hasEnvUnsup || !hasSetupUnsup {
		t.Fatalf("expected unsupported env & setup notices for old node, got %v", oldCodes)
	}
}

func TestRemoteIsolatedWorktreeAndTempDirFollowUpColdResumeLandAndRipple(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	localFake := &taskTestHarness{
		kind: "wtfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "loc-wt", Text: "local"}, nil
		},
	}
	h, store := newTaskTestHub(t, localFake, func(cfg *config.HubConfig) {
		cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", Port: 3799}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	remoteRepo := t.TempDir()
	initHubTestGitRepo(t, remoteRepo)
	nodeStateDir := t.TempDir()

	var failMissingSessionOnce atomic.Bool
	var mu sync.Mutex
	var observedWorkdirs []string
	var observedSessions []string
	var turnIdx atomic.Int32

	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "wtfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if failMissingSessionOnce.CompareAndSwap(true, false) {
				return nil, errors.New("session not found: " + opts.SessionID)
			}
			n := turnIdx.Add(1)
			mu.Lock()
			observedWorkdirs = append(observedWorkdirs, opts.Bot.Workspace)
			observedSessions = append(observedSessions, opts.SessionID)
			mu.Unlock()
			targetFile := filepath.Join(opts.Bot.Workspace, "app.txt")
			prev, _ := os.ReadFile(targetFile)
			next := string(prev) + fmt.Sprintf("turn-%d:%s\n", n, strings.TrimSpace(opts.Prompt))
			if err := os.WriteFile(targetFile, []byte(next), 0o644); err != nil {
				return nil, err
			}
			sid := opts.SessionID
			if sid == "" {
				sid = fmt.Sprintf("rt-sess-%d", n)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: fmt.Sprintf("ok-turn-%d", n)}, nil
		},
	})

	srv := startTestNodeWSServer(t, h, nil)
	agent := node.NewAgent(node.AgentOptions{
		NodeID:          "remote-wt-node",
		Name:            "Remote WT Node",
		BaseURL:         srv.URL,
		StateDir:        nodeStateDir,
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermFiles},
		Enabled:         true,
		Workspaces:      []node.NodeWorkspace{{ID: "repo", Name: "Repo", Path: remoteRepo}},
		HarnessRegistry: remoteReg,
	})
	defer agent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-wt-node")
		return ok && info.Connected && info.Transport == "ws"
	}, "remote-wt-node connected")

	// 1. Remote worktree Turn 1 -> Diff -> Hot follow-up -> Diff shows stacked edits.
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:        "ops",
		Title:        "Remote WT Feature",
		Prompt:       "step1",
		DeviceID:     "remote-wt-node",
		WorkspaceID:  "repo",
		Isolation:    state.TaskIsolationWorktree,
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	tbMust(t, err)
	done1, err := h.WaitTask(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, done1.Status != state.TaskStatusCompleted || done1.WorktreePath == "", "turn 1 failed: %+v", done1)

	diff1, err := h.GetTaskDiff(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(diff1.Patch, "turn-1:step1"), "expected turn-1 edit in diff1, got:\n%s", diff1.Patch)

	// Hot follow-up on completed remote worktree task.
	_, err = h.SendToTask(ctx, tk.ID, "step2")
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted && cur.Output == "ok-turn-2"
	}, "hot follow-up turn 2 completed")

	diff2, err := h.GetTaskDiff(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(diff2.Patch, "turn-1:step1") || !strings.Contains(diff2.Patch, "turn-2:step2"), "expected stacked edits in diff2, got:\n%s", diff2.Patch)

	// 2. Cold resume with stale remote runtime session (simulates Hub restart + remote harness session lost):
	//    must auto-retry with fresh session while preserving the SAME remote WorktreePath!
	h.removeRemoteBridge(tk.ID)
	failMissingSessionOnce.Store(true)
	_, err = h.SendToTask(ctx, tk.ID, "step3-cold")
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted && cur.Output == "ok-turn-3"
	}, "cold follow-up turn 3 completed after fatal session retry")

	mu.Lock()
	if len(observedWorkdirs) < 3 || observedWorkdirs[0] != observedWorkdirs[1] || observedWorkdirs[1] != observedWorkdirs[2] {
		mu.Unlock()
		t.Fatalf("expected all 3 turns to run in the same remote worktree dir, got %v", observedWorkdirs)
	}
	if observedSessions[1] != "rt-sess-1" {
		mu.Unlock()
		t.Fatalf("expected hot follow-up to reuse SessionID rt-sess-1, got %v", observedSessions)
	}
	mu.Unlock()

	diff3, err := h.GetTaskDiff(ctx, tk.ID)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(diff3.Patch, "turn-3:"), "expected turn-3 edit in diff3, got:\n%s", diff3.Patch)

	// 3. Land with removeWorktree=true -> subsequent follow-up must fail with "isolated workspace was removed".
	landRes, err := h.LandTask(ctx, tk.ID, true)
	tbMust(t, err)
	tbFailIf(t, !landRes.Landed || !landRes.RemovedWorktree, "expected landed + removedWorktree, got %+v", landRes)
	if _, err := h.SendToTask(ctx, tk.ID, "after-land"); err == nil || !strings.Contains(err.Error(), "isolated workspace was removed") {
		t.Fatalf("expected isolated workspace was removed error after land, got %v", err)
	}

	// 4. Remote temp_dir task follow-up resume.
	tmpTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "ops",
		Title:     "Remote TempDir",
		Prompt:    "tmp1",
		DeviceID:  "remote-wt-node",
		Isolation: state.TaskIsolationTempDir,
		Delivery:  state.TaskDeliverySilent,
	})
	tbMust(t, err)
	tmpDone1, err := h.WaitTask(ctx, tmpTk.ID)
	tbMust(t, err)
	tbFailIf(t, tmpDone1.Status != state.TaskStatusCompleted || tmpDone1.WorktreePath == "", "temp_dir turn 1 failed: %+v", tmpDone1)

	_, err = h.SendToTask(ctx, tmpTk.ID, "tmp2")
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(tmpTk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted && cur.Output == "ok-turn-5"
	}, "remote temp_dir follow-up completed")

	// 5. Ripple remote worktree member: @alias wake + SwitchRippleMemberModel + land.
	rip, err := store.CreateRipple(state.Ripple{
		BotID:       "ops",
		Title:       "Remote Ripple WT",
		Goal:        "remote worktree collaboration",
		Status:      state.RippleStatusActive,
		DeviceID:    "remote-wt-node",
		WorkspaceID: "repo",
	})
	tbMust(t, err)
	mem, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:       "ops",
		Title:       "Worker Alpha",
		Prompt:      "ripple-step1",
		DeviceID:    "remote-wt-node",
		WorkspaceID: "repo",
		Isolation:   state.TaskIsolationWorktree,
		RippleID:    rip.ID,
		Alias:       "alpha",
		Role:        state.TaskRoleWorker,
		Delivery:    state.TaskDeliverySilent,
	})
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(mem.ID)
		return gErr == nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted)
	}, "ripple remote member turn 1 settled")

	// Wake via @alpha board post.
	_, err = h.PostRippleBoard(ctx, rip.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorAlias: "coordinator",
		Body:        "@alpha please add second change",
	})
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(mem.ID)
		return gErr == nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted) && cur.Output == "ok-turn-7"
	}, "ripple remote member @alpha follow-up completed")

	// SwitchRippleMemberModel with Resume=true wakes remote worktree member cleanly.
	resume := true
	_, err = h.SwitchRippleMemberModel(ctx, rip.ID, "alpha", RippleModelSwitchRequest{
		Harness: "wtfake",
		Model:   "model-v2",
		Resume:  &resume,
	})
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gErr := h.GetTask(mem.ID)
		return gErr == nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted) && cur.Output == "ok-turn-8"
	}, "ripple remote member model switch resume completed")

	// Land remote ripple member.
	ripLand, err := h.LandTask(ctx, mem.ID, true)
	tbMust(t, err)
	tbFailIf(t, !ripLand.Landed, "expected ripple remote member to land, got %+v", ripLand)
}

func TestAuthorizeMeshAgentTurnRejectsEmptyWorktreeOnIsolatedTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-allowed")
	tbMust(t, os.MkdirAll(wsAllowed, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "state", "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node: &config.NodeConfig{
			ID:           "host-iso",
			Name:         "Host Iso",
			PriorityTier: protocol.PeerPriorityStandard,
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermAgent},
			Workspaces:   []config.NodeWorkspaceConfig{{ID: "proj-a", Name: "Project A", Path: wsAllowed}},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	peerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("peer-iso", peerID.PeerID)

	// Empty WorktreePath for worktree or temp_dir isolation must NEVER fall back to main workspace or scratch dir.
	for _, iso := range []string{state.TaskIsolationWorktree, state.TaskIsolationTempDir} {
		if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
			TaskID:       "tsk-iso-empty",
			WorkspaceID:  "proj-a",
			Isolation:    iso,
			WorktreePath: "",
		}); err == nil || !strings.Contains(err.Error(), "isolated task workspace") {
			t.Fatalf("expected isolated task workspace error for isolation=%q with empty WorktreePath, got %v", iso, err)
		}
	}

	// Worktree directory without .git must be rejected for isolation=worktree.
	badWT := filepath.Join(h.stateDir(), "worktrees", "tsk_no_git")
	tbMust(t, os.MkdirAll(badWT, 0o755))
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		TaskID:       "tsk_no_git",
		WorkspaceID:  "proj-a",
		Isolation:    state.TaskIsolationWorktree,
		WorktreePath: badWT,
	}); err == nil || !strings.Contains(err.Error(), "valid git worktree") {
		t.Fatalf("expected valid git worktree error when .git is missing, got %v", err)
	}

	// Valid managed worktree directory with .git succeeds and reports AllowExec, StateDir, BaseWorkdir.
	tbMust(t, os.WriteFile(filepath.Join(badWT, ".git"), []byte("gitdir: "+filepath.Join(wsAllowed, ".git", "worktrees", "tsk_no_git")+"\n"), 0o644))
	pol, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		TaskID:       "tsk_no_git",
		WorkspaceID:  "proj-a",
		Isolation:    state.TaskIsolationWorktree,
		WorktreePath: badWT,
	})
	tbFailIf(t, err != nil, "expected valid managed worktree to authorize, got %v", err)
	tbFailIf(t, !pol.AllowExec || pol.StateDir == "" || pol.BaseWorkdir == "", "expected AllowExec/StateDir/BaseWorkdir populated, got %+v", pol)
}

func TestRippleBoardSystemNoticeWhenRemoteWakeFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, store := newTaskTestHub(t, &taskTestHarness{kind: "ripfake"}, nil)

	rip, err := store.CreateRipple(state.Ripple{
		BotID:  "ops",
		Title:  "Offline Wake Notice",
		Goal:   "test",
		Status: state.RippleStatusActive,
	})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:           "tsk-rip-offline",
		BotID:        "ops",
		Kind:         state.TaskKindWorker,
		Title:        "Remote Offline Member",
		Prompt:       "work",
		Status:       state.TaskStatusCompleted,
		DeviceID:     "offline-node-xyz",
		Isolation:    state.TaskIsolationWorktree,
		WorktreePath: "/managed/worktrees/tsk-rip-offline",
		RippleID:     rip.ID,
		Alias:        "ghost",
		Role:         state.TaskRoleWorker,
		Delivery:     state.TaskDeliverySilent,
	})
	tbMust(t, err)

	_, err = h.PostRippleBoard(ctx, rip.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorAlias: "coordinator",
		Body:        "@ghost please continue",
	})
	tbMust(t, err)

	posts, err := store.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
	tbMust(t, err)
	sawSysNotice := false
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Could not wake @ghost") {
			sawSysNotice = true
		}
	}
	if !sawSysNotice {
		t.Fatalf("expected non-recursive system notice on ripple board when remote wake fails, got posts: %+v", posts)
	}
}
