package channel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
)

func newTestMeshHTTPServer(t *testing.T, apiToken string) (*hub.Hub, *HTTPServer) {
	t.Helper()
	tmp := t.TempDir()
	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh: &config.MeshConfig{
			Enabled:    &enabled,
			ListenAddr: "127.0.0.1:0",
		},
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			APIToken: apiToken,
		},
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	h := hub.New(cfg, store, nil, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })

	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	if h.MeshNode() == nil {
		t.Fatal("expected Hub.MeshNode to be running")
	}
	return h, srv
}

func TestMeshHTTPServingFailClosedAuthPingAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hostA, srvA := newTestMeshHTTPServer(t, "host-a-secret")
	hostB, srvB := newTestMeshHTTPServer(t, "host-b-secret")

	stA := hostA.MeshStatus()
	if !stA.Enabled || stA.Link == "" {
		t.Fatalf("expected MeshStatus Link on host A, got %+v", stA)
	}
	srvA.meshHTTP.mu.Lock()
	srvAMounted := srvA.meshHTTP.srv != nil
	srvA.meshHTTP.mu.Unlock()
	if !srvAMounted {
		t.Fatal("expected srvA meshHTTP server to be mounted")
	}

	cli, base, tok, cleanup, err := srvB.dialPeerHTTP(ctx, config.SyncPeerConfig{
		ID:    "host-a",
		URL:   stA.Link + "#token=host-a-secret",
		Token: "",
	}, 5*time.Second)
	if err != nil {
		t.Fatalf("dialPeerHTTP mesh:// failed: %v", err)
	}
	defer cleanup()

	reqUnauth, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
	respUnauth, err := cli.Do(reqUnauth)
	if err != nil {
		t.Fatalf("unauthenticated GET /api/health failed: %v", err)
	}
	respUnauth.Body.Close()
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized without Bearer token over mesh://, got %d", respUnauth.StatusCode)
	}

	reqAuth, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/mesh/status", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+tok)
	respAuth, err := cli.Do(reqAuth)
	if err != nil {
		t.Fatalf("authenticated GET /api/mesh/status failed: %v", err)
	}
	raw, _ := io.ReadAll(respAuth.Body)
	respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK over mesh://, got %d (%s)", respAuth.StatusCode, string(raw))
	}
	var gotSt hub.MeshStatus
	if err := json.Unmarshal(raw, &gotSt); err != nil {
		t.Fatalf("decode /api/mesh/status: %v", err)
	}
	if !gotSt.Enabled || gotSt.PeerID != stA.PeerID || gotSt.Link != stA.Link {
		t.Fatalf("unexpected remote MeshStatus: %+v (want peer=%s)", gotSt, stA.PeerID)
	}

	if rtt, err := hostB.MeshNode().Ping(ctx, hostA.MeshNode().PeerID()); err != nil || rtt < 0 {
		t.Fatalf("StreamControlRPC Ping concurrently with StreamHTTP failed: rtt=%v err=%v", rtt, err)
	}

	hostA.RevokeMeshPeer(hostB.MeshNode().PeerID())

	reqRevoked, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
	reqRevoked.Header.Set("Authorization", "Bearer "+tok)
	if respRev, err := cli.Do(reqRevoked); err == nil {
		respRev.Body.Close()
		t.Fatalf("expected revoked peer HTTP call over mesh:// to fail, got status %d", respRev.StatusCode)
	}
}

func TestMeshHTTPShutdownIgnoresLateAttach(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	mn, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	defer func() { _ = mn.Close() }()

	srv.attachMeshHTTPServer(mn)

	srv.meshHTTP.mu.Lock()
	mounted := srv.meshHTTP.srv != nil || srv.meshHTTP.tr != nil || srv.meshHTTP.node != nil
	srv.meshHTTP.mu.Unlock()
	if mounted {
		t.Fatal("expected post-Shutdown attachMeshHTTPServer to remain unmounted")
	}
}
