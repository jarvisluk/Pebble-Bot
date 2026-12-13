package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubMeshAgentTurnE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	enabled := true
	hangStarted := make(chan struct{})
	hangCanceled := make(chan struct{})
	var cancelOnce sync.Once

	remoteHarness := &taskTestHarness{
		kind: "claude",
		fn: func(rctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "hang") {
				close(hangStarted)
				<-rctx.Done()
				cancelOnce.Do(func() { close(hangCanceled) })
				return nil, rctx.Err()
			}
			if opts.OnText != nil {
				opts.OnText("mesh-chunk-1 ")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			perm, err := opts.OnPermission(rctx, harness.PermissionRequest{
				ID:       "mesh-ap-1",
				ToolName: "bash",
				Kind:     "exec",
				Title:    "Approve remote mesh turn action",
			})
			if err != nil {
				return nil, err
			}
			if perm.Decision != "allow" && perm.Decision != "allow_once" && perm.Decision != "allow_always" {
				return nil, errors.New("approval denied")
			}
			if opts.OnText != nil {
				opts.OnText("mesh-chunk-2")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "remote-mesh-sess-1",
				Text:      "mesh-chunk-1 mesh-chunk-2",
				Tools:     []string{"read_file", "bash"},
			}, nil
		},
	}

	hubB, _ := newTaskTestHub(t, remoteHarness, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "hub-b", Name: "Hub B"}
	})
	if hubB.MeshNode() == nil || hubB.MeshTurnServer() == nil {
		t.Fatal("expected hubB MeshNode and MeshTurnServer to be active")
	}

	localNoop := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "local"}, nil
		},
	}
	hubA, _ := newTaskTestHub(t, localNoop, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
	})
	if hubA.MeshNode() == nil {
		t.Fatal("expected hubA MeshNode to be active")
	}

	if len(hubA.Nodes().List()) != 0 {
		t.Fatalf("expected 0 legacy WS nodes before test, got %d", len(hubA.Nodes().List()))
	}

	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.MeshNode().AddPeer(hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	task, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:          "ops",
		Title:          "mesh turn approval",
		Prompt:         "run remote mesh task",
		DeviceID:       "hub-b",
		Harness:        "claude",
		PermissionMode: config.PermissionModeAsk,
	})
	if err != nil {
		t.Fatalf("SpawnTask over QUIC StreamAgentTurn failed: %v", err)
	}

	approveDeadline := time.Now().Add(8 * time.Second)
	approved := false
	for time.Now().Before(approveDeadline) {
		aps := hubA.ListApprovals("")
		if len(aps) > 0 {
			if _, rerr := hubA.ReplyApproval(aps[0].ID, "allow_once", "allow_once", "ok"); rerr != nil {
				t.Fatalf("ReplyApproval failed: %v", rerr)
			}
			approved = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !approved {
		t.Fatal("timed out waiting for interactive approval forwarded over QUIC StreamAgentTurn")
	}

	doneTask, err := hubA.WaitTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("WaitTask failed: %v", err)
	}
	if doneTask.Status != state.TaskStatusCompleted || doneTask.Output != "mesh-chunk-1 mesh-chunk-2" {
		t.Fatalf("unexpected task completion: status=%s output=%q err=%q", doneTask.Status, doneTask.Output, doneTask.Error)
	}
	if len(hubA.Nodes().List()) != 0 {
		t.Fatalf("expected 0 legacy WS nodes after pure-QUIC task, got %d", len(hubA.Nodes().List()))
	}

	hangTask, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "mesh cancel",
		Prompt:   "hang forever",
		DeviceID: "hub-b",
		Harness:  "claude",
	})
	if err != nil {
		t.Fatalf("SpawnTask hang failed: %v", err)
	}
	select {
	case <-hangStarted:
	case <-time.After(6 * time.Second):
		t.Fatal("remote hang task did not start over StreamAgentTurn")
	}
	if _, err := hubA.CancelTask(hangTask.ID); err != nil {
		t.Fatalf("CancelTask failed: %v", err)
	}
	select {
	case <-hangCanceled:
	case <-time.After(6 * time.Second):
		t.Fatal("remote hang task was not canceled over StreamAgentTurn")
	}
	_, _ = hubA.WaitTask(ctx, hangTask.ID)

	hubB.RevokeMeshPeer(hubA.MeshNode().PeerID())
	revokedTask, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "revoked task",
		Prompt:   "should fail closed",
		DeviceID: "hub-b",
		Harness:  "claude",
	})
	if err == nil {
		finishedRevoked, _ := hubA.WaitTask(ctx, revokedTask.ID)
		if finishedRevoked.Status == state.TaskStatusCompleted {
			t.Fatalf("expected revoked peer task not to complete, got %+v", finishedRevoked)
		}
	}
}

func TestHubMeshRemoteShellE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	enabled := true
	wsB := t.TempDir()
	realWSB, err := filepath.EvalSymlinks(wsB)
	if err != nil {
		realWSB = wsB
	}
	if err := os.WriteFile(filepath.Join(realWSB, "marker.txt"), []byte("hello-from-ssh"), 0o644); err != nil {
		t.Fatal(err)
	}

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "hub-b",
			Name:        "Hub B",
			Permissions: []string{"files", "exec", "agent"},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-b", Name: "Workspace B", Path: realWSB},
			},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
	})

	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.MeshNode().AddPeer(hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	res, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{
		Command: "cat marker.txt && printf '|%s' \"$PWD\"",
		Cwd:     "ws-b",
	})
	if err != nil {
		t.Fatalf("RunRemoteShell over QUIC StreamSSH failed: %v", err)
	}
	if !res.OK || res.ExitCode != 0 || res.Output != "hello-from-ssh|"+realWSB {
		t.Fatalf("unexpected RunRemoteShell result: %+v", res)
	}

	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{
		Command: "pwd",
		Cwd:     "/etc",
	}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied for unauthorized workspace, got %v", err)
	}

	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{"files"}
	hubB.lanesMu.Unlock()
	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{
		Command: "pwd",
		Cwd:     "ws-b",
	}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied when PermExec disabled on hubB, got %v", err)
	}

	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{"files", "exec"}
	hubB.lanesMu.Unlock()
	hubB.RevokeMeshPeer(hubA.MeshNode().PeerID())
	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{
		Command: "pwd",
		Cwd:     "ws-b",
	}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied after revocation, got %v", err)
	}
}

func TestHubMeshSplitGitSyncE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	enabled := true
	repoB := t.TempDir()
	realRepoB, err := filepath.EvalSymlinks(repoB)
	if err != nil {
		realRepoB = repoB
	}
	runGitForE2E(t, realRepoB, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(realRepoB, "app.txt"), []byte("committed-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForE2E(t, realRepoB, "add", "app.txt")
	runGitForE2E(t, realRepoB, "commit", "-m", "initial")
	headBefore := runGitForE2E(t, realRepoB, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(realRepoB, "app.txt"), []byte("dirty-from-hands\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realRepoB, "untracked.txt"), []byte("untracked-from-hands\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	statusBefore := runGitForE2E(t, realRepoB, "status", "--porcelain")

	dummyB := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "noop"}, nil
		},
	}
	hubB, _ := newTaskTestHub(t, dummyB, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "hub-b",
			Name:        "Hands MacBook",
			Permissions: []string{"files", "exec"},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-split", Name: "Split Repo", ProjectID: "proj-split", Path: realRepoB},
			},
		}
	})

	var (
		seenWorkspace atomic.Value
		seenApp       atomic.Value
		seenUntracked atomic.Value
	)
	brainHarness := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenWorkspace.Store(opts.Bot.Workspace)
			if b, rerr := os.ReadFile(filepath.Join(opts.Bot.Workspace, "app.txt")); rerr == nil {
				seenApp.Store(string(b))
			}
			if b, rerr := os.ReadFile(filepath.Join(opts.Bot.Workspace, "untracked.txt")); rerr == nil {
				seenUntracked.Store(string(b))
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "split-brain-s1",
				Text:      "inspected-snapshot",
			}, nil
		},
	}

	hubA, _ := newTaskTestHub(t, brainHarness, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:           "hub-a",
			Name:         "Brain Studio",
			PriorityTier: config.PeerPriorityPrimary,
		}
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(cfg.ProjectRoot, "workspaces", "ops"), Harness: "claude"},
		}
		cfg.Projects = []project.ProjectConfig{
			{ID: "proj-split", Name: "Split Project"},
		}
	})
	hubA.SetLocalHarnessProber(func(_ context.Context) []execplane.HarnessCap {
		return []execplane.HarnessCap{
			{Kind: "claude", Label: "Claude", Installed: true, AuthStatus: "ready"},
		}
	})

	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.MeshNode().AddPeer(hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("hub-b", execplane.PeerCapability{
		PeerID:   "hub-b",
		Name:     "Hands MacBook",
		Online:   true,
		HasAgent: false,
		HasShell: true,
		Workspaces: []execplane.WorkspaceCap{
			{ID: "ws-split", Name: "Split Repo", ProjectID: "proj-split", Path: realRepoB, IsGit: true, SyncEnabled: true},
		},
	})

	task, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:       "ops",
		Title:       "split git snapshot",
		Prompt:      "review dirty changes",
		DeviceID:    "hub-b",
		ProjectID:   "proj-split",
		WorkspaceID: "ws-split",
	})
	if err != nil {
		t.Fatalf("SpawnTask ModeSplitGitSync failed: %v", err)
	}

	doneTask, err := hubA.WaitTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("WaitTask failed: %v", err)
	}
	if doneTask.Status != state.TaskStatusCompleted || doneTask.Output != "inspected-snapshot" {
		t.Fatalf("unexpected task status=%s output=%q err=%q", doneTask.Status, doneTask.Output, doneTask.Error)
	}

	dec, ok := hubA.GetTaskPlacement(task.ID)
	if !ok || dec.Mode != execplane.ModeSplitGitSync || !dec.BrainIsLocal || dec.HandsPeerID != "hub-b" {
		t.Fatalf("expected ModeSplitGitSync local brain -> hub-b hands, got ok=%v dec=%+v", ok, dec)
	}
	if strings.TrimSpace(doneTask.BaseRef) == "" {
		t.Fatal("expected split snapshot commit SHA recorded in task.BaseRef")
	}

	gotWS, _ := seenWorkspace.Load().(string)
	if gotWS == "" || gotWS == realRepoB {
		t.Fatalf("expected isolated local snapshot workdir != %q, got %q", realRepoB, gotWS)
	}
	gotApp, _ := seenApp.Load().(string)
	if gotApp != "dirty-from-hands\n" {
		t.Fatalf("expected dirty app.txt in split snapshot, got %q", gotApp)
	}
	gotUntracked, _ := seenUntracked.Load().(string)
	if gotUntracked != "untracked-from-hands\n" {
		t.Fatalf("expected untracked.txt in split snapshot, got %q", gotUntracked)
	}

	if headAfter := runGitForE2E(t, realRepoB, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("hands HEAD mutated: before=%s after=%s", headBefore, headAfter)
	}
	if statusAfter := runGitForE2E(t, realRepoB, "status", "--porcelain"); statusAfter != statusBefore {
		t.Fatalf("hands working tree status mutated: before=%q after=%q", statusBefore, statusAfter)
	}
}
