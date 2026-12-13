package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/durable"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/mesh"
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
	full := append([]string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "protocol.ext.allow=never",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Pebble E2E",
		"GIT_AUTHOR_EMAIL=e2e@pebble.local",
		"GIT_COMMITTER_NAME=Pebble E2E",
		"GIT_COMMITTER_EMAIL=e2e@pebble.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestPeerMeshE2E_EventSyncBlobsAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idRevoked, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	manifest := mesh.NewClusterManifest()
	manifest.Revoke(idRevoked.PeerID)

	nodeA, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   idA,
		ListenAddr: "127.0.0.1:0",
		Manifest:   manifest,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeA.Close()

	nodeB, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Manifest:   manifest,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeB.Close()

	nodeRevoked, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   idRevoked,
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeRevoked.Close()

	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())
	nodeRevoked.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())

	tmp := t.TempDir()
	logA, err := eventlog.Open(filepath.Join(tmp, "peer-a.db"), idA.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logA.Close()

	logB, err := eventlog.Open(filepath.Join(tmp, "peer-b.db"), idB.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logB.Close()

	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	if err != nil {
		t.Fatal(err)
	}
	defer syncA.Close()

	syncB, err := eventlog.NewMeshSync(nodeB, logB)
	if err != nil {
		t.Fatal(err)
	}
	defer syncB.Close()

	// 1. Offline divergent writes on both peers.
	for i := 0; i < 10; i++ {
		if _, err := logA.AppendLocal(ctx, "session:main", "msg.created", []byte("desktop-a-msg-"+string(rune('0'+i)))); err != nil {
			t.Fatal(err)
		}
		if _, err := logB.AppendLocal(ctx, "session:main", "msg.created", []byte("server-b-msg-"+string(rune('0'+i)))); err != nil {
			t.Fatal(err)
		}
	}

	// 2. Real QUIC StreamEventSync Negentropy convergence.
	stats, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	if err != nil {
		t.Fatalf("SyncEventLog over QUIC failed: %v", err)
	}
	if stats.Sent != 10 || stats.Received != 10 {
		t.Fatalf("unexpected Negentropy stats: %+v (want Sent=10, Received=10)", stats)
	}

	evA, err := logA.QueryStream(ctx, "session:main", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	evB, err := logB.QueryStream(ctx, "session:main", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evA) != 20 || len(evB) != 20 {
		t.Fatalf("expected 20 converged events on both peers, got A=%d B=%d", len(evA), len(evB))
	}
	for i := range evA {
		if evA[i].ID != evB[i].ID {
			t.Fatalf("divergent HLC event order at index %d: A=%x B=%x", i, evA[i].ID[:4], evB[i].ID[:4])
		}
	}

	// 3. Real QUIC StreamBlobCAS fetch with BLAKE2b-256 verification.
	blobData := bytes.Repeat([]byte("pebble-e2e-cas-payload-"), 256)
	refB, err := logB.PutBlob(ctx, "text/plain", bytes.NewReader(blobData))
	if err != nil {
		t.Fatal(err)
	}
	refA, err := syncA.FetchBlob(ctx, nodeB.PeerID(), refB.Hash)
	if err != nil {
		t.Fatalf("FetchBlob over QUIC failed: %v", err)
	}
	if refA.Hash != refB.Hash || refA.Size != int64(len(blobData)) {
		t.Fatalf("unexpected blob ref: %+v", refA)
	}
	rc, _, err := logA.GetBlob(ctx, refA.Hash)
	if err != nil {
		t.Fatal(err)
	}
	gotBlob, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(gotBlob, blobData) {
		t.Fatalf("fetched CAS blob bytes mismatch (len=%d err=%v)", len(gotBlob), err)
	}

	// 4. Revoked peer rejection on mTLS handshake.
	revLog, err := eventlog.Open(filepath.Join(tmp, "revoked.db"), idRevoked.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer revLog.Close()
	syncRev, err := eventlog.NewMeshSync(nodeRevoked, revLog)
	if err != nil {
		t.Fatal(err)
	}
	defer syncRev.Close()

	revCtx, revCancel := context.WithTimeout(ctx, 3*time.Second)
	defer revCancel()
	if _, err := syncRev.SyncEventLog(revCtx, nodeB.PeerID()); err == nil {
		t.Fatal("expected revoked peer to be rejected by Peer B mTLS handshake")
	}
	if _, err := nodeB.OpenStream(revCtx, idRevoked.PeerID, mesh.StreamEventSync); !errors.Is(err, mesh.ErrPeerRevoked) {
		t.Fatalf("expected ErrPeerRevoked dialing revoked peer from Peer B, got %v", err)
	}
}

func TestPeerMeshE2E_ZeroProxyPlacementSplitShellAndSplitGitSync(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	tmp := t.TempDir()
	brainLocalDir := filepath.Join(tmp, "peer-a-brain-local")
	targetWSRoot := filepath.Join(tmp, "peer-b-server-ws")
	outsideSecretPath := filepath.Join(tmp, "peer-b-outside-secret.txt")
	if err := os.MkdirAll(brainLocalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetWSRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideSecretPath, []byte("TOP-SECRET-OUTSIDE-ROOT"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Initialize Git workspace on Peer B with a clean commit, then dirty + untracked edits.
	runGitForE2E(t, targetWSRoot, "init", "--quiet")
	if err := os.WriteFile(filepath.Join(targetWSRoot, "app.go"), []byte("package app\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForE2E(t, targetWSRoot, "add", "app.go")
	runGitForE2E(t, targetWSRoot, "commit", "-m", "initial")

	headBefore := runGitForE2E(t, targetWSRoot, "rev-parse", "HEAD")
	indexPath := filepath.Join(targetWSRoot, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	// Local clone on Peer A (Brain) so incremental worktree restore uses BaseCommit.
	brainCloneRepo := filepath.Join(tmp, "peer-a-brain-repo")
	runGitForE2E(t, tmp, "clone", "--quiet", targetWSRoot, brainCloneRepo)

	// Uncommitted + untracked files on Peer B (Hands target server).
	if err := os.WriteFile(filepath.Join(targetWSRoot, "app.go"), []byte("package app\n// v2-dirty-on-target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetWSRoot, "wip_notes.txt"), []byte("untracked-wip-on-peer-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Spin up Peer A (primary desktop with claude ready) and Peer B (on_demand server with NO claude).
	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeB.Close()

	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())

	// Mount StreamSSH on Peer B pinned strictly to targetWSRoot.
	sshSrvB, err := mesh.NewSSHServer(idB, func(peer mesh.PeerID, req mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if peer != idA.PeerID {
			return mesh.SSHPolicy{}, errors.New("unknown peer")
		}
		return mesh.SSHPolicy{
			AllowedRoot: targetWSRoot,
			WorkDir:     targetWSRoot,
			AllowExec:   true,
			AllowShell:  true,
			AllowSFTP:   true,
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sshSrvB.Close()
	sshSrvB.AttachToNode(nodeB)

	// Mount StreamEventSync + StreamBlobCAS + workspace-authorized StreamGitPack on Peer B & Peer A.
	logA, err := eventlog.Open(filepath.Join(tmp, "a-mesh.db"), idA.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logA.Close()
	logB, err := eventlog.Open(filepath.Join(tmp, "b-mesh.db"), idB.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logB.Close()

	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	if err != nil {
		t.Fatal(err)
	}
	defer syncA.Close()

	syncB, err := eventlog.NewMeshSync(nodeB, logB, eventlog.WithGitPackAuthorizer(func(peer mesh.PeerID, req eventlog.GitPackAuthReq) (eventlog.GitPackPolicy, error) {
		if peer != idA.PeerID || req.Workspace != "target-app" {
			return eventlog.GitPackPolicy{}, errors.New("unauthorized workspace")
		}
		return eventlog.GitPackPolicy{AllowedRoot: targetWSRoot}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer syncB.Close()

	// Zero-proxy capability catalog: Peer A = primary with claude ready, Peer B = on_demand with NO claude.
	peers := []execplane.PeerCapability{
		{
			PeerID:         idA.PeerID.String(),
			Name:           "Primary Desktop",
			IsLocal:        true,
			Online:         true,
			PriorityTier:   execplane.PriorityPrimary,
			PriorityWeight: execplane.DefaultWeightPrimary,
			HasAgent:       true,
			HasShell:       true,
			Harnesses: []execplane.HarnessCap{
				{Kind: "claude", Installed: true, AuthStatus: "ready"},
			},
			Workspaces: []execplane.WorkspaceCap{
				{ID: "brain-app", ProjectID: "proj-app", Path: brainCloneRepo, IsGit: true, SyncEnabled: true},
			},
		},
		{
			PeerID:         idB.PeerID.String(),
			Name:           "Target Server",
			IsLocal:        false,
			Online:         true,
			PriorityTier:   execplane.PriorityOnDemand,
			PriorityWeight: execplane.DefaultWeightOnDemand,
			HasAgent:       false,
			HasShell:       true,
			Harnesses:      nil, // No claude installed/authenticated on target server.
			Workspaces: []execplane.WorkspaceCap{
				{ID: "target-app", ProjectID: "proj-app", Path: targetWSRoot, IsGit: true, SyncEnabled: true},
			},
		},
	}

	router := execplane.NewRouter()

	// Part A: split_remote_shell placement -> Brain=Peer A, Hands=Peer B -> pinned StreamSSH + SFTP!
	shellDec, err := router.DecidePlacement(peers, execplane.PlacementRequest{
		RequestedHarness:  "claude",
		ExplicitDeviceID:  idB.PeerID.String(),
		TargetWorkspaceID: "target-app",
		TaskKind:          execplane.TaskKindCoding,
		RequireTargetEnv:  true,
	})
	if err != nil {
		t.Fatalf("DecidePlacement split_remote_shell failed: %v", err)
	}
	if shellDec.Mode != execplane.ModeSplitRemoteShell ||
		shellDec.BrainPeerID != idA.PeerID.String() ||
		shellDec.HandsPeerID != idB.PeerID.String() {
		t.Fatalf("unexpected split_remote_shell decision: %+v", shellDec)
	}

	sshClient, err := mesh.DialSSH(ctx, nodeA, nodeB.PeerID(), mesh.SSHDialOptions{
		Workspace: "target-app",
		Timeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("DialSSH Peer A -> Peer B failed: %v", err)
	}
	defer sshClient.Close()

	// Execute pinned command on Peer B's workspace via QUIC StreamSSH.
	execRes, err := sshClient.RunCommand(ctx, "pwd && printf 'written-on-hands' > hands_marker.txt")
	if err != nil || execRes.ExitCode != 0 {
		t.Fatalf("SSH RunCommand failed: res=%+v err=%v", execRes, err)
	}
	realTargetWS, _ := filepath.EvalSymlinks(targetWSRoot)
	if !strings.Contains(strings.TrimSpace(string(execRes.Stdout)), realTargetWS) {
		t.Fatalf("expected SSH cwd pinned to %q, got %q", realTargetWS, string(execRes.Stdout))
	}

	// Verify file landed on Peer B and Brain local disk remained completely untouched.
	if got, err := os.ReadFile(filepath.Join(targetWSRoot, "hands_marker.txt")); err != nil || string(got) != "written-on-hands" {
		t.Fatalf("expected hands_marker.txt on Peer B, got %q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(brainLocalDir, "hands_marker.txt")); !os.IsNotExist(err) {
		t.Fatalf("Brain local disk must remain untouched, stat err=%v", err)
	}

	// Verify SFTP over QUIC StreamSSH can read inside targetWSRoot and blocks workspace escape!
	sftpClient, err := sshClient.OpenSFTP()
	if err != nil {
		t.Fatalf("OpenSFTP failed: %v", err)
	}
	defer sftpClient.Close()

	f, err := sftpClient.Open("/hands_marker.txt")
	if err != nil {
		t.Fatalf("SFTP open /hands_marker.txt failed: %v", err)
	}
	sftpData, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || string(sftpData) != "written-on-hands" {
		t.Fatalf("unexpected SFTP read: %q err=%v", string(sftpData), err)
	}
	if _, err := sftpClient.Open("/../peer-b-outside-secret.txt"); err == nil {
		t.Fatal("expected SFTP workspace escape to ../peer-b-outside-secret.txt to be blocked")
	}

	// Part B: split_git_sync placement -> Brain=Peer A, Hands=Peer B -> anonymous StreamGitPack -> Brain worktree!
	gitDec, err := router.DecidePlacement(peers, execplane.PlacementRequest{
		RequestedHarness:  "claude",
		ExplicitDeviceID:  idB.PeerID.String(),
		TargetWorkspaceID: "target-app",
		ProjectID:         "proj-app",
		ProjectGitSynced:  true,
		TaskKind:          execplane.TaskKindCoding,
		RequireTargetEnv:  false,
	})
	if err != nil {
		t.Fatalf("DecidePlacement split_git_sync failed: %v", err)
	}
	if gitDec.Mode != execplane.ModeSplitGitSync ||
		gitDec.BrainPeerID != idA.PeerID.String() ||
		gitDec.HandsPeerID != idB.PeerID.String() {
		t.Fatalf("unexpected split_git_sync decision: %+v", gitDec)
	}

	brainWorktree := filepath.Join(tmp, "peer-a-brain-worktree")
	snap, err := syncA.FetchGitSnapshotToWorktree(ctx, nodeB.PeerID(), eventlog.GitPackAuthReq{
		Workspace:  "target-app",
		BaseCommit: headBefore,
		Message:    "split_git_sync e2e snapshot",
	}, brainCloneRepo, brainWorktree)
	if err != nil {
		t.Fatalf("FetchGitSnapshotToWorktree over QUIC failed: %v", err)
	}
	if snap.CommitSHA == "" || snap.ParentSHA != headBefore {
		t.Fatalf("unexpected snapshot metadata: %+v", snap)
	}

	// Verify restored worktree on Peer A contains modified + untracked + SSH-created files from Peer B!
	for name, want := range map[string]string{
		"app.go":           "package app\n// v2-dirty-on-target\n",
		"wip_notes.txt":    "untracked-wip-on-peer-b\n",
		"hands_marker.txt": "written-on-hands",
	} {
		got, rerr := os.ReadFile(filepath.Join(brainWorktree, name))
		if rerr != nil || string(got) != want {
			t.Fatalf("restored worktree file %s mismatch: got=%q want=%q err=%v", name, string(got), want, rerr)
		}
	}

	// Verify Peer B's HEAD and .git/index were NEVER mutated.
	headAfter := runGitForE2E(t, targetWSRoot, "rev-parse", "HEAD")
	if headAfter != headBefore {
		t.Fatalf("Peer B HEAD mutated: before=%s after=%s", headBefore, headAfter)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("Peer B .git/index was mutated during anonymous StreamGitPack snapshot")
	}

	// Verify zero-proxy refusal when requested harness is missing on ALL peers.
	_, err = router.DecidePlacement(peers, execplane.PlacementRequest{
		RequestedHarness: "codex",
		ExplicitDeviceID: idB.PeerID.String(),
		TaskKind:         execplane.TaskKindCoding,
	})
	var pErr *execplane.PlacementError
	if !errors.As(err, &pErr) || pErr.Code != execplane.ErrCodeNoEligibleBrainPeer {
		t.Fatalf("expected PlacementError(%s), got %v", execplane.ErrCodeNoEligibleBrainPeer, err)
	}
}

func TestPeerMeshE2E_DurableCrashResumeAndPrimaryFailoverOverQUIC(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeB.Close()

	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())

	tmp := t.TempDir()
	logA, err := eventlog.Open(filepath.Join(tmp, "durable-a.db"), idA.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logA.Close()
	logB, err := eventlog.Open(filepath.Join(tmp, "durable-b.db"), idB.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer logB.Close()

	syncA, err := eventlog.NewMeshSync(nodeA, logA)
	if err != nil {
		t.Fatal(err)
	}
	defer syncA.Close()
	syncB, err := eventlog.NewMeshSync(nodeB, logB)
	if err != nil {
		t.Fatal(err)
	}
	defer syncB.Close()

	// Peer A (primary) uses SQLiteStepStore mirrored to logA; Peer B (standard failover)
	// uses EventLogBackedStepStore directly over logB. Also keep an EventLogBackedStepStore
	// view on logA to verify stale lease rejection once Peer B's bumped epoch replicates back.
	sqliteA, err := durable.OpenSQLiteStepStore(filepath.Join(tmp, "durable-primary-a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteA.Close()

	mirroredA, err := durable.NewMirroredEventLogStepStore(sqliteA, logA, durable.DefaultEventLogStreamPrefix)
	if err != nil {
		t.Fatal(err)
	}
	replicatedViewA, err := durable.NewEventLogBackedStepStore(logA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := durable.NewEventLogBackedStepStore(logB)
	if err != nil {
		t.Fatal(err)
	}

	engA := durable.NewEngine(mirroredA, durable.EngineOptions{
		OwnerPeer:         idA.PeerID.String(),
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: time.Second,
	})
	engB := durable.NewEngine(storeB, durable.EngineOptions{
		OwnerPeer:         idB.PeerID.String(),
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: time.Second,
	})

	const taskID = "durable-failover-task-1"
	if _, err := engA.CreateTask(ctx, taskID, map[string]string{"goal": "multi-step-release"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.PlaceTask(ctx, taskID, durable.PlacementMeta{
		Mode:        string(execplane.ModeLocalSamePeer),
		BrainPeerID: idA.PeerID.String(),
		HandsPeerID: idA.PeerID.String(),
		Harness:     "claude",
	}); err != nil {
		t.Fatal(err)
	}

	var step1ExecCount atomic.Int32
	var step2ExecCount atomic.Int32
	var staleLeaseA durable.Lease

	// Peer A runs Step 1 then crashes mid-task.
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
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled simulating Peer A crash, got %v", err)
	}
	if step1ExecCount.Load() != 1 {
		t.Fatalf("expected Step 1 count == 1 before failover, got %d", step1ExecCount.Load())
	}

	// Reconcile Peer A's mirrored eventlog to Peer B over real localhost QUIC StreamEventSync.
	stats1, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	if err != nil {
		t.Fatalf("SyncEventLog Peer A -> Peer B failed: %v", err)
	}
	if stats1.Sent == 0 {
		t.Fatalf("expected mirrored durable events sent to Peer B, got %+v", stats1)
	}

	// Peer B (standard tier failover) resumes task with bumped LeaseEpoch.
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
		if !res1.Replayed {
			t.Errorf("expected Step 1 to replay from durable eventlog cache")
		}
		if _, err := tc.RunStep(tctx, 2, "finalize_step2", func(context.Context) (any, error) {
			step2ExecCount.Add(1)
			return map[string]string{"done": "peer-b"}, nil
		}); err != nil {
			return nil, err
		}
		return map[string]string{"status": "completed-on-peer-b"}, nil
	}, durable.WithForceTakeover())
	if err != nil {
		t.Fatalf("engB.ResumeTask failed: %v", err)
	}
	if snapB.State != durable.StateCompleted {
		t.Fatalf("expected StateCompleted after Peer B failover resume, got %s", snapB.State)
	}
	if resumedEpoch <= staleLeaseA.Epoch {
		t.Fatalf("expected bumped LeaseEpoch > %d on Peer B, got %d", staleLeaseA.Epoch, resumedEpoch)
	}
	if step1ExecCount.Load() != 1 {
		t.Fatalf("Step 1 side effect must execute strictly once, got %d", step1ExecCount.Load())
	}
	if step2ExecCount.Load() != 1 {
		t.Fatalf("Step 2 must execute once, got %d", step2ExecCount.Load())
	}

	// Reconcile Peer B's bumped LeaseEpoch & completion back to Peer A over real QUIC.
	if _, err := syncB.SyncEventLog(ctx, nodeA.PeerID()); err != nil {
		t.Fatalf("SyncEventLog Peer B -> Peer A failed: %v", err)
	}

	// Stale Peer A lease must be fenced out with ErrStaleLease.
	if _, err := replicatedViewA.RenewLease(ctx, staleLeaseA, time.Second); !errors.Is(err, durable.ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing stale Peer A lease, got %v", err)
	}
	engAReplicated := durable.NewEngine(replicatedViewA, durable.EngineOptions{OwnerPeer: idA.PeerID.String()})
	if _, err := engAReplicated.RunStep(durable.WithLease(ctx, staleLeaseA), taskID, 3, "late_write", func(context.Context) (any, error) {
		return "stale", nil
	}); !errors.Is(err, durable.ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease for stale Peer A step write, got %v", err)
	}

	// Also verify live Hub task execution records durable placement, lease epoch, and step
	// lifecycle and mirrors cleanly into an attached *eventlog.Log!
	hubHarness := &taskTestHarness{
		kind: "claude",
		caps: harness.PermissionCapabilities{
			Modes:                 []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan},
			SupportsNativeSandbox: true,
		},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "hub-durable-s1",
				Text:      "hub-durable-ok",
			}, nil
		},
	}
	h, _ := newTaskTestHub(t, hubHarness, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-peer-a", Name: "Hub Peer A", PriorityTier: config.PeerPriorityPrimary}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})
	h.AttachEventLog(logA)

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "verify durable hub lifecycle",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("Hub.SpawnTask failed: %v", err)
	}
	doneTk, err := h.WaitTask(ctx, tk.ID)
	if err != nil || doneTk.Status != state.TaskStatusCompleted {
		t.Fatalf("unexpected Hub task completion: %+v err=%v", doneTk, err)
	}

	hubSnap, err := h.GetDurableTaskSnapshot(ctx, tk.ID)
	if err != nil {
		t.Fatalf("Hub.GetDurableTaskSnapshot failed: %v", err)
	}
	if hubSnap.State != durable.StateCompleted || hubSnap.LeaseEpoch < 1 || hubSnap.Placement == nil || len(hubSnap.CompletedSteps) != 1 {
		t.Fatalf("unexpected Hub durable snapshot: %+v", hubSnap)
	}

	// Replicate Hub's mirrored durable task stream over QUIC to Peer B and inspect on Peer B.
	if _, err := syncA.SyncEventLog(ctx, nodeB.PeerID()); err != nil {
		t.Fatalf("SyncEventLog Hub -> Peer B failed: %v", err)
	}
	peerBSnap, err := engB.Inspect(ctx, tk.ID)
	if err != nil {
		t.Fatalf("Peer B Inspect Hub durable task failed: %v", err)
	}
	if peerBSnap.State != durable.StateCompleted || peerBSnap.Placement == nil || peerBSnap.Placement.Harness != "claude" {
		t.Fatalf("unexpected Peer B replicated Hub snapshot: %+v", peerBSnap)
	}
}

func TestPeerMeshE2E_WorkspaceSandboxThreadingAndValidation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		localSeenOpts  []harness.RunOptions
		remoteSeenOpts []harness.RunOptions
	)

	localClaude := &taskTestHarness{
		kind: "claude",
		caps: harness.PermissionCapabilities{
			Modes:                 []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan},
			SupportsNativeSandbox: true,
		},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			localSeenOpts = append(localSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "local-sb-s1",
				Text:      "local-sandbox-ok",
			}, nil
		},
	}
	localPi := &taskTestHarness{
		kind: "pi",
		caps: harness.PermissionCapabilities{
			Modes:                 []string{config.PermissionModeAuto},
			SupportsNativeSandbox: false,
		},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "pi-s1", Text: "pi-ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, localClaude, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "local-sb-host", Name: "Local SB", PriorityTier: config.PeerPriorityStandard}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
		cfg.Bots[0].WorkspaceSandbox = false
	})
	h.registry.Register(localPi)
	h.SetLocalBatteryHook(func() bool { return false })

	// 1. Hub.ValidateBotUpdate rejects explicit WorkspaceSandbox: true on non-supporting harness (pi).
	trueVal := true
	piKind := "pi"
	if _, err := h.ValidateBotUpdate(ctx, "ops", BotUpdate{
		Harness:          &piKind,
		WorkspaceSandbox: &trueVal,
	}, false); err == nil {
		t.Fatal("expected ValidateBotUpdate to reject explicit WorkspaceSandbox: true on unsupported harness pi")
	}

	// 2. Hub.ValidateBotUpdate accepts WorkspaceSandbox: true on claude (SupportsNativeSandbox == true).
	preview, err := h.ValidateBotUpdate(ctx, "ops", BotUpdate{
		WorkspaceSandbox: &trueVal,
	}, false)
	if err != nil {
		t.Fatalf("ValidateBotUpdate(WorkspaceSandbox: true) on claude failed: %v", err)
	}
	if !preview.WorkspaceSandbox {
		t.Fatalf("expected preview.WorkspaceSandbox == true, got %+v", preview)
	}

	// 3. Hub.UpdateBot applies WorkspaceSandbox: true and reflects in BotStatus.
	st, err := h.UpdateBot("ops", BotUpdate{WorkspaceSandbox: &trueVal})
	if err != nil {
		t.Fatalf("UpdateBot(WorkspaceSandbox: true) failed: %v", err)
	}
	if !st.WorkspaceSandbox {
		t.Fatalf("expected BotStatus.WorkspaceSandbox == true, got %+v", st)
	}

	// 4. Switching harness to pi without explicitly passing WorkspaceSandbox clears it cleanly in preview.
	switchPreview, err := h.ValidateBotUpdate(ctx, "ops", BotUpdate{Harness: &piKind}, false)
	if err != nil {
		t.Fatalf("ValidateBotUpdate harness switch to pi failed: %v", err)
	}
	if switchPreview.WorkspaceSandbox {
		t.Fatalf("expected switchPreview.WorkspaceSandbox == false when switching to unsupported harness, got %+v", switchPreview)
	}

	// 5. Local execution path: Hub -> execplane.LocalExecutor -> harness.RunOptions.WorkspaceSandbox == true.
	localTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "run local sandboxed turn",
		DeviceID: "local",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("local SpawnTask failed: %v", err)
	}
	doneLocal, err := h.WaitTask(ctx, localTk.ID)
	if err != nil || doneLocal.Status != state.TaskStatusCompleted {
		t.Fatalf("unexpected local task completion: %+v err=%v", doneLocal, err)
	}
	mu.Lock()
	if len(localSeenOpts) != 1 || !localSeenOpts[0].WorkspaceSandbox {
		mu.Unlock()
		t.Fatalf("expected local harness.RunOptions.WorkspaceSandbox == true, got %+v", localSeenOpts)
	}
	mu.Unlock()

	// 6. Remote execution path: Hub -> execplane.RemoteNodeExecutor -> AgentStartRequest -> node.Agent -> harness.RunOptions.WorkspaceSandbox == true.
	srv := startTestNodeWSServer(t, h, nil)
	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "claude",
		caps: harness.PermissionCapabilities{
			Modes:                 []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan},
			SupportsNativeSandbox: true,
		},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			remoteSeenOpts = append(remoteSeenOpts, opts)
			mu.Unlock()
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "remote-sb-s1",
				Text:      "remote-sandbox-ok",
			}, nil
		},
	})
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:          "remote-sb-desktop",
		Name:            "Remote SB Desktop",
		PriorityTier:    protocol.PeerPriorityPrimary,
		OnBatteryFunc:   func() bool { return false },
		BaseURL:         srv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermFiles},
		HarnessRegistry: remoteReg,
		Enabled:         true,
	})
	defer remoteAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-sb-desktop")
		return ok && info.Connected
	}, "remote-sb-desktop connected")
	time.Sleep(20 * time.Millisecond)

	remoteTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "run remote sandboxed turn",
		DeviceID: "remote-sb-desktop",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("remote SpawnTask failed: %v", err)
	}
	doneRemote, err := h.WaitTask(ctx, remoteTk.ID)
	if err != nil || doneRemote.Status != state.TaskStatusCompleted {
		t.Fatalf("unexpected remote task completion: %+v err=%v", doneRemote, err)
	}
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
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitForE2E(t, projDir, "init", "--quiet")
	if err := os.WriteFile(filepath.Join(projDir, "README.md"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForE2E(t, projDir, "add", "README.md")
	runGitForE2E(t, projDir, "commit", "-m", "init")

	followUpStarted := make(chan struct{})
	var turnNum atomic.Int32
	th := &taskTestHarness{
		kind: "claude",
		caps: harness.PermissionCapabilities{
			Modes:                 []string{config.PermissionModeAuto},
			SupportsNativeSandbox: true,
		},
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			if n == 1 {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "sess-1",
					Text:      "turn-1-complete",
				}, nil
			}
			close(followUpStarted)
			<-tctx.Done()
			return nil, tctx.Err()
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "local-proj-host",
			Name:         "Local Proj Host",
			PriorityTier: config.PeerPriorityPrimary,
			Workspaces: []config.NodeWorkspaceConfig{
				{
					ID:        "ws-alpha",
					Name:      "WS Alpha",
					Path:      projDir,
					ProjectID: "proj-alpha",
					IsGit:     true,
				},
			},
		}
		cfg.Projects = []project.ProjectConfig{
			{
				ID:            "proj-alpha",
				Name:          "Alpha Project",
				DefaultBranch: "main",
			},
		}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	// 1. Spawn task with distinct ProjectID ("proj-alpha") and WorkspaceID ("ws-alpha").
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:       "ops",
		Prompt:      "turn 1 in proj-alpha",
		ProjectID:   "proj-alpha",
		WorkspaceID: "ws-alpha",
		Isolation:   state.TaskIsolationCurrent,
		Delivery:    state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}
	done1, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done1.Status != state.TaskStatusCompleted {
		t.Fatalf("unexpected turn 1 completion: %+v err=%v", done1, err)
	}

	// Verify durable EventTaskCreated payload recorded the real ProjectID ("proj-alpha"), not WorkspaceID.
	steps, err := h.DurableStepLog().LoadSteps(ctx, tk.ID)
	if err != nil || len(steps) == 0 {
		t.Fatalf("LoadSteps failed: len=%d err=%v", len(steps), err)
	}
	var gotInput durableTaskInput
	if err := json.Unmarshal(steps[0].Payload, &gotInput); err != nil {
		t.Fatalf("unmarshal durableTaskInput: %v", err)
	}
	if gotInput.ProjectID != "proj-alpha" {
		t.Fatalf("expected durableTaskInput.ProjectID == %q, got %q (workspace=%q)", "proj-alpha", gotInput.ProjectID, gotInput.WorkspaceID)
	}
	if gotInput.WorkspaceID != "ws-alpha" {
		t.Fatalf("expected durableTaskInput.WorkspaceID == %q, got %q", "ws-alpha", gotInput.WorkspaceID)
	}

	// 2. Send follow-up turn to the completed worker task, wait for it to enter execution, then cancel it.
	fuTask, err := h.SendToTask(ctx, tk.ID, "turn 2 follow-up that will be cancelled")
	if err != nil {
		t.Fatalf("SendToTask failed: %v", err)
	}
	select {
	case <-followUpStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for follow-up turn to start")
	}

	lease, hasLease := h.DurableTaskLease(tk.ID)
	if !hasLease {
		t.Fatal("expected active durable lease during running follow-up turn")
	}
	expectedFollowUpStream := fmt.Sprintf("%s:followup:%d", tk.ID, fuTask.DispatchSeq)
	if lease.TaskID != expectedFollowUpStream {
		t.Fatalf("expected follow-up lease TaskID %q, got %q", expectedFollowUpStream, lease.TaskID)
	}

	if _, err := h.CancelTask(tk.ID); err != nil {
		t.Fatalf("CancelTask on follow-up failed: %v", err)
	}
	cancelledTask, err := h.WaitTask(ctx, tk.ID)
	if err != nil || cancelledTask.Status != state.TaskStatusCancelled {
		t.Fatalf("expected cancelled follow-up task, got %+v err=%v", cancelledTask, err)
	}

	// Verify the :followup:<dispatchSeq> continuation durable stream transitioned to StateCancelled
	// while the completed parent durable snapshot remains intact.
	fuSnap, err := h.GetDurableTaskSnapshot(ctx, expectedFollowUpStream)
	if err != nil {
		t.Fatalf("GetDurableTaskSnapshot(%q) failed: %v", expectedFollowUpStream, err)
	}
	if fuSnap.State != durable.StateCancelled {
		t.Fatalf("expected follow-up durable stream %q state == %s, got %s", expectedFollowUpStream, durable.StateCancelled, fuSnap.State)
	}
	if fuSnap.LeaseEpoch <= lease.Epoch {
		t.Fatalf("expected cancel to bump follow-up LeaseEpoch > %d, got %d", lease.Epoch, fuSnap.LeaseEpoch)
	}
	parentSnap, err := h.GetDurableTaskSnapshot(ctx, tk.ID)
	if err != nil || parentSnap.State != durable.StateCompleted {
		t.Fatalf("expected completed parent durable snapshot intact, got %+v err=%v", parentSnap, err)
	}
}
