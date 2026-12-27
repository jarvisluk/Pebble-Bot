package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/mcp"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func assertProjectForbiddenErr(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected project_forbidden error, got nil", label)
	}
	if code := project.ErrorCode(err); code != "project_forbidden" {
		t.Fatalf("%s: error code = %q (err=%v), want project_forbidden", label, code, err)
	}
	if !errors.Is(err, ErrProjectForbidden) {
		t.Fatalf("%s: expected errors.Is(err, ErrProjectForbidden), got %v", label, err)
	}
}

func TestScopedBotProjectAuthorizationAllEntrypoints(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		realTmp = tmp
	}
	alphaRepo := filepath.Join(realTmp, "repo-alpha")
	betaRepo := filepath.Join(realTmp, "repo-beta")
	betaSubDir := filepath.Join(betaRepo, "nested", "pkg")
	initHubTestRepo(t, alphaRepo, "AGENTS.md", "alpha rules\n")
	initHubTestRepo(t, betaRepo, "AGENTS.md", "beta top secret rules\n")
	tbMust(t, os.MkdirAll(betaSubDir, 0o755))

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Bots = append(cfg.Bots, config.BotConfig{
			ID:              "qa-alpha",
			Name:            "QA Alpha",
			Harness:         "codex",
			AllowedProjects: []string{"alpha", "alpha-unmounted"},
		})
	})

	alphaView, err := h.AddProject(ctx, ProjectCreateRequest{
		ID:           "alpha",
		Name:         "Alpha",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: alphaRepo},
	})
	tbFailIf(t, err != nil || alphaView == nil, "AddProject alpha failed: %v", err)
	alphaRemoteOnlyView, err := h.AddProject(ctx, ProjectCreateRequest{
		ID:   "alpha-unmounted",
		Name: "Alpha Unmounted",
	})
	tbFailIf(t, err != nil || alphaRemoteOnlyView == nil, "AddProject alpha-unmounted failed: %v", err)
	betaView, err := h.AddProject(ctx, ProjectCreateRequest{
		ID:           "beta",
		Name:         "Beta",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: betaRepo},
	})
	tbFailIf(t, err != nil || betaView == nil, "AddProject beta failed: %v", err)

	var alphaWSID, betaWSID string
	for _, ws := range h.snapshotLocalWorkspaces() {
		switch ws.ProjectID {
		case "alpha":
			alphaWSID = ws.ID
		case "beta":
			betaWSID = ws.ID
		}
	}
	tbFailIf(t, alphaWSID == "" || betaWSID == "", "expected local workspace IDs for alpha (%q) and beta (%q)", alphaWSID, betaWSID)

	// Register an offline remote peer workspace for beta to verify pre-RPC authorization
	// blocks forbidden remote workspaceId/path lookups BEFORE returning ErrNodeOffline.
	h.SetPeerProjectWorkspaces("remote-peer-beta", "Remote Peer Beta", false, []cluster.PeerWorkspace{
		{ID: "ws-beta-remote", Name: "beta", Path: "/remote/repos/beta", ProjectID: "beta"},
	})

	contexts := []struct {
		name string
		ctx  context.Context
	}{
		{
			name: "ProjectAccessPolicy",
			ctx: WithProjectAccessPolicy(ctx, ProjectAccessPolicy{
				CallerBotID: "qa-alpha",
				AllowProject: func(projectID string) bool {
					return config.AllowedProjectsPermit([]string{"alpha", "alpha-unmounted"}, projectID)
				},
			}),
		},
		{
			name: "WithProjectAccessFilter",
			ctx: WithProjectAccessFilter(ctx, func(projectID string) bool {
				return config.AllowedProjectsPermit([]string{"alpha", "alpha-unmounted"}, projectID)
			}),
		},
		{
			name: "WithCallerBotID",
			ctx:  WithCallerBotID(ctx, "qa-alpha"),
		},
	}

	for _, tc := range contexts {
		t.Run(tc.name, func(t *testing.T) {
			list, err := h.ListProjects(tc.ctx)
			tbFailIf(t, err != nil, "ListProjects: %v", err)
			tbFailIf(t, len(list) != 2, "expected filtered list of 2 allowed projects, got %+v", list)
			for _, item := range list {
				tbFailIf(t, item.Config.ID == "beta", "beta must not appear in filtered ListProjects")
			}

			_, err = h.GetProject(tc.ctx, "beta")
			assertProjectForbiddenErr(t, "GetProject(beta)", err)

			_, err = h.GetProject(tc.ctx, "non-existent")
			assertProjectForbiddenErr(t, "GetProject(non-existent)", err)

			newName := "Hacked"
			_, err = h.UpdateProject(tc.ctx, "beta", ProjectUpdateRequest{Name: &newName})
			assertProjectForbiddenErr(t, "UpdateProject(beta)", err)

			err = h.RemoveProject(tc.ctx, "beta", false)
			assertProjectForbiddenErr(t, "RemoveProject(beta)", err)

			_, err = h.AttachProject(tc.ctx, "beta", ProjectAttachRequest{NodeID: "local", Path: betaRepo})
			assertProjectForbiddenErr(t, "AttachProject(beta)", err)

			_, err = h.CheckoutProject(tc.ctx, "beta", ProjectCheckoutRequest{NodeID: "local", TargetDir: filepath.Join(realTmp, "co-"+tc.name)})
			assertProjectForbiddenErr(t, "CheckoutProject(beta)", err)

			_, err = h.SyncProject(tc.ctx, "beta", ProjectSyncRequest{Direction: "fetch"})
			assertProjectForbiddenErr(t, "SyncProject(beta)", err)

			_, err = h.GetProjectStatus(tc.ctx, "beta")
			assertProjectForbiddenErr(t, "GetProjectStatus(beta)", err)

			_, _, err = h.GetProjectLog(tc.ctx, "beta", "", 5)
			assertProjectForbiddenErr(t, "GetProjectLog(beta)", err)

			_, err = h.GetProjectDiff(tc.ctx, "beta", "a", "b", 1024)
			assertProjectForbiddenErr(t, "GetProjectDiff(beta)", err)

			_, err = h.AddProject(tc.ctx, ProjectCreateRequest{ID: "beta", Name: "Beta"})
			assertProjectForbiddenErr(t, "AddProject(beta)", err)

			_, err = h.AddProject(tc.ctx, ProjectCreateRequest{
				InitialMount: &ProjectInitialMount{NodeID: "local", Path: betaRepo},
			})
			assertProjectForbiddenErr(t, "AddProject(dedup beta)", err)

			// GetProjectContext by projectId, workspaceId-only, path-only, subdir path-only, and remote workspaceId/path-only.
			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "beta"})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=beta)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{WorkspaceID: betaWSID})
			assertProjectForbiddenErr(t, "GetProjectContext(workspaceId-only beta)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{Path: betaRepo})
			assertProjectForbiddenErr(t, "GetProjectContext(path-only beta)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{Path: betaSubDir})
			assertProjectForbiddenErr(t, "GetProjectContext(subdir path-only beta)", err)

			// Remote peer is offline: pre-RPC authorization MUST return project_forbidden (not ErrNodeOffline).
			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{NodeID: "remote-peer-beta", WorkspaceID: "ws-beta-remote"})
			assertProjectForbiddenErr(t, "GetProjectContext(remote workspaceId-only beta)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{NodeID: "remote-peer-beta", Path: "/remote/repos/beta/sub/dir"})
			assertProjectForbiddenErr(t, "GetProjectContext(remote path-only beta)", err)

			// Combination bypass checks: authorized projectId paired with forbidden workspaceId/path MUST fail.
			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", NodeID: "local", WorkspaceID: "non-matching-ws", Path: betaRepo})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + local + mismatched ws + beta path)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", NodeID: "local", Path: betaSubDir})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + local + beta subdir)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha-unmounted", NodeID: "local", Path: betaRepo})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha-unmounted + local + beta path)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", NodeID: "local", WorkspaceID: betaWSID})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + local + beta workspaceId)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", WorkspaceID: betaWSID})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + auto + beta workspaceId)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", NodeID: "remote-peer-beta", WorkspaceID: "ws-beta-remote"})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + remote + beta workspaceId)", err)

			_, err = h.GetProjectContext(tc.ctx, ProjectContextRequest{ProjectID: "alpha", NodeID: "remote-peer-beta", Path: "/remote/repos/beta/sub"})
			assertProjectForbiddenErr(t, "GetProjectContext(projectId=alpha + remote + beta path)", err)

			// SetBotProjectFocus must enforce caller policy even when targeting an unrestricted bot.
			unrestrictedBotID := h.cfg.Bots[0].ID
			_, err = h.SetBotProjectFocus(tc.ctx, unrestrictedBotID, SetBotProjectFocusRequest{Target: "beta", Scope: ProjectFocusScopeSession})
			assertProjectForbiddenErr(t, "SetBotProjectFocus(unrestricted bot -> beta)", err)

			focusRes, err := h.SetBotProjectFocus(tc.ctx, unrestrictedBotID, SetBotProjectFocusRequest{Target: "alpha", Scope: ProjectFocusScopeSession})
			tbFailIf(t, err != nil || focusRes.EffectiveTarget != "alpha", "SetBotProjectFocus(unrestricted bot -> alpha): %v", err)

			// prepareTaskProjectHandoff must enforce project_forbidden.
			_, err = h.prepareTaskProjectHandoff(tc.ctx, taskProjectHandoffRequest{ProjectID: "beta", DeviceID: "local"})
			assertProjectForbiddenErr(t, "prepareTaskProjectHandoff(beta)", err)

			// Allowed project alpha succeeds across read/sync/context/handoff.
			gotAlpha, err := h.GetProject(tc.ctx, "alpha")
			tbFailIf(t, err != nil || gotAlpha == nil || gotAlpha.Config.ID != "alpha", "GetProject(alpha): %v", err)

			pctxWS, err := h.GetProjectContext(tc.ctx, ProjectContextRequest{WorkspaceID: alphaWSID})
			tbFailIf(t, err != nil || pctxWS == nil || pctxWS.ProjectID != "alpha", "GetProjectContext(workspaceId alpha): %v", err)

			pctxPath, err := h.GetProjectContext(tc.ctx, ProjectContextRequest{Path: alphaRepo})
			tbFailIf(t, err != nil || pctxPath == nil || pctxPath.ProjectID != "alpha", "GetProjectContext(path alpha): %v", err)

			handoffRes, err := h.prepareTaskProjectHandoff(tc.ctx, taskProjectHandoffRequest{ProjectID: "alpha", DeviceID: "local"})
			tbFailIf(t, err != nil || handoffRes == nil || evalCleanPath(handoffRes.Workdir) != evalCleanPath(alphaRepo), "prepareTaskProjectHandoff(alpha): %v", err)
		})
	}

	// Verify AllowOp policy enforcement.
	readOnlyCtx := WithProjectAccessPolicy(ctx, ProjectAccessPolicy{
		AllowOp: func(op ProjectOp) bool {
			return op == ProjectOpRead || op == ProjectOpList || op == ProjectOpContext
		},
	})
	if _, err := h.GetProject(readOnlyCtx, "alpha"); err != nil {
		t.Fatalf("readOnlyCtx GetProject(alpha) unexpected error: %v", err)
	}
	if _, err := h.SyncProject(readOnlyCtx, "alpha", ProjectSyncRequest{Direction: "fetch"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("readOnlyCtx SyncProject(alpha) expected ErrForbidden, got %v", err)
	}
	if err := h.RemoveProject(readOnlyCtx, "alpha", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("readOnlyCtx RemoveProject(alpha) expected ErrForbidden, got %v", err)
	}
}

func TestProjectCrossNodePermissionSymmetry(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		realTmp = tmp
	}
	repoB := filepath.Join(realTmp, "repo-b")
	initHubTestRepo(t, repoB, "AGENTS.md", "remote repo b rules\n")
	repoWS := filepath.Join(realTmp, "repo-ws")
	initHubTestRepo(t, repoWS, "AGENTS.md", "ws repo rules\n")

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	enabled := true
	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "mesh-peer-b",
			Name:        "Mesh Peer B",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-mesh-b", Name: "sym", Path: repoB, IsGit: true, ProjectID: "sym-proj"},
			},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "hub-a",
			Name:        "Hub A",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "sym-proj", Name: "Sym Proj"}}
	})

	hubA.RegisterDeviceMeshPeer("mesh-peer-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetPeerProjectWorkspaces("mesh-peer-b", "Mesh Peer B", true, []cluster.PeerWorkspace{
		{ID: "ws-mesh-b", Name: "sym", Path: repoB, ProjectID: "sym-proj"},
	})
	// Pre-warm hubB's local MCP catalog cache with an empty snapshot so ActionMCPCatalog
	// tests never spawn host stdio MCP servers under parallel -race runs.
	if c := hubB.mcpCatalogCache(); c != nil {
		c.mu.Lock()
		c.local = mcpCatalogCacheEntry{
			entries:   []mcp.RemoteMCPToolEntry{},
			fetchedAt: time.Now(),
			policyKey: mcpPolicyCacheKey(nil, nil),
		}
		c.mu.Unlock()
	}

	// --- Part 1: Legacy WS Node missing PermFiles & client_only ---
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		hubA.Nodes().ServeWS(r.Context(), c)
	}))
	defer wsSrv.Close()

	wsNoFiles := node.NewAgent(node.AgentOptions{
		NodeID:      "ws-no-files",
		Name:        "WS No Files",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermExec}, // missing PermFiles
		Workspaces:  []node.NodeWorkspace{{ID: "ws-nf", Name: "sym", Path: repoWS, IsGit: true, ProjectID: "sym-proj"}},
		Enabled:     true,
	})
	defer wsNoFiles.Close()

	wsClientOnly := node.NewAgent(node.AgentOptions{
		NodeID:       "ws-client-only",
		Name:         "WS Client Only",
		BaseURL:      wsSrv.URL,
		PriorityTier: protocol.PeerPriorityClientOnly,
		Permissions:  []string{node.PermFiles},
		Workspaces:   []node.NodeWorkspace{{ID: "ws-co", Name: "sym", Path: repoWS, IsGit: true, ProjectID: "sym-proj"}},
		Enabled:      true,
	})
	defer wsClientOnly.Close()

	waitConnected := func(id string) {
		t.Helper()
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for {
			if info, ok := hubA.Nodes().Get(id); ok && info.Connected && !info.Reconnecting {
				return
			}
			select {
			case <-ticker.C:
			case <-timeout.C:
				t.Fatalf("WS node %s did not connect within timeout", id)
			}
		}
	}
	waitConnected("ws-no-files")
	waitConnected("ws-client-only")

	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "ws-no-files", Path: repoWS}); !errors.Is(err, ErrMeshPolicyDenied) || !strings.Contains(strings.ToLower(err.Error()), "permission") {
		t.Fatalf("WS node missing PermFiles expected ErrMeshPolicyDenied(permission), got %v", err)
	}
	if _, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "sym-proj", NodeID: "ws-no-files"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("WS node missing PermFiles GetProjectContext expected ErrMeshPolicyDenied, got %v", err)
	}
	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "ws-client-only", Path: repoWS}); !errors.Is(err, ErrMeshPolicyDenied) || !strings.Contains(strings.ToLower(err.Error()), "client_only") {
		t.Fatalf("WS client_only node expected ErrMeshPolicyDenied(client_only), got %v", err)
	}

	// --- Part 2: Mesh Peer missing PermFiles (caller-side preflight blocks even though hubB allows) ---
	hubA.SetDeviceMeshCapability("mesh-peer-b", execplane.PeerCapability{
		PeerID:       "mesh-peer-b",
		Name:         "Mesh Peer B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermExec},
		PermsKnown:   true,
	})
	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "mesh-peer-b", Path: repoB}); !errors.Is(err, ErrMeshPolicyDenied) || !strings.Contains(strings.ToLower(err.Error()), "permission") {
		t.Fatalf("Mesh peer missing PermFiles expected caller-side ErrMeshPolicyDenied(permission), got %v", err)
	}
	if _, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "sym-proj", NodeID: "mesh-peer-b"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("Mesh peer missing PermFiles GetProjectContext expected ErrMeshPolicyDenied, got %v", err)
	}
	// Auto-routing GetProjectContext (no NodeID) must skip all ineligible nodes (ws-no-files, ws-client-only, mesh-peer-b without PermFiles).
	if _, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "sym-proj"}); err == nil {
		t.Fatal("expected auto-routing GetProjectContext to skip peers without PermFiles / client_only")
	}
	// MCP federation uses callRemoteNodeRPC with requiredPerm="" and MUST NOT be blocked by missing PermFiles!
	mcpRes, mcpErr := hubA.callRemoteNodeRPC(ctx, "mesh-peer-b", "", ActionMCPCatalog, nil, 5*time.Second)
	tbFailIf(t, mcpErr != nil || mcpRes == nil || !mcpRes.OK, "expected ActionMCPCatalog with requiredPerm=\"\" to succeed without PermFiles, got res=%+v err=%v", mcpRes, mcpErr)

	// --- Part 3: Mesh Peer explicit empty []string{} MUST fail closed ---
	hubA.SetDeviceMeshCapability("mesh-peer-b", execplane.PeerCapability{
		PeerID:       "mesh-peer-b",
		Name:         "Mesh Peer B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{}, // explicit empty slice (PermsKnown omitted)
	})
	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "mesh-peer-b", Path: repoB}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("Mesh peer with explicit []string{} expected fail-closed ErrMeshPolicyDenied, got %v", err)
	}
	// Post-JSON-roundtrip representation: Permissions=nil, PermsKnown=true MUST also fail closed.
	hubA.SetDeviceMeshCapability("mesh-peer-b", execplane.PeerCapability{
		PeerID:       "mesh-peer-b",
		Name:         "Mesh Peer B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  nil,
		PermsKnown:   true,
	})
	if _, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "sym-proj", NodeID: "mesh-peer-b"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("Mesh peer with PermsKnown=true & nil Permissions expected fail-closed ErrMeshPolicyDenied, got %v", err)
	}

	// --- Part 4: Mesh Peer client_only MUST fail closed (including empty requiredPerm) ---
	hubA.SetDeviceMeshCapability("mesh-peer-b", execplane.PeerCapability{
		PeerID:       "mesh-peer-b",
		Name:         "Mesh Peer B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityClientOnly,
		Permissions:  []string{node.PermFiles},
		PermsKnown:   true,
	})
	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "mesh-peer-b", Path: repoB}); !errors.Is(err, ErrMeshPolicyDenied) || !strings.Contains(strings.ToLower(err.Error()), "client_only") {
		t.Fatalf("Mesh peer client_only expected ErrMeshPolicyDenied(client_only), got %v", err)
	}
	if _, err := hubA.callRemoteNodeRPC(ctx, "mesh-peer-b", "", ActionMCPCatalog, nil, 5*time.Second); !errors.Is(err, ErrMeshPolicyDenied) || !strings.Contains(strings.ToLower(err.Error()), "client_only") {
		t.Fatalf("Mesh peer client_only ActionMCPCatalog expected ErrMeshPolicyDenied(client_only), got %v", err)
	}

	// --- Part 5: Legacy Mesh Peer (PermsKnown=false, Permissions=nil) delegates arbitration to remote authorizePeer ---
	hubA.SetDeviceMeshCapability("mesh-peer-b", execplane.PeerCapability{
		PeerID:       "mesh-peer-b",
		Name:         "Mesh Peer B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  nil,
		PermsKnown:   false,
	})
	// When remote hubB allows PermFiles, auto-routing GetProjectContext and explicit AttachProject succeed!
	pctx, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "sym-proj"})
	tbFailIf(t, err != nil || pctx == nil || len(pctx.Instructions) == 0, "legacy Mesh peer (PermsKnown=false) auto-routing GetProjectContext failed: %v", err)

	// When remote hubB denies PermFiles, caller lets RPC through and remote authorizePeerPerm rejects it.
	hubB.lanesMu.Lock()
	hubB.cfg.Node.Permissions = []string{node.PermExec}
	hubB.lanesMu.Unlock()
	if _, err := hubA.AttachProject(ctx, "sym-proj", ProjectAttachRequest{NodeID: "mesh-peer-b", Path: repoB}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission") {
		t.Fatalf("legacy Mesh peer with remote PermFiles disabled expected remote permission error, got %v", err)
	}
}

func TestGetProjectContextRemoteResolveDirRejectsCrossProjectPath(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		realTmp = tmp
	}
	betaMeshRepo := filepath.Join(realTmp, "remote-beta-mesh")
	betaMeshSub := filepath.Join(betaMeshRepo, "pkg", "secret")
	initHubTestRepo(t, betaMeshRepo, "AGENTS.md", "mesh beta secret\n")
	tbMust(t, os.MkdirAll(betaMeshSub, 0o755))

	betaWSRepo := filepath.Join(realTmp, "remote-beta-ws")
	betaWSSub := filepath.Join(betaWSRepo, "pkg", "secret")
	initHubTestRepo(t, betaWSRepo, "AGENTS.md", "ws beta secret\n")
	tbMust(t, os.MkdirAll(betaWSSub, 0o755))

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	enabled := true
	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "mesh-remote-b",
			Name:        "Mesh Remote B",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-beta-mesh", Name: "beta", Path: betaMeshRepo, IsGit: true, ProjectID: "beta"},
			},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "hub-a",
			Name:        "Hub A",
			Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
		}
		cfg.Projects = []project.ProjectConfig{
			{ID: "alpha", Name: "Alpha"},
			{ID: "beta", Name: "Beta"},
		}
	})

	// Register mesh peer WITHOUT populating hubA.meshPeerWorkspaces so the request reaches
	// hubB's localProjectNodeExecutor.resolveLocalDir directly.
	hubA.RegisterDeviceMeshPeer("mesh-remote-b", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("mesh-remote-b", execplane.PeerCapability{
		PeerID:       "mesh-remote-b",
		Name:         "Mesh Remote B",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermFiles},
		PermsKnown:   true,
	})

	alphaOnlyCtx := WithProjectAccessPolicy(ctx, ProjectAccessPolicy{
		AllowProject: func(projectID string) bool { return projectID == "alpha" },
	})

	if _, err := hubA.GetProjectContext(alphaOnlyCtx, ProjectContextRequest{
		ProjectID: "alpha",
		NodeID:    "mesh-remote-b",
		Path:      betaMeshRepo,
	}); err == nil {
		t.Fatal("expected remote Mesh peer resolveLocalDir to reject beta path for projectId=alpha")
	}
	if _, err := hubA.GetProjectContext(alphaOnlyCtx, ProjectContextRequest{
		ProjectID: "alpha",
		NodeID:    "mesh-remote-b",
		Path:      betaMeshSub,
	}); err == nil {
		t.Fatal("expected remote Mesh peer resolveLocalDir to reject beta subdir path for projectId=alpha")
	}
	if _, err := hubA.GetProjectContext(alphaOnlyCtx, ProjectContextRequest{
		ProjectID:   "alpha",
		NodeID:      "mesh-remote-b",
		WorkspaceID: "ws-beta-mesh",
	}); err == nil {
		t.Fatal("expected remote Mesh peer resolveLocalDir to reject beta workspaceId for projectId=alpha")
	}

	// Same check for Legacy WS node.Agent.resolveProjectDir directly.
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		hubA.Nodes().ServeWS(r.Context(), c)
	}))
	defer wsSrv.Close()

	wsAgent := node.NewAgent(node.AgentOptions{
		NodeID:      "ws-remote-b",
		Name:        "WS Remote B",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces:  []node.NodeWorkspace{{ID: "ws-beta-ws", Name: "beta", Path: betaWSRepo, IsGit: true, ProjectID: "beta"}},
		Enabled:     true,
	})
	defer wsAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := hubA.Nodes().Get("ws-remote-b")
		return ok && info.Connected && !info.Reconnecting
	}, "ws-remote-b connected")

	// Also exercise direct RPC to bypass Hub workspace cache and verify Agent.resolveProjectDir itself.
	if _, err := hubA.callNodeProjectContext(ctx, "ws-remote-b", node.ProjectContextArgs{ProjectID: "alpha", Path: betaWSRepo}); err == nil {
		t.Fatal("expected Legacy WS Agent.resolveProjectDir to reject beta path for projectId=alpha")
	}
	if _, err := hubA.callNodeProjectContext(ctx, "ws-remote-b", node.ProjectContextArgs{ProjectID: "alpha", Path: betaWSSub}); err == nil {
		t.Fatal("expected Legacy WS Agent.resolveProjectDir to reject beta subdir path for projectId=alpha")
	}
}

func TestOfflineLegacyWSNodeDoesNotShadowOnlineMeshPeerMounts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		realTmp = tmp
	}
	staleRepo := filepath.Join(realTmp, "stale-ws-repo")
	freshRepo := filepath.Join(realTmp, "fresh-mesh-repo")
	offlineOnlyRepo := filepath.Join(realTmp, "offline-only-repo")
	initHubTestRepo(t, staleRepo, "AGENTS.md", "stale ws rules\n")
	initHubTestRepo(t, freshRepo, "AGENTS.md", "fresh mesh rules\n")
	initHubTestRepo(t, offlineOnlyRepo, "AGENTS.md", "offline only rules\n")

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	enabled := true
	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "dual-node",
			Name:        "Dual Node",
			Permissions: []string{node.PermFiles, node.PermExec},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-fresh-mesh", Name: "fresh", Path: freshRepo, IsGit: true, ProjectID: "proj-mesh"},
			},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "hub-a",
			Name:        "Hub A",
			Permissions: []string{node.PermFiles, node.PermExec},
		}
		cfg.Projects = []project.ProjectConfig{
			{ID: "proj-mesh", Name: "Proj Mesh"},
			{ID: "proj-offline-ws", Name: "Proj Offline WS"},
		}
	})

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		hubA.Nodes().ServeWS(r.Context(), c)
	}))
	defer wsSrv.Close()

	// Connect dual-node over Legacy WS with stale workspace & NO PermFiles, plus an offline-only WS node.
	dualWS := node.NewAgent(node.AgentOptions{
		NodeID:      "dual-node",
		Name:        "Dual Node WS",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermExec}, // stale WS missing PermFiles
		Workspaces:  []node.NodeWorkspace{{ID: "ws-stale", Name: "stale", Path: staleRepo, IsGit: true, ProjectID: "proj-mesh"}},
		Enabled:     true,
	})
	offlineOnlyWS := node.NewAgent(node.AgentOptions{
		NodeID:      "offline-ws-only",
		Name:        "Offline WS Only",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces:  []node.NodeWorkspace{{ID: "ws-offline", Name: "off", Path: offlineOnlyRepo, IsGit: true, ProjectID: "proj-offline-ws"}},
		Enabled:     true,
	})

	waitForHubCondition(t, 5*time.Second, func() bool {
		a, okA := hubA.Nodes().Get("dual-node")
		b, okB := hubA.Nodes().Get("offline-ws-only")
		return okA && a.Connected && okB && b.Connected
	}, "WS nodes connected")

	// Disconnect both WS agents so their stale entries remain in hubA.Nodes() with Connected=false.
	dualWS.Close()
	offlineOnlyWS.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		a, okA := hubA.Nodes().Get("dual-node")
		b, okB := hubA.Nodes().Get("offline-ws-only")
		return okA && !a.Connected && okB && !b.Connected
	}, "WS nodes disconnected")

	// Now bring dual-node online over QUIC Mesh with fresh workspace and PermFiles enabled.
	hubA.RegisterDeviceMeshPeer("dual-node", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("dual-node", execplane.PeerCapability{
		PeerID:       "dual-node",
		Name:         "Dual Node",
		Online:       true,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermFiles, node.PermExec},
		PermsKnown:   true,
	})
	hubA.SetPeerProjectWorkspaces("dual-node", "Dual Node", true, []cluster.PeerWorkspace{
		{ID: "ws-fresh-mesh", Name: "fresh", Path: freshRepo, ProjectID: "proj-mesh"},
	})

	// 1. listProjectMounts must prefer the online Mesh peer mount & permissions over the offline WS record.
	mounts := hubA.listProjectMounts("proj-mesh")
	tbFailIf(t, len(mounts) != 1, "expected 1 mount for proj-mesh, got %+v", mounts)
	m := mounts[0]
	tbFailIf(t, m.Transport != projectNodeMeshPeer || !m.Online || m.WorkspaceID != "ws-fresh-mesh" || !m.Permits(node.PermFiles),
		"expected online Mesh mount ws-fresh-mesh with PermFiles, got %+v", m)

	// 2. findRemoteNodeWorkspaces must return the fresh Mesh workspace, not stale WS workspace.
	remoteWS := hubA.findRemoteNodeWorkspaces("dual-node")
	tbFailIf(t, len(remoteWS) != 1 || remoteWS[0].ID != "ws-fresh-mesh", "expected fresh Mesh workspace from findRemoteNodeWorkspaces, got %+v", remoteWS)

	// 3. Auto-routing GetProjectContext must use the online Mesh peer (fresh rules) rather than failing on stale WS permissions.
	pctx, err := hubA.GetProjectContext(ctx, ProjectContextRequest{ProjectID: "proj-mesh"})
	tbFailIf(t, err != nil || pctx == nil || !strings.Contains(pctx.FormatForCoordinator(), "fresh mesh rules"),
		"expected auto-routing GetProjectContext to fetch fresh mesh rules, got pctx=%+v err=%v", pctx, err)

	// 4. Offline WS node without any Mesh peer entry must still appear as offline fallback.
	offMounts := hubA.listProjectMounts("proj-offline-ws")
	tbFailIf(t, len(offMounts) != 1 || offMounts[0].Transport != projectNodeLegacyWS || offMounts[0].Online || offMounts[0].WorkspaceID != "ws-offline",
		"expected offline WS fallback mount, got %+v", offMounts)
	offWS := hubA.findRemoteNodeWorkspaces("offline-ws-only")
	tbFailIf(t, len(offWS) != 1 || offWS[0].ID != "ws-offline", "expected offline WS fallback from findRemoteNodeWorkspaces, got %+v", offWS)
}
