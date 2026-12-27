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
	realAllowed, err := filepath.EvalSymlinks(wsAllowed)
	tbMust(t, err)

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

	// 1. Empty workspaceId/workdir/worktreePath must fall back to remote default authorized workspace (never empty or caller Bot.Workspace).
	pol, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		Bot: config.BotConfig{ID: "ops", Workspace: "/Users/caller/nonexistent/workspace"},
	})
	tbFailIf(t, err != nil, "expected default workspace fallback to succeed, got err=%v", err)
	tbFailIf(t, pol.AllowedWorkdir != realAllowed, "expected AllowedWorkdir=%q, got %q", realAllowed, pol.AllowedWorkdir)

	// 2. Managed worktree under stateDir/worktrees is allowed even when workspaceId/workdir are empty.
	managedWT := filepath.Join(h.stateDir(), "worktrees", "tsk_wt_1")
	tbMust(t, os.MkdirAll(managedWT, 0o755))
	realWT, err := filepath.EvalSymlinks(managedWT)
	tbMust(t, err)
	polWT, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		WorktreePath: managedWT,
	})
	tbFailIf(t, err != nil, "expected managed worktree path to succeed, got err=%v", err)
	tbFailIf(t, polWT.AllowedWorkdir != realWT, "expected AllowedWorkdir=%q, got %q", realWT, polWT.AllowedWorkdir)

	// 3. Unmanaged worktree path outside stateDir must be rejected.
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{WorktreePath: wsOutside}); err == nil {
		t.Fatalf("expected unmanaged worktreePath %q to be rejected", wsOutside)
	}

	// 4. Unauthorized workdir must be rejected.
	if _, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{Workdir: wsOutside}); err == nil {
		t.Fatalf("expected unauthorized workdir %q to be rejected", wsOutside)
	}

	// 5. When no authorized workspaces are configured, empty request must fail closed (never return empty AllowedWorkdir).
	h.lanesMu.Lock()
	h.cfg.Node.Workspaces = nil
	h.lanesMu.Unlock()
	if polEmpty, err := h.authorizeMeshAgentTurn(peerID.PeerID, &execplane.MeshTurnStartReq{
		Bot: config.BotConfig{ID: "ops", Workspace: "/Users/caller/nonexistent/workspace"},
	}); err == nil {
		t.Fatalf("expected fail-closed error when no authorized workspaces configured, got policy=%+v", polEmpty)
	}
}
