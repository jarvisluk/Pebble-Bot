package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/durable"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func runGitForE2E(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.ext.allow=never"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_NAME=Pebble E2E", "GIT_AUTHOR_EMAIL=e2e@pebble.local", "GIT_COMMITTER_NAME=Pebble E2E", "GIT_COMMITTER_EMAIL=e2e@pebble.local")
	out, err := cmd.CombinedOutput()
	tbFailIf(t, err != nil, "git %v in %s failed: %v\n%s", args, dir, err, string(out))
	return strings.TrimSpace(string(out))
}
func TestPeerMeshE2E_EventSyncBlobsAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	idA, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idRevoked, err := mesh.GenerateIdentity()
	tbMust(t, err)
	manifest := mesh.NewClusterManifest()
	manifest.Revoke(idRevoked.PeerID)
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", Manifest: manifest})
	tbMust(t, err)
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0", Manifest: manifest})
	tbMust(t, err)
	defer nodeB.Close()
	nodeRevoked, err := mesh.NewNode(mesh.NodeConfig{Identity: idRevoked, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer nodeRevoked.Close()
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())
	nodeRevoked.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	tmp := t.TempDir()
	logA, err := eventlog.Open(filepath.Join(tmp, "peer-a.db"), idA.PrivateKey)
	tbMust(t, err)
	defer logA.Close()
	logB, err := eventlog.Open(filepath.Join(tmp, "peer-b.db"), idB.PrivateKey)
	tbMust(t, err)
	defer logB.Close()
	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	tbMust(t, err)
	defer syncA.Close()
	syncB, err := eventlog.NewMeshSync(nodeB, logB)
	tbMust(t, err)
	defer syncB.Close()
	for i := 0; i < 10; i++ {
		tbMust(t, tbDrop1(logA.AppendLocal(ctx, "session:main", "msg.created", []byte("desktop-a-msg-"+string(rune('0'+i))))))
		tbMust(t, tbDrop1(logB.AppendLocal(ctx, "session:main", "msg.created", []byte("server-b-msg-"+string(rune('0'+i))))))
	}
	stats, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	tbFailIf(t, err != nil, "SyncEventLog over QUIC failed: %v", err)
	tbFailIf(t, stats.Sent != 10 || stats.Received != 10, "unexpected Negentropy stats: %+v (want Sent=10, Received=10)", stats)
	evA, err := logA.QueryStream(ctx, "session:main", eventlog.HLC{}, 0)
	tbMust(t, err)
	evB, err := logB.QueryStream(ctx, "session:main", eventlog.HLC{}, 0)
	tbMust(t, err)
	tbFailIf(t, len(evA) != 20 || len(evB) != 20, "expected 20 converged events on both peers, got A=%d B=%d", len(evA), len(evB))
	for i := range evA {
		tbLazyF(t, evA[i].ID != evB[i].ID, "divergent HLC event order at index %d: A=%x B=%x", func() []any { return []any{i, evA[i].ID[:4], evB[i].ID[:4]} })
	}
	blobData := bytes.Repeat([]byte("pebble-e2e-cas-payload-"), 256)
	refB, err := logB.PutBlob(ctx, "text/plain", bytes.NewReader(blobData))
	tbMust(t, err)
	refA, err := syncA.FetchBlob(ctx, nodeB.PeerID(), refB.Hash)
	tbFailIf(t, err != nil, "FetchBlob over QUIC failed: %v", err)
	tbFailIf(t, refA.Hash != refB.Hash || refA.Size != int64(len(blobData)), "unexpected blob ref: %+v", refA)
	rc, _, err := logA.GetBlob(ctx, refA.Hash)
	tbMust(t, err)
	gotBlob, err := io.ReadAll(rc)
	_ = rc.Close()
	tbFailIf(t, err != nil || !bytes.Equal(gotBlob, blobData), "fetched CAS blob bytes mismatch (len=%d err=%v)", len(gotBlob), err)
	revLog, err := eventlog.Open(filepath.Join(tmp, "revoked.db"), idRevoked.PrivateKey)
	tbMust(t, err)
	defer revLog.Close()
	syncRev, err := eventlog.NewMeshSync(nodeRevoked, revLog)
	tbMust(t, err)
	defer syncRev.Close()
	revCtx, revCancel := context.WithTimeout(ctx, 3*time.Second)
	defer revCancel()
	tbFailNowIf(t, tbDrop1(syncRev.SyncEventLog(revCtx, nodeB.PeerID())) == nil, "expected revoked peer to be rejected by Peer B mTLS handshake")
	if _, err := nodeB.OpenStream(revCtx, idRevoked.PeerID, mesh.StreamEventSync); !errors.Is(err, mesh.ErrPeerRevoked) {
		t.Fatalf("expected ErrPeerRevoked dialing revoked peer from Peer B, got %v", err)
	}
}
func TestPeerMeshE2E_ZeroProxyPlacementSplitShellAndSplitGitSync(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	tmp := t.TempDir()
	brainLocalDir, targetWSRoot, outsideSecretPath := filepath.Join(tmp, "peer-a-brain-local"), filepath.Join(tmp, "peer-b-server-ws"), filepath.Join(tmp, "peer-b-outside-secret.txt")
	tbMust(t, os.MkdirAll(brainLocalDir, 0o755))
	tbMust(t, os.MkdirAll(targetWSRoot, 0o755))
	tbMust(t, os.WriteFile(outsideSecretPath, []byte("TOP-SECRET-OUTSIDE-ROOT"), 0o600))
	runGitForE2E(t, targetWSRoot, "init", "--quiet")
	tbMust(t, os.WriteFile(filepath.Join(targetWSRoot, "app.go"), []byte("package app\n// v1\n"), 0o644))
	runGitForE2E(t, targetWSRoot, "add", "app.go")
	runGitForE2E(t, targetWSRoot, "commit", "-m", "initial")
	headBefore, indexPath := runGitForE2E(t, targetWSRoot, "rev-parse", "HEAD"), filepath.Join(targetWSRoot, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	tbMust(t, err)
	brainCloneRepo := filepath.Join(tmp, "peer-a-brain-repo")
	runGitForE2E(t, tmp, "clone", "--quiet", targetWSRoot, brainCloneRepo)
	tbMust(t, os.WriteFile(filepath.Join(targetWSRoot, "app.go"), []byte("package app\n// v2-dirty-on-target\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(targetWSRoot, "wip_notes.txt"), []byte("untracked-wip-on-peer-b\n"), 0o644))
	idA, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer nodeB.Close()
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())
	sshSrvB, err := mesh.NewSSHServer(idB, func(peer mesh.PeerID, req mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if peer != idA.PeerID {
			return mesh.SSHPolicy{}, errors.New("unknown peer")
		}
		return mesh.SSHPolicy{AllowedRoot: targetWSRoot, WorkDir: targetWSRoot, AllowExec: true, AllowShell: true, AllowSFTP: true}, nil
	})
	tbMust(t, err)
	defer sshSrvB.Close()
	sshSrvB.AttachToNode(nodeB)
	logA, err := eventlog.Open(filepath.Join(tmp, "a-mesh.db"), idA.PrivateKey)
	tbMust(t, err)
	defer logA.Close()
	logB, err := eventlog.Open(filepath.Join(tmp, "b-mesh.db"), idB.PrivateKey)
	tbMust(t, err)
	defer logB.Close()
	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	tbMust(t, err)
	defer syncA.Close()
	syncB, err := eventlog.NewMeshSync(
		nodeB, logB,
		eventlog.WithGitPackAuthorizer(func(peer mesh.PeerID, req eventlog.GitPackAuthReq) (eventlog.GitPackPolicy, error) {
			if peer != idA.PeerID || req.Workspace != "target-app" {
				return eventlog.GitPackPolicy{}, errors.New("unauthorized workspace")
			}
			return eventlog.GitPackPolicy{AllowedRoot: targetWSRoot}, nil
		}),
	)
	tbMust(t, err)
	defer syncB.Close()
	peers, router := []execplane.PeerCapability{{PeerID: idA.PeerID.String(), Name: "Primary Desktop", IsLocal: true, Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: execplane.DefaultWeightPrimary, HasAgent: true, HasShell: true, Harnesses: []execplane.HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}}, Workspaces: []execplane.WorkspaceCap{{ID: "brain-app", ProjectID: "proj-app", Path: brainCloneRepo, IsGit: true, SyncEnabled: true}}}, {PeerID: idB.PeerID.String(), Name: "Target Server", IsLocal: false, Online: true, PriorityTier: execplane.PriorityOnDemand, PriorityWeight: execplane.DefaultWeightOnDemand, HasAgent: false, HasShell: true, Harnesses: nil, Workspaces: []execplane.WorkspaceCap{{ID: "target-app", ProjectID: "proj-app", Path: targetWSRoot, IsGit: true, SyncEnabled: true}}}}, execplane.NewRouter()
	shellDec, err := router.DecidePlacement(peers, execplane.PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: idB.PeerID.String(), TargetWorkspaceID: "target-app", TaskKind: execplane.TaskKindCoding, RequireTargetEnv: true})
	tbFailIf(t, err != nil, "DecidePlacement split_remote_shell failed: %v", err)
	tbFailIf(t, shellDec.Mode != execplane.ModeSplitRemoteShell || shellDec.BrainPeerID != idA.PeerID.String() || shellDec.HandsPeerID != idB.PeerID.String(), "unexpected split_remote_shell decision: %+v", shellDec)
	sshClient, err := mesh.DialSSH(ctx, nodeA, nodeB.PeerID(), mesh.SSHDialOptions{Workspace: "target-app", Timeout: 5 * time.Second})
	tbFailIf(t, err != nil, "DialSSH Peer A -> Peer B failed: %v", err)
	defer sshClient.Close()
	execRes, err := sshClient.RunCommand(ctx, "pwd && printf 'written-on-hands' > hands_marker.txt")
	tbFailIf(t, err != nil || execRes.ExitCode != 0, "SSH RunCommand failed: res=%+v err=%v", execRes, err)
	if realTargetWS, _ := filepath.EvalSymlinks(targetWSRoot); !strings.Contains(strings.TrimSpace(string(execRes.Stdout)), realTargetWS) {
		t.Fatalf("expected SSH cwd pinned to %q, got %q", realTargetWS, string(execRes.Stdout))
	}
	if got, err := os.ReadFile(filepath.Join(targetWSRoot, "hands_marker.txt")); err != nil || string(got) != "written-on-hands" {
		t.Fatalf("expected hands_marker.txt on Peer B, got %q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(brainLocalDir, "hands_marker.txt")); !os.IsNotExist(err) {
		t.Fatalf("Brain local disk must remain untouched, stat err=%v", err)
	}
	sftpClient, err := sshClient.OpenSFTP()
	tbFailIf(t, err != nil, "OpenSFTP failed: %v", err)
	defer sftpClient.Close()
	f, err := sftpClient.Open("/hands_marker.txt")
	tbFailIf(t, err != nil, "SFTP open /hands_marker.txt failed: %v", err)
	sftpData, err := io.ReadAll(f)
	_ = f.Close()
	tbFailIf(t, err != nil || string(sftpData) != "written-on-hands", "unexpected SFTP read: %q err=%v", string(sftpData), err)
	tbFailNowIf(t, tbDrop1(sftpClient.Open("/../peer-b-outside-secret.txt")) == nil, "expected SFTP workspace escape to ../peer-b-outside-secret.txt to be blocked")
	gitDec, err := router.DecidePlacement(peers, execplane.PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: idB.PeerID.String(), TargetWorkspaceID: "target-app", ProjectID: "proj-app", ProjectGitSynced: true, TaskKind: execplane.TaskKindCoding, RequireTargetEnv: false})
	tbFailIf(t, err != nil, "DecidePlacement split_git_sync failed: %v", err)
	tbFailIf(t, gitDec.Mode != execplane.ModeSplitGitSync || gitDec.BrainPeerID != idA.PeerID.String() || gitDec.HandsPeerID != idB.PeerID.String(), "unexpected split_git_sync decision: %+v", gitDec)
	brainWorktree := filepath.Join(tmp, "peer-a-brain-worktree")
	snap, err := syncA.FetchGitSnapshotToWorktree(ctx, nodeB.PeerID(), eventlog.GitPackAuthReq{Workspace: "target-app", BaseCommit: headBefore, Message: "split_git_sync e2e snapshot"}, brainCloneRepo, brainWorktree)
	tbFailIf(t, err != nil, "FetchGitSnapshotToWorktree over QUIC failed: %v", err)
	tbFailIf(t, snap.CommitSHA == "" || snap.ParentSHA != headBefore, "unexpected snapshot metadata: %+v", snap)
	for name, want := range map[string]string{"app.go": "package app\n// v2-dirty-on-target\n", "wip_notes.txt": "untracked-wip-on-peer-b\n", "hands_marker.txt": "written-on-hands"} {
		got, rerr := os.ReadFile(filepath.Join(brainWorktree, name))
		tbFailIf(t, rerr != nil || string(got) != want, "restored worktree file %s mismatch: got=%q want=%q err=%v", name, string(got), want, rerr)
	}
	headAfter := runGitForE2E(t, targetWSRoot, "rev-parse", "HEAD")
	tbFailIf(t, headAfter != headBefore, "Peer B HEAD mutated: before=%s after=%s", headBefore, headAfter)
	indexAfter, err := os.ReadFile(indexPath)
	tbFailNowIf(t, err != nil || !bytes.Equal(indexBefore, indexAfter), "Peer B .git/index was mutated during anonymous StreamGitPack snapshot")
	_, err = router.DecidePlacement(peers, execplane.PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: idB.PeerID.String(), TaskKind: execplane.TaskKindCoding})
	var pErr *execplane.PlacementError
	tbLazyF(t, !errors.As(err, &pErr) || pErr.Code != execplane.ErrCodeNoEligibleBrainPeer, "expected PlacementError(%s), got %v", func() []any { return []any{execplane.ErrCodeNoEligibleBrainPeer, err} })
}
func TestPeerMeshE2E_DurableCrashResumeAndPrimaryFailoverOverQUIC(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	idA, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer nodeB.Close()
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())
	tmp := t.TempDir()
	logA, err := eventlog.Open(filepath.Join(tmp, "durable-a.db"), idA.PrivateKey)
	tbMust(t, err)
	defer logA.Close()
	logB, err := eventlog.Open(filepath.Join(tmp, "durable-b.db"), idB.PrivateKey)
	tbMust(t, err)
	defer logB.Close()
	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	tbMust(t, err)
	defer syncA.Close()
	syncB, err := eventlog.NewMeshSync(nodeB, logB)
	tbMust(t, err)
	defer syncB.Close()
	sqliteA, err := durable.OpenSQLiteStepStore(filepath.Join(tmp, "durable-primary-a.db"))
	tbMust(t, err)
	defer sqliteA.Close()
	mirroredA, err := durable.NewMirroredEventLogStepStore(sqliteA, logA, durable.DefaultEventLogStreamPrefix)
	tbMust(t, err)
	replicatedViewA, err := durable.NewEventLogBackedStepStore(logA)
	tbMust(t, err)
	storeB, err := durable.NewEventLogBackedStepStore(logB)
	tbMust(t, err)
	engA, engB := durable.NewEngine(mirroredA, durable.EngineOptions{OwnerPeer: idA.PeerID.String(), LeaseTTL: 5 * time.Second, HeartbeatInterval: time.Second}), durable.NewEngine(storeB, durable.EngineOptions{OwnerPeer: idB.PeerID.String(), LeaseTTL: 5 * time.Second, HeartbeatInterval: time.Second})
	const taskID = "durable-failover-task-1"
	tbMust(t, tbDrop1(engA.CreateTask(ctx, taskID, map[string]string{"goal": "multi-step-release"})))
	tbMust(t, tbDrop1(engA.PlaceTask(ctx, taskID, durable.PlacementMeta{Mode: string(execplane.ModeLocalSamePeer), BrainPeerID: idA.PeerID.String(), HandsPeerID: idA.PeerID.String(), Harness: "claude"})))
	var step1ExecCount, step2ExecCount atomic.Int32
	var staleLeaseA durable.Lease
	runCtxA, cancelCrashA := context.WithCancel(ctx)
	_, err = engA.RunTask(runCtxA, taskID, func(tctx context.Context, tc *durable.TaskContext) (any, error) {
		staleLeaseA = tc.Lease()
		if _, err := tc.RunStep(tctx, 1, "side_effect_step1", func(context.Context) (any, error) {
			step1ExecCount.Add(1)
			return map[string]string{"tx": "applied-once"}, nil
		}); err != nil {
			return nil, err
		}
		cancelCrashA()
		return nil, context.Canceled
	})
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled simulating Peer A crash, got %v", err)
	tbLazyF(t, step1ExecCount.Load() != 1, "expected Step 1 count == 1 before failover, got %d", func() []any { return []any{step1ExecCount.Load()} })
	stats1, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	tbFailIf(t, err != nil, "SyncEventLog Peer A -> Peer B failed: %v", err)
	tbFailIf(t, stats1.Sent == 0, "expected mirrored durable events sent to Peer B, got %+v", stats1)
	var resumedEpoch uint64
	snapB, err := engB.ResumeTask(ctx, taskID, func(tctx context.Context, tc *durable.TaskContext) (any, error) {
		resumedEpoch = tc.Lease().Epoch
		res1, err := tc.RunStep(tctx, 1, "side_effect_step1", func(context.Context) (any, error) {
			step1ExecCount.Add(1)
			return map[string]string{"tx": "must-not-execute-twice"}, nil
		})
		if err != nil {
			return nil, err
		}
		tbErrIf(t, !res1.Replayed, "expected Step 1 to replay from durable eventlog cache")
		if _, err := tc.RunStep(tctx, 2, "finalize_step2", func(context.Context) (any, error) {
			step2ExecCount.Add(1)
			return map[string]string{"done": "peer-b"}, nil
		}); err != nil {
			return nil, err
		}
		return map[string]string{"status": "completed-on-peer-b"}, nil
	},
		durable.WithForceTakeover(),
	)
	tbFailIf(t, err != nil, "engB.ResumeTask failed: %v", err)
	tbFailIf(t, snapB.State != durable.StateCompleted, "expected StateCompleted after Peer B failover resume, got %s", snapB.State)
	tbFailIf(t, resumedEpoch <= staleLeaseA.Epoch, "expected bumped LeaseEpoch > %d on Peer B, got %d", staleLeaseA.Epoch, resumedEpoch)
	tbLazyF(t, step1ExecCount.Load() != 1, "Step 1 side effect must execute strictly once, got %d", func() []any { return []any{step1ExecCount.Load()} })
	tbLazyF(t, step2ExecCount.Load() != 1, "Step 2 must execute once, got %d", func() []any { return []any{step2ExecCount.Load()} })
	tbMustf(t, tbDrop1(syncB.SyncEventLog(ctx, nodeA.PeerID())), "SyncEventLog Peer B -> Peer A failed: %v")
	if _, err := replicatedViewA.RenewLease(ctx, staleLeaseA, time.Second); !errors.Is(err, durable.ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing stale Peer A lease, got %v", err)
	}
	engAReplicated := durable.NewEngine(replicatedViewA, durable.EngineOptions{OwnerPeer: idA.PeerID.String()})
	if _, err := engAReplicated.RunStep(durable.WithLease(ctx, staleLeaseA), taskID, 3, "late_write", func(context.Context) (any, error) { return "stale", nil }); !errors.Is(err, durable.ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease for stale Peer A step write, got %v", err)
	}
	hubHarness := &taskTestHarness{
		kind: "claude", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, SupportsNativeSandbox: true},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "hub-durable-s1", Text: "hub-durable-ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, hubHarness, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-peer-a", Name: "Hub Peer A", PriorityTier: config.PeerPriorityPrimary}, config.PermissionModeAuto
	})
	h.AttachEventLog(logA)
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "verify durable hub lifecycle", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "Hub.SpawnTask failed: %v", err)
	doneTk, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "unexpected Hub task completion: %+v err=%v", doneTk, err)
	hubSnap := tbVal(h.GetDurableTaskSnapshot(ctx, tk.ID))(t, "Hub.GetDurableTaskSnapshot failed: %v")
	tbFailIf(t, hubSnap.State != durable.StateCompleted || hubSnap.LeaseEpoch < 1 || hubSnap.Placement == nil || len(hubSnap.CompletedSteps) != 1, "unexpected Hub durable snapshot: %+v", hubSnap)
	tbMustf(t, tbDrop1(syncA.SyncEventLog(ctx, nodeB.PeerID())), "SyncEventLog Hub -> Peer B failed: %v")
	peerBSnap := tbVal(engB.Inspect(ctx, tk.ID))(t, "Peer B Inspect Hub durable task failed: %v")
	tbFailIf(t, peerBSnap.State != durable.StateCompleted || peerBSnap.Placement == nil || peerBSnap.Placement.Harness != "claude", "unexpected Peer B replicated Hub snapshot: %+v", peerBSnap)
}
func TestPeerMeshE2E_WorkspaceSandboxThreadingAndValidation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var mu sync.Mutex
	var localSeenOpts, remoteSeenOpts []harness.RunOptions
	localClaude := &taskTestHarness{
		kind: "claude", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, SupportsNativeSandbox: true},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "local-sb-s1", Text: "local-sandbox-ok"}, nil
		},
	}
	localPi := &taskTestHarness{
		kind: "pi", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto}, SupportsNativeSandbox: false},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "pi-s1", Text: "pi-ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localClaude, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode, cfg.Bots[0].WorkspaceSandbox = &config.NodeConfig{ID: "local-sb-host", Name: "Local SB", PriorityTier: config.PeerPriorityStandard}, config.PermissionModeAuto, false
	})
	h.registry.Register(localPi)
	h.SetLocalBatteryHook(func() bool { return false })
	trueVal, piKind := true, "pi"
	tbFailNowIf(t, tbDrop1(h.ValidateBotUpdate(ctx, "ops", BotUpdate{Harness: &piKind, WorkspaceSandbox: &trueVal}, false)) == nil, "expected ValidateBotUpdate to reject explicit WorkspaceSandbox: true on unsupported harness pi")
	preview, err := h.ValidateBotUpdate(ctx, "ops", BotUpdate{WorkspaceSandbox: &trueVal}, false)
	tbFailIf(t, err != nil, "ValidateBotUpdate(WorkspaceSandbox: true) on claude failed: %v", err)
	tbFailIf(t, !preview.WorkspaceSandbox, "expected preview.WorkspaceSandbox == true, got %+v", preview)
	st, err := h.UpdateBot("ops", BotUpdate{WorkspaceSandbox: &trueVal})
	tbFailIf(t, err != nil, "UpdateBot(WorkspaceSandbox: true) failed: %v", err)
	tbFailIf(t, !st.WorkspaceSandbox, "expected BotStatus.WorkspaceSandbox == true, got %+v", st)
	switchPreview, err := h.ValidateBotUpdate(ctx, "ops", BotUpdate{Harness: &piKind}, false)
	tbFailIf(t, err != nil, "ValidateBotUpdate harness switch to pi failed: %v", err)
	tbFailIf(t, switchPreview.WorkspaceSandbox, "expected switchPreview.WorkspaceSandbox == false when switching to unsupported harness, got %+v", switchPreview)
	localTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "run local sandboxed turn", DeviceID: "local", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "local SpawnTask failed: %v", err)
	doneLocal, err := h.WaitTask(ctx, localTk.ID)
	tbFailIf(t, err != nil || doneLocal.Status != state.TaskStatusCompleted, "unexpected local task completion: %+v err=%v", doneLocal, err)
	mu.Lock()
	if len(localSeenOpts) != 1 || !localSeenOpts[0].WorkspaceSandbox {
		mu.Unlock()
		t.Fatalf("expected local harness.RunOptions.WorkspaceSandbox == true, got %+v", localSeenOpts)
	}
	mu.Unlock()
	srv, remoteReg := startTestNodeWSServer(t, h, nil), harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "claude", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, SupportsNativeSandbox: true},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			remoteSeenOpts = append(remoteSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote-sb-s1", Text: "remote-sandbox-ok"}, nil
		},
	})
	remoteAgent := node.NewAgent(node.AgentOptions{NodeID: "remote-sb-desktop", Name: "Remote SB Desktop", PriorityTier: protocol.PeerPriorityPrimary, OnBatteryFunc: func() bool { return false }, BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles}, HarnessRegistry: remoteReg, Enabled: true})
	defer remoteAgent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-sb-desktop")
		return ok && info.Connected
	}, "remote-sb-desktop connected")
	time.Sleep(20 * time.Millisecond)
	remoteTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "run remote sandboxed turn", DeviceID: "remote-sb-desktop", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "remote SpawnTask failed: %v", err)
	doneRemote, err := h.WaitTask(ctx, remoteTk.ID)
	tbFailIf(t, err != nil || doneRemote.Status != state.TaskStatusCompleted, "unexpected remote task completion: %+v err=%v", doneRemote, err)
	mu.Lock()
	if len(remoteSeenOpts) != 1 || !remoteSeenOpts[0].WorkspaceSandbox {
		mu.Unlock()
		t.Fatalf("expected remote harness.RunOptions.WorkspaceSandbox == true, got %+v", remoteSeenOpts)
	}
	mu.Unlock()
}
func TestPeerMeshE2E_DurableProjectIDAndFollowUpCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj-alpha-repo")
	tbMust(t, os.MkdirAll(projDir, 0o755))
	runGitForE2E(t, projDir, "init", "--quiet")
	tbMust(t, os.WriteFile(filepath.Join(projDir, "README.md"), []byte("alpha\n"), 0o644))
	runGitForE2E(t, projDir, "add", "README.md")
	runGitForE2E(t, projDir, "commit", "-m", "init")
	followUpStarted := make(chan struct{})
	var followUpStartedOnce sync.Once
	var turnNum atomic.Int32
	th := &taskTestHarness{
		kind: "claude", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto}, SupportsNativeSandbox: true},
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if n := turnNum.Add(1); n == 1 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-1", Text: "turn-1-complete"}, nil
			}
			followUpStartedOnce.Do(func() { close(followUpStarted) })
			<-tctx.Done()
			return nil, tctx.Err()
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Projects, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "local-proj-host", Name: "Local Proj Host", PriorityTier: config.PeerPriorityPrimary, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-alpha", Name: "WS Alpha", Path: projDir, ProjectID: "proj-alpha", IsGit: true}}}, []project.ProjectConfig{{ID: "proj-alpha", Name: "Alpha Project", DefaultBranch: "main"}}, config.PermissionModeAuto
	})
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "turn 1 in proj-alpha", ProjectID: "proj-alpha", WorkspaceID: "ws-alpha", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask failed: %v", err)
	done1, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done1.Status != state.TaskStatusCompleted, "unexpected turn 1 completion: %+v err=%v", done1, err)
	steps, err := h.DurableStepLog().LoadSteps(ctx, tk.ID)
	tbFailIf(t, err != nil || len(steps) == 0, "LoadSteps failed: len=%d err=%v", len(steps), err)
	var gotInput durableTaskInput
	tbMustf(t, json.Unmarshal(steps[0].Payload, &gotInput), "unmarshal durableTaskInput: %v")
	tbFailIf(t, gotInput.ProjectID != "proj-alpha", "expected durableTaskInput.ProjectID == %q, got %q (workspace=%q)", "proj-alpha", gotInput.ProjectID, gotInput.WorkspaceID)
	tbFailIf(t, gotInput.WorkspaceID != "ws-alpha", "expected durableTaskInput.WorkspaceID == %q, got %q", "ws-alpha", gotInput.WorkspaceID)
	fuTask, err := h.SendToTask(ctx, tk.ID, "turn 2 follow-up that will be cancelled")
	tbFailIf(t, err != nil, "SendToTask failed: %v", err)
	select {
	case <-followUpStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for follow-up turn to start")
	}
	lease, hasLease := h.DurableTaskLease(tk.ID)
	tbFailNowIf(t, !hasLease, "expected active durable lease during running follow-up turn")
	expectedFollowUpStream := fmt.Sprintf("%s:followup:%d", tk.ID, fuTask.DispatchSeq)
	tbFailIf(t, lease.TaskID != expectedFollowUpStream, "expected follow-up lease TaskID %q, got %q", expectedFollowUpStream, lease.TaskID)
	tbMustf(t, tbDrop1(h.CancelTask(tk.ID)), "CancelTask on follow-up failed: %v")
	cancelledTask, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || cancelledTask.Status != state.TaskStatusCancelled, "expected cancelled follow-up task, got %+v err=%v", cancelledTask, err)
	fuSnap, err := h.GetDurableTaskSnapshot(ctx, expectedFollowUpStream)
	tbFailIf(t, err != nil, "GetDurableTaskSnapshot(%q) failed: %v", expectedFollowUpStream, err)
	tbFailIf(t, fuSnap.State != durable.StateCancelled, "expected follow-up durable stream %q state == %s, got %s", expectedFollowUpStream, durable.StateCancelled, fuSnap.State)
	tbFailIf(t, fuSnap.LeaseEpoch <= lease.Epoch, "expected cancel to bump follow-up LeaseEpoch > %d, got %d", lease.Epoch, fuSnap.LeaseEpoch)
	parentSnap, err := h.GetDurableTaskSnapshot(ctx, tk.ID)
	tbFailIf(t, err != nil || parentSnap.State != durable.StateCompleted, "expected completed parent durable snapshot intact, got %+v err=%v", parentSnap, err)
}
