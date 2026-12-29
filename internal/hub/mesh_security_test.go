package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHubMeshUntrustedPeerRejectedAcrossAllStreams(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-allowed")
	tbMust(t, os.MkdirAll(wsAllowed, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node: &config.NodeConfig{
			ID:           "host-sec",
			Name:         "Host Sec",
			PriorityTier: protocol.PeerPriorityStandard,
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermAgent},
			Workspaces:   []config.NodeWorkspaceConfig{{ID: "proj-a", Name: "Project A", Path: wsAllowed}},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	unknownID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	unknownNode, err := mesh.NewNode(mesh.NodeConfig{Identity: unknownID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = unknownNode.Close() }()

	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	tbMust(t, err)
	unknownNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))

	if h.IsMeshPeerTrusted(unknownID.PeerID) {
		t.Fatalf("expected unknown peer %s to be untrusted", unknownID.PeerID)
	}

	// 1. Direct authorizer checks must all reject the untrusted peer with ErrMeshPolicyDenied.
	if _, err := h.authorizeMeshSSH(unknownID.PeerID, mesh.SSHAuthReq{User: "pebble", Workspace: "proj-a"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("authorizeMeshSSH expected ErrMeshPolicyDenied, got %v", err)
	}
	if _, err := h.authorizeMeshGitPack(unknownID.PeerID, eventlog.GitPackAuthReq{Workspace: "proj-a"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("authorizeMeshGitPack expected ErrMeshPolicyDenied, got %v", err)
	}
	if _, err := h.authorizeMeshAgentTurn(unknownID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsAllowed}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("authorizeMeshAgentTurn expected ErrMeshPolicyDenied, got %v", err)
	}
	if err := h.authorizeMeshEmbedding(unknownID.PeerID, execplane.MeshEmbedRequest{Model: "embeddinggemma-300m"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("authorizeMeshEmbedding expected ErrMeshPolicyDenied, got %v", err)
	}

	// 2. Live QUIC StreamSSH dial from an unknown peer must fail closed.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if cli, err := mesh.DialSSH(ctx, unknownNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble", Workspace: "proj-a"}); err == nil {
		_ = cli.Close()
		t.Fatal("expected live DialSSH from unknown peer to fail closed")
	}

	// 3. Pairing via an active DeviceToken makes the peer trusted; revoking flips it back to untrusted.
	tbMust(t, h.UpsertDeviceToken(config.DeviceTokenConfig{
		ID:         "dev_test_1",
		Name:       "Paired Laptop",
		DeviceName: "Paired Laptop",
		PeerID:     unknownID.PeerID.String(),
		Platform:   "darwin",
		TokenHash:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Scopes:     []string{"admin"},
		Revoked:    false,
	}))
	if !h.IsMeshPeerTrusted(unknownID.PeerID) {
		t.Fatalf("expected peer with active DeviceToken to be trusted")
	}
	if _, err := h.authorizeMeshSSH(unknownID.PeerID, mesh.SSHAuthReq{User: "pebble", Workspace: "proj-a"}); err != nil {
		t.Fatalf("expected paired peer SSH to succeed, got %v", err)
	}
	if _, ok, err := h.RevokeDeviceToken("dev_test_1"); err != nil || !ok {
		t.Fatalf("RevokeDeviceToken failed: ok=%v err=%v", ok, err)
	}
	if h.IsMeshPeerTrusted(unknownID.PeerID) {
		t.Fatalf("expected revoked DeviceToken peer to be untrusted")
	}
	if _, err := h.authorizeMeshSSH(unknownID.PeerID, mesh.SSHAuthReq{User: "pebble", Workspace: "proj-a"}); !errors.Is(err, ErrMeshPolicyDenied) {
		t.Fatalf("expected revoked peer SSH to fail closed, got %v", err)
	}
}

func TestHubMeshAgentTurnWorkdirAuthorization(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-allowed")
	wsOutside := filepath.Join(tmp, "ws-outside")
	tbMust(t, os.MkdirAll(wsAllowed, 0o755))
	tbMust(t, os.MkdirAll(wsOutside, 0o755))

	store, err := state.NewStore(filepath.Join(tmp, "state", "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "state", "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node: &config.NodeConfig{
			ID:           "host-auth",
			Name:         "Host Auth",
			PriorityTier: protocol.PeerPriorityStandard,
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermAgent},
			Workspaces:   []config.NodeWorkspaceConfig{{ID: "proj-a", Name: "Project A", Path: wsAllowed}},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	peerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("peer-trusted", peerID.PeerID)

	// 1. Empty workspaceId/workdir/worktreePath must explicitly use an isolated scratch dir (never fall back to workspaces[0] or caller Bot.Workspace).
	pol, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		Bot: config.BotConfig{ID: "ops", Workspace: "/Users/caller/nonexistent/workspace"},
	})
	tbFailIf(t, err != nil, "expected empty-param turn to succeed with scratch dir, got err=%v", err)
	tbFailIf(t, !pol.UseScratchDir || pol.AllowedWorkdir != "", "expected UseScratchDir=true and AllowedWorkdir=\"\", got %+v", pol)

	// 2. Managed worktree under stateDir/worktrees is allowed when TaskID matches the worktree entry.
	managedWT := filepath.Join(h.stateDir(), "worktrees", "tsk_wt_1")
	tbMust(t, os.MkdirAll(managedWT, 0o755))
	realWT, err := filepath.EvalSymlinks(managedWT)
	tbMust(t, err)
	polWT, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		TaskID:       "tsk_wt_1",
		WorktreePath: managedWT,
	})
	tbFailIf(t, err != nil, "expected managed worktree path with matching TaskID to succeed, got err=%v", err)
	tbFailIf(t, polWT.AllowedWorkdir != realWT, "expected AllowedWorkdir=%q, got %q", realWT, polWT.AllowedWorkdir)

	// 2b. Cross-task worktree mount (wrong TaskID or missing TaskID without workspace ownership) must be rejected.
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		TaskID:       "tsk_other",
		WorktreePath: managedWT,
	}); err == nil {
		t.Fatalf("expected cross-task worktree mount to be rejected")
	}
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		WorktreePath: managedWT,
	}); err == nil {
		t.Fatalf("expected unowned worktree mount without TaskID/workspace to be rejected")
	}

	// 2c. WorkspaceID + relative workdir must join with allowedRoot and enforce containment.
	subDir := filepath.Join(wsAllowed, "sub", "pkg")
	tbMust(t, os.MkdirAll(subDir, 0o755))
	realSub, err := filepath.EvalSymlinks(subDir)
	tbMust(t, err)
	polSub, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		WorkspaceID: "proj-a",
		Workdir:     filepath.Join("sub", "pkg"),
	})
	tbFailIf(t, err != nil, "expected relative workdir under workspaceId to succeed, got err=%v", err)
	tbFailIf(t, polSub.AllowedWorkdir != realSub, "expected AllowedWorkdir=%q, got %q", realSub, polSub.AllowedWorkdir)
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		WorkspaceID: "proj-a",
		Workdir:     "../ws-outside",
	}); err == nil {
		t.Fatalf("expected escaping relative workdir under workspaceId to be rejected")
	}

	// 2d. authorizeMeshGitPack must reject empty Workspace.
	if _, err := h.authorizeMeshGitPack(peerID.PeerID, eventlog.GitPackAuthReq{Workspace: ""}); err == nil {
		t.Fatalf("expected authorizeMeshGitPack to reject empty workspace")
	}

	// 3. Unmanaged worktree path outside stateDir must be rejected.
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{TaskID: "tsk_wt_1", WorktreePath: wsOutside}); err == nil {
		t.Fatalf("expected unmanaged worktreePath %q to be rejected", wsOutside)
	}

	// 4. Unauthorized workdir: allowed in unrestricted auto mode, rejected when RestrictWorkspaces=true or mode=ask.
	realOutside, err := filepath.EvalSymlinks(wsOutside)
	tbMust(t, err)
	if polOpen, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsOutside, PermissionMode: config.PermissionModeAuto}); err != nil || polOpen.AllowedWorkdir != realOutside {
		t.Fatalf("expected unrestricted auto workdir %q to be allowed, got pol=%+v err=%v", realOutside, polOpen, err)
	}
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsOutside, PermissionMode: config.PermissionModeAsk}); err == nil {
		t.Fatalf("expected unauthorized workdir %q to be rejected in ask mode", wsOutside)
	}
	h.lanesMu.Lock()
	h.cfg.Node.RestrictWorkspaces = true
	h.lanesMu.Unlock()
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsOutside}); err == nil {
		t.Fatalf("expected unauthorized workdir %q to be rejected when RestrictWorkspaces=true", wsOutside)
	}

	// 5. When no authorized workspaces are configured, empty request still uses isolated scratch dir (never leaks host paths), while explicit workdir fails closed.
	h.lanesMu.Lock()
	h.cfg.Node.Workspaces = nil
	h.lanesMu.Unlock()
	polEmpty, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		Bot: config.BotConfig{ID: "ops", Workspace: "/Users/caller/nonexistent/workspace"},
	})
	tbFailIf(t, err != nil || !polEmpty.UseScratchDir || polEmpty.AllowedWorkdir != "", "expected empty request without workspaces to use scratch dir, got policy=%+v err=%v", polEmpty, err)
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsAllowed}); err == nil {
		t.Fatalf("expected explicit workdir without configured workspaces to fail closed")
	}
}
