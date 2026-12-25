package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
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
)

type echoSyncHarness struct{ kind string }

func (e echoSyncHarness) Kind() string  { return e.kind }
func (e echoSyncHarness) Label() string { return e.kind }
func (e echoSyncHarness) RunTurn(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{Text: "reply:hello from mac"}, nil
}
func (e echoSyncHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (e echoSyncHarness) Close()                                   {}
func setupRealtimeSyncNode(t *testing.T, name string, rawCfg string) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "%s config.Load: %v", name, err)
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbFailIf(t, err != nil, "%s NewStore: %v", name, err)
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
	tbMustf(t, tbDrop2(hubA.SetPinnedBots([]string{"beta", "alpha"})), "SetPinnedBots on node-a: %v")
	gotSettingsChanged, deadline := false, time.After(2*time.Second)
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
	tbFailIf(t, !slices.Equal(pinnedB, []string{"beta", "alpha"}) || updatedAtB == "", "node-b pinnedBots = %+v (updatedAt=%q), want [beta alpha]", pinnedB, updatedAtB)
	bundleA := hubA.ExportPortableBundle("node-a")
	tbFailIf(t, !slices.Equal(bundleA.PinnedBots, []string{"beta", "alpha"}) || bundleA.PinnedBotsUpdatedAt == "" || bundleA.PrimaryBotID != "alpha", "ExportPortableBundle missing fields: %+v", bundleA)
	startAutoMsg := time.Now()
	sendReq, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/message", bytes.NewBufferString(`{"message":"hello from mac"}`))
	tbMust(t, err)
	sendReq.Header.Set("Authorization", "Bearer sync-tok")
	sendReq.Header.Set("Content-Type", "application/json")
	sendResp, err := http.DefaultClient.Do(sendReq)
	tbFailIf(t, err != nil, "POST /api/bots/alpha/message on node-a: %v", err)
	_ = sendResp.Body.Close()
	tbFailIf(t, sendResp.StatusCode != http.StatusOK, "send status = %d", sendResp.StatusCode)
	gotUserOnB, gotReplyOnB, deadlineMsg := false, false, time.After(3*time.Second)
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
	tbFailIf(t, err != nil, "GET /api/bots: %v", err)
	defer statusResp.Body.Close()
	var botsBody struct {
		BotPreviewsIncluded bool            `json:"botPreviewsIncluded"`
		Bots                []hub.BotStatus `json:"bots"`
	}
	tbMustf(t, json.NewDecoder(statusResp.Body).Decode(&botsBody), "decode /api/bots: %v")
	tbFailNowIf(t, !botsBody.BotPreviewsIncluded, "expected botPreviewsIncluded=true in /api/bots response")
	var alphaPreview *state.ChatMessage
	for i := range botsBody.Bots {
		if botsBody.Bots[i].ID == "alpha" {
			alphaPreview = botsBody.Bots[i].LastMessage
		}
	}
	tbFailIf(t, alphaPreview == nil || alphaPreview.Text != "reply:hello from mac", "unexpected alpha lastMessage preview: %+v", alphaPreview)
	tbMust(t, tbDrop1(hubB.Store().AppendMessage(state.ChatMessage{ID: "msg-private-beta", BotID: "beta", Role: "assistant", From: "beta", Text: "top secret beta preview", OriginHost: hubB.HostID(), CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat)})))
	hubB.InvalidateBotStatusCache("beta")
	alphaScopedTok := hubB.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	scopedReq, _ := http.NewRequest(http.MethodGet, tsB.URL+"/api/bots", nil)
	scopedReq.Header.Set("Authorization", "Bearer "+alphaScopedTok)
	scopedResp := tbVal(http.DefaultClient.Do(scopedReq))(t, "scoped GET /api/bots: %v")
	defer scopedResp.Body.Close()
	var scopedBody struct {
		Bots []hub.BotStatus `json:"bots"`
	}
	tbMust(t, json.NewDecoder(scopedResp.Body).Decode(&scopedBody))
	for _, b := range scopedBody.Bots {
		tbFailIf(t, b.ID == "beta" && b.LastMessage != nil, "private bot beta leaked lastMessage to scoped alpha token: %+v", b.LastMessage)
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
	tbMustf(t, hubA.StartMesh(), "hubA.StartMesh: %v")
	tbMustf(t, hubB.StartMesh(), "hubB.StartMesh: %v")
	mnA, mnB := hubA.MeshNode(), hubB.MeshNode()
	hubA.RegisterDeviceMeshPeer("mesh-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("mesh-a", mnA.PeerID(), mnA.LocalAddr().String())
	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)
	msg := state.ChatMessage{ID: "msg-mesh-passive-1", BotID: "alpha", Role: "assistant", From: "alpha", Text: "hello over quic mesh", OriginHost: hubA.HostID(), CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat)}
	tbMustf(t, tbDrop1(hubA.Store().AppendMessage(msg)), "AppendMessage: %v")
	tbMustf(t, tbDrop1(hubA.EventLogBridge().RecordMessage(context.Background(), msg)), "RecordMessage: %v")
	start, stats := time.Now(), tbVal(hubA.MeshSync().SyncEventLog(context.Background(), mnB.PeerID()))(t, "SyncEventLog A -> B: %v")
	tbFailIf(t, stats.Sent == 0, "expected SyncEventLog to send >= 1 event, got %+v", stats)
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

func TestFastPeerSyncSessionContextAndGlobalSettings(t *testing.T) {
	t.Parallel()
	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupRealtimeSyncNode(t, "node-b", rawB)
	rawA := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-b", "label": "Node B", "url": "` + tsB.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubA, _, _ := setupRealtimeSyncNode(t, "node-a", rawA)
	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	autoRotate := true
	tbMust(t, hubA.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: &autoRotate, MinRotateTokens: 44000}))
	tbMust(t, hubA.SetDefaultPermissionMode(config.PermissionModeAsk))
	tbMust(t, hubA.SetDefaultRunningSendMode(config.RunningSendModeQueue))

	deadline := time.After(3 * time.Second)
	for {
		scB := hubB.SessionContextConfig()
		if scB.IsAutoRotate() && scB.MinRotateTokens == 44000 && hubB.DefaultPermissionMode() == config.PermissionModeAsk && hubB.DefaultRunningSendMode() == config.RunningSendModeQueue {
			break
		}
		select {
		case <-evCh:
		case <-deadline:
			t.Fatalf("timed out waiting for global settings fast sync on node-b: sc=%+v perm=%q send=%q", hubB.SessionContextConfig(), hubB.DefaultPermissionMode(), hubB.DefaultRunningSendMode())
		}
	}
}

func TestHandleSyncDeltaPostBroadcastsBotStatusOnSessionSync(t *testing.T) {
	t.Parallel()
	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupRealtimeSyncNode(t, "node-b", rawB)
	oldSess, err := hubB.Store().EnsureActiveSession("alpha", "opencode", "m1")
	tbMust(t, err)
	oldTouch := time.Now().UTC().Add(-10 * time.Minute).Format(state.FixedWidthUTCFormat)
	_, err = hubB.Store().RecordTurnDetail(oldSess.ID, state.TurnRecordUpdate{
		Harness:             "opencode",
		Model:               "m1",
		TouchAt:             oldTouch,
		IncrementTurn:       true,
		ContextTokens:       103000,
		ContextWindowTokens: 400000,
	})
	tbMust(t, err)
	hubB.InvalidateBotStatusCache("alpha")

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	delta := state.SyncDelta{
		Sessions: []state.SyncSessionRow{
			{
				ID:           oldSess.ID,
				BotID:        "alpha",
				Status:       "cache_rotated",
				CreatedAt:    oldSess.CreatedAt,
				LastActiveAt: nowStr,
				EndedAt:      nowStr,
				TurnCount:    1,
			},
			{
				ID:                  "ses_synced_new",
				BotID:               "alpha",
				Status:              "active",
				Harness:             "opencode",
				Model:               "m1",
				CreatedAt:           nowStr,
				LastActiveAt:        nowStr,
				LastContextTokens:   34000,
				LastContextWindowTokens: 400000,
			},
		},
	}
	body, err := json.Marshal(delta)
	tbMust(t, err)
	req, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/sync/delta", bytes.NewReader(body))
	tbMust(t, err)
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	tbMust(t, err)
	_ = resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "POST /api/sync/delta status = %d", resp.StatusCode)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" && ev.BotID == "alpha" {
				if st, ok := ev.Payload.(hub.BotStatus); ok && st.Session != nil && st.Session.ID == "ses_synced_new" && st.Session.LastContextTokens == 34000 {
					return
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for bot_status SSE after synced session rotation delta")
		}
	}
}
