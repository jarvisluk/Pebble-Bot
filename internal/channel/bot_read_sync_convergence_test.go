package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func newReadSyncChannelHub(t *testing.T, hostID string, meshEnabled bool) (*hub.Hub, *HTTPServer, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore %s: %v", hostID, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_ = store.SetMeta("sync_host_id", hostID)

	me := meshEnabled
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Node:        &config.NodeConfig{ID: hostID},
		Mesh:        &config.MeshConfig{Enabled: &me, ListenAddr: "127.0.0.1:0"},
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Harness: "claude"}},
	}
	h := hub.New(cfg, store, nil, nil)
	t.Cleanup(func() { h.Close() })
	if meshEnabled {
		if err := h.StartMesh(); err != nil {
			t.Fatalf("StartMesh %s: %v", hostID, err)
		}
	}
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return h, srv, dir
}

func TestReplayMeshEventLogBroadcastsAuthoritativeBotRead(t *testing.T) {
	t.Parallel()
	hubA, _, _ := newReadSyncChannelHub(t, "host-a", true)
	hubB, srvB, _ := newReadSyncChannelHub(t, "host-b", true)

	ctx := context.Background()
	base := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	msg1 := state.ChatMessage{
		ID:         "msg_race_1",
		BotID:      "ops",
		Role:       "assistant",
		From:       "bot:ops",
		Text:       "already read on host A",
		OriginHost: "host-a",
		CreatedAt:  base.Format(state.FixedWidthUTCFormat),
	}
	if _, err := hubA.Store().AppendMessage(msg1); err != nil {
		t.Fatalf("hubA AppendMessage: %v", err)
	}
	msgEv, err := hubA.EventLogBridge().RecordMessage(ctx, msg1)
	if err != nil {
		t.Fatalf("hubA RecordMessage: %v", err)
	}
	if _, err := hubA.MarkBotRead("ops", msg1.ID, msg1.CreatedAt, false); err != nil {
		t.Fatalf("hubA MarkBotRead: %v", err)
	}

	// Simulate race on hubB: bot_read_state arrives and is merged BEFORE msg_race_1 is replayed.
	readEvents, err := hubA.EventLog().QueryStream(ctx, "mesh:bot_read_state", eventlog.HLC{}, 0)
	if err != nil || len(readEvents) == 0 {
		t.Fatalf("expected bot_read_state event on hubA, got %d err=%v", len(readEvents), err)
	}
	for _, ev := range readEvents {
		if _, err := hubB.EventLog().Append(ctx, ev); err != nil {
			t.Fatalf("hubB Append read event: %v", err)
		}
	}
	hubB.SyncMeshBotReadStateFromStats(ctx, eventlog.ReconcileStats{
		Received:       len(readEvents),
		MinReceivedHLC: readEvents[0].HLC,
		ReceivedEvents: readEvents,
	})

	// Subscribe on hubB before replaying msg_race_1.
	subID, subCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	msgEvents := []eventlog.Event{msgEv}
	for _, ev := range msgEvents {
		if _, err := hubB.EventLog().Append(ctx, ev); err != nil {
			t.Fatalf("hubB Append msg event: %v", err)
		}
	}

	replayed, err := srvB.replayMeshEventLog(ctx, mesh.ZeroPeerID, eventlog.ReconcileStats{
		Received:       len(msgEvents),
		MinReceivedHLC: msgEvents[0].HLC,
		ReceivedEvents: msgEvents,
	})
	if err != nil || replayed.ReplayedMessages != 1 {
		t.Fatalf("replayMeshEventLog: replayed=%+v err=%v", replayed, err)
	}

	// Must receive SSE "message" AND a trailing authoritative "bot_read" with unreadCount=0.
	gotMessage := false
	gotAuthBotReadAfterMessage := false
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for !gotAuthBotReadAfterMessage {
		select {
		case evt := <-subCh:
			if evt.Type == "message" && evt.BotID == "ops" {
				gotMessage = true
			}
			if evt.Type == "bot_read" && evt.BotID == "ops" && gotMessage {
				if p, ok := evt.Payload.(hub.BotReadPayload); ok && p.UnreadCount == 0 && p.LastReadMsgID == msg1.ID {
					gotAuthBotReadAfterMessage = true
				}
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for authoritative bot_read after message SSE (gotMessage=%v)", gotMessage)
		}
	}
}

func TestHTTPFallbackRealtimeBotReadSyncAndHeterogeneousConvergence(t *testing.T) {
	t.Parallel()
	// Two HTTP-only nodes (Mesh disabled) verify real-time MarkBotRead -> HTTP Syncer fallback.
	hubA, srvA, _ := newReadSyncChannelHub(t, "host-a", false)
	hubB, srvB, _ := newReadSyncChannelHub(t, "host-b", false)

	tsB := httptest.NewServer(srvB.srv.Handler)
	defer tsB.Close()
	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()

	autoSync := true
	hubA.Config().Sync = &config.SyncConfig{
		AutoSync: &autoSync,
		Peers:    []config.SyncPeerConfig{{ID: "host-b", URL: tsB.URL}},
	}
	hubB.Config().Sync = &config.SyncConfig{
		AutoSync: &autoSync,
		Peers:    []config.SyncPeerConfig{{ID: "host-a", URL: tsA.URL}},
	}
	srvA.fastSyncDebounceOverride = 2 * time.Millisecond
	srvB.fastSyncDebounceOverride = 2 * time.Millisecond

	base := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	m1 := state.ChatMessage{
		ID: "http_m1", BotID: "ops", Role: "assistant", Text: "reply 1",
		OriginHost: "host-a", CreatedAt: base.Format(state.FixedWidthUTCFormat),
	}
	_, _ = hubA.Store().AppendMessage(m1)
	_, _ = hubB.Store().AppendMessage(m1)

	subID, subCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	// Mark read on hubA without Mesh -> must push via HTTP Syncer delta fallback to hubB.
	if _, err := hubA.MarkBotRead("ops", m1.ID, m1.CreatedAt, false); err != nil {
		t.Fatalf("hubA MarkBotRead: %v", err)
	}

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	gotSSE := false
	for !gotSSE {
		select {
		case evt := <-subCh:
			if evt.Type == "bot_read" && evt.BotID == "ops" {
				if p, ok := evt.Payload.(hub.BotReadPayload); ok && p.UnreadCount == 0 && p.LastReadMsgID == m1.ID {
					gotSSE = true
				}
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for hubB bot_read SSE via HTTP Syncer fallback")
		}
	}

	// Verify heterogeneous HTTP + EventLog 4-round convergence against an older peer
	// that ignores botReadStates on HTTP /api/sync/delta and only syncs EventLog.
	hubNew, srvNew, _ := newReadSyncChannelHub(t, "host-new", true)
	hubOld, _, _ := newReadSyncChannelHub(t, "host-old", true)

	_, _ = hubNew.Store().AppendMessage(m1)
	_, _ = hubOld.Store().AppendMessage(m1)
	if _, err := hubNew.MarkBotRead("ops", m1.ID, m1.CreatedAt, false); err != nil {
		t.Fatalf("hubNew MarkBotRead: %v", err)
	}

	var oldPosts atomic.Int32
	oldMux := http.NewServeMux()
	oldMux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(state.SyncDelta{})
	})
	oldMux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		oldPosts.Add(1)
		// Old node ignores unknown botReadStates JSON field cleanly.
		var raw map[string]any
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	tsOld := httptest.NewServer(oldMux)
	defer tsOld.Close()

	// Also simulate old node receiving EventLog from new node across 4 rounds.
	ctx := context.Background()
	for round := 1; round <= 4; round++ {
		postsBefore := oldPosts.Load()
		if _, err := srvNew.syncService().PushDeltaToPeer(ctx, tsOld.Client(), tsOld.URL, "", "host-old", nil); err != nil {
			t.Fatalf("round %d PushDeltaToPeer to old node: %v", round, err)
		}
		// Replicate eventlog New -> Old -> New
		evsNew, _ := hubNew.EventLog().QueryStream(ctx, "mesh:bot_read_state", eventlog.HLC{}, 0)
		var ingestedByOld []eventlog.Event
		for _, ev := range evsNew {
			if ok, _ := hubOld.EventLog().Append(ctx, ev); ok {
				ingestedByOld = append(ingestedByOld, ev)
			}
		}
		if len(ingestedByOld) > 0 {
			hubOld.SyncMeshBotReadState(ctx)
		}
		evsOld, _ := hubOld.EventLog().QueryStream(ctx, "mesh:bot_read_state", eventlog.HLC{}, 0)
		var ingestedByNew []eventlog.Event
		for _, ev := range evsOld {
			if ok, _ := hubNew.EventLog().Append(ctx, ev); ok {
				ingestedByNew = append(ingestedByNew, ev)
			}
		}
		if len(ingestedByNew) > 0 {
			hubNew.SyncMeshBotReadStateFromStats(ctx, eventlog.ReconcileStats{
				Received:       len(ingestedByNew),
				MinReceivedHLC: ingestedByNew[0].HLC,
				ReceivedEvents: ingestedByNew,
			})
		}
		if round >= 2 {
			if got := oldPosts.Load() - postsBefore; got != 0 {
				t.Fatalf("round %d: expected 0 HTTP delta POSTs to old peer after convergence, got %d", round, got)
			}
			if len(ingestedByOld) != 0 || len(ingestedByNew) != 0 {
				t.Fatalf("round %d: expected 0 repeated eventlog ingests, got old=%d new=%d", round, len(ingestedByOld), len(ingestedByNew))
			}
		}
	}

	// Verify old node converged via EventLog and POST /api/sync/delta JSON encoding omits empty fields.
	stsOld, err := hubOld.Status("ops")
	if err != nil || len(stsOld) != 1 || stsOld[0].UnreadCount != 0 || stsOld[0].LastReadMsgID != m1.ID {
		t.Fatalf("expected old node converged to unread=0 lastReadMsgId=%s, got %+v err=%v", m1.ID, stsOld, err)
	}
	emptyRaw, _ := json.Marshal(state.SyncDelta{})
	if bytes.Contains(emptyRaw, []byte("botReadStates")) {
		t.Fatalf("expected omitempty on empty BotReadStates, got %s", string(emptyRaw))
	}
}
