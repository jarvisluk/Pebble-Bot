package hub

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
)

func TestHubMeshStartupShutdownAndPersistence(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	if err := os.MkdirAll(filepath.Dir(stateFile), 0o755); err != nil {
		t.Fatal(err)
	}

	disabled := false
	storeOff, err := state.NewStore(filepath.Join(tmp, "off", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	hOff := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "off", "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &disabled},
	}, storeOff, nil, harness.NewRegistry())
	if err := hOff.StartMesh(); err != nil {
		t.Fatalf("StartMesh when disabled returned error: %v", err)
	}
	if hOff.MeshNode() != nil {
		t.Fatal("expected nil MeshNode when mesh is explicitly disabled")
	}
	if st := hOff.MeshStatus(); st.Enabled {
		t.Fatalf("expected disabled MeshStatus, got %+v", st)
	}
	hOff.Close()

	enabled := true
	store1, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	h1 := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}, store1, nil, harness.NewRegistry())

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

	// Reopening against the same StateFile must reuse the persisted Ed25519 PeerID.
	store2, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	h2 := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}, store2, nil, harness.NewRegistry())
	defer h2.Close()

	st2 := h2.MeshStatus()
	if !st2.Enabled || st2.PeerID != peerID1 {
		t.Fatalf("expected persisted PeerID %q after restart, got %+v", peerID1, st2)
	}
	if st2.Security == nil || !st2.Security.PostQuantumKEX || st2.Security.PQPubKeyFingerprint != pqFP1 {
		t.Fatalf("expected persisted PQPubKeyFingerprint %q after restart, got %+v", pqFP1, st2.Security)
	}
}

func TestHubMeshEventSyncAndRevocation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	enabled := true
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if h.EventLog() == nil {
		t.Fatal("expected Hub.EventLog() to be attached when mesh starts")
	}
	if _, err := h.EventLog().AppendLocal(ctx, "task:sync-1", "task.created", []byte(`{"id":"sync-1"}`)); err != nil {
		t.Fatalf("append local event: %v", err)
	}

	peerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	peerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: peerID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peerNode.Close() }()

	peerLog, err := eventlog.Open(":memory:", peerID.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peerLog.Close() }()

	peerSync, err := eventlog.NewMeshSync(peerNode, peerLog)
	if err != nil {
		t.Fatal(err)
	}
	defer peerSync.Close()

	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	peerNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	hubNode.AddPeer(peerNode.PeerID(), peerNode.LocalAddr().String())

	stats, err := peerSync.SyncEventLog(ctx, hubNode.PeerID())
	if err != nil {
		t.Fatalf("SyncEventLog failed: %v", err)
	}
	if stats.Received < 1 {
		t.Fatalf("expected at least 1 received event, got %+v", stats)
	}

	peerCount, err := peerLog.CountEvents(ctx)
	if err != nil || peerCount < 1 {
		t.Fatalf("expected synced event in peer eventlog, count=%d err=%v", peerCount, err)
	}

	st := h.MeshStatus()
	if st.EventLogCount < 1 {
		t.Fatalf("expected EventLogCount >= 1, got %+v", st)
	}
	foundPeer := false
	for _, p := range st.ConnectedPeers {
		if p == peerNode.PeerID().String() {
			foundPeer = true
			break
		}
	}
	if !foundPeer {
		t.Fatalf("expected connected peer %s in MeshStatus, got %+v", peerNode.PeerID(), st.ConnectedPeers)
	}

	// Revoke peer and confirm server rejects all subsequent pings/streams and never admits it.
	h.RevokeMeshPeer(peerNode.PeerID())
	peerNode.DisconnectPeer(hubNode.PeerID())

	redialCtx, redialCancel := context.WithTimeout(ctx, 2*time.Second)
	defer redialCancel()
	if _, err := peerNode.Ping(redialCtx, hubNode.PeerID()); err == nil {
		t.Fatal("expected ping from revoked peer to fail")
	}
	for _, cp := range hubNode.ConnectedPeers() {
		if cp == peerNode.PeerID() {
			t.Fatal("hub admitted revoked peer into connected peer pool")
		}
	}
}

func TestHubMeshSSHFailClosedAndAuthorizedWorkspace(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-allowed")
	wsDenied := filepath.Join(tmp, "ws-denied")
	if err := os.MkdirAll(wsAllowed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsDenied, 0o755); err != nil {
		t.Fatal(err)
	}
	realAllowed, err := filepath.EvalSymlinks(wsAllowed)
	if err != nil {
		t.Fatal(err)
	}

	enabled := true
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Node: &config.NodeConfig{
			ID:           "host-ssh",
			Name:         "Host SSH",
			PriorityTier: protocol.PeerPriorityStandard,
			Permissions:  []string{node.PermExec, node.PermFiles},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	clientID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	clientNode, err := mesh.NewNode(mesh.NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientNode.Close() }()

	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	clientNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	hubNode.AddPeer(clientNode.PeerID(), clientNode.LocalAddr().String())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. No workspaces configured -> fail closed.
	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{User: "pebble"}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed when no authorized workspaces are configured")
	}

	// 2. Configure one authorized workspace.
	h.lanesMu.Lock()
	h.cfg.Node.Workspaces = []config.NodeWorkspaceConfig{
		{ID: "proj-a", Name: "Project A", Path: wsAllowed},
	}
	h.lanesMu.Unlock()

	// Requesting an unauthorized workspace fails closed.
	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{
		User:      "pebble",
		Workspace: wsDenied,
	}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed for unauthorized workspace")
	}

	// Requesting authorized workspace succeeds and is pinned to wsAllowed.
	cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{
		User:      "pebble",
		Workspace: "proj-a",
	})
	if err != nil {
		t.Fatalf("DialSSH authorized workspace failed: %v", err)
	}
	var stdout, stderr bytes.Buffer
	exitCode, err := cli.ExecStream(ctx, "pwd", nil, &stdout, &stderr)
	_ = cli.Close()
	if err != nil || exitCode != 0 {
		t.Fatalf("SSH pwd failed: exit=%d err=%v stderr=%q", exitCode, err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != realAllowed {
		t.Fatalf("SSH pwd = %q, want pinned workspace %q", got, realAllowed)
	}

	// 3. Switching node priority tier to client_only blocks SSH execution fail-closed.
	clientOnly := protocol.PeerPriorityClientOnly
	if err := h.SetNodePriority(&clientOnly, nil); err != nil {
		t.Fatalf("SetNodePriority client_only failed: %v", err)
	}
	if cli2, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{
		User:      "pebble",
		Workspace: "proj-a",
	}); err == nil {
		_ = cli2.Close()
		t.Fatal("expected embedded SSH to fail closed on client_only peer")
	}
}

func TestHubMeshExplicitEmptyPermissionsFailClosedAndConcurrentStartMesh(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsAllowed := filepath.Join(tmp, "ws-empty-perms")
	if err := os.MkdirAll(wsAllowed, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Concurrent StartMesh calls when Hub starts without eager mesh must serialize cleanly
	// and never close the live eventlog out from under MeshSync.
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Node: &config.NodeConfig{
			ID:           "host-empty-perms",
			Name:         "Host Empty Perms",
			PriorityTier: protocol.PeerPriorityStandard,
			Permissions:  []string{},
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "proj-a", Name: "Project A", Path: wsAllowed},
			},
		},
	}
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
		if startErr != nil {
			t.Fatalf("concurrent StartMesh returned error: %v", startErr)
		}
	}
	if h.MeshNode() == nil || h.EventLog() == nil {
		t.Fatal("expected live MeshNode and EventLog after concurrent StartMesh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.EventLog().AppendLocal(ctx, "stream:conc", "mesh.started", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("EventLog should remain open and usable after concurrent StartMesh: %v", err)
	}

	// 2. Explicit empty Permissions ([]string{}) must fail closed for both SSH and GitPack.
	clientID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	clientNode, err := mesh.NewNode(mesh.NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientNode.Close() }()

	hubNode := h.MeshNode()
	_, hubPort, err := net.SplitHostPort(hubNode.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	clientNode.AddPeer(hubNode.PeerID(), net.JoinHostPort("127.0.0.1", hubPort))
	hubNode.AddPeer(clientNode.PeerID(), clientNode.LocalAddr().String())

	if cli, err := mesh.DialSSH(ctx, clientNode, hubNode.PeerID(), mesh.SSHDialOptions{
		User:      "pebble",
		Workspace: "proj-a",
	}); err == nil {
		_ = cli.Close()
		t.Fatal("expected embedded SSH to fail closed when Node.Permissions is explicit []string{}")
	}
	if _, err := h.authorizeMeshGitPack(clientNode.PeerID(), eventlog.GitPackAuthReq{Workspace: "proj-a"}); err == nil {
		t.Fatal("expected GitPack authorization to fail closed when Node.Permissions is explicit []string{}")
	}
}
