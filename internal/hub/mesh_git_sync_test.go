package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/project"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initMeshGitTestRepo(t *testing.T, dir string) string {
	t.Helper()
	tbMustf(t, os.MkdirAll(dir, 0o755), "mkdir %s: %v", dir)
	runGit := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		out, err := cmd.CombinedOutput()
		tbFailIf(t, err != nil, "git %v failed: %v\n%s", args, err, string(out))
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "main")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello mesh git\n"), 0o644), "write README: %v")
	runGit("add", "README.md")
	runGit("commit", "--no-verify", "-m", "chore: initial")
	return runGit("rev-list", "--max-parents=0", "HEAD")
}
func TestCheckoutProjectFromMeshPeerP2PAndRootVerification(t *testing.T) {
	meshEnabled, sourceRepo := true, filepath.Join(t.TempDir(), "src-repo")
	rootCommit := initMeshGitTestRepo(t, sourceRepo)
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Projects, cfg.Mesh = &config.NodeConfig{ID: "peer-b", PriorityTier: config.PeerPriorityPrimary, Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-demo", Name: "mesh-demo", Path: sourceRepo, ProjectID: "mesh-demo", IsGit: true}}}, []project.ProjectConfig{{ID: "mesh-demo", Name: "Mesh Demo", RootCommit: rootCommit}}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Projects, cfg.Mesh = &config.NodeConfig{ID: "peer-a", PriorityTier: config.PeerPriorityStandard}, []project.ProjectConfig{{ID: "mesh-demo", Name: "Mesh Demo", RootCommit: rootCommit}, {ID: "mesh-mismatch", Name: "Mismatch", RootCommit: "0000000000000000000000000000000000000000"}}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	mnB := hubB.MeshNode()
	tbFailIf(t, mnB == nil || hubA.MeshNode() == nil, "expected both mesh hubs started")
	hubA.RegisterDeviceMeshPeer("peer-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("peer-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("peer-b", execplane.PeerCapability{PeerID: "peer-b", Name: "Peer B", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 800, Workspaces: []execplane.WorkspaceCap{{ID: "ws-demo", Name: "mesh-demo", Path: sourceRepo, ProjectID: "mesh-demo", IsGit: true}}})
	targetDir, registerWS := filepath.Join(t.TempDir(), "checked-out"), false
	res, err := hubA.CheckoutProject(context.Background(), "mesh-demo", ProjectCheckoutRequest{NodeID: "local", TargetDir: targetDir, RegisterWorkspace: &registerWS})
	tbFailIf(t, err != nil, "CheckoutProject via Mesh P2P failed: %v", err)
	tbLazyF(t, !strings.HasPrefix(res.ClonedFrom, "mesh://peer-b/"), "expected ClonedFrom mesh://peer-b/..., got %q", func() []any { return []any{res.ClonedFrom} })
	tbLazyF(t, !strings.EqualFold(res.RootCommit, rootCommit), "RootCommit = %q, want %q", func() []any { return []any{res.RootCommit, rootCommit} })
	data, err := os.ReadFile(filepath.Join(targetDir, "README.md"))
	tbFailIf(t, err != nil || strings.TrimSpace(string(data)) != "hello mesh git", "expected README.md content from peer-b, got %q err=%v", string(data), err)
	mismatchDir := filepath.Join(t.TempDir(), "mismatch-out")
	_, err = hubA.checkoutProjectFromMeshPeerID(context.Background(), hubA.MeshSync(), project.ProjectConfig{ID: "mesh-demo", RootCommit: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"}, "peer-b", mnB.PeerID(), mismatchDir)
	tbFailIf(t, err == nil, "expected root mismatch error")
	tbFailIf(t, !strings.Contains(err.Error(), "does not match"), "unexpected mismatch error: %v", err)
	if _, statErr := os.Stat(mismatchDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected mismatched target dir to be removed, statErr=%v", statErr)
	}
}
