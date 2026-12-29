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
	enabled, hangStarted, hangCanceled := true, make(chan struct{}), make(chan struct{})
	wsB := t.TempDir()
	realWSB, err := filepath.EvalSymlinks(wsB)
	tbIf(err != nil, func() { realWSB = wsB })
	var seenRemoteWS atomic.Value
	var seenNoPool, seenSkipWrites atomic.Bool
	var cancelOnce sync.Once
	remoteHarness := &taskTestHarness{
		kind: "claude",
		fn: func(rctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenRemoteWS.Store(opts.Bot.Workspace)
			seenNoPool.Store(opts.NoPool)
			seenSkipWrites.Store(opts.SkipWorkspaceWrites)
			if strings.Contains(opts.Prompt, "hang") {
				close(hangStarted)
				<-rctx.Done()
				cancelOnce.Do(func() { close(hangCanceled) })
				return nil, rctx.Err()
			}
			tbIf(opts.OnText != nil, func() { opts.OnText("mesh-chunk-1 ") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
			perm, err := opts.OnPermission(rctx, harness.PermissionRequest{ID: "mesh-ap-1", ToolName: "bash", Kind: "exec", Title: "Approve remote mesh turn action"})
			if err != nil {
				return nil, err
			}
			if perm.Decision != "allow" && perm.Decision != "allow_once" && perm.Decision != "allow_always" {
				return nil, errors.New("approval denied")
			}
			tbIf(opts.OnText != nil, func() { opts.OnText("mesh-chunk-2") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote-mesh-sess-1", Text: "mesh-chunk-1 mesh-chunk-2", Tools: []string{"read_file", "bash"}}, nil
		},
	}
	hubB, _ := newTaskTestHub(t, remoteHarness, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Node = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, &config.NodeConfig{ID: "hub-b", Name: "Hub B", Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-b", Name: "Workspace B", Path: realWSB}}}
	})
	tbFailNowIf(t, hubB.MeshNode() == nil || hubB.MeshTurnServer() == nil, "expected hubB MeshNode and MeshTurnServer to be active")
	localNoop := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "local"}, nil
		},
	}
	hubA, _ := newTaskTestHub(t, localNoop, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Node = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
	})
	tbFailNowIf(t, hubA.MeshNode() == nil, "expected hubA MeshNode to be active")
	tbLazyF(t, len(hubA.Nodes().List()) != 0, "expected 0 legacy WS nodes before test, got %d", func() []any { return []any{len(hubA.Nodes().List())} })
	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	task, err := hubA.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "mesh turn approval", Prompt: "run remote mesh task", DeviceID: "hub-b", Harness: "claude", PermissionMode: config.PermissionModeAsk})
	tbFailIf(t, err != nil, "SpawnTask over QUIC StreamAgentTurn failed: %v", err)
	approveDeadline, approved := time.Now().Add(8*time.Second), false
	for time.Now().Before(approveDeadline) {
		if aps := hubA.ListApprovals(""); len(aps) > 0 {
			if _, rerr := hubA.ReplyApproval(aps[0].ID, "allow_once", "allow_once", "ok"); rerr != nil {
				t.Fatalf("ReplyApproval failed: %v", rerr)
			}
			approved = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tbFailNowIf(t, !approved, "timed out waiting for interactive approval forwarded over QUIC StreamAgentTurn")
	doneTask, err := hubA.WaitTask(ctx, task.ID)
	tbFailIf(t, err != nil, "WaitTask failed: %v", err)
	tbFailIf(t, doneTask.Status != state.TaskStatusCompleted || doneTask.Output != "mesh-chunk-1 mesh-chunk-2", "unexpected task completion: status=%s output=%q err=%q", doneTask.Status, doneTask.Output, doneTask.Error)
	gotWS, _ := seenRemoteWS.Load().(string)
	tbFailIf(t, gotWS == "" || gotWS == realWSB || !strings.Contains(filepath.Base(gotWS), "pebble-mesh-turn-"), "expected empty-param remote mesh task to run in isolated scratch dir (not default workspace %q), got %q", realWSB, gotWS)
	tbFailIf(t, !seenNoPool.Load() || !seenSkipWrites.Load(), "expected remote mesh task isolation flags NoPool=%v SkipWorkspaceWrites=%v", seenNoPool.Load(), seenSkipWrites.Load())
	tbLazyF(t, len(hubA.Nodes().List()) != 0, "expected 0 legacy WS nodes after pure-QUIC task, got %d", func() []any { return []any{len(hubA.Nodes().List())} })
	hangTask, err := hubA.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "mesh cancel", Prompt: "hang forever", DeviceID: "hub-b", Harness: "claude"})
	tbFailIf(t, err != nil, "SpawnTask hang failed: %v", err)
	select {
	case <-hangStarted:
	case <-time.After(6 * time.Second):
		t.Fatal("remote hang task did not start over StreamAgentTurn")
	}
	tbMustf(t, tbDrop1(hubA.CancelTask(hangTask.ID)), "CancelTask failed: %v")
	select {
	case <-hangCanceled:
	case <-time.After(6 * time.Second):
		t.Fatal("remote hang task was not canceled over StreamAgentTurn")
	}
	_, _ = hubA.WaitTask(ctx, hangTask.ID)
	hubB.RevokeMeshPeer(hubA.MeshNode().PeerID())
	if revokedTask, err := hubA.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "revoked task", Prompt: "should fail closed", DeviceID: "hub-b", Harness: "claude"}); err == nil {
		finishedRevoked, _ := hubA.WaitTask(ctx, revokedTask.ID)
		tbFailIf(t, finishedRevoked.Status == state.TaskStatusCompleted, "expected revoked peer task not to complete, got %+v", finishedRevoked)
	}
}
func TestHubMeshRemoteShellE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	enabled, wsB := true, t.TempDir()
	realWSB, err := filepath.EvalSymlinks(wsB)
	tbIf(err != nil, func() { realWSB = wsB })
	tbMust(t, os.WriteFile(filepath.Join(realWSB, "marker.txt"), []byte("hello-from-ssh"), 0o644))
	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Node = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, &config.NodeConfig{ID: "hub-b", Name: "Hub B", Permissions: []string{"files", "exec", "agent"}, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-b", Name: "Workspace B", Path: realWSB}}, RestrictWorkspaces: true}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Node = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
	})
	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	res, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{Command: "cat marker.txt && printf '|%s' \"$PWD\"", Cwd: "ws-b"})
	tbFailIf(t, err != nil, "RunRemoteShell over QUIC StreamSSH failed: %v", err)
	tbFailIf(t, !res.OK || res.ExitCode != 0 || res.Output != "hello-from-ssh|"+realWSB, "unexpected RunRemoteShell result: %+v", res)
	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{Command: "pwd", Cwd: "/etc"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied for unauthorized workspace, got %v", err)
	}
	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{"files"}
	hubB.lanesMu.Unlock()
	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{Command: "pwd", Cwd: "ws-b"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied when PermExec disabled on hubB, got %v", err)
	}
	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{"files", "exec"}
	hubB.lanesMu.Unlock()
	hubB.RevokeMeshPeer(hubA.MeshNode().PeerID())
	if _, err := hubA.RunRemoteShell(ctx, "hub-b", execplane.ShellRequest{Command: "pwd", Cwd: "ws-b"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected ErrMeshPolicyDenied after revocation, got %v", err)
	}
}
func TestHubMeshSplitGitSyncE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	enabled, repoB := true, t.TempDir()
	realRepoB, err := filepath.EvalSymlinks(repoB)
	tbIf(err != nil, func() { realRepoB = repoB })
	runGitForE2E(t, realRepoB, "init", "--initial-branch=main")
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "app.txt"), []byte("committed-v1\n"), 0o644))
	runGitForE2E(t, realRepoB, "add", "app.txt")
	runGitForE2E(t, realRepoB, "commit", "-m", "initial")
	headBefore := runGitForE2E(t, realRepoB, "rev-parse", "HEAD")
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "app.txt"), []byte("dirty-from-hands\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "untracked.txt"), []byte("untracked-from-hands\n"), 0o644))
	statusBefore := runGitForE2E(t, realRepoB, "status", "--porcelain")
	dummyB := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "noop"}, nil
		},
	}
	hubB, _ := newTaskTestHub(t, dummyB, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Node = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, &config.NodeConfig{ID: "hub-b", Name: "Hands MacBook", Permissions: []string{"files", "exec"}, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-split", Name: "Split Repo", ProjectID: "proj-split", Path: realRepoB}}}
	})
	var seenWorkspace, seenApp, seenUntracked atomic.Value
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
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "split-brain-s1", Text: "inspected-snapshot"}, nil
		},
	}
	hubA, _ := newTaskTestHub(t, brainHarness, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Brain Studio", PriorityTier: config.PeerPriorityPrimary}
		cfg.Bots = []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(cfg.ProjectRoot, "workspaces", "ops"), Harness: "claude"}}
		cfg.Projects = []project.ProjectConfig{{ID: "proj-split", Name: "Split Project"}}
	})
	hubA.SetLocalHarnessProber(func(_ context.Context) []execplane.HarnessCap {
		return []execplane.HarnessCap{{Kind: "claude", Label: "Claude", Installed: true, AuthStatus: "ready"}}
	})
	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("hub-b", execplane.PeerCapability{PeerID: "hub-b", Name: "Hands MacBook", Online: true, HasAgent: false, HasShell: true, Workspaces: []execplane.WorkspaceCap{{ID: "ws-split", Name: "Split Repo", ProjectID: "proj-split", Path: realRepoB, IsGit: true, SyncEnabled: true}}})
	task := tbVal(hubA.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "split git snapshot", Prompt: "review dirty changes", DeviceID: "hub-b", ProjectID: "proj-split", WorkspaceID: "ws-split"}))(t, "SpawnTask ModeSplitGitSync failed: %v")
	doneTask := tbVal(hubA.WaitTask(ctx, task.ID))(t, "WaitTask failed: %v")
	tbFailIf(t, doneTask.Status != state.TaskStatusCompleted || doneTask.Output != "inspected-snapshot", "unexpected task status=%s output=%q err=%q", doneTask.Status, doneTask.Output, doneTask.Error)
	if dec, ok := hubA.GetTaskPlacement(task.ID); !ok || dec.Mode != execplane.ModeSplitGitSync || !dec.BrainIsLocal || dec.HandsPeerID != "hub-b" {
		t.Fatalf("expected ModeSplitGitSync local brain -> hub-b hands, got ok=%v dec=%+v", ok, dec)
	}
	tbFailNowIf(t, strings.TrimSpace(doneTask.BaseRef) == "", "expected split snapshot commit SHA recorded in task.BaseRef")
	gotWS, _ := seenWorkspace.Load().(string)
	tbFailIf(t, gotWS == "" || gotWS == realRepoB, "expected isolated local snapshot workdir != %q, got %q", realRepoB, gotWS)
	gotApp, _ := seenApp.Load().(string)
	tbFailIf(t, gotApp != "dirty-from-hands\n", "expected dirty app.txt in split snapshot, got %q", gotApp)
	gotUntracked, _ := seenUntracked.Load().(string)
	tbFailIf(t, gotUntracked != "untracked-from-hands\n", "expected untracked.txt in split snapshot, got %q", gotUntracked)
	if headAfter := runGitForE2E(t, realRepoB, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("hands HEAD mutated: before=%s after=%s", headBefore, headAfter)
	}
	if statusAfter := runGitForE2E(t, realRepoB, "status", "--porcelain"); statusAfter != statusBefore {
		t.Fatalf("hands working tree status mutated: before=%q after=%q", statusBefore, statusAfter)
	}
}
