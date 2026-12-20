package hub

import (
	"bot-hub/internal/cluster"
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
	t.Parallel()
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

func TestMeshGitSyncCandidatesOrderingByFreshnessAndWeight(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubMain, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-local", PriorityTier: config.PeerPriorityStandard}
		cfg.Projects = []project.ProjectConfig{{ID: "rank-proj", Name: "Rank Project"}}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubP1, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-old-heavy", PriorityTier: config.PeerPriorityPrimary}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubP2, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-fresh-light", PriorityTier: config.PeerPriorityStandard}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubP3, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-fallback-no-ws", PriorityTier: config.PeerPriorityPrimary}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	for _, item := range []struct {
		id  string
		hub *Hub
	}{
		{"peer-old-heavy", hubP1},
		{"peer-fresh-light", hubP2},
		{"peer-fallback-no-ws", hubP3},
	} {
		mn := item.hub.MeshNode()
		tbFailIf(t, mn == nil, "expected mesh node for %s", item.id)
		hubMain.RegisterDeviceMeshPeer(item.id, mn.PeerID(), mn.LocalAddr().String())
	}

	hubMain.SetDeviceMeshCapability("peer-old-heavy", execplane.PeerCapability{
		PeerID: "peer-old-heavy", Name: "Old Heavy", Online: true,
		PriorityTier: execplane.PriorityPrimary, PriorityWeight: 900, RTTMs: 5,
		Workspaces: []execplane.WorkspaceCap{{ID: "ws-1", ProjectID: "rank-proj", IsGit: true}},
	})
	hubMain.SetDeviceMeshCapability("peer-fresh-light", execplane.PeerCapability{
		PeerID: "peer-fresh-light", Name: "Fresh Light", Online: true,
		PriorityTier: execplane.PriorityStandard, PriorityWeight: 400, RTTMs: 25,
		Workspaces: []execplane.WorkspaceCap{{ID: "ws-2", ProjectID: "rank-proj", IsGit: true}},
	})
	hubMain.SetDeviceMeshCapability("peer-fallback-no-ws", execplane.PeerCapability{
		PeerID: "peer-fallback-no-ws", Name: "Fallback No WS", Online: true,
		PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000, RTTMs: 2,
	})

	// Report fresher sync timestamp on peer-fresh-light than peer-old-heavy.
	hubMain.SetPeerProjectWorkspaces("peer-old-heavy", "Old Heavy", true, []cluster.PeerWorkspace{
		{ID: "ws-1", ProjectID: "rank-proj", LastSyncAt: "2026-12-17T10:00:00Z"},
	})
	hubMain.SetPeerProjectWorkspaces("peer-fresh-light", "Fresh Light", true, []cluster.PeerWorkspace{
		{ID: "ws-2", ProjectID: "rank-proj", LastSyncAt: "2026-12-17T12:30:00Z"},
	})

	cands := hubMain.meshGitSyncCandidates(context.Background(), "rank-proj")
	tbFailIf(t, len(cands) != 3, "expected 3 candidates, got %d: %+v", len(cands), cands)
	tbFailIf(t, cands[0].PeerID != "peer-fresh-light", "expected freshest peer first, got %q", cands[0].PeerID)
	tbFailIf(t, cands[1].PeerID != "peer-old-heavy", "expected older mounted peer second, got %q", cands[1].PeerID)
	tbFailIf(t, cands[2].PeerID != "peer-fallback-no-ws", "expected unmounted fallback peer last, got %q", cands[2].PeerID)
}

func TestMeshGitSyncMultiPeerFailoverWhenPrimaryFailsAndMirrorUnavailable(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	badRepo := filepath.Join(t.TempDir(), "bad-repo")
	tbMustf(t, os.MkdirAll(badRepo, 0o755), "mkdir badRepo: %v")
	runBadGit := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = badRepo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Other", "GIT_AUTHOR_EMAIL=other@example.com", "GIT_COMMITTER_NAME=Other", "GIT_COMMITTER_EMAIL=other@example.com")
		out, err := c.CombinedOutput()
		tbFailIf(t, err != nil, "git %v failed: %v\n%s", args, err, string(out))
		return strings.TrimSpace(string(out))
	}
	runBadGit("init", "-b", "main")
	tbMustf(t, os.WriteFile(filepath.Join(badRepo, "UNRELATED.md"), []byte("unrelated repo\n"), 0o644), "write UNRELATED.md: %v")
	runBadGit("add", "UNRELATED.md")
	runBadGit("commit", "--no-verify", "-m", "chore: unrelated root")
	badRoot := runBadGit("rev-list", "--max-parents=0", "HEAD")

	goodRepo := filepath.Join(t.TempDir(), "good-repo")
	goodRoot := initMeshGitTestRepo(t, goodRepo)
	tbFailIf(t, strings.EqualFold(badRoot, goodRoot), "expected distinct root commits for badRepo and goodRepo")
	tbMustf(t, os.WriteFile(filepath.Join(goodRepo, "GOOD.txt"), []byte("healthy failover peer\n"), 0o644), "write GOOD.txt: %v")
	cmd := exec.Command("git", "add", "GOOD.txt")
	cmd.Dir = goodRepo
	tbMustf(t, cmd.Run(), "git add GOOD.txt: %v")
	cmd = exec.Command("git", "commit", "--no-verify", "-m", "feat: good peer marker")
	cmd.Dir = goodRepo
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
	tbMustf(t, cmd.Run(), "git commit GOOD.txt: %v")

	// Peer 1 (higher weight & fresher) holds a mismatched root commit so checkout from it fails.
	hubBad, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "peer-bad",
			PriorityTier: config.PeerPriorityPrimary,
			Workspaces:   []config.NodeWorkspaceConfig{{ID: "ws-bad", Name: "failover-proj", Path: badRepo, ProjectID: "failover-proj", IsGit: true}},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "failover-proj", Name: "Failover", RootCommit: goodRoot}}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	// Peer 2 holds the valid repository matching goodRoot.
	hubGood, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "peer-good",
			PriorityTier: config.PeerPriorityStandard,
			Workspaces:   []config.NodeWorkspaceConfig{{ID: "ws-good", Name: "failover-proj", Path: goodRepo, ProjectID: "failover-proj", IsGit: true}},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "failover-proj", Name: "Failover", RootCommit: goodRoot}}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	// Target hub has NO mirror manager (simulating Hub mirror unavailable / De-SPOF failover).
	hubTarget, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-target", PriorityTier: config.PeerPriorityStandard}
		cfg.Projects = []project.ProjectConfig{{ID: "failover-proj", Name: "Failover", RootCommit: goodRoot}}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubTarget.mirrors = nil

	hubTarget.RegisterDeviceMeshPeer("peer-bad", hubBad.MeshNode().PeerID(), hubBad.MeshNode().LocalAddr().String())
	hubBad.RegisterDeviceMeshPeer("peer-target", hubTarget.MeshNode().PeerID(), hubTarget.MeshNode().LocalAddr().String())
	hubTarget.RegisterDeviceMeshPeer("peer-good", hubGood.MeshNode().PeerID(), hubGood.MeshNode().LocalAddr().String())
	hubGood.RegisterDeviceMeshPeer("peer-target", hubTarget.MeshNode().PeerID(), hubTarget.MeshNode().LocalAddr().String())

	hubTarget.SetDeviceMeshCapability("peer-bad", execplane.PeerCapability{
		PeerID: "peer-bad", Name: "Bad Peer", Online: true,
		PriorityTier: execplane.PriorityPrimary, PriorityWeight: 900,
		Workspaces: []execplane.WorkspaceCap{{ID: "ws-bad", Name: "failover-proj", Path: badRepo, ProjectID: "failover-proj", IsGit: true}},
	})
	hubTarget.SetDeviceMeshCapability("peer-good", execplane.PeerCapability{
		PeerID: "peer-good", Name: "Good Peer", Online: true,
		PriorityTier: execplane.PriorityStandard, PriorityWeight: 500,
		Workspaces: []execplane.WorkspaceCap{{ID: "ws-good", Name: "failover-proj", Path: goodRepo, ProjectID: "failover-proj", IsGit: true}},
	})

	targetDir, registerWS := filepath.Join(t.TempDir(), "failover-out"), false
	res, err := hubTarget.CheckoutProject(context.Background(), "failover-proj", ProjectCheckoutRequest{
		NodeID:            "local",
		TargetDir:         targetDir,
		RegisterWorkspace: &registerWS,
	})
	tbFailIf(t, err != nil, "CheckoutProject multi-peer failover failed: %v", err)
	tbFailIf(t, !strings.HasPrefix(res.ClonedFrom, "mesh://peer-good/"), "expected failover to mesh://peer-good/, got %q", res.ClonedFrom)
	data, err := os.ReadFile(filepath.Join(targetDir, "GOOD.txt"))
	tbFailIf(t, err != nil || strings.TrimSpace(string(data)) != "healthy failover peer", "expected GOOD.txt from peer-good, got %q err=%v", string(data), err)
}
