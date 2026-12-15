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
	tbFailIf(t, err != nil, "GenerateIdentity A: %v", err)
	idB, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity B: %v", err)
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode A: %v", err)
	t.Cleanup(func() { _ = nodeA.Close() })
	nodeB := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"}))(t, "NewNode B: %v")
	t.Cleanup(func() { _ = nodeB.Close() })
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	nodeB.AddPeer(nodeA.PeerID(), nodeA.LocalAddr().String())
	dir := t.TempDir()
	logA := tbVal(Open(filepath.Join(dir, "a.db"), idA.PrivateKey))(t, "Open logA: %v")
	t.Cleanup(func() { _ = logA.Close() })
	logB := tbVal(Open(filepath.Join(dir, "b.db"), idB.PrivateKey))(t, "Open logB: %v")
	t.Cleanup(func() { _ = logB.Close() })
	syncA := tbVal(NewMeshSync(nodeA, logA))(t, "NewMeshSync A: %v")
	t.Cleanup(syncA.Close)
	var optsB []MeshSyncOption
	tbIf(authB != nil, func() { optsB = append(optsB, WithGitPackAuthorizer(authB)) })
	syncB := tbVal(NewMeshSync(nodeB, logB, optsB...))(t, "NewMeshSync B: %v")
	t.Cleanup(syncB.Close)
	return nodeA, logA, syncA, nodeB, logB, syncB
}
func TestMeshSyncEventLogAndBlobCASOverQUIC(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, logA, syncA, nodeB, logB, _ := newTestMeshPair(t, nil)
	for i := 0; i < 12; i++ {
		tbMustf(t, tbDrop1(logA.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("from-a-"+string(rune('a'+i))))), "logA.AppendLocal: %v")
		tbMustf(t, tbDrop1(logB.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("from-b-"+string(rune('a'+i))))), "logB.AppendLocal: %v")
	}
	stats, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	tbFailIf(t, err != nil, "SyncEventLog over QUIC failed: %v", err)
	tbFailIf(t, stats.Sent != 12 || stats.Received != 12, "unexpected sync stats: %+v (want Sent=12, Received=12)", stats)
	evA, err := logA.QueryStream(ctx, "chat:bot1", HLC{}, 0)
	tbMust(t, err)
	evB, err := logB.QueryStream(ctx, "chat:bot1", HLC{}, 0)
	tbMust(t, err)
	tbFailIf(t, len(evA) != 24 || len(evB) != 24, "expected 24 converged events on both logs, got A=%d B=%d", len(evA), len(evB))
	for i := range evA {
		tbLazyF(t, evA[i].ID != evB[i].ID, "event order mismatch at %d: A=%x B=%x", func() []any { return []any{i, evA[i].ID[:4], evB[i].ID[:4]} })
	}
	stats2, err := syncA.SyncEventLog(ctx, nodeB.PeerID())
	tbFailIf(t, err != nil, "second SyncEventLog failed: %v", err)
	tbFailIf(t, stats2.Sent != 0 || stats2.Received != 0, "expected 0 delta on converged second sync, got %+v", stats2)
	payload := bytes.Repeat([]byte("pebble-mesh-blob-data-"), 512)
	refB, err := logB.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	tbFailIf(t, err != nil, "logB.PutBlob: %v", err)
	refA, err := syncA.FetchBlob(ctx, nodeB.PeerID(), refB.Hash)
	tbFailIf(t, err != nil, "FetchBlob over QUIC failed: %v", err)
	tbFailIf(t, refA.Hash != refB.Hash || refA.Size != int64(len(payload)) || refA.Mime != "application/octet-stream", "unexpected fetched blob ref: %+v (want %+v)", refA, refB)
	rc, _, err := logA.GetBlob(ctx, refA.Hash)
	tbFailIf(t, err != nil, "logA.GetBlob: %v", err)
	defer rc.Close()
	got, err := io.ReadAll(rc)
	tbFailIf(t, err != nil || !bytes.Equal(got, payload), "blob bytes mismatch (len=%d err=%v)", len(got), err)
}
func TestMeshSyncGitSnapshotStreamAndBoundaryChecks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tmp := t.TempDir()
	remoteRoot := filepath.Join(tmp, "remote-ws")
	tbMust(t, os.MkdirAll(remoteRoot, 0o755))
	tbMustf(t, tbDrop1(runGit(ctx, remoteRoot, nil, nil, "init", "--quiet")), "git init remote: %v")
	tbMust(t, os.WriteFile(filepath.Join(remoteRoot, "base.txt"), []byte("base-v1\n"), 0o644))
	gitEnv := sanitizeGitEnv("GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
	tbMust(t, tbDrop1(runGit(ctx, remoteRoot, gitEnv, nil, "add", "base.txt")))
	tbMust(t, tbDrop1(runGit(ctx, remoteRoot, gitEnv, nil, "commit", "-m", "initial")))
	headBefore, err := runGit(ctx, remoteRoot, nil, nil, "rev-parse", "HEAD")
	tbMust(t, err)
	indexPath := filepath.Join(remoteRoot, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	tbMust(t, err)
	tbMust(t, os.WriteFile(filepath.Join(remoteRoot, "base.txt"), []byte("base-v2-dirty\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(remoteRoot, "untracked.txt"), []byte("hello-untracked\n"), 0o644))
	localRepo := filepath.Join(tmp, "local-repo")
	tbMustf(t, tbDrop1(runGit(ctx, tmp, nil, nil, "clone", "--quiet", remoteRoot, localRepo)), "git clone: %v")
	enclosingDir := filepath.Join(tmp, "enclosing")
	childDir := filepath.Join(enclosingDir, "sub")
	tbMust(t, os.MkdirAll(childDir, 0o755))
	tbMust(t, tbDrop1(runGit(ctx, enclosingDir, nil, nil, "init", "--quiet")))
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
	snap, err := syncA.FetchGitSnapshotToWorktree(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "allowed", BaseCommit: headBefore, Message: "e2e split_git_sync snapshot"}, localRepo, wtDir)
	tbFailIf(t, err != nil, "FetchGitSnapshotToWorktree failed: %v", err)
	tbFailIf(t, snap.CommitSHA == "" || snap.ParentSHA != headBefore, "unexpected snapshot: %+v (want parent=%s)", snap, headBefore)
	gotBase, err := os.ReadFile(filepath.Join(wtDir, "base.txt"))
	tbFailIf(t, err != nil || string(gotBase) != "base-v2-dirty\n", "restored base.txt mismatch: %q err=%v", string(gotBase), err)
	gotUntracked, err := os.ReadFile(filepath.Join(wtDir, "untracked.txt"))
	tbFailIf(t, err != nil || string(gotUntracked) != "hello-untracked\n", "restored untracked.txt mismatch: %q err=%v", string(gotUntracked), err)
	headAfter, err := runGit(ctx, remoteRoot, nil, nil, "rev-parse", "HEAD")
	tbFailIf(t, err != nil || headAfter != headBefore, "remote HEAD mutated: before=%s after=%s err=%v", headBefore, headAfter, err)
	indexAfter, err := os.ReadFile(indexPath)
	tbFailIf(t, err != nil || !bytes.Equal(indexBefore, indexAfter), "remote .git/index was mutated during StreamGitPack snapshot!")
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "forbidden"}); !errors.Is(err, ErrGitPackUnauthorized) {
		t.Fatalf("expected ErrGitPackUnauthorized, got %v", err)
	}
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "allowed", Subpath: "../escape"}); !errors.Is(err, ErrGitPackPathEscape) {
		t.Fatalf("expected ErrGitPackPathEscape for .. traversal, got %v", err)
	}
	if _, _, err := syncA.FetchGitSnapshotPack(ctx, nodeB.PeerID(), GitPackAuthReq{Workspace: "enclosing-sub"}); !errors.Is(err, ErrGitPackPathEscape) {
		t.Fatalf("expected ErrGitPackPathEscape for enclosing git repo, got %v", err)
	}
	tbLazyF(t, !strings.Contains(snap.RootCommit, headBefore), "expected RootCommit %s, got %s", func() []any { return []any{headBefore, snap.RootCommit} })
}
