package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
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
