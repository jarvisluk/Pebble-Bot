package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeChannelFakePebbleBinary(t *testing.T, path, ver, commit string) {
	t.Helper()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix shell script fake binary unsupported on windows") })
	script := fmt.Sprintf("#!/bin/sh\nprintf '{\"version\":\"%s\",\"commit\":\"%s\"}\\n'\n", ver, commit)
	tbMustf(t, os.WriteFile(path, []byte(script), 0o755), "write fake binary %s: %v", path)
}
func TestClusterPeerAutoUpdateAndRollingGuard(t *testing.T) {
	t.Parallel()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update integration test") })
	dirA := t.TempDir()
	binA := filepath.Join(dirA, "pebble")
	writeChannelFakePebbleBinary(t, binA, "0.2.0", "new2222")
	srvA, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-a"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srvA.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(dirA, "state"), CurrentVersion: "0.2.0", InstallTargetPath: binA}))
	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()
	dirB := t.TempDir()
	binB := filepath.Join(dirB, "pebble")
	writeChannelFakePebbleBinary(t, binB, "0.1.0", "old1111")
	srvB, _ := newTestServer(t, fmt.Sprintf(
		`{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-b"},
		"sync": {
			"priority": 20,
			"peers": [{"id": "host-a", "label": "Host A", "url": %q, "token": "tok-a", "priority": 10}]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
		tsA.URL,
	))
	restartCh := make(chan update.RestartRequest, 1)
	srvB.peerAutoUpdateIdleOverride = 20 * time.Millisecond
	srvB.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(dirB, "state"), CurrentVersion: "0.1.0", InstallTargetPath: binB, RestartGrace: time.Millisecond, OnRestart: func(req update.RestartRequest) { restartCh <- req }}))
	srvB.maybeAutoFollowPeerUpdate(context.Background(), []config.SyncPeerConfig{{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "tok-a", Priority: 10}}, map[string]cluster.PeerObservation{"host-a": {HostID: "host-a", Online: true, Version: "0.2.0", OS: runtime.GOOS, Arch: runtime.GOARCH, InstallKind: update.InstallKindBinary, SelfBundleSupported: true, UpdateState: update.StateRestarting}})
	if st := srvB.updateManager().Status(); update.IsApplyingState(st.State) {
		t.Fatalf("expected rolling guard to defer update while peer is restarting, got state=%q", st.State)
	}
	srvB.evaluateFleetOwnership(context.Background())
	wantBinB, _ := filepath.EvalSymlinks(binB)
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.2.0" || req.TargetPath != wantBinB, "unexpected restart request: %+v (want target=%s)", req, wantBinB)
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for peer auto-update restart; status=%+v", srvB.updateManager().Status())
	}
	wantBytes, _ := os.ReadFile(binA)
	gotBytes, _ := os.ReadFile(binB)
	tbFailNowIf(t, !bytes.Equal(gotBytes, wantBytes), "expected srvB binary to match srvA copy after peer auto-update")
}
func TestClusterCompatGatesExcludeOldPeersAndPreserveUpdateEscapeHatch(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update integration test") })
	prevAppVer, prevMinPeer := protocol.AppVersion, protocol.MinPeerVersion
	t.Cleanup(func() {
		protocol.AppVersion, protocol.MinPeerVersion = prevAppVer, prevMinPeer
	})
	protocol.AppVersion, protocol.MinPeerVersion = "0.2.0", "0.2.0"
	dirNew := t.TempDir()
	binNew := filepath.Join(dirNew, "pebble")
	writeChannelFakePebbleBinary(t, binNew, "0.2.0", "new2222")
	srvNew, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-new"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srvNew.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(dirNew, "state"), CurrentVersion: "0.2.0", InstallTargetPath: binNew}))
	// Read-only sync (GET) from an older peer is allowed with degraded header so old peers can pull & recover.
	syncGetReq := httptest.NewRequest(http.MethodGet, "/api/sync/manifest", nil)
	syncGetReq.Host = "127.0.0.1:3789"
	syncGetReq.Header.Set("Authorization", "Bearer tok-new")
	syncGetReq.Header.Set(protocol.HeaderProtocol, "2")
	syncGetReq.Header.Set(protocol.HeaderVersion, "0.1.0")
	syncGetRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(syncGetRec, syncGetReq)
	tbLazyF(t, syncGetRec.Code != http.StatusOK, "expected 200 read-only sync pull for old peer, got %d body=%s", func() []any { return []any{syncGetRec.Code, syncGetRec.Body.String()} })
	tbGotEq(t, syncGetRec.Header().Get("X-Pebble-Compat-Status"), "degraded", "X-Pebble-Compat-Status = %q, want degraded")

	// Write sync (POST) from an older peer is still blocked with 426 to prevent LWW zero-value overwrites.
	syncPostReq := httptest.NewRequest(http.MethodPost, "/api/sync/portable", strings.NewReader(`{}`))
	syncPostReq.Host = "127.0.0.1:3789"
	syncPostReq.Header.Set("Authorization", "Bearer tok-new")
	syncPostReq.Header.Set(protocol.HeaderProtocol, "2")
	syncPostReq.Header.Set(protocol.HeaderVersion, "0.1.0")
	syncPostRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(syncPostRec, syncPostReq)
	tbLazyF(t, syncPostRec.Code != http.StatusUpgradeRequired, "expected 426 for old peer write sync, got %d body=%s", func() []any { return []any{syncPostRec.Code, syncPostRec.Body.String()} })
	tbLazyF(t, !strings.Contains(syncPostRec.Body.String(), protocol.ErrCodePeerVersionTooOld), "expected %s in 426 body, got %s", func() []any { return []any{protocol.ErrCodePeerVersionTooOld, syncPostRec.Body.String()} })
	bundleReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/update/self-bundle?os=%s&arch=%s&kind=binary", runtime.GOOS, runtime.GOARCH), nil)
	bundleReq.Host = "127.0.0.1:3789"
	bundleReq.Header.Set("Authorization", "Bearer tok-new")
	bundleReq.Header.Set(protocol.HeaderProtocol, "1")
	bundleReq.Header.Set(protocol.HeaderVersion, "0.1.0")
	bundleRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(bundleRec, bundleReq)
	tbLazyF(t, bundleRec.Code != http.StatusOK, "expected 200 on self-bundle escape hatch, got %d body=%s", func() []any { return []any{bundleRec.Code, bundleRec.Body.String()} })
	tbGotEq(t, bundleRec.Header().Get(update.HeaderBundleVersion), "0.2.0", "bundle header version = %q, want 0.2.0")
	oldPeerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/meta":
			_ = json.NewEncoder(w).Encode(protocol.ServerInfo{ProtocolVersion: 2, Version: "0.1.0", MinPeerVersion: "0.1.0", HostID: "old-host"})
		case "/api/cluster/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"selfHostId": "old-host", "activeHostId": "old-host", "roleState": "active", "version": "0.1.0", "minPeerVersion": "0.1.0", "hosts": []map[string]any{{"hostId": "old-host", "isSelf": true, "online": true, "version": "0.1.0", "minPeerVersion": "0.1.0"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer oldPeerSrv.Close()
	prevReq := httptest.NewRequest(http.MethodPost, "/api/cluster/join/preview", strings.NewReader(fmt.Sprintf(`{"peerUrl":%q}`, oldPeerSrv.URL)))
	prevReq.Host = "127.0.0.1:3789"
	prevReq.Header.Set("Authorization", "Bearer tok-new")
	prevRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(prevRec, prevReq)
	tbLazyF(t, prevRec.Code != http.StatusOK, "join preview status = %d body=%s", func() []any { return []any{prevRec.Code, prevRec.Body.String()} })
	var prevBody struct {
		CompatStatus    string `json:"compatStatus"`
		CompatReason    string `json:"compatReason"`
		RequiredVersion string `json:"requiredVersion"`
	}
	tbMust(t, json.Unmarshal(prevRec.Body.Bytes(), &prevBody))
	tbFailIf(t, prevBody.CompatStatus != protocol.CompatIncompatible || prevBody.CompatReason != protocol.ErrCodePeerVersionTooOld || prevBody.RequiredVersion != "0.2.0", "unexpected join preview compat: %+v", prevBody)
	joinReq := httptest.NewRequest(http.MethodPost, "/api/cluster/join", strings.NewReader(fmt.Sprintf(`{"peerUrl":%q}`, oldPeerSrv.URL)))
	joinReq.Host = "127.0.0.1:3789"
	joinReq.Header.Set("Authorization", "Bearer tok-new")
	joinRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(joinRec, joinReq)
	tbLazyF(t, joinRec.Code != http.StatusOK, "expected 200 degraded join on older peer, got %d body=%s", func() []any { return []any{joinRec.Code, joinRec.Body.String()} })
	var joinBody struct {
		OK           bool   `json:"ok"`
		Degraded     bool   `json:"degraded"`
		CompatStatus string `json:"compatStatus"`
		Compat       struct {
			Status  string `json:"status"`
			CanPair bool   `json:"canPair"`
		} `json:"compat"`
	}
	tbMust(t, json.Unmarshal(joinRec.Body.Bytes(), &joinBody))
	tbFailIf(t, !joinBody.OK || !joinBody.Degraded || joinBody.CompatStatus != protocol.CompatIncompatible || !joinBody.Compat.CanPair, "unexpected degraded cluster join response: %+v", joinBody)

	// Legacy X-Pebble-Protocol: 1 client must NOT be blocked on /api/meta or /api/mesh/join.
	metaReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	metaReq.Host = "127.0.0.1:3789"
	metaReq.Header.Set("Authorization", "Bearer tok-new")
	metaReq.Header.Set(protocol.HeaderProtocol, "1")
	metaRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(metaRec, metaReq)
	tbLazyF(t, metaRec.Code != http.StatusOK, "expected 200 on /api/meta for legacy proto=1 client, got %d body=%s", func() []any { return []any{metaRec.Code, metaRec.Body.String()} })
}
func TestRemoteNodeCompatQuarantineAndAutoSelfUpdate(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only remote node auto-update test") })
	prevAppVer, prevMinNode := protocol.AppVersion, protocol.MinNodeVersion
	t.Cleanup(func() {
		protocol.AppVersion, protocol.MinNodeVersion = prevAppVer, prevMinNode
	})
	protocol.AppVersion, protocol.MinNodeVersion = "0.2.0", "0.2.0"
	hubDir := t.TempDir()
	hubBin := filepath.Join(hubDir, "pebble")
	writeChannelFakePebbleBinary(t, hubBin, "0.2.0", "hub2222")
	srv, hubInst := newTestServer(
		t,
		`{
		"http": {
			"host": "127.0.0.1",
			"port": 0,
			"apiToken": "admin-tok",
			"deviceTokens": [{"id": "dt-node", "nodeId": "node-old", "token": "node-tok", "scopes": ["node"]}]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	srv.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(hubDir, "state"), CurrentVersion: "0.2.0", InstallTargetPath: hubBin}))
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	scopedTok := hubInst.IssueScopedToken(hub.ScopedTokenClaims{BotID: "a"})
	scopedReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/update/self-bundle", nil)
	scopedReq.Header.Set("Authorization", "Bearer "+scopedTok)
	scopedResp := tbVal(ts.Client().Do(scopedReq))(t)
	scopedResp.Body.Close()
	tbFailIf(t, scopedResp.StatusCode != http.StatusForbidden, "expected 403 for bot scoped token on self-bundle, got %d", scopedResp.StatusCode)
	nodeDir := t.TempDir()
	nodeBin := filepath.Join(nodeDir, "pebble")
	writeChannelFakePebbleBinary(t, nodeBin, "0.1.0", "oldnode")
	var restartMu sync.Mutex
	var restartReq *update.RestartRequest
	var restartCh = make(chan update.RestartRequest, 1)
	agent := node.NewAgent(node.AgentOptions{
		NodeID: "node-old", Name: "Old Node", BaseURL: ts.URL, Token: "node-tok", Permissions: []string{node.PermExec}, Enabled: true, AutoUpdate: true, UpdateStateDir: filepath.Join(nodeDir, "state"), UpdateTargetPath: nodeBin, UpdateIdleWait: 20 * time.Millisecond, VersionOverride: "0.1.0",
		OnUpdateRestart: func(req update.RestartRequest) {
			restartMu.Lock()
			cp := req
			restartReq = &cp
			restartMu.Unlock()
			select {
			case restartCh <- req:
			default:
			}
		},
	})
	defer agent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := srv.nodes().Get("node-old"); ok && info.Connected {
			tbFailIf(t, info.CompatStatus != protocol.CompatIncompatible || info.RequiredVersion != "0.2.0", "expected node-old to be incompatible (req 0.2.0), got %+v", info)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	callReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/node-old/call", strings.NewReader(`{"action":"exec","args":{"command":"echo hi"}}`))
	callReq.Header.Set("Authorization", "Bearer admin-tok")
	callResp := tbVal(ts.Client().Do(callReq))(t)
	var callBody bytes.Buffer
	_, _ = callBody.ReadFrom(callResp.Body)
	callResp.Body.Close()
	tbLazyF(t, callResp.StatusCode != http.StatusUpgradeRequired || !strings.Contains(callBody.String(), protocol.ErrCodeNodeVersionTooOld), "expected 426 %s for incompatible node call, got %d body=%s", func() []any { return []any{protocol.ErrCodeNodeVersionTooOld, callResp.StatusCode, callBody.String()} })
	wantNodeBin, _ := filepath.EvalSymlinks(nodeBin)
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.2.0" || req.TargetPath != wantNodeBin, "unexpected node restart req: %+v (want target=%s)", req, wantNodeBin)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for outdated remote node to auto-pull update from Hub")
	}
	restartMu.Lock()
	gotReq := restartReq
	restartMu.Unlock()
	tbFailIf(t, gotReq == nil || gotReq.NewVersion != "0.2.0", "unexpected recorded restart req: %+v", gotReq)
	hubBytes, _ := os.ReadFile(hubBin)
	nodeBytes, _ := os.ReadFile(nodeBin)
	tbFailNowIf(t, !bytes.Equal(nodeBytes, hubBytes), "expected remote node binary to be replaced by Hub copy")
}

func TestReleaseArtifactEndpointAndUpdateOfferPush(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only test") })
	dir := t.TempDir()
	bin := filepath.Join(dir, "pebble")
	writeChannelFakePebbleBinary(t, bin, "0.5.0", "relay123")
	srv, _ := newTestServer(t, `{
		"http": {
			"host": "127.0.0.1",
			"port": 0,
			"apiToken": "admin-tok",
			"deviceTokens": [{"id": "dt-node", "nodeId": "node-1", "token": "node-tok", "scopes": ["node"]}]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srv.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(dir, "state"), CurrentVersion: "0.5.0", InstallTargetPath: bin}))

	// Unauthenticated request must return 401.
	unauthReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/update/release-artifact?version=0.5.0&os=%s&arch=%s&kind=binary", runtime.GOOS, runtime.GOARCH), nil)
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(unauthRec, unauthReq)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 for unauthenticated release-artifact, got %d", unauthRec.Code)

	// Authenticated node token gets fast-path self-bundle headers.
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/update/release-artifact?version=0.5.0&os=%s&arch=%s&kind=binary", runtime.GOOS, runtime.GOARCH), nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer node-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "expected 200 on release-artifact fast path, got %d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbGotEq(t, rec.Header().Get(update.HeaderBundleVersion), "0.5.0", "version header = %q, want 0.5.0")
	tbGotEq(t, rec.Header().Get(update.HeaderBundleSource), update.BundleSourceSelfBundle, "source header = %q, want self-bundle")
	tbGotEq(t, rec.Header().Get(update.HeaderBundleFormat), update.BundleFormatBinary, "format header = %q, want binary")
	tbFailIf(t, rec.Header().Get("ETag") == "", "expected ETag header on release-artifact")
	tbFailIf(t, rec.Header().Get("Content-Length") == "", "expected Content-Length header on release-artifact")

	// Cluster update-offer endpoint records peer observation immediately.
	offerReq := httptest.NewRequest(http.MethodPost, "/api/cluster/update-offer", strings.NewReader(`{"hostId":"peer-x","version":"0.6.0","os":"linux","arch":"amd64","installKind":"binary","selfBundleSupported":true,"artifactRelaySupported":true}`))
	offerReq.Host = "127.0.0.1:3789"
	offerReq.Header.Set("Authorization", "Bearer admin-tok")
	offerRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(offerRec, offerReq)
	tbLazyF(t, offerRec.Code != http.StatusAccepted, "expected 202 on update-offer, got %d body=%s", func() []any { return []any{offerRec.Code, offerRec.Body.String()} })
	srv.fleetObsMu.Lock()
	obs, ok := srv.fleetPeerObs["peer-x"]
	srv.fleetObsMu.Unlock()
	tbFailIf(t, !ok || obs.Version != "0.6.0" || !obs.ArtifactRelaySupported, "expected peer-x observation to record 0.6.0 with artifactRelaySupported=true, got %+v (ok=%v)", obs, ok)
}

func TestMeshAutoFollowFiltersTargetPlatformAndEnforcesCooldown(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	dir := t.TempDir()
	bin := filepath.Join(dir, "pebble")
	writeChannelFakePebbleBinary(t, bin, "0.1.0", "old1111")
	srv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-self"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srv.peerAutoUpdateIdleOverride = 20 * time.Millisecond
	srv.peerAutoFollowCooldown = 10 * time.Minute
	srv.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(dir, "state"), CurrentVersion: "0.1.0", InstallTargetPath: bin}))

	otherOS := "linux"
	if runtime.GOOS == "linux" {
		otherOS = "darwin"
	}
	peers := []config.SyncPeerConfig{{ID: "peer-other", Label: "Other OS", URL: "http://127.0.0.1:1", Token: "tok"}}
	srv.maybeAutoFollowPeerUpdate(context.Background(), peers, map[string]cluster.PeerObservation{
		"peer-other": {
			HostID:                 "peer-other",
			Online:                 true,
			Version:                "0.2.0",
			OS:                     otherOS,
			Arch:                   runtime.GOARCH,
			InstallKind:            update.InstallKindBinary,
			SelfBundleSupported:    true,
			ArtifactRelaySupported: true,
		},
	})
	if st := srv.updateManager().Status(); update.IsApplyingState(st.State) {
		t.Fatalf("expected incompatible OS peer to be filtered out, got state=%q", st.State)
	}

	// Simulate recent auto-follow within cooldown window: even a matching native peer must be deferred.
	srv.fleetObsMu.Lock()
	srv.lastAutoFollowAt = time.Now()
	srv.fleetObsMu.Unlock()
	srv.maybeAutoFollowPeerUpdate(context.Background(), []config.SyncPeerConfig{{ID: "peer-native", Label: "Native", URL: "http://127.0.0.1:1", Token: "tok"}}, map[string]cluster.PeerObservation{
		"peer-native": {
			HostID:              "peer-native",
			Online:              true,
			Version:             "0.2.0",
			OS:                  runtime.GOOS,
			Arch:                runtime.GOARCH,
			InstallKind:         update.InstallKindBinary,
			SelfBundleSupported: true,
		},
	})
	if st := srv.updateManager().Status(); update.IsApplyingState(st.State) {
		t.Fatalf("expected cooldown to defer auto-follow update, got state=%q", st.State)
	}
}
