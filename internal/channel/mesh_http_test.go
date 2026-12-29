package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func newTestMeshHTTPServer(t *testing.T, apiToken string) (*hub.Hub, *HTTPServer) {
	t.Helper()
	tmp, enabled := t.TempDir(), true
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}}
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	t.Cleanup(func() { _ = store.Close() })
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	tbFailNowIf(t, h.MeshNode() == nil, "expected Hub.MeshNode to be running")
	return h, srv
}
func TestMeshHTTPServingFailClosedAuthPingAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hostA, srvA := newTestMeshHTTPServer(t, "host-a-secret")
	hostB, srvB := newTestMeshHTTPServer(t, "host-b-secret")
	stA := hostA.MeshStatus()
	tbFailIf(t, !stA.Enabled || stA.Link == "", "expected MeshStatus Link on host A, got %+v", stA)
	srvA.meshHTTP.mu.Lock()
	srvAMounted := srvA.meshHTTP.srv != nil
	srvA.meshHTTP.mu.Unlock()
	tbFailNowIf(t, !srvAMounted, "expected srvA meshHTTP server to be mounted")
	cli, base, tok, cleanup, err := srvB.dialPeerHTTP(ctx, config.SyncPeerConfig{ID: "host-a", URL: stA.Link + "#token=host-a-secret", Token: ""}, 5*time.Second)
	tbFailIf(t, err != nil, "dialPeerHTTP mesh:// failed: %v", err)
	defer cleanup()
	reqUnauth, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
	respUnauth, err := cli.Do(reqUnauth)
	tbFailIf(t, err != nil, "unauthenticated GET /api/health failed: %v", err)
	respUnauth.Body.Close()
	tbFailIf(t, respUnauth.StatusCode != http.StatusUnauthorized, "expected 401 Unauthorized without Bearer token over mesh://, got %d", respUnauth.StatusCode)
	reqAuth, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/mesh/status", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+tok)
	respAuth, err := cli.Do(reqAuth)
	tbFailIf(t, err != nil, "authenticated GET /api/mesh/status failed: %v", err)
	raw, _ := io.ReadAll(respAuth.Body)
	respAuth.Body.Close()
	tbFailIf(t, respAuth.StatusCode != http.StatusOK, "expected 200 OK over mesh://, got %d (%s)", respAuth.StatusCode, string(raw))
	var gotSt hub.MeshStatus
	tbMustf(t, json.Unmarshal(raw, &gotSt), "decode /api/mesh/status: %v")
	tbLazyF(t, !gotSt.Enabled || gotSt.PeerID != stA.PeerID || gotSt.Link != stA.Link, "unexpected remote MeshStatus: %+v (want peer=%s)", func() []any { return []any{gotSt, stA.PeerID} })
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
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"}}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tbMustf(t, srv.Shutdown(shutCtx), "Shutdown: %v")
	mn := tbVal(mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"}))(t, "NewNode: %v")
	defer func() { _ = mn.Close() }()
	srv.attachMeshHTTPServer(mn)
	srv.meshHTTP.mu.Lock()
	mounted := srv.meshHTTP.srv != nil || srv.meshHTTP.tr != nil || srv.meshHTTP.node != nil
	srv.meshHTTP.mu.Unlock()
	tbFailNowIf(t, mounted, "expected post-Shutdown attachMeshHTTPServer to remain unmounted")
}

func TestIsDirectMeshTransportFailure(t *testing.T) {
	tbFailIf(t, !isDirectMeshTransportFailure(errors.New("read mesh turn frame: timeout: no recent network activity")), "expected QUIC idle timeout matched")
	tbFailIf(t, !isDirectMeshTransportFailure(errors.New("write udp: sendmsg: no route to host")), "expected no route to host matched")
	tbFailIf(t, isDirectMeshTransportFailure(errors.New("http 500 internal server error")), "ordinary HTTP error must not match")
	tbFailIf(t, isDirectMeshTransportFailure(context.DeadlineExceeded), "generic handler context deadline must not match")
}
