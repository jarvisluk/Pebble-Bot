package channel

import (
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

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
)

func writeChannelFakePebbleBinary(t *testing.T, path, ver, commit string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell script fake binary unsupported on windows")
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '{\"version\":\"%s\",\"commit\":\"%s\"}\\n'\n", ver, commit)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary %s: %v", path, err)
	}
}

func TestClusterPeerAutoUpdateAndRollingGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update integration test")
	}

	dirA := t.TempDir()
	binA := filepath.Join(dirA, "pebble")
	writeChannelFakePebbleBinary(t, binA, "0.2.0", "new2222")

	srvA, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-a"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srvA.SetUpdater(update.NewManager(update.Options{
		StateDir:          filepath.Join(dirA, "state"),
		CurrentVersion:    "0.2.0",
		InstallTargetPath: binA,
	}))
	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()

	dirB := t.TempDir()
	binB := filepath.Join(dirB, "pebble")
	writeChannelFakePebbleBinary(t, binB, "0.1.0", "old1111")

	srvB, _ := newTestServer(t, fmt.Sprintf(`{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-b"},
		"sync": {
			"priority": 20,
			"peers": [{"id": "host-a", "label": "Host A", "url": %q, "token": "tok-a", "priority": 10}]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`, tsA.URL))

	restartCh := make(chan update.RestartRequest, 1)
	srvB.peerAutoUpdateIdleOverride = 20 * time.Millisecond
	srvB.SetUpdater(update.NewManager(update.Options{
		StateDir:          filepath.Join(dirB, "state"),
		CurrentVersion:    "0.1.0",
		InstallTargetPath: binB,
		RestartGrace:      time.Millisecond,
		OnRestart: func(req update.RestartRequest) {
			restartCh <- req
		},
	}))

	// Rolling restart guard: if another peer is currently restarting, do not start an overlapping apply.
	srvB.maybeAutoFollowPeerUpdate(context.Background(),
		[]config.SyncPeerConfig{{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "tok-a", Priority: 10}},
		map[string]cluster.PeerObservation{
			"host-a": {
				HostID:              "host-a",
				Online:              true,
				Version:             "0.2.0",
				OS:                  runtime.GOOS,
				Arch:                runtime.GOARCH,
				InstallKind:         update.InstallKindBinary,
				SelfBundleSupported: true,
				UpdateState:         update.StateRestarting,
			},
		},
	)
	if st := srvB.updateManager().Status(); update.IsApplyingState(st.State) {
		t.Fatalf("expected rolling guard to defer update while peer is restarting, got state=%q", st.State)
	}

	// Heartbeat on srvB discovers srvA (v0.2.0, idle) -> auto-pulls binary copy -> swaps -> requests restart.
	srvB.evaluateFleetOwnership(context.Background())

	wantBinB, _ := filepath.EvalSymlinks(binB)
	select {
	case req := <-restartCh:
		if req.NewVersion != "0.2.0" || req.TargetPath != wantBinB {
			t.Fatalf("unexpected restart request: %+v (want target=%s)", req, wantBinB)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for peer auto-update restart; status=%+v", srvB.updateManager().Status())
	}

	wantBytes, _ := os.ReadFile(binA)
	gotBytes, _ := os.ReadFile(binB)
	if !bytes.Equal(gotBytes, wantBytes) {
		t.Fatal("expected srvB binary to match srvA copy after peer auto-update")
	}
}

func TestClusterCompatGatesExcludeOldPeersAndPreserveUpdateEscapeHatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update integration test")
	}

	prevAppVer := protocol.AppVersion
	prevMinPeer := protocol.MinPeerVersion
	t.Cleanup(func() {
		protocol.AppVersion = prevAppVer
		protocol.MinPeerVersion = prevMinPeer
	})
	protocol.AppVersion = "0.2.0"
	protocol.MinPeerVersion = "0.2.0"

	dirNew := t.TempDir()
	binNew := filepath.Join(dirNew, "pebble")
	writeChannelFakePebbleBinary(t, binNew, "0.2.0", "new2222")

	srvNew, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-new"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srvNew.SetUpdater(update.NewManager(update.Options{
		StateDir:          filepath.Join(dirNew, "state"),
		CurrentVersion:    "0.2.0",
		InstallTargetPath: binNew,
	}))

	// 1. Old peer (0.1.0) calling /api/sync/manifest is rejected with 426 peer_version_too_old.
	syncReq := httptest.NewRequest(http.MethodGet, "/api/sync/manifest", nil)
	syncReq.Host = "127.0.0.1:3789"
	syncReq.Header.Set("Authorization", "Bearer tok-new")
	syncReq.Header.Set(protocol.HeaderProtocol, "2")
	syncReq.Header.Set(protocol.HeaderVersion, "0.1.0")
	syncRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 for old peer sync, got %d body=%s", syncRec.Code, syncRec.Body.String())
	}
	if !strings.Contains(syncRec.Body.String(), protocol.ErrCodePeerVersionTooOld) {
		t.Fatalf("expected %s in 426 body, got %s", protocol.ErrCodePeerVersionTooOld, syncRec.Body.String())
	}

	// 2. Escape hatch: old peer CAN still fetch /api/update/self-bundle and /api/cluster/status!
	bundleReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/update/self-bundle?os=%s&arch=%s&kind=binary", runtime.GOOS, runtime.GOARCH), nil)
	bundleReq.Host = "127.0.0.1:3789"
	bundleReq.Header.Set("Authorization", "Bearer tok-new")
	bundleReq.Header.Set(protocol.HeaderProtocol, "1")
	bundleReq.Header.Set(protocol.HeaderVersion, "0.1.0")
	bundleRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(bundleRec, bundleReq)
	if bundleRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on self-bundle escape hatch, got %d body=%s", bundleRec.Code, bundleRec.Body.String())
	}
	if gotVer := bundleRec.Header().Get(update.HeaderBundleVersion); gotVer != "0.2.0" {
		t.Fatalf("bundle header version = %q, want 0.2.0", gotVer)
	}

	// 3. Fake old peer (0.1.0) -> join preview reports incompatible; join returns 426.
	oldPeerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/meta":
			_ = json.NewEncoder(w).Encode(protocol.ServerInfo{
				ProtocolVersion: 2,
				Version:         "0.1.0",
				MinPeerVersion:  "0.1.0",
				HostID:          "old-host",
			})
		case "/api/cluster/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"selfHostId":     "old-host",
				"activeHostId":   "old-host",
				"roleState":      "active",
				"version":        "0.1.0",
				"minPeerVersion": "0.1.0",
				"hosts": []map[string]any{
					{"hostId": "old-host", "isSelf": true, "online": true, "version": "0.1.0", "minPeerVersion": "0.1.0"},
				},
			})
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
	if prevRec.Code != http.StatusOK {
		t.Fatalf("join preview status = %d body=%s", prevRec.Code, prevRec.Body.String())
	}
	var prevBody struct {
		CompatStatus    string `json:"compatStatus"`
		CompatReason    string `json:"compatReason"`
		RequiredVersion string `json:"requiredVersion"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevBody); err != nil {
		t.Fatal(err)
	}
	if prevBody.CompatStatus != protocol.CompatIncompatible || prevBody.CompatReason != protocol.ErrCodePeerVersionTooOld || prevBody.RequiredVersion != "0.2.0" {
		t.Fatalf("unexpected join preview compat: %+v", prevBody)
	}

	joinReq := httptest.NewRequest(http.MethodPost, "/api/cluster/join", strings.NewReader(fmt.Sprintf(`{"peerUrl":%q}`, oldPeerSrv.URL)))
	joinReq.Host = "127.0.0.1:3789"
	joinReq.Header.Set("Authorization", "Bearer tok-new")
	joinRec := httptest.NewRecorder()
	srvNew.srv.Handler.ServeHTTP(joinRec, joinReq)
	if joinRec.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 on incompatible cluster join, got %d body=%s", joinRec.Code, joinRec.Body.String())
	}
}

func TestRemoteNodeCompatQuarantineAndAutoSelfUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only remote node auto-update test")
	}

	prevAppVer := protocol.AppVersion
	prevMinNode := protocol.MinNodeVersion
	t.Cleanup(func() {
		protocol.AppVersion = prevAppVer
		protocol.MinNodeVersion = prevMinNode
	})
	protocol.AppVersion = "0.2.0"
	protocol.MinNodeVersion = "0.2.0"

	hubDir := t.TempDir()
	hubBin := filepath.Join(hubDir, "pebble")
	writeChannelFakePebbleBinary(t, hubBin, "0.2.0", "hub2222")

	srv, hubInst := newTestServer(t, `{
		"http": {
			"host": "127.0.0.1",
			"port": 0,
			"apiToken": "admin-tok",
			"deviceTokens": [{"id": "dt-node", "nodeId": "node-old", "token": "node-tok", "scopes": ["node"]}]
		},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	srv.SetUpdater(update.NewManager(update.Options{
		StateDir:          filepath.Join(hubDir, "state"),
		CurrentVersion:    "0.2.0",
		InstallTargetPath: hubBin,
	}))
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	// Scoped bot token must be forbidden from /api/update/self-bundle.
	scopedTok := hubInst.IssueScopedToken(hub.ScopedTokenClaims{BotID: "a"})
	scopedReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/update/self-bundle", nil)
	scopedReq.Header.Set("Authorization", "Bearer "+scopedTok)
	scopedResp, err := ts.Client().Do(scopedReq)
	if err != nil {
		t.Fatal(err)
	}
	scopedResp.Body.Close()
	if scopedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bot scoped token on self-bundle, got %d", scopedResp.StatusCode)
	}

	// Connect an outdated Remote Node (v0.1.0) with a node-scoped device token.
	nodeDir := t.TempDir()
	nodeBin := filepath.Join(nodeDir, "pebble")
	writeChannelFakePebbleBinary(t, nodeBin, "0.1.0", "oldnode")

	var (
		restartMu  sync.Mutex
		restartReq *update.RestartRequest
		restartCh  = make(chan update.RestartRequest, 1)
	)
	agent := node.NewAgent(node.AgentOptions{
		NodeID:           "node-old",
		Name:             "Old Node",
		BaseURL:          ts.URL,
		Token:            "node-tok",
		Permissions:      []string{node.PermExec},
		Enabled:          true,
		AutoUpdate:       true,
		UpdateStateDir:   filepath.Join(nodeDir, "state"),
		UpdateTargetPath: nodeBin,
		UpdateIdleWait:   20 * time.Millisecond,
		VersionOverride:  "0.1.0",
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

	// Wait until node registers as incompatible on Hub.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := srv.nodes().Get("node-old"); ok && info.Connected {
			if info.CompatStatus != protocol.CompatIncompatible || info.RequiredVersion != "0.2.0" {
				t.Fatalf("expected node-old to be incompatible (req 0.2.0), got %+v", info)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Attempting to call exec on the incompatible node must return 426 node_version_too_old.
	callReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/nodes/node-old/call", strings.NewReader(`{"action":"exec","args":{"command":"echo hi"}}`))
	callReq.Header.Set("Authorization", "Bearer admin-tok")
	callResp, err := ts.Client().Do(callReq)
	if err != nil {
		t.Fatal(err)
	}
	var callBody bytes.Buffer
	_, _ = callBody.ReadFrom(callResp.Body)
	callResp.Body.Close()
	if callResp.StatusCode != http.StatusUpgradeRequired || !strings.Contains(callBody.String(), protocol.ErrCodeNodeVersionTooOld) {
		t.Fatalf("expected 426 %s for incompatible node call, got %d body=%s", protocol.ErrCodeNodeVersionTooOld, callResp.StatusCode, callBody.String())
	}

	// Meanwhile, node automatically pulls v0.2.0 copy over /api/update/self-bundle and triggers restart!
	wantNodeBin, _ := filepath.EvalSymlinks(nodeBin)
	select {
	case req := <-restartCh:
		if req.NewVersion != "0.2.0" || req.TargetPath != wantNodeBin {
			t.Fatalf("unexpected node restart req: %+v (want target=%s)", req, wantNodeBin)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for outdated remote node to auto-pull update from Hub")
	}

	restartMu.Lock()
	gotReq := restartReq
	restartMu.Unlock()
	if gotReq == nil || gotReq.NewVersion != "0.2.0" {
		t.Fatalf("unexpected recorded restart req: %+v", gotReq)
	}
	hubBytes, _ := os.ReadFile(hubBin)
	nodeBytes, _ := os.ReadFile(nodeBin)
	if !bytes.Equal(nodeBytes, hubBytes) {
		t.Fatal("expected remote node binary to be replaced by Hub copy")
	}
}
