package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHubMeshStartupShutdownAndPersistence(t *testing.T) {
	// Not t.Parallel(): exercises default UDP port persistence across restart and must not race with parallel hub.New tests.
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	tbMust(t, os.MkdirAll(filepath.Dir(stateFile), 0o755))
	disabled := false
	storeOff, err := state.NewStore(filepath.Join(tmp, "off", "sessions.json"))
	tbMust(t, err)
	hOff := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "off", "sessions.json"), Mesh: &config.MeshConfig{Enabled: &disabled}}, storeOff, nil, harness.NewRegistry())
	tbMustf(t, hOff.StartMesh(), "StartMesh when disabled returned error: %v")
	tbFailNowIf(t, hOff.MeshNode() != nil, "expected nil MeshNode when mesh is explicitly disabled")
	if st := hOff.MeshStatus(); st.Enabled {
		t.Fatalf("expected disabled MeshStatus, got %+v", st)
	}
	hOff.Close()
	enabled := true
	store1, err := state.NewStore(stateFile)
	tbMust(t, err)
	h1 := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: stateFile, Mesh: &config.MeshConfig{Enabled: &enabled}}, store1, nil, harness.NewRegistry())
	if h1.MeshNode() == nil || h1.MeshSync() == nil || h1.MeshSSHServer() == nil {
		h1.Close()
		t.Fatalf("expected live mesh components on startup: node=%v sync=%v ssh=%v", h1.MeshNode() != nil, h1.MeshSync() != nil, h1.MeshSSHServer() != nil)
	}
	st1 := h1.MeshStatus()
	if !st1.Enabled || st1.PeerID == "" || len(st1.ListenAddrs) == 0 {
		h1.Close()
		t.Fatalf("unexpected initial MeshStatus: %+v", st1)
	}
	if st1.Security == nil || !st1.Security.PostQuantumKEX || st1.Security.KEX != "X25519MLKEM768" || st1.Security.IdentityAuth != "Ed25519+ML-DSA-65" || st1.Security.PQPubKeyFingerprint == "" {
		h1.Close()
		t.Fatalf("unexpected initial MeshStatus.Security: %+v", st1.Security)
	}
	pqFP1 := st1.Security.PQPubKeyFingerprint
	_, port, err := net.SplitHostPort(st1.ListenAddrs[0])
	if err != nil {
		h1.Close()
		t.Fatalf("parse listen addr %q: %v", st1.ListenAddrs[0], err)
	}
	if port == "3789" {
		h1.Close()
		t.Fatalf("mesh node must never bind port 3789, got %s", st1.ListenAddrs[0])
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(stateFile), "mesh-identity.json")); err != nil {
		h1.Close()
		t.Fatalf("expected persisted mesh-identity.json in temp state dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(stateFile), "eventlog.db")); err != nil {
		h1.Close()
		t.Fatalf("expected persisted eventlog.db in temp state dir: %v", err)
	}
	peerID1 := st1.PeerID
	h1.Close()
	if stAfter := h1.MeshStatus(); stAfter.Enabled {
		t.Fatalf("expected MeshStatus disabled after Close(), got %+v", stAfter)
	}
	store2 := tbVal(state.NewStore(stateFile))(t)
	h2 := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: stateFile, Mesh: &config.MeshConfig{Enabled: &enabled}}, store2, nil, harness.NewRegistry())
	defer h2.Close()
	st2 := h2.MeshStatus()
	tbFailIf(t, !st2.Enabled || st2.PeerID != peerID1, "expected persisted PeerID %q after restart, got %+v", peerID1, st2)
	tbFailIf(t, len(st2.ListenAddrs) == 0 || st2.ListenAddrs[0] != st1.ListenAddrs[0], "expected mesh restart to reuse persisted UDP port %v, got %v", st1.ListenAddrs, st2.ListenAddrs)
	tbFailIf(t, st2.Security == nil || !st2.Security.PostQuantumKEX || st2.Security.PQPubKeyFingerprint != pqFP1, "expected persisted PQPubKeyFingerprint %q after restart, got %+v", pqFP1, st2.Security)
}

func TestShouldPersistMeshListenPort(t *testing.T) {
	t.Parallel()
	tbFailIf(t, !shouldPersistMeshListenPort("", mesh.DefaultListenPort), "default port 4433 must be persisted")
	tbFailIf(t, shouldPersistMeshListenPort("", 54321), "ephemeral fallback port must not be persisted when listenAddr is implicit")
	tbFailIf(t, !shouldPersistMeshListenPort("0.0.0.0:54321", 54321), "explicit listenAddr port must be persisted")
	tbFailIf(t, shouldPersistMeshListenPort("", 0), "port 0 must never be persisted")
	tbFailIf(t, shouldPersistMeshListenPort("0.0.0.0:3789", 3789), "HTTP port 3789 must never be persisted")
}
func TestHubMeshEventSyncAndRevocation(t *testing.T) {
	t.Parallel()
	tmp, enabled := t.TempDir(), true
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	h := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}, store, nil, harness.NewRegistry())
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tbFailNowIf(t, h.EventLog() == nil, "expected Hub.EventLog() to be attached when mesh starts")
	tbMustf(t, tbDrop1(h.EventLog().AppendLocal(ctx, "task:sync-1", "task.created", []byte(`{"id":"sync-1"}`))), "append local event: %v")
	peerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	peerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: peerID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = peerNode.Close() }()
	peerLog, err := eventlog.Open(":memory:", peerID.PrivateKey)
	tbMust(t, err)
	defer func() { _ = peerLog.Close() }()
	peerSync, err := eventlog.NewMeshSync(peerNode, peerLog)
	tbMust(t, err)
	defer peerSync.Close()
	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	tbMust(t, err)
	peerNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	h.RegisterDeviceMeshPeer("peer-sync", peerNode.PeerID(), peerNode.LocalAddr().String())
	stats, err := peerSync.SyncEventLog(ctx, hubNode.PeerID())
	tbFailIf(t, err != nil, "SyncEventLog failed: %v", err)
	tbFailIf(t, stats.Received < 1, "expected at least 1 received event, got %+v", stats)
	peerCount, err := peerLog.CountEvents(ctx)
	tbFailIf(t, err != nil || peerCount < 1, "expected synced event in peer eventlog, count=%d err=%v", peerCount, err)
	st := h.MeshStatus()
	tbFailIf(t, st.EventLogCount < 1, "expected EventLogCount >= 1, got %+v", st)
	foundPeer := false
	for _, p := range st.ConnectedPeers {
		if p == peerNode.PeerID().String() {
			foundPeer = true
			break
		}
	}
	tbLazyF(t, !foundPeer, "expected connected peer %s in MeshStatus, got %+v", func() []any { return []any{peerNode.PeerID(), st.ConnectedPeers} })
	h.RevokeMeshPeer(peerNode.PeerID())
	peerNode.DisconnectPeer(hubNode.PeerID())
	redialCtx, redialCancel := context.WithTimeout(ctx, 2*time.Second)
	defer redialCancel()
	tbFailNowIf(t, tbDrop1(peerNode.Ping(redialCtx, hubNode.PeerID())) == nil, "expected ping from revoked peer to fail")
	for _, cp := range hubNode.ConnectedPeers() {
		tbFailNowIf(t, cp == peerNode.PeerID(), "hub admitted revoked peer into connected peer pool")
	}
}
func TestHubMeshSSHFailClosedAndAuthorizedWorkspace(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed, wsDenied := filepath.Join(tmp, "ws-allowed"), filepath.Join(tmp, "ws-denied")
	tbMust(t, os.MkdirAll(wsAllowed, 0o755))
	tbMust(t, os.MkdirAll(wsDenied, 0o755))
	realAllowed, err := filepath.EvalSymlinks(wsAllowed)
	tbMust(t, err)
	enabled := true
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, Node: &config.NodeConfig{ID: "host-ssh", Name: "Host SSH", PriorityTier: protocol.PeerPriorityStandard, Permissions: []string{node.PermExec, node.PermFiles}, RestrictWorkspaces: true}}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	clientID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	clientNode, err := mesh.NewNode(mesh.NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = clientNode.Close() }()
	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	tbMust(t, err)
	clientNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	h.RegisterDeviceMeshPeer("client-ssh", clientNode.PeerID(), clientNode.LocalAddr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble"}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed when no authorized workspaces are configured")
	}
	h.lanesMu.Lock()
	h.cfg.Node.Workspaces = []config.NodeWorkspaceConfig{{ID: "proj-a", Name: "Project A", Path: wsAllowed}}
	h.lanesMu.Unlock()
	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble", Workspace: wsDenied}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed for unauthorized workspace")
	}
	cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble", Workspace: "proj-a"})
	tbFailIf(t, err != nil, "DialSSH authorized workspace failed: %v", err)
	var stdout, stderr bytes.Buffer
	exitCode, err := cli.ExecStream(ctx, "pwd", nil, &stdout, &stderr)
	_ = cli.Close()
	tbLazyF(t, err != nil || exitCode != 0, "SSH pwd failed: exit=%d err=%v stderr=%q", func() []any { return []any{exitCode, err, stderr.String()} })
	if got := strings.TrimSpace(stdout.String()); got != realAllowed {
		t.Fatalf("SSH pwd = %q, want pinned workspace %q", got, realAllowed)
	}
	clientOnly := protocol.PeerPriorityClientOnly
	tbMustf(t, h.SetNodePriority(&clientOnly, nil), "SetNodePriority client_only failed: %v")
	if cli2, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble", Workspace: "proj-a"}); err == nil {
		_ = cli2.Close()
		t.Fatal("expected embedded SSH to fail closed on client_only peer")
	}
}
func TestHubMeshExplicitEmptyPermissionsFailClosedAndConcurrentStartMesh(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-empty-perms")
	tbMust(t, os.MkdirAll(wsAllowed, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Node: &config.NodeConfig{ID: "host-empty-perms", Name: "Host Empty Perms", PriorityTier: protocol.PeerPriorityStandard, Permissions: []string{}, Workspaces: []config.NodeWorkspaceConfig{{ID: "proj-a", Name: "Project A", Path: wsAllowed}}}}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- h.StartMesh()
		}()
	}
	wg.Wait()
	close(errs)
	for startErr := range errs {
		tbFailIf(t, startErr != nil, "concurrent StartMesh returned error: %v", startErr)
	}
	tbFailNowIf(t, h.MeshNode() == nil || h.EventLog() == nil, "expected live MeshNode and EventLog after concurrent StartMesh")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tbMustf(t, tbDrop1(h.EventLog().AppendLocal(ctx, "stream:conc", "mesh.started", []byte(`{"ok":true}`))), "EventLog should remain open and usable after concurrent StartMesh: %v")
	clientID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	clientNode, err := mesh.NewNode(mesh.NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = clientNode.Close() }()
	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	tbMust(t, err)
	clientNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	h.RegisterDeviceMeshPeer("client-empty", clientNode.PeerID(), clientNode.LocalAddr().String())
	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble", Workspace: "proj-a"}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed when Node.Permissions is explicit []string{}")
	}
	tbFailNowIf(t, tbDrop1(h.authorizeMeshGitPack(clientNode.PeerID(), eventlog.GitPackAuthReq{Workspace: "proj-a"})) == nil, "expected GitPack authorization to fail closed when Node.Permissions is explicit []string{}")
}
