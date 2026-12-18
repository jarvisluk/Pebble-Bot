package channel

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestLiveSyncOfflinePeerDoesNotDelayOnlinePeer(t *testing.T) {
	t.Parallel()

	stallRelease := make(chan struct{})

	// Slow/offline peer blocks HTTP requests until test cleanup.
	slowPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stallRelease:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer slowPeer.Close()
	defer close(stallRelease)

	// Healthy online peer records receipt immediately.
	onlineHitCh := make(chan time.Time, 8)
	onlinePeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sync/live" {
			select {
			case onlineHitCh <- time.Now():
			default:
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer onlinePeer.Close()

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "slow-offline", "label": "Slow Offline", "url": "` + slowPeer.URL + `", "token": "sync-tok", "priority": 10},
      {"id": "healthy-online", "label": "Healthy Online", "url": "` + onlinePeer.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	_, srvA, _ := setupLiveSyncNode(t, "node-a", rawA, nil)
	// Use a large trailing window (500ms) to prove leading-edge 0ms dispatch works
	// AND that back-to-back updates to healthy-online are never blocked by slow-offline.
	srvA.liveSyncDebounceOverride = 500 * time.Millisecond

	start := time.Now()
	srvA.enqueueLiveSyncEvent(hub.Event{
		Type:    "turn_chunk",
		BotID:   "alpha",
		Payload: map[string]any{"text": "first-leading-chunk"},
	})

	select {
	case gotAt := <-onlineHitCh:
		elapsed := gotAt.Sub(start)
		t.Logf("leading-edge live sync to online peer while offline peer stalled: %v", elapsed)
		if elapsed > 200*time.Millisecond {
			t.Fatalf("expected leading-edge live sync <200ms (trailing=500ms, slowPeer=blocked), got %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for leading-edge live sync on online peer")
	}

	// Now push a second event via PeerDispatcher directly while slow-offline is still blocked in-flight.
	start2 := time.Now()
	srvA.pushLiveSyncBatch(srvA.serverBaseContext(), liveSyncBatch{
		OriginHost: "node-a",
		SentAt:     time.Now().UnixMilli(),
		Events: []liveSyncEvent{
			{Type: "turn_chunk", BotID: "alpha", Payload: json.RawMessage(`{"text":"second-unblocked"}`)},
		},
	})
	select {
	case gotAt := <-onlineHitCh:
		elapsed := gotAt.Sub(start2)
		t.Logf("second live sync to online peer while offline peer still blocked: %v", elapsed)
		if elapsed > 100*time.Millisecond {
			t.Fatalf("expected unblocked online peer live sync <100ms, got %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second live sync on online peer (HoL blocked by offline peer)")
	}
}

func TestRealtimeSyncLeadingEdgeAndNoHoLBlocking(t *testing.T) {
	t.Parallel()

	stallRelease := make(chan struct{})

	var slowHits atomic.Int32
	slowPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowHits.Add(1)
		select {
		case <-stallRelease:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer slowPeer.Close()
	defer close(stallRelease)

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupRealtimeSyncNode(t, "node-b", rawB)

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "slow-offline", "label": "Slow Offline", "url": "` + slowPeer.URL + `", "token": "sync-tok", "priority": 10},
      {"id": "node-b", "label": "Node B", "url": "` + tsB.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubA, srvA, _ := setupRealtimeSyncNode(t, "node-a", rawA)
	// Use a 1200ms trailing debounce override so any trailing-only implementation would fail the <900ms assertion,
	// while remaining resilient to SQLite/race-detector CPU contention during full-suite parallel runs.
	srvA.fastSyncDebounceOverride = 1200 * time.Millisecond

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	// 1. Trigger a message write and verify leading-edge dispatch hits node-b immediately
	// even though slow-offline is hanging and debounce override is 500ms.
	start := time.Now()
	_, err := hubA.Store().AppendMessage(state.ChatMessage{
		ID:    "msg-leading-1",
		BotID: "alpha",
		Role:  "user",
		Text:  "leading-edge hello",
	})
	tbMust(t, err)
	srvA.scheduleFastPeerSync("messages", "")

	gotMsg := false
	deadline := time.After(2 * time.Second)
	for !gotMsg {
		select {
		case ev := <-evCh:
			if ev.Type == "message" || ev.Type == "sync_merged" {
				gotMsg = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for leading-edge message sync on node-b")
		}
	}
	elapsed := time.Since(start)
	t.Logf("leading-edge realtime message sync to node-b with slow peer stalled: %v", elapsed)
	if elapsed > 900*time.Millisecond {
		t.Fatalf("expected leading-edge message sync <900ms (debounce=1200ms, slowPeer=stalled), got %v", elapsed)
	}

	// 2. While slow-offline is still stalled in-flight, push a settings change and verify
	// node-b receives it immediately without waiting for slow-offline.
	start2 := time.Now()
	_, _, err = hubA.SetPinnedBots([]string{"alpha"})
	tbMust(t, err)
	gotSettings := false
	deadline2 := time.After(2 * time.Second)
	for !gotSettings {
		select {
		case ev := <-evCh:
			if ev.Type == "settings_changed" {
				gotSettings = true
			}
		case <-deadline2:
			t.Fatal("timed out waiting for settings_changed on node-b while slow peer stalled")
		}
	}
	elapsed2 := time.Since(start2)
	t.Logf("settings sync to node-b while slow peer stalled: %v", elapsed2)
	if elapsed2 > 900*time.Millisecond {
		t.Fatalf("expected settings sync <900ms while slow peer stalled, got %v", elapsed2)
	}
}

func TestRealtimeSyncWANBurst10Messages300msLatency(t *testing.T) {
	t.Parallel()

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupRealtimeSyncNode(t, "node-b-wan", rawB)

	targetURL, err := url.Parse(tsB.URL)
	tbMust(t, err)
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	wanProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate 300ms WAN RTT per sync round-trip.
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer wanProxy.Close()

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-b-wan", "label": "Node B WAN", "url": "` + wanProxy.URL + `", "token": "sync-tok", "priority": 10}
    ]
  }
}`
	hubA, srvA, _ := setupRealtimeSyncNode(t, "node-a-wan", rawA)

	const burstCount = 10
	wantIDs := make(map[string]bool, burstCount)
	start := time.Now()
	for i := 0; i < burstCount; i++ {
		msgID := fmt.Sprintf("wan-burst-%02d", i)
		wantIDs[msgID] = true
		saved, appendErr := hubA.Store().AppendMessage(state.ChatMessage{
			ID:    msgID,
			BotID: "alpha",
			Role:  "user",
			Text:  fmt.Sprintf("burst payload %02d", i),
		})
		tbMust(t, appendErr)
		srvA.scheduleFastPeerSync("messages", saved.ID)
		if i < burstCount-1 {
			time.Sleep(100 * time.Millisecond) // archcheck:allow intentional 100ms burst pacing
		}
	}

	deadline := time.Now().Add(6 * time.Second)
	pollTicker := time.NewTicker(50 * time.Millisecond)
	defer pollTicker.Stop()
	for {
		msgs, listErr := hubB.Store().ListMessages("alpha", 50)
		tbMust(t, listErr)
		got := 0
		for _, m := range msgs {
			if wantIDs[m.ID] {
				got++
			}
		}
		if got == burstCount {
			t.Logf("WAN 300ms-latency 10-msg 100ms burst delivered %d/%d in %v", got, burstCount, time.Since(start))
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("WAN burst stalled: delivered only %d/%d messages within 6s", got, burstCount)
		}
		<-pollTicker.C
	}
}

func TestMeshSyncPassiveEventNotDroppedDuringActiveSync(t *testing.T) {
	t.Parallel()

	raw := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "node-passive-replay", raw)
	tbMust(t, h.StartMesh())
	evLog := h.EventLog()
	if evLog == nil {
		t.Fatal("expected eventlog to be initialized")
	}

	// Verify LocalAppendGen advances monotonically on local appends.
	gen0 := evLog.LocalAppendGen()
	ev1, err := evLog.AppendLocal(context.Background(), "messages:alpha", state.EventKindMsgAppended, []byte(`{"id":"m1"}`))
	tbMust(t, err)
	gen1 := evLog.LocalAppendGen()
	if gen1 <= gen0 {
		t.Fatalf("expected LocalAppendGen to advance after AppendLocal: gen0=%d gen1=%d", gen0, gen1)
	}

	// Append a valid message payload to eventlog for passive replay verification.
	msgPayload, err := json.Marshal(state.ChatMessage{
		ID:    "passive-during-active-1",
		BotID: "alpha",
		Role:  "user",
		Text:  "hello during active sync",
	})
	tbMust(t, err)
	msgEv, err := evLog.AppendLocal(context.Background(), "messages:alpha", state.EventKindMsgAppended, msgPayload)
	tbMust(t, err)
	if evLog.LocalAppendGen() <= gen1 || ev1.ID == msgEv.ID {
		t.Fatalf("expected second local append to advance generation and produce distinct event")
	}

	// Simulate an active outbound mesh sync to remotePeer already in flight.
	var remotePeer mesh.PeerID
	remotePeer[0] = 0x42
	srv.peerMeshMu.Lock()
	if srv.activeMeshSync == nil {
		srv.activeMeshSync = make(map[mesh.PeerID]int)
	}
	srv.activeMeshSync[remotePeer] = 1
	srv.peerMeshMu.Unlock()
	defer func() {
		srv.peerMeshMu.Lock()
		delete(srv.activeMeshSync, remotePeer)
		srv.peerMeshMu.Unlock()
	}()

	// Passive inbound reconciliation from remotePeer MUST still replay ReceivedEvents
	// even while activeMeshSync[remotePeer] > 0.
	srv.onPassiveMeshEventSync(remotePeer, eventlog.ReconcileStats{
		Received:       1,
		ReceivedEvents: []eventlog.Event{msgEv},
		Passive:        true,
	})

	deadline := time.Now().Add(3 * time.Second)
	pollTicker := time.NewTicker(20 * time.Millisecond)
	defer pollTicker.Stop()
	for {
		msgs, listErr := h.Store().ListMessages("alpha", 20)
		tbMust(t, listErr)
		found := false
		for _, m := range msgs {
			if m.ID == "passive-during-active-1" {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("passive mesh event received during active sync was dropped")
		}
		<-pollTicker.C
	}
}

func TestSyncManifestPrewarmAndConcurrentInvalidation(t *testing.T) {
	t.Parallel()

	srv, h := newTestServer(t, `{
		"http":{"apiToken":"sync-tok"},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	wsDir := filepath.Join(h.Config().ProjectRoot, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	for i := 0; i < 60; i++ {
		tbMust(t, os.WriteFile(filepath.Join(wsDir, fmt.Sprintf("doc-%02d.md", i)), []byte("manifest prewarm content"), 0o644))
	}

	// Trigger background pre-warm and let it populate cache + gzip bytes.
	srv.scheduleManifestPrewarm()

	doGet := func(ifNoneMatch string, gzipOK bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer sync-tok")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		if gzipOK {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	rec1 := doGet("", true)
	if rec1.Code != http.StatusOK || rec1.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip 200, got status=%d ce=%q", rec1.Code, rec1.Header().Get("Content-Encoding"))
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("expected non-empty ETag")
	}

	// Concurrent PUT invalidation + parallel GET readers under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doGet(etag1, idx%2 == 0)
			if rec.Code != http.StatusOK && rec.Code != http.StatusNotModified {
				t.Errorf("unexpected status %d", rec.Code)
			}
		}(i)
	}
	payload := []byte("fresh file triggering prewarm")
	sum := sha256.Sum256(payload)
	putReq := httptest.NewRequest(
		http.MethodPut,
		"/api/sync/file?path=workspaces/alpha/fresh.md&host=peer-wan&sha256="+hex.EncodeToString(sum[:]),
		bytes.NewReader(payload),
	)
	putReq.Host = "127.0.0.1:3789"
	putReq.Header.Set("Authorization", "Bearer sync-tok")
	putRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/sync/file = %d: %s", putRec.Code, putRec.Body.String())
	}
	wg.Wait()

	recAfter := doGet(etag1, true)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("expected 200 after PUT invalidation, got %d", recAfter.Code)
	}
	if recAfter.Header().Get("ETag") == etag1 {
		t.Fatal("expected new ETag after PUT invalidation")
	}
}

func TestBroadcastSyncedMessagesEmitsIndividualSSEForWANBurst(t *testing.T) {
	t.Parallel()

	raw := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "node-wan-burst-sse", raw)
	tbMust(t, h.StartMesh())
	evLog := h.EventLog()
	if evLog == nil {
		t.Fatal("expected eventlog to be initialized")
	}

	// Pre-insert 20 messages in SQLite (simulating an earlier partial HTTP delta).
	baseTS := time.Now().UTC().Add(-time.Minute)
	for i := 0; i < 20; i++ {
		_, err := h.Store().AppendMessage(state.ChatMessage{
			ID:         fmt.Sprintf("wan-burst-msg-%03d", i),
			BotID:      "alpha",
			Role:       "assistant",
			Text:       fmt.Sprintf("pre-existing-%02d", i),
			OriginHost: "peer-wan",
			CreatedAt:  baseTS.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano),
		})
		tbMust(t, err)
	}

	// Build 40 eventlog events (20 pre-existing + 20 new), matching a 30+10 WAN burst.
	batch40 := make([]eventlog.Event, 0, 40)
	for i := 0; i < 40; i++ {
		payload, err := json.Marshal(state.ChatMessage{
			ID:         fmt.Sprintf("wan-burst-msg-%03d", i),
			BotID:      "alpha",
			Role:       "assistant",
			Text:       fmt.Sprintf("burst-seq-%02d", i),
			OriginHost: "peer-wan",
			CreatedAt:  baseTS.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano),
		})
		tbMust(t, err)
		ev, err := evLog.AppendLocal(context.Background(), "messages:alpha", state.EventKindMsgAppended, payload)
		tbMust(t, err)
		batch40 = append(batch40, ev)
	}

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	var remotePeer mesh.PeerID
	remotePeer[0] = 0x77
	res, err := srv.replayMeshEventLog(context.Background(), remotePeer, eventlog.ReconcileStats{
		Received:       len(batch40),
		ReceivedEvents: batch40,
		Passive:        true,
	})
	tbMust(t, err)
	if res.ReplayedMessages != 20 {
		t.Fatalf("expected 20 newly imported messages, got %d", res.ReplayedMessages)
	}

	seenIDs := make(map[string]bool, 20)
	deadline := time.After(3 * time.Second)
	for len(seenIDs) < 20 {
		select {
		case ev := <-evCh:
			if ev.Type == "sync_merged" {
				t.Fatalf("expected individual message SSE events for 40-row/20-new WAN burst, got sync_merged: %+v", ev.Payload)
			}
			if ev.Type == "message" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok {
					seenIDs[msg.ID] = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for 20 individual message SSE events; got %d", len(seenIDs))
		}
	}

	// Bulk historical import (>128 rows) must still collapse into sync_merged.
	bulk := make([]eventlog.Event, 0, 135)
	for i := 0; i < 135; i++ {
		payload, err := json.Marshal(state.ChatMessage{
			ID:         fmt.Sprintf("wan-bulk-msg-%03d", i),
			BotID:      "alpha",
			Role:       "assistant",
			Text:       fmt.Sprintf("bulk-%03d", i),
			OriginHost: "peer-wan",
			CreatedAt:  baseTS.Add(time.Duration(1000+i) * time.Millisecond).Format(time.RFC3339Nano),
		})
		tbMust(t, err)
		ev, err := evLog.AppendLocal(context.Background(), "messages:alpha", state.EventKindMsgAppended, payload)
		tbMust(t, err)
		bulk = append(bulk, ev)
	}

	bulkRes, err := srv.replayMeshEventLog(context.Background(), remotePeer, eventlog.ReconcileStats{
		Received:       len(bulk),
		ReceivedEvents: bulk,
		Passive:        true,
	})
	tbMust(t, err)
	if bulkRes.ReplayedMessages != 135 {
		t.Fatalf("expected 135 bulk imported messages, got %d", bulkRes.ReplayedMessages)
	}

	gotMerged := false
	deadline2 := time.After(3 * time.Second)
	for !gotMerged {
		select {
		case ev := <-evCh:
			if ev.Type == "sync_merged" {
				gotMerged = true
			}
		case <-deadline2:
			t.Fatal("timed out waiting for sync_merged on 135-message bulk import")
		}
	}
}
