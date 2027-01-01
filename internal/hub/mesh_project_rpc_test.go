package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"github.com/jarvisluk/pebble-kit/mesh"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeshProjectRPCStreamKind(t *testing.T) {
	t.Parallel()
	if !mesh.StreamProjectRPC.IsValid() || mesh.StreamProjectRPC.String() != "project_rpc" {
		t.Fatalf("unexpected StreamProjectRPC: valid=%v string=%q", mesh.StreamProjectRPC.IsValid(), mesh.StreamProjectRPC.String())
	}
}

func TestHubMeshProjectAttachAndRPCE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	enabled := true
	rootB := t.TempDir()
	realRootB, err := filepath.EvalSymlinks(rootB)
	if err != nil {
		realRootB = rootB
	}
	realRepoB := filepath.Join(realRootB, "repo-b")
	tbMust(t, os.MkdirAll(realRepoB, 0o755))
	runGitForE2E(t, realRepoB, "init", "--initial-branch=main")
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "README.md"), []byte("# Mesh Demo Repo\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "AGENTS.md"), []byte("Always run go test before commit.\n"), 0o644))
	runGitForE2E(t, realRepoB, "add", "README.md", "AGENTS.md")
	runGitForE2E(t, realRepoB, "commit", "-m", "initial commit")

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "Luks-MacBook-Pro",
			Name:        "Luks-MacBook-Pro",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
			Workspaces:  []config.NodeWorkspaceConfig{{ID: "ws-root", Name: "Root", Path: realRootB}},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "acer-predator",
			Name:        "Acer Predator",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "mesh-demo", Name: "Mesh Demo"}}
	})

	tbFailNowIf(t, hubA.MeshNode() == nil || hubB.MeshNode() == nil, "expected both hubs to have active MeshNode")
	tbFailIf(t, len(hubA.Nodes().List()) != 0, "expected 0 legacy WS nodes before test, got %d", len(hubA.Nodes().List()))

	hubA.RegisterDeviceMeshPeer("Luks-MacBook-Pro", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("acer-predator", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	// 1. Cross-node AttachProject over QUIC Mesh (0 legacy WS nodes).
	view, err := hubA.AttachProject(ctx, "mesh-demo", ProjectAttachRequest{
		NodeID: "Luks-MacBook-Pro",
		Path:   realRepoB,
	})
	tbFailIf(t, err != nil, "AttachProject over QUIC Mesh failed: %v", err)
	tbFailIf(t, view == nil || view.Deduplicated, "expected fresh attach view, got %+v", view)

	foundMount := false
	for _, m := range view.Mounts {
		if m.NodeID == "Luks-MacBook-Pro" && m.Online && filepath.Clean(m.Path) == filepath.Clean(realRepoB) {
			foundMount = true
			break
		}
	}
	tbFailIf(t, !foundMount, "expected ProjectView.Mounts to contain online mount for Luks-MacBook-Pro at %s, got %+v", realRepoB, view.Mounts)

	// Verify Hub B persisted the bound workspace locally.
	hubBWorkspaces := hubB.snapshotLocalWorkspaces()
	persistedOnB := false
	for _, ws := range hubBWorkspaces {
		if ws.ProjectID == "mesh-demo" && evalCleanPath(ws.Path) == evalCleanPath(realRepoB) {
			persistedOnB = true
			break
		}
	}
	tbFailIf(t, !persistedOnB, "expected hubB local workspaces to persist mesh-demo mount, got %+v", hubBWorkspaces)

	// Re-attaching the same path deduplicates cleanly.
	dedupView, err := hubA.AttachProject(ctx, "mesh-demo", ProjectAttachRequest{
		NodeID: "Luks-MacBook-Pro",
		Path:   realRepoB,
	})
	tbFailIf(t, err != nil, "duplicate AttachProject over QUIC Mesh failed: %v", err)
	tbFailIf(t, !dedupView.Deduplicated, "expected duplicate AttachProject to be marked Deduplicated")

	// 2. probeMountTarget over QUIC Mesh.
	probe, existingProjID, err := hubA.probeMountTarget(ctx, "Luks-MacBook-Pro", "", realRepoB)
	tbFailIf(t, err != nil, "probeMountTarget over QUIC Mesh failed: %v", err)
	tbFailIf(t, probe == nil || !probe.IsGit || evalCleanPath(probe.RepoRoot) != evalCleanPath(realRepoB), "unexpected probe result: %+v", probe)
	tbFailIf(t, existingProjID != "mesh-demo", "expected existingProjID=mesh-demo, got %q", existingProjID)

	// 3. GetProjectContext over QUIC Mesh.
	pctx, err := hubA.GetProjectContext(ctx, ProjectContextRequest{
		ProjectID: "mesh-demo",
		NodeID:    "Luks-MacBook-Pro",
	})
	tbFailIf(t, err != nil, "GetProjectContext over QUIC Mesh failed: %v", err)
	tbFailIf(t, pctx == nil || len(pctx.Instructions) == 0, "expected remote AGENTS.md instruction in ProjectContext, got %+v", pctx)
	foundAgentsRule := false
	for _, ins := range pctx.Instructions {
		if strings.Contains(ins.Content, "Always run go test before commit.") {
			foundAgentsRule = true
			break
		}
	}
	tbFailIf(t, !foundAgentsRule, "expected AGENTS.md content from hubB in ProjectContext: %+v", pctx.Instructions)

	// 4. SyncProject over QUIC Mesh.
	syncResp, err := hubA.SyncProject(ctx, "mesh-demo", ProjectSyncRequest{
		NodeIDs:   []string{"Luks-MacBook-Pro"},
		Direction: "both",
	})
	tbFailIf(t, err != nil, "SyncProject over QUIC Mesh failed: %v", err)
	tbFailIf(t, len(syncResp.Nodes) != 1 || !syncResp.Nodes[0].OK, "unexpected SyncProject nodes result: %+v", syncResp.Nodes)

	// 5. prepareTaskProjectHandoff over QUIC Mesh.
	handoff, err := hubA.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
		ProjectID: "mesh-demo",
		DeviceID:  "Luks-MacBook-Pro",
	})
	tbFailIf(t, err != nil, "prepareTaskProjectHandoff over QUIC Mesh failed: %v", err)
	tbFailIf(t, evalCleanPath(handoff.Workdir) != evalCleanPath(realRepoB), "unexpected handoff workdir: %q", handoff.Workdir)

	// 6. CheckoutProject over QUIC Mesh (cloning from hubB's local mirror populated during attach/sync).
	checkoutDir := filepath.Join(realRootB, "checked-out-copy")
	regWS := false
	coResp, err := hubA.CheckoutProject(ctx, "mesh-demo", ProjectCheckoutRequest{
		NodeID:            "Luks-MacBook-Pro",
		TargetDir:         checkoutDir,
		RegisterWorkspace: &regWS,
	})
	tbFailIf(t, err != nil, "CheckoutProject over QUIC Mesh failed: %v", err)
	tbFailIf(t, coResp == nil || evalCleanPath(coResp.TargetDir) != evalCleanPath(checkoutDir), "unexpected checkout response: %+v", coResp)

	// 6b. CheckoutProject & AttachProject outside hubB's configured Workspaces must be rejected and never escalate Workspaces.
	outsideDir := t.TempDir()
	wsBefore := len(hubB.snapshotLocalWorkspaces())
	if _, err := hubA.CheckoutProject(ctx, "mesh-demo", ProjectCheckoutRequest{
		NodeID:    "Luks-MacBook-Pro",
		TargetDir: filepath.Join(outsideDir, "escaped-copy"),
	}); err == nil || !strings.Contains(err.Error(), "outside authorized workspaces") {
		t.Fatalf("expected CheckoutProject outside workspaces to be rejected, got %v", err)
	}
	if _, err := hubA.AttachProject(ctx, "mesh-demo", ProjectAttachRequest{
		NodeID: "Luks-MacBook-Pro",
		Path:   outsideDir,
	}); err == nil || !strings.Contains(err.Error(), "outside authorized workspaces") {
		t.Fatalf("expected AttachProject outside workspaces to be rejected, got %v", err)
	}
	tbFailIf(t, len(hubB.snapshotLocalWorkspaces()) != wsBefore, "outside project RPC escalated hubB Workspaces")

	// 7. Offline nodes still return ErrNodeOffline.
	if _, err := hubA.AttachProject(ctx, "mesh-demo", ProjectAttachRequest{
		NodeID: "ghost-offline-node",
		Path:   realRepoB,
	}); !errors.Is(err, ErrNodeOffline) {
		t.Fatalf("expected ErrNodeOffline for unknown node, got %v", err)
	}

	// Peer registered with zero addresses and no active connection is also offline.
	offlineID, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity failed: %v", err)
	hubA.RegisterDeviceMeshPeer("offline-mesh-peer", offlineID.PeerID)
	if _, err := hubA.AttachProject(ctx, "mesh-demo", ProjectAttachRequest{
		NodeID: "offline-mesh-peer",
		Path:   realRepoB,
	}); !errors.Is(err, ErrNodeOffline) {
		t.Fatalf("expected ErrNodeOffline for unreachable mesh peer without addrs, got %v", err)
	}

	// Ensure no legacy WS nodes were needed at any point.
	tbFailIf(t, len(hubA.Nodes().List()) != 0, "expected 0 legacy WS nodes after pure-QUIC project RPCs, got %d", len(hubA.Nodes().List()))
}

func TestHubMeshProjectRPCSecurityPolicies(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	enabled := true
	rootB := t.TempDir()
	realRootB, err := filepath.EvalSymlinks(rootB)
	if err != nil {
		realRootB = rootB
	}
	realRepoB := filepath.Join(realRootB, "repo-b")
	tbMust(t, os.MkdirAll(realRepoB, 0o755))
	runGitForE2E(t, realRepoB, "init", "--initial-branch=main")
	tbMust(t, os.WriteFile(filepath.Join(realRepoB, "file.txt"), []byte("hello\n"), 0o644))
	runGitForE2E(t, realRepoB, "add", "file.txt")
	runGitForE2E(t, realRepoB, "commit", "-m", "init")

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
			Permissions: []string{node.PermExec}, // missing PermFiles
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
		cfg.Projects = []project.ProjectConfig{{ID: "sec-proj", Name: "Sec Proj"}}
	})

	hubA.RegisterDeviceMeshPeer("hub-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	// 1. Missing PermFiles on hubB must deny project_attach.
	if _, err := hubA.AttachProject(ctx, "sec-proj", ProjectAttachRequest{NodeID: "hub-b", Path: realRepoB}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission") {
		t.Fatalf("expected permission denial when PermFiles is disabled on hubB, got %v", err)
	}

	// 2. client_only peer on hubB must deny project_attach even if PermFiles is set.
	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{node.PermFiles}
	hubB.cfg.Node.PriorityTier = protocol.PeerPriorityClientOnly
	hubB.lanesMu.Unlock()
	if _, err := hubA.AttachProject(ctx, "sec-proj", ProjectAttachRequest{NodeID: "hub-b", Path: realRepoB}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "client_only") {
		t.Fatalf("expected client_only denial on hubB, got %v", err)
	}

	// 3. Path traversal must be rejected.
	hubB.lanesMu.Lock()
	hubB.cfg.Node.PriorityTier = protocol.PeerPriorityStandard
	hubB.lanesMu.Unlock()
	if _, err := hubA.AttachProject(ctx, "sec-proj", ProjectAttachRequest{NodeID: "hub-b", Path: realRepoB + "/../escape"}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "traversal") {
		t.Fatalf("expected path traversal rejection, got %v", err)
	}

	// 4. Revoked peer on hubB must fail closed.
	hubB.RevokeMeshPeer(hubA.MeshNode().PeerID())
	if _, err := hubA.AttachProject(ctx, "sec-proj", ProjectAttachRequest{NodeID: "hub-b", Path: realRepoB}); err == nil {
		t.Fatal("expected revoked peer project_attach to fail closed")
	}
}

func TestHubMeshProjectAttachMultiRootAndMismatch(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	enabled := true
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		realTmp = tmp
	}
	multiRepo := filepath.Join(realTmp, "multi-repo")
	origRoot, _ := makeHubMultiRootRepo(t, multiRepo)
	unrelatedRepo := filepath.Join(realTmp, "unrelated-repo")
	initHubTestRepo(t, unrelatedRepo, "other.txt", "other\n")

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "mesh-b",
			Name:        "Mesh B",
			Permissions: []string{node.PermFiles},
			Workspaces:  []config.NodeWorkspaceConfig{{ID: "ws-root", Name: "Root", Path: realTmp}},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "mesh-a", Name: "Mesh A", Permissions: []string{node.PermFiles}}
		cfg.Projects = []project.ProjectConfig{{ID: "mesh-multi", Name: "Mesh Multi", RootCommit: origRoot}}
	})

	hubA.RegisterDeviceMeshPeer("mesh-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("mesh-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	// 1. Multi-root repo where origRoot is second-parent root -> attach over mesh succeeds.
	view, err := hubA.AttachProject(ctx, "mesh-multi", ProjectAttachRequest{NodeID: "mesh-b", Path: multiRepo})
	tbFailIf(t, err != nil, "mesh AttachProject(multi-root) failed: %v", err)
	tbFailIf(t, view == nil || view.Config.RootCommit != origRoot, "unexpected mesh attach view: %+v", view)

	hubBWorkspaces := hubB.snapshotLocalWorkspaces()
	foundMulti := false
	for _, ws := range hubBWorkspaces {
		if ws.ProjectID == "mesh-multi" && ws.RootCommit == origRoot {
			foundMulti = true
			break
		}
	}
	tbFailIf(t, !foundMulti, "expected mesh-b persisted workspace RootCommit=%s, got %+v", origRoot, hubBWorkspaces)

	// 2. Unrelated repo -> fails with ErrRootCommitMismatch.
	if _, err := hubA.AttachProject(ctx, "mesh-multi", ProjectAttachRequest{NodeID: "mesh-b", Path: unrelatedRepo}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch over mesh for unrelated repo, got %v", err)
	}
}

func BenchmarkWriteMeshProjectRPCFrame(b *testing.B) {
	req := MeshProjectRPCRequest{
		Action: "project_probe",
		Args:   []byte(`{"path":"/tmp/demo-repo","includeInstructions":true}`),
	}
	var sink discardWriter
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeMeshProjectRPCFrame(&sink, req); err != nil {
			b.Fatal(err)
		}
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
