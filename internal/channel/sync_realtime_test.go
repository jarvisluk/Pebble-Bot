package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type echoSyncHarness struct{ kind string }

func (e echoSyncHarness) Kind() string { return e.kind }

func (e echoSyncHarness) Label() string { return e.kind }

func (e echoSyncHarness) RunTurn(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{Text: "reply:hello from mac"}, nil
}

func (e echoSyncHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (e echoSyncHarness) Close() {}

func setupRealtimeSyncNode(t *testing.T, name string, rawCfg string) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(rawCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("%s config.Load: %v", name, err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("%s NewStore: %v", name, err)
	}
	_ = store.GetOrCreateHostID(name)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(echoSyncHarness{kind: "opencode"})
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sync-tok"})
	srv.fastSyncDebounceOverride = 5 * time.Millisecond
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)
	return h, srv, ts
}

func TestFastPeerSyncPinnedBotsAndRealtimeMessages(t *testing.T) {
	t.Parallel()

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "opencode", "privateSessions": true}
  ],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupRealtimeSyncNode(t, "node-b", rawB)

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "opencode", "privateSessions": true}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-b", "label": "Node B", "url": "` + tsB.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubA, _, tsA := setupRealtimeSyncNode(t, "node-a", rawA)

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	startPin := time.Now()
	if _, _, err := hubA.SetPinnedBots([]string{"beta", "alpha"}); err != nil {
		t.Fatalf("SetPinnedBots on node-a: %v", err)
	}

	gotSettingsChanged := false
	deadline := time.After(2 * time.Second)
	for !gotSettingsChanged {
		select {
		case ev := <-evCh:
			if ev.Type == "settings_changed" {
				gotSettingsChanged = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for fast peer pin sync settings_changed on node-b")
		}
	}
	t.Logf("cross-node pin sync latency: %v", time.Since(startPin))

	pinnedB, updatedAtB := hubB.PinnedBotsSnapshot()
	if !slices.Equal(pinnedB, []string{"beta", "alpha"}) || updatedAtB == "" {
		t.Fatalf("node-b pinnedBots = %+v (updatedAt=%q), want [beta alpha]", pinnedB, updatedAtB)
	}

	bundleA := hubA.ExportPortableBundle("node-a")
	if !slices.Equal(bundleA.PinnedBots, []string{"beta", "alpha"}) || bundleA.PinnedBotsUpdatedAt == "" || bundleA.PrimaryBotID != "alpha" {
		t.Fatalf("ExportPortableBundle missing fields: %+v", bundleA)
	}

	startAutoMsg := time.Now()
	sendReq, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/message", bytes.NewBufferString(`{"message":"hello from mac"}`))
	if err != nil {
		t.Fatal(err)
	}
	sendReq.Header.Set("Authorization", "Bearer sync-tok")
	sendReq.Header.Set("Content-Type", "application/json")
	sendResp, err := http.DefaultClient.Do(sendReq)
	if err != nil {
		t.Fatalf("POST /api/bots/alpha/message on node-a: %v", err)
	}
	_ = sendResp.Body.Close()
	if sendResp.StatusCode != http.StatusOK {
		t.Fatalf("send status = %d", sendResp.StatusCode)
	}

	gotUserOnB := false
	gotReplyOnB := false
	deadlineMsg := time.After(3 * time.Second)
	for !(gotUserOnB && gotReplyOnB) {
		select {
		case ev := <-evCh:
			if ev.Type == "message" && ev.BotID == "alpha" {
				if m, ok := ev.Payload.(state.ChatMessage); ok {
					if m.Role == "user" && m.Text == "hello from mac" {
						gotUserOnB = true
					}
					if (m.Role == "assistant" || m.Role == "agent_reply") && m.Text == "reply:hello from mac" {
						gotReplyOnB = true
					}
				}
			}
		case <-deadlineMsg:
			t.Fatalf("timed out waiting for automatic fast peer message sync on node-b (user=%v reply=%v)", gotUserOnB, gotReplyOnB)
		}
	}
	t.Logf("end-to-end auto message sync (node-a -> node-b SSE) latency: %v", time.Since(startAutoMsg))

	statusReq, _ := http.NewRequest(http.MethodGet, tsB.URL+"/api/bots", nil)
	statusReq.Header.Set("Authorization", "Bearer sync-tok")
	statusResp, err := http.DefaultClient.Do(statusReq)
	if err != nil {
		t.Fatalf("GET /api/bots: %v", err)
	}
	defer statusResp.Body.Close()
	var botsBody struct {
		BotPreviewsIncluded bool            `json:"botPreviewsIncluded"`
		Bots                []hub.BotStatus `json:"bots"`
	}
	if err := json.NewDecoder(statusResp.Body).Decode(&botsBody); err != nil {
		t.Fatalf("decode /api/bots: %v", err)
	}
	if !botsBody.BotPreviewsIncluded {
		t.Fatal("expected botPreviewsIncluded=true in /api/bots response")
	}
	var alphaPreview *state.ChatMessage
	for i := range botsBody.Bots {
		if botsBody.Bots[i].ID == "alpha" {
			alphaPreview = botsBody.Bots[i].LastMessage
		}
	}
	if alphaPreview == nil || alphaPreview.Text != "reply:hello from mac" {
		t.Fatalf("unexpected alpha lastMessage preview: %+v", alphaPreview)
	}

	_, err = hubB.Store().AppendMessage(state.ChatMessage{
		ID:         "msg-private-beta",
		BotID:      "beta",
		Role:       "assistant",
		From:       "beta",
		Text:       "top secret beta preview",
		OriginHost: hubB.HostID(),
		CreatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})
	if err != nil {
		t.Fatal(err)
	}
	hubB.InvalidateBotStatusCache("beta")
	alphaScopedTok := hubB.GetOrIssueBotToken("alpha")
	scopedReq, _ := http.NewRequest(http.MethodGet, tsB.URL+"/api/bots", nil)
	scopedReq.Header.Set("Authorization", "Bearer "+alphaScopedTok)
	scopedResp, err := http.DefaultClient.Do(scopedReq)
	if err != nil {
		t.Fatalf("scoped GET /api/bots: %v", err)
	}
	defer scopedResp.Body.Close()
	var scopedBody struct {
		Bots []hub.BotStatus `json:"bots"`
	}
	if err := json.NewDecoder(scopedResp.Body).Decode(&scopedBody); err != nil {
		t.Fatal(err)
	}
	for _, b := range scopedBody.Bots {
		if b.ID == "beta" && b.LastMessage != nil {
			t.Fatalf("private bot beta leaked lastMessage to scoped alpha token: %+v", b.LastMessage)
		}
	}
}

func TestPassiveMeshEventSyncReplaysAndBroadcastsMessages(t *testing.T) {
	t.Parallel()

	rawCfg := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "mesh": {"enabled": true, "listenAddr": "127.0.0.1:0"},
  "sync": {"autoSync": true}
}`
	hubA, _, _ := setupRealtimeSyncNode(t, "mesh-a", rawCfg)
	hubB, _, _ := setupRealtimeSyncNode(t, "mesh-b", rawCfg)

	if err := hubA.StartMesh(); err != nil {
		t.Fatalf("hubA.StartMesh: %v", err)
	}
	if err := hubB.StartMesh(); err != nil {
		t.Fatalf("hubB.StartMesh: %v", err)
	}
	mnA := hubA.MeshNode()
	mnB := hubB.MeshNode()
	mnA.AddPeer(mnB.PeerID(), mnB.LocalAddr().String())
	mnB.AddPeer(mnA.PeerID(), mnA.LocalAddr().String())

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	msg := state.ChatMessage{
		ID:         "msg-mesh-passive-1",
		BotID:      "alpha",
		Role:       "assistant",
		From:       "alpha",
		Text:       "hello over quic mesh",
		OriginHost: hubA.HostID(),
		CreatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
	}
	if _, err := hubA.Store().AppendMessage(msg); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if _, err := hubA.EventLogBridge().RecordMessage(context.Background(), msg); err != nil {
		t.Fatalf("RecordMessage: %v", err)
	}

	start := time.Now()
	stats, err := hubA.MeshSync().SyncEventLog(context.Background(), mnB.PeerID())
	if err != nil {
		t.Fatalf("SyncEventLog A -> B: %v", err)
	}
	if stats.Sent == 0 {
		t.Fatalf("expected SyncEventLog to send >= 1 event, got %+v", stats)
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "message" && ev.BotID == "alpha" {
				if got, ok := ev.Payload.(state.ChatMessage); ok && got.ID == "msg-mesh-passive-1" {
					t.Logf("QUIC mesh passive receive -> replay -> SSE broadcast latency: %v", time.Since(start))
					return
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for passive QUIC mesh replay + SSE message broadcast on hubB")
		}
	}
}
