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
