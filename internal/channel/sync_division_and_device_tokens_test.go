package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncConfiguredPeersMeshDivisionAndHTTPFallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Host A with a message, a media attachment, and a workspace file.
	hostA, srvA, _ := newStarterMeshTestServer(t, "host-a-tok")
	var (
		manifestWithMedia    atomic.Int32
		manifestWithoutMedia atomic.Int32
		deltaSkipMsgs        atomic.Int32
		deltaWithMsgs        atomic.Int32
	)
	wrappedA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/manifest":
			if r.URL.Query().Get("media") == "1" {
				manifestWithMedia.Add(1)
			} else {
				manifestWithoutMedia.Add(1)
			}
		case "/api/sync/delta":
			if r.Method == http.MethodGet {
				if r.URL.Query().Get("skipMessages") == "1" {
					deltaSkipMsgs.Add(1)
				} else {
					deltaWithMsgs.Add(1)
				}
			}
		}
		srvA.srv.Handler.ServeHTTP(w, r)
	}))
	defer wrappedA.Close()

	// Write workspace file + send message with media on Host A.
	wsNoteA := filepath.Join(hostA.Config().ProjectRoot, "workspaces", "assistant", "division.md")
	tbMust(t, os.MkdirAll(filepath.Dir(wsNoteA), 0o755))
	tbMust(t, os.WriteFile(wsNoteA, []byte("from host A"), 0o644))

	tinyPNG := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	outBody, _ := json.Marshal(map[string]any{
		"text":   "division test message",
		"images": []map[string]any{{"dataBase64": base64.StdEncoding.EncodeToString(tinyPNG), "filename": "div.png"}},
	})
	code, rawMsg := doMeshTestAPI(t, wrappedA.URL, "host-a-tok", http.MethodPost, "/api/bots/assistant/outbound", string(outBody))
	tbFailIf(t, code != http.StatusOK, "POST outbound status=%d body=%s", code, string(rawMsg))
	var sentMsg state.ChatMessage
	tbMust(t, json.Unmarshal(rawMsg, &sentMsg))
	mediaID := sentMsg.Media[0].ID

	// Case 1: Host B has Mesh enabled and connected to Host A -> HTTP must skip media & messages.
	hostB, srvB, _ := newStarterMeshTestServer(t, "host-b-tok")
	hostA.RegisterDeviceMeshPeer("host-b", hostB.MeshNode().PeerID(), hostB.MeshNode().LocalAddr().String())
	tbMust(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "host-a", Label: "Host A", URL: wrappedA.URL, Token: "host-a-tok", Priority: 10}))

	_, syncedB, _, _, _ := srvB.syncConfiguredPeers(ctx, "pull")
	if syncedB != 1 {
		t.Fatalf("expected Host B syncedPeers=1, got %d", syncedB)
	}
	if manifestWithoutMedia.Load() < 1 || manifestWithMedia.Load() != 0 {
		t.Fatalf("expected Mesh-enabled pull to request manifest without media=1, got without=%d with=%d", manifestWithoutMedia.Load(), manifestWithMedia.Load())
	}
	if deltaSkipMsgs.Load() < 1 || deltaWithMsgs.Load() != 0 {
		t.Fatalf("expected Mesh-enabled pull to request delta with skipMessages=1, got skip=%d with=%d", deltaSkipMsgs.Load(), deltaWithMsgs.Load())
	}
	// Verify Host B got workspace file via HTTP AND message + media via Mesh.
	gotWS, err := os.ReadFile(filepath.Join(hostB.Config().ProjectRoot, "workspaces", "assistant", "division.md"))
	tbFailIf(t, err != nil || string(gotWS) != "from host A", "Host B missing workspace file: %q err=%v", string(gotWS), err)
	gotMediaB, err := os.ReadFile(filepath.Join(hostB.MediaDir(), mediaID))
	tbFailIf(t, err != nil || !bytes.Equal(gotMediaB, tinyPNG), "Host B missing media via Mesh: err=%v", err)

	// Case 2: Host C has Mesh DISABLED -> HTTP must automatically fall back to full sync (media=1 & no skipMessages).
	tmpC := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmpC, "opencode")))
	cfgC, _, err := config.Load(tmpC, "")
	tbMust(t, err)
	meshDisabled := false
	cfgC.Mesh = &config.MeshConfig{Enabled: &meshDisabled}
	cfgC.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: "host-c-tok"}
	storeC, err := state.NewStore(cfgC.StateFile)
	tbMust(t, err)
	t.Cleanup(func() { _ = storeC.Close() })
	hostC := hub.New(cfgC, storeC, nil, harness.NewRegistry())
	t.Cleanup(hostC.Close)
	srvC := NewHTTPServer(hostC, cfgC.HTTP)
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		_ = srvC.Shutdown(sctx)
	})
	tbMust(t, hostC.UpsertClusterPeer(config.SyncPeerConfig{ID: "host-a", Label: "Host A", URL: wrappedA.URL, Token: "host-a-tok", Priority: 10}))

	_, syncedC, _, _, _ := srvC.syncConfiguredPeers(ctx, "pull")
	if syncedC != 1 {
		t.Fatalf("expected Host C syncedPeers=1, got %d", syncedC)
	}
	if manifestWithMedia.Load() < 1 {
		t.Fatalf("expected Mesh-disabled fallback to request manifest with media=1, got %d", manifestWithMedia.Load())
	}
	if deltaWithMsgs.Load() < 1 {
		t.Fatalf("expected Mesh-disabled fallback to request delta without skipMessages=1, got %d", deltaWithMsgs.Load())
	}
	msgsC, err := hostC.Store().ListMessages("assistant", 10)
	tbMust(t, err)
	foundC := false
	for _, m := range msgsC {
		if m.ID == sentMsg.ID {
			foundC = true
			break
		}
	}
	if !foundC {
		t.Fatalf("expected Host C to receive message via HTTP fallback, got %+v", msgsC)
	}
	gotMediaC, err := os.ReadFile(filepath.Join(hostC.MediaDir(), mediaID))
	tbFailIf(t, err != nil || !bytes.Equal(gotMediaC, tinyPNG), "Host C missing media via HTTP fallback: err=%v", err)
}

func TestDeviceTokensSingleWriteSourceAndImmediateAuthIndexRefresh(t *testing.T) {
	t.Parallel()

	h, srv, ts := newStarterMeshTestServer(t, "legacy-admin-tok")
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })

	// 1. Upgrade legacy apiToken -> pbd_* deviceToken.
	upgReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/upgrade-device-token", bytes.NewBufferString(`{"deviceName":"Test iPhone","platform":"ios"}`))
	tbMust(t, err)
	upgReq.Header.Set("Authorization", "Bearer legacy-admin-tok")
	upgReq.Header.Set("Content-Type", "application/json")
	upgReq.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	upgResp, err := ts.Client().Do(upgReq)
	tbMust(t, err)
	defer upgResp.Body.Close()
	if upgResp.StatusCode != http.StatusOK {
		t.Fatalf("upgrade-device-token status=%d", upgResp.StatusCode)
	}
	var upgOut struct {
		OK      bool   `json:"ok"`
		Token   string `json:"token"`
		TokenID string `json:"tokenId"`
	}
	tbMust(t, json.NewDecoder(upgResp.Body).Decode(&upgOut))
	if !upgOut.OK || upgOut.Token == "" || upgOut.TokenID == "" {
		t.Fatalf("unexpected upgrade response: %+v", upgOut)
	}

	// 2. Hub snapshot and HTTPServer copy must match (Hub is single write source).
	hubTokens := h.DeviceTokensSnapshot()
	srv.cfgMu.RLock()
	srvTokens := append([]config.DeviceTokenConfig(nil), srv.cfg.DeviceTokens...)
	srv.cfgMu.RUnlock()
	if !config.DeviceTokensEqual(hubTokens, srvTokens) {
		t.Fatalf("Hub and HTTPServer DeviceTokens diverged after mint: hub=%+v srv=%+v", hubTokens, srvTokens)
	}

	// 3. Newly minted token must immediately authenticate protected routes.
	code, _ := doMeshTestAPI(t, ts.URL, upgOut.Token, http.MethodGet, "/api/mesh/devices", "")
	if code != http.StatusOK {
		t.Fatalf("expected minted device token to immediately auth /api/mesh/devices, got %d", code)
	}

	// 4. Revoke via DELETE /api/mesh/devices/{id} -> Hub + auth index immediately updated.
	delCode, delBody := doMeshTestAPI(t, ts.URL, "legacy-admin-tok", http.MethodDelete, "/api/mesh/devices/"+upgOut.TokenID, "")
	if delCode != http.StatusOK {
		t.Fatalf("DELETE /api/mesh/devices/%s status=%d body=%s", upgOut.TokenID, delCode, string(delBody))
	}
	hubTokensAfter := h.DeviceTokensSnapshot()
	srv.cfgMu.RLock()
	srvTokensAfter := append([]config.DeviceTokenConfig(nil), srv.cfg.DeviceTokens...)
	srv.cfgMu.RUnlock()
	if !config.DeviceTokensEqual(hubTokensAfter, srvTokensAfter) {
		t.Fatalf("Hub and HTTPServer DeviceTokens diverged after revoke")
	}
	codeAfter, _ := doMeshTestAPI(t, ts.URL, upgOut.Token, http.MethodGet, "/api/mesh/devices", "")
	if codeAfter != http.StatusUnauthorized {
		t.Fatalf("expected revoked device token to immediately return 401, got %d", codeAfter)
	}
}

func TestDeliverFastPeerSyncTaskDoFilesWithPortableAndMediaFallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Target peer A with an HTTP spy recording /api/sync/portable and /api/sync/manifest?media=1.
	_, srvA, _ := newStarterMeshTestServer(t, "peer-a-tok")
	var (
		portablePostCount atomic.Int32
		manifestWithMedia atomic.Int32
	)
	wrappedA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/sync/portable" && r.Method == http.MethodPost:
			portablePostCount.Add(1)
		case r.URL.Path == "/api/sync/manifest" && r.URL.Query().Get("media") == "1":
			manifestWithMedia.Add(1)
		}
		srvA.srv.Handler.ServeHTTP(w, r)
	}))
	defer wrappedA.Close()

	// Sender B with Mesh enabled (connected to A) so meshConnected == true,
	// testing that:
	// 1. Combined doFiles + doPortable (with nil portableRaw, as produced by runFastPeerSyncBatch)
	//    still pushes portable config instead of setting SkipPortable: true.
	// 2. When meshSynced is false (doMessages=false, doEventLog=false, or mesh sync failure),
	//    SkipMedia is false so HTTP manifest requests media=1.
	hostB, srvB, _ := newStarterMeshTestServer(t, "peer-b-tok")
	peerCfg := config.SyncPeerConfig{ID: "peer-a", Label: "Peer A", URL: wrappedA.URL, Token: "peer-a-tok", Priority: 10}
	tbMust(t, hostB.UpsertClusterPeer(peerCfg))

	wsFileB := filepath.Join(hostB.Config().ProjectRoot, "workspaces", "assistant", "fast-batch.md")
	tbMust(t, os.MkdirAll(filepath.Dir(wsFileB), 0o755))
	tbMust(t, os.WriteFile(wsFileB, []byte("fast batch content"), 0o644))

	err := srvB.deliverFastPeerSyncTask(ctx, peerCfg.ID, fastPeerSyncTask{
		peer:       peerCfg,
		doFiles:    true,
		doPortable: true,
	})
	tbMust(t, err)

	if portablePostCount.Load() < 1 {
		t.Fatalf("expected doFiles+doPortable batch to push /api/sync/portable, got count=%d", portablePostCount.Load())
	}
	if manifestWithMedia.Load() < 1 {
		t.Fatalf("expected meshSynced=false fast sync to request /api/sync/manifest?media=1, got count=%d", manifestWithMedia.Load())
	}
}
