package eventlog

import (
	"bot-hub/internal/mesh"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestMeshPair(t *testing.T, authB GitPackAuthorizer) (*mesh.Node, *Log, *MeshSync, *mesh.Node, *Log, *MeshSync) {
	t.Helper()

	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}

	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode A: %v", err)
	}
	t.Cleanup(func() { _ = nodeA.Close() })

	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode B: %v", err)
	}
	t.Cleanup(func() { _ = nodeB.Close() })

	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())

	dir := t.TempDir()
	logA, err := Open(filepath.Join(dir, "a.db"), idA.PrivateKey)
	if err != nil {
		t.Fatalf("Open logA: %v", err)
	}
	t.Cleanup(func() { _ = logA.Close() })

	logB, err := Open(filepath.Join(dir, "b.db"), idB.PrivateKey)
	if err != nil {
		t.Fatalf("Open logB: %v", err)
	}
	t.Cleanup(func() { _ = logB.Close() })

	syncA, err := NewMeshSync(nodeA, logA)
	if err != nil {
		t.Fatalf("NewMeshSync A: %v", err)
	}
	t.Cleanup(syncA.Close)

	var optsB []MeshSyncOption
	if authB != nil {
		optsB = append(optsB, WithGitPackAuthorizer(authB))
	}
	syncB, err := NewMeshSync(nodeB, logB, optsB...)
	if err != nil {
		t.Fatalf("NewMeshSync B: %v", err)
	}
	t.Cleanup(syncB.Close)

	return nodeA, logA, syncA, nodeB, logB, syncB
}

func TestMeshSyncEventLogAndBlobCASOverQUIC(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, logA, syncA, nodeB, logB, _ := newTestMeshPair(t, nil)

	// Offline divergent writes on both peers.
	for i := 0; i < 12; i++ {
		if _, err := logA.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("from-a-"+string(rune('a'+i)))); err != nil {
			t.Fatalf("logA.AppendLocal: %v", err)
		}
		if _, err := logB.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("from-b-"+string(rune('a'+i)))); err != nil {
			t.Fatalf("logB.AppendLocal: %v", err)
		}
	}

	stats, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	if err != nil {
		t.Fatalf("SyncEventLog over QUIC failed: %v", err)
	}
	if stats.Sent != 12 || stats.Received != 12 {
		t.Fatalf("unexpected sync stats: %+v (want Sent=12, Received=12)", stats)
	}

	evA, err := logA.QueryStream(ctx, "chat:bot1", HLC{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	evB, err := logB.QueryStream(ctx, "chat:bot1", HLC{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evA) != 24 || len(evB) != 24 {
		t.Fatalf("expected 24 converged events on both logs, got A=%d B=%d", len(evA), len(evB))
	}
	for i := range evA {
		if evA[i].ID != evB[i].ID {
			t.Fatalf("event order mismatch at %d: A=%x B=%x", i, evA[i].ID[:4], evB[i].ID[:4])
		}
	}

	// Second sync should transfer zero events.
	stats2, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	if err != nil {
		t.Fatalf("second SyncEventLog failed: %v", err)
	}
	if stats2.Sent != 0 || stats2.Received != 0 {
		t.Fatalf("expected 0 delta on converged second sync, got %+v", stats2)
	}

	// Store CAS blob on Peer B and fetch over StreamBlobCAS from Peer A.
	payload := bytes.Repeat([]byte("pebble-mesh-blob-data-"), 512)
	refB, err := logB.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("logB.PutBlob: %v", err)
	}
	refA, err := syncA.FetchBlob(ctx, nodeB.PeerID(), refB.Hash)
	if err != nil {
		t.Fatalf("FetchBlob over QUIC failed: %v", err)
	}
	if refA.Hash != refB.Hash || refA.Size != int64(len(payload)) || refA.Mime != "application/octet-stream" {
		t.Fatalf("unexpected fetched blob ref: %+v (want %+v)", refA, refB)
	}
	rc, _, err := logA.GetBlob(ctx, refA.Hash)
	if err != nil {
		t.Fatalf("logA.GetBlob: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("blob bytes mismatch (len=%d err=%v)", len(got), err)
	}
}

func TestMeshSyncGitSnapshotStreamAndBoundaryChecks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := t.TempDir()
	remoteRoot := filepath.Join(tmp, "remote-ws")
	if err := os.MkdirAll(remoteRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, remoteRoot, nil, nil, "init", "--quiet"); err != nil {
		t.Fatalf("git init remote: %v", err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "base.txt"), []byte("base-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitEnv := sanitizeGitEnv(
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if _, err := runGit(ctx, remoteRoot, gitEnv, nil, "add", "base.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, remoteRoot, gitEnv, nil, "commit", "-m", "initial"); err != nil {
		t.Fatal(err)
	}
	headBefore, err := runGit(ctx, remoteRoot, nil, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(remoteRoot, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	// Dirty tracked file + untracked file on remote peer.
	if err := os.WriteFile(filepath.Join(remoteRoot, "base.txt"), []byte("base-v2-dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "untracked.txt"), []byte("hello-untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a local clone/seed repo on Peer A so incremental worktree restore works.
	localRepo := filepath.Join(tmp, "local-repo")
	if _, err := runGit(ctx, tmp, nil, nil, "clone", "--quiet", remoteRoot, localRepo); err != nil {
		t.Fatalf("git clone: %v", err)
	}

	// Also prepare an enclosing git repo whose child subdir is authorized (to verify parent-repo escape fails).
	enclosingDir := filepath.Join(tmp, "enclosing")
	childDir := filepath.Join(enclosingDir, "sub")
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, enclosingDir, nil, nil, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}

	_, _, syncA, nodeB, _, _ := newTestMeshPair(t, func(peer mesh.PeerID, req GitPackAuthReq) (GitPackPolicy, error) {
		switch req.Workspace {
		case "allowed":
			return GitPackPolicy{AllowedRoot: remoteRoot}, nil
		case "enclosing-sub":
			return GitPackPolicy{AllowedRoot: childDir}, nil
		default:
			return GitPackPolicy{}, errors.New("workspace denied")
		}
	})

	wtDir := filepath.Join(tmp, "restored-wt")
	snap, err := syncA.FetchGitSnapshotToWorktree(ctx, nodeB.PeerID(), GitPackAuthReq{
		Workspace:  "allowed",
		BaseCommit: headBefore,
		Message:    "e2e split_git_sync snapshot",
	}, localRepo, wtDir)
	if err != nil {
		t.Fatalf("FetchGitSnapshotToWorktree failed: %v", err)
	}
	if snap.CommitSHA == "" || snap.ParentSHA != headBefore {
		t.Fatalf("unexpected snapshot: %+v (want parent=%s)", snap, headBefore)
	}

	// Verify restored worktree contains both modified and untracked files.
	gotBase, err := os.ReadFile(filepath.Join(wtDir, "base.txt"))
	if err != nil || string(gotBase) != "base-v2-dirty\n" {
		t.Fatalf("restored base.txt mismatch: %q err=%v", string(gotBase), err)
	}
	gotUntracked, err := os.ReadFile(filepath.Join(wtDir, "untracked.txt"))
	if err != nil || string(gotUntracked) != "hello-untracked\n" {
		t.Fatalf("restored untracked.txt mismatch: %q err=%v", string(gotUntracked), err)
	}

	// Verify remote peer's HEAD and .git/index were NEVER mutated.
	headAfter, err := runGit(ctx, remoteRoot, nil, nil, "rev-parse", "HEAD")
	if err != nil || headAfter != headBefore {
		t.Fatalf("remote HEAD mutated: before=%s after=%s err=%v", headBefore, headAfter, err)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(indexBefore, indexAfter) {
		t.Fatalf("remote .git/index was mutated during StreamGitPack snapshot!")
	}

	// Verify unauthorized workspace is rejected.
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "forbidden"}); !errors.Is(err, ErrGitPackUnauthorized) {
		t.Fatalf("expected ErrGitPackUnauthorized, got %v", err)
	}

	// Verify path traversal subpath is rejected.
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "allowed", Subpath: "../escape"}); !errors.Is(err, ErrGitPackPathEscape) {
		t.Fatalf("expected ErrGitPackPathEscape for .. traversal, got %v", err)
	}

	// Verify enclosing git repository outside AllowedRoot is rejected.
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "enclosing-sub"}); !errors.Is(err, ErrGitPackPathEscape) {
		t.Fatalf("expected ErrGitPackPathEscape for enclosing git repo, got %v", err)
	}
	if !strings.Contains(snap.RootCommit, headBefore) {
		t.Fatalf("expected RootCommit %s, got %s", headBefore, snap.RootCommit)
	}
}
