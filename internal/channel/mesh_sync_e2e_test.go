package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newStarterMeshTestServer(t *testing.T, apiToken string, extraBots ...config.BotConfig) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _, err := config.Load(tmp, "")
	tbMust(t, err)
	if len(extraBots) > 0 {
		if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
			raw.Bots = append(raw.Bots, extraBots...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cfg, _, err = config.Load(tmp, "")
		tbMust(t, err)
	}
	enabled := true
	cfg.Mesh, cfg.HTTP = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)
	tbFailNowIf(t, h.MeshNode() == nil || h.MeshSync() == nil || h.EventLog() == nil, "expected Hub mesh node, MeshSync, and EventLog to be active")
	return h, srv, ts
}
func doMeshTestAPI(t *testing.T, baseURL, token, method, path, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	tbIf(body != "", func() { reader = strings.NewReader(body) })
	req := tbVal(http.NewRequest(method, baseURL+path, reader))(t)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
	resp := tbVal((&http.Client{Timeout: 10 * time.Second}).Do(req))(t)
	defer resp.Body.Close()
	raw := tbVal(io.ReadAll(resp.Body))(t)
	return resp.StatusCode, raw
}
func TestMeshEventLogNegentropyAndMediaCASSyncE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	hostA, _, tsA := newStarterMeshTestServer(t, "host-a-tok", config.BotConfig{ID: "worker", Name: "Worker Bot", Harness: "opencode"})
	hostB, srvB, tsB := newStarterMeshTestServer(t, "host-b-tok")
	tinyPNG := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	outBody, _ := json.Marshal(map[string]any{"text": "artifact screenshot over mesh", "images": []map[string]any{{"dataBase64": base64.StdEncoding.EncodeToString(tinyPNG), "filename": "shot.png"}}})
	code, rawMsg := doMeshTestAPI(t, tsA.URL, "host-a-tok", http.MethodPost, "/api/bots/assistant/outbound", string(outBody))
	tbFailIf(t, code != http.StatusOK, "POST /api/bots/assistant/outbound status=%d body=%s", code, string(rawMsg))
	var sentMsg state.ChatMessage
	tbMustf(t, json.Unmarshal(rawMsg, &sentMsg), "decode outbound message: %v")
	tbLazyF(t, len(sentMsg.Media) != 1 || sentMsg.Media[0].ID == "", "expected 1 saved media attachment, got %+v", func() []any { return []any{sentMsg.Media} })
	mediaID := sentMsg.Media[0].ID
	origMediaBytes, err := os.ReadFile(filepath.Join(hostA.MediaDir(), mediaID))
	tbFailIf(t, err != nil || !bytes.Equal(origMediaBytes, tinyPNG), "read Host A media file: len=%d err=%v", len(origMediaBytes), err)
	code, rawDel := doMeshTestAPI(t, tsA.URL, "host-a-tok", http.MethodDelete, "/api/bots/worker", "")
	tbFailIf(t, code != http.StatusOK, "DELETE /api/bots/worker status=%d body=%s", code, string(rawDel))
	hostA.RegisterDeviceMeshPeer("host-b", hostB.MeshNode().PeerID(), hostB.MeshNode().LocalAddr().String())
	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "host-a-tok", Priority: 10}), "UpsertClusterPeer: %v")
	code, syncRaw := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	tbFailIf(t, code != http.StatusOK, "POST /api/mesh/sync status=%d body=%s", code, string(syncRaw))
	var syncResp struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	tbMustf(t, json.Unmarshal(syncRaw, &syncResp), "decode /api/mesh/sync: %v")
	tbFailIf(t, !syncResp.OK || len(syncResp.Results) != 1, "unexpected syncResp: %+v", syncResp)
	r0 := syncResp.Results[0]
	tbFailIf(t, r0.Error != "", "unexpected first mesh sync error: %+v", r0)
	// Event-driven peer-connect sync may already have reconciled host-a before this explicit POST;
	// if this POST performed the initial pull, verify full replay and CAS fetch counts.
	if r0.EventsReceived > 0 {
		tbFailIf(t, r0.ReplayedMessages < 1 || r0.MediaBlobsMaterialized != 1 || r0.MediaBlobsFetched != 1, "unexpected first mesh sync result: %+v", r0)
	}
	msgsB, err := hostB.Store().ListMessages("assistant", 20)
	tbFailIf(t, err != nil, "ListMessages B: %v", err)
	var foundMsg *state.ChatMessage
	for i := range msgsB {
		if msgsB[i].ID == sentMsg.ID {
			foundMsg = &msgsB[i]
			break
		}
	}
	tbLazyF(t, foundMsg == nil, "expected message %s synced to Host B", func() []any { return []any{sentMsg.ID} })
	tbLazyF(t, foundMsg.OriginHost != hostA.HostID(), "OriginHost = %q, want %q", func() []any { return []any{foundMsg.OriginHost, hostA.HostID()} })
	tbLazyF(t, len(foundMsg.Media) != 1 || foundMsg.Media[0].ID != mediaID, "unexpected media refs on synced message: %+v", func() []any { return []any{foundMsg.Media} })
	gotMediaBytes, err := os.ReadFile(filepath.Join(hostB.MediaDir(), mediaID))
	tbFailIf(t, err != nil, "expected materialized media on Host B: %v", err)
	tbFailIf(t, !bytes.Equal(gotMediaBytes, origMediaBytes), "materialized media byte mismatch: got %d bytes want %d", len(gotMediaBytes), len(origMediaBytes))
	// Bot entity streams are no longer dual-written to eventlog.db; they sync via PortableBundle.
	if botEnt, ok, err := hostB.EventLog().GetEntity(ctx, eventlog.EntityTypeBot, "assistant"); err != nil || ok {
		t.Fatalf("expected no bot.* entity dual-write in eventlog on Host B: ok=%v ent=%+v err=%v", ok, botEnt, err)
	}
	if workerEnt, ok, err := hostB.EventLog().GetEntity(ctx, eventlog.EntityTypeBot, "worker"); err != nil || ok {
		t.Fatalf("expected no worker bot.* entity dual-write in eventlog on Host B: ok=%v ent=%+v err=%v", ok, workerEnt, err)
	}
	code2, syncRaw2 := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	tbFailIf(t, code2 != http.StatusOK, "second POST /api/mesh/sync status=%d body=%s", code2, string(syncRaw2))
	var syncResp2 struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	tbMustf(t, json.Unmarshal(syncRaw2, &syncResp2), "decode second /api/mesh/sync: %v")
	if r1 := syncResp2.Results[0]; r1.EventsReceived != 0 || r1.ReplayedMessages != 0 || r1.MediaBlobsMaterialized != 0 || r1.MediaBlobsFetched != 0 {
		t.Fatalf("expected idempotent second mesh sync, got %+v", r1)
	}
	_, syncedPeers, _, _, _ := srvB.syncConfiguredPeers(ctx, "pull")
	tbFailIf(t, syncedPeers != 1, "expected syncConfiguredPeers syncedPeers=1, got %d", syncedPeers)
}
func TestMeshMediaBlobReplayRejectsPathTraversal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hostA, _, tsA := newStarterMeshTestServer(t, "host-a-tok")
	hostB, _, tsB := newStarterMeshTestServer(t, "host-b-tok")
	blobRef, err := hostA.EventLog().PutBlob(ctx, "text/plain", bytes.NewReader([]byte("EVIL=1")))
	tbMust(t, err)
	hashHex := hex.EncodeToString(blobRef.Hash[:])
	for _, badID := range []string{"../hub.db", ".env", "state/hub.db"} {
		recJSON, _ := json.Marshal(state.MediaBlobRecord{MediaID: badID, BlobHash: hashHex, MimeType: "text/plain", Size: blobRef.Size})
		payload := tbVal(eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: badID, Data: recJSON}))(t)
		if _, aerr := hostA.EventLog().AppendLocal(ctx, state.MediaStreamID(badID), state.EventKindMediaBlob, payload); aerr != nil {
			t.Fatal(aerr)
		}
	}
	hostA.RegisterDeviceMeshPeer("host-b", hostB.MeshNode().PeerID(), hostB.MeshNode().LocalAddr().String())
	tbMust(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "host-a-tok", Priority: 10}))
	code, syncRaw := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	tbFailIf(t, code != http.StatusOK, "POST /api/mesh/sync status=%d body=%s", code, string(syncRaw))
	var syncResp struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	tbMust(t, json.Unmarshal(syncRaw, &syncResp))
	tbLazyF(t, len(syncResp.Results) != 1 || syncResp.Results[0].MediaBlobsMaterialized != 0, "expected 0 materialized files for malicious media IDs, got %+v", func() []any { return []any{syncResp.Results} })
	stateDirB := filepath.Dir(hostB.MediaDir())
	if _, err := os.Stat(filepath.Join(stateDirB, ".env")); !os.IsNotExist(err) {
		t.Fatalf("expected %s/.env not to exist", stateDirB)
	}
	if _, err := os.Stat(filepath.Join(hostB.MediaDir(), ".env")); !os.IsNotExist(err) {
		t.Fatalf("expected media/.env not to exist")
	}
	if raw, rerr := os.ReadFile(hostB.Store().DBPath()); rerr != nil || bytes.Equal(raw, []byte("EVIL=1")) {
		t.Fatalf("hub.db must never be overwritten by media.blob replay")
	}
}
