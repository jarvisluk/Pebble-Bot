package channel

import (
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

	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
)

func newStarterMeshTestServer(t *testing.T, apiToken string, extraBots ...config.BotConfig) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "opencode"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(extraBots) > 0 {
		if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
			raw.Bots = append(raw.Bots, extraBots...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cfg, _, err = config.Load(tmp, "")
		if err != nil {
			t.Fatal(err)
		}
	}
	enabled := true
	cfg.Mesh = &config.MeshConfig{
		Enabled:    &enabled,
		ListenAddr: "127.0.0.1:0",
	}
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: apiToken,
	}

	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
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

	if h.MeshNode() == nil || h.MeshSync() == nil || h.EventLog() == nil {
		t.Fatal("expected Hub mesh node, MeshSync, and EventLog to be active")
	}
	return h, srv, ts
}

func doMeshTestAPI(t *testing.T, baseURL, token, method, path, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, baseURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func TestMeshEventLogNegentropyAndMediaCASSyncE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hostA, _, tsA := newStarterMeshTestServer(t, "host-a-tok", config.BotConfig{
		ID:      "worker",
		Name:    "Worker Bot",
		Harness: "opencode",
	})
	hostB, srvB, tsB := newStarterMeshTestServer(t, "host-b-tok")

	tinyPNG := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	outBody, _ := json.Marshal(map[string]any{
		"text": "artifact screenshot over mesh",
		"images": []map[string]any{
			{
				"dataBase64": base64.StdEncoding.EncodeToString(tinyPNG),
				"filename":   "shot.png",
			},
		},
	})
	code, rawMsg := doMeshTestAPI(t, tsA.URL, "host-a-tok", http.MethodPost, "/api/bots/assistant/outbound", string(outBody))
	if code != http.StatusOK {
		t.Fatalf("POST /api/bots/assistant/outbound status=%d body=%s", code, string(rawMsg))
	}
	var sentMsg state.ChatMessage
	if err := json.Unmarshal(rawMsg, &sentMsg); err != nil {
		t.Fatalf("decode outbound message: %v", err)
	}
	if len(sentMsg.Media) != 1 || sentMsg.Media[0].ID == "" {
		t.Fatalf("expected 1 saved media attachment, got %+v", sentMsg.Media)
	}
	mediaID := sentMsg.Media[0].ID
	origMediaBytes, err := os.ReadFile(filepath.Join(hostA.MediaDir(), mediaID))
	if err != nil || !bytes.Equal(origMediaBytes, tinyPNG) {
		t.Fatalf("read Host A media file: len=%d err=%v", len(origMediaBytes), err)
	}

	code, rawDel := doMeshTestAPI(t, tsA.URL, "host-a-tok", http.MethodDelete, "/api/bots/worker", "")
	if code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/worker status=%d body=%s", code, string(rawDel))
	}

	if err := hostB.UpsertClusterPeer(config.SyncPeerConfig{
		ID:       "host-a",
		Label:    "Host A",
		URL:      tsA.URL,
		Token:    "host-a-tok",
		Priority: 10,
	}); err != nil {
		t.Fatalf("UpsertClusterPeer: %v", err)
	}

	code, syncRaw := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	if code != http.StatusOK {
		t.Fatalf("POST /api/mesh/sync status=%d body=%s", code, string(syncRaw))
	}
	var syncResp struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	if err := json.Unmarshal(syncRaw, &syncResp); err != nil {
		t.Fatalf("decode /api/mesh/sync: %v", err)
	}
	if !syncResp.OK || len(syncResp.Results) != 1 {
		t.Fatalf("unexpected syncResp: %+v", syncResp)
	}
	r0 := syncResp.Results[0]
	if r0.EventsReceived <= 0 || r0.ReplayedMessages < 1 || r0.MediaBlobsMaterialized != 1 || r0.MediaBlobsFetched != 1 {
		t.Fatalf("unexpected first mesh sync result: %+v", r0)
	}

	msgsB, err := hostB.Store().ListMessages("assistant", 20)
	if err != nil {
		t.Fatalf("ListMessages B: %v", err)
	}
	var foundMsg *state.ChatMessage
	for i := range msgsB {
		if msgsB[i].ID == sentMsg.ID {
			foundMsg = &msgsB[i]
			break
		}
	}
	if foundMsg == nil {
		t.Fatalf("expected message %s synced to Host B", sentMsg.ID)
	}
	if foundMsg.OriginHost != hostA.HostID() {
		t.Fatalf("OriginHost = %q, want %q", foundMsg.OriginHost, hostA.HostID())
	}
	if len(foundMsg.Media) != 1 || foundMsg.Media[0].ID != mediaID {
		t.Fatalf("unexpected media refs on synced message: %+v", foundMsg.Media)
	}

	gotMediaBytes, err := os.ReadFile(filepath.Join(hostB.MediaDir(), mediaID))
	if err != nil {
		t.Fatalf("expected materialized media on Host B: %v", err)
	}
	if !bytes.Equal(gotMediaBytes, origMediaBytes) {
		t.Fatalf("materialized media byte mismatch: got %d bytes want %d", len(gotMediaBytes), len(origMediaBytes))
	}

	botEnt, ok, err := hostB.EventLog().GetEntity(ctx, eventlog.EntityTypeBot, "assistant")
	if err != nil || !ok || botEnt.Deleted {
		t.Fatalf("expected assistant entity projected on Host B: ok=%v deleted=%v err=%v", ok, botEnt.Deleted, err)
	}
	workerEnt, ok, err := hostB.EventLog().GetEntity(ctx, eventlog.EntityTypeBot, "worker")
	if err != nil || !ok || !workerEnt.Deleted {
		t.Fatalf("expected worker deletion tombstone projected on Host B: ok=%v deleted=%v err=%v", ok, workerEnt.Deleted, err)
	}

	code2, syncRaw2 := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	if code2 != http.StatusOK {
		t.Fatalf("second POST /api/mesh/sync status=%d body=%s", code2, string(syncRaw2))
	}
	var syncResp2 struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	if err := json.Unmarshal(syncRaw2, &syncResp2); err != nil {
		t.Fatalf("decode second /api/mesh/sync: %v", err)
	}
	r1 := syncResp2.Results[0]
	if r1.EventsReceived != 0 || r1.ReplayedMessages != 0 || r1.MediaBlobsMaterialized != 0 || r1.MediaBlobsFetched != 0 {
		t.Fatalf("expected idempotent second mesh sync, got %+v", r1)
	}

	_, syncedPeers, _, _, _ := srvB.syncConfiguredPeers(ctx, "pull")
	if syncedPeers != 1 {
		t.Fatalf("expected syncConfiguredPeers syncedPeers=1, got %d", syncedPeers)
	}
}

func TestMeshMediaBlobReplayRejectsPathTraversal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hostA, _, tsA := newStarterMeshTestServer(t, "host-a-tok")
	hostB, _, tsB := newStarterMeshTestServer(t, "host-b-tok")

	blobRef, err := hostA.EventLog().PutBlob(ctx, "text/plain", bytes.NewReader([]byte("EVIL=1")))
	if err != nil {
		t.Fatal(err)
	}
	hashHex := hex.EncodeToString(blobRef.Hash[:])

	for _, badID := range []string{"../hub.db", ".env", "state/hub.db"} {
		recJSON, _ := json.Marshal(state.MediaBlobRecord{
			MediaID:  badID,
			BlobHash: hashHex,
			MimeType: "text/plain",
			Size:     blobRef.Size,
		})
		payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID: badID,
			Data:     recJSON,
		})
		if perr != nil {
			t.Fatal(perr)
		}
		if _, aerr := hostA.EventLog().AppendLocal(ctx, state.MediaStreamID(badID), state.EventKindMediaBlob, payload); aerr != nil {
			t.Fatal(aerr)
		}
	}

	if err := hostB.UpsertClusterPeer(config.SyncPeerConfig{
		ID:       "host-a",
		Label:    "Host A",
		URL:      tsA.URL,
		Token:    "host-a-tok",
		Priority: 10,
	}); err != nil {
		t.Fatal(err)
	}

	code, syncRaw := doMeshTestAPI(t, tsB.URL, "host-b-tok", http.MethodPost, "/api/mesh/sync", `{"hostId":"host-a"}`)
	if code != http.StatusOK {
		t.Fatalf("POST /api/mesh/sync status=%d body=%s", code, string(syncRaw))
	}
	var syncResp struct {
		OK      bool                 `json:"ok"`
		Results []MeshSyncPeerResult `json:"results"`
	}
	if err := json.Unmarshal(syncRaw, &syncResp); err != nil {
		t.Fatal(err)
	}
	if len(syncResp.Results) != 1 || syncResp.Results[0].MediaBlobsMaterialized != 0 {
		t.Fatalf("expected 0 materialized files for malicious media IDs, got %+v", syncResp.Results)
	}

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
