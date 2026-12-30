package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"sync"
	"testing"
	"time"
)

func TestHubMeshBotReadStateSync(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	// Seed identical assistant messages on both hubs so both start with 2 unread messages.
	const botID = "ops"
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	msgs := []state.ChatMessage{
		{ID: "msg_sync_1", BotID: botID, Role: "assistant", Text: "first reply", CreatedAt: base.Format(state.FixedWidthUTCFormat)},
		{ID: "msg_sync_2", BotID: botID, Role: "assistant", Text: "second reply", CreatedAt: base.Add(time.Minute).Format(state.FixedWidthUTCFormat)},
	}
	for _, m := range msgs {
		if _, err := hubA.Store().AppendMessage(m); err != nil {
			t.Fatalf("hubA AppendMessage: %v", err)
		}
		if _, err := hubB.Store().AppendMessage(m); err != nil {
			t.Fatalf("hubB AppendMessage: %v", err)
		}
	}

	stsB, err := hubB.Status(botID)
	if err != nil || len(stsB) != 1 || stsB[0].UnreadCount != 2 || stsB[0].FirstUnreadMsgID != "msg_sync_1" {
		t.Fatalf("expected hubB initial unread=2 firstUnread=msg_sync_1, got %+v err=%v", stsB, err)
	}

	// Subscribe to SSE events on hubB before syncing read state from hubA.
	subID, subCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	// Mark read on hubA (auto-resolving latest visible message msg_sync_2).
	resA, err := hubA.MarkBotRead(botID, "", "", false)
	if err != nil {
		t.Fatalf("hubA MarkBotRead: %v", err)
	}
	if resA.UnreadCount != 0 || resA.LastReadMsgID != "msg_sync_2" {
		t.Fatalf("unexpected hubA MarkBotRead result: %+v", resA)
	}

	// Replicate mesh:bot_read_state eventlog from hubA to hubB.
	evA, evB := hubA.EventLog(), hubB.EventLog()
	if evA == nil || evB == nil {
		t.Fatal("expected event logs on both mesh hubs")
	}
	events, err := evA.QueryStream(context.Background(), meshBotReadStateStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		t.Fatalf("expected bot_read_state events on hubA, got %d err=%v", len(events), err)
	}
	for _, ev := range events {
		if _, err := evB.Append(context.Background(), ev); err != nil {
			t.Fatalf("evB Append: %v", err)
		}
	}
	hubB.SyncMeshBotReadState(context.Background())

	// hubB should now report 0 unread and emit a bot_read SSE event.
	stsB, err = hubB.Status(botID)
	if err != nil || len(stsB) != 1 || stsB[0].UnreadCount != 0 || stsB[0].LastReadMsgID != "msg_sync_2" {
		t.Fatalf("expected hubB synced unread=0 lastReadMsgId=msg_sync_2, got %+v err=%v", stsB, err)
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	gotSSE := false
	for !gotSSE {
		select {
		case evt := <-subCh:
			if evt.Type == "bot_read" && evt.BotID == botID {
				if p, ok := evt.Payload.(BotReadPayload); ok && p.UnreadCount == 0 && p.LastReadMsgID == "msg_sync_2" {
					gotSSE = true
				}
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for hubB bot_read SSE event after mesh sync")
		}
	}

	// Mark manual unread on hubB -> replicate back to hubA -> verify lastReadMsgId does NOT regress.
	resB, err := hubB.MarkBotRead(botID, "", "", true)
	if err != nil || !resB.ManualUnread || resB.LastReadMsgID != "msg_sync_2" {
		t.Fatalf("expected hubB manualUnread=true without regressing cursor, got %+v err=%v", resB, err)
	}
	eventsB, err := evB.QueryStream(context.Background(), meshBotReadStateStreamID, eventlog.HLC{}, 0)
	if err != nil || len(eventsB) == 0 {
		t.Fatalf("expected events on hubB: %v", err)
	}
	for _, ev := range eventsB {
		_, _ = evA.Append(context.Background(), ev)
	}
	hubA.SyncMeshBotReadState(context.Background())
	stsA, err := hubA.Status(botID)
	if err != nil || len(stsA) != 1 || !stsA[0].ManualUnread || stsA[0].LastReadMsgID != "msg_sync_2" {
		t.Fatalf("expected hubA manualUnread=true and monotonic lastReadMsgId=msg_sync_2, got %+v err=%v", stsA, err)
	}
	if badge := hubA.TotalUnreadBadgeCount(); badge < 1 {
		t.Fatalf("expected TotalUnreadBadgeCount >= 1 with manualUnread, got %d", badge)
	}
}

func TestHubPresenceTTLRemovalAndRemoteMerge(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
	})

	var (
		clockMu sync.Mutex
		nowTime = time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return nowTime
	}
	h.nowFunc.Store(&nowFn)
	h.SetPresenceTTLForTest(45 * time.Second)

	callbackCh := make(chan int, 8)
	h.SetOnLocalPresenceChanged(func(_ string, snap []ClientPresence) {
		callbackCh <- len(snap)
	})

	// Update local presence -> triggers callback.
	if !h.UpdateLocalPresence(ClientPresence{
		ClientID: "web-1", DeviceID: "mac-1", Platform: "web", ActiveBotID: "alpha", Focused: true,
	}) {
		t.Fatal("expected first UpdateLocalPresence to report changed=true")
	}
	select {
	case n := <-callbackCh:
		if n != 1 {
			t.Fatalf("expected 1 local presence in callback, got %d", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for presence callback")
	}

	// Same heartbeat with unchanged focused/activeBotId should NOT re-trigger callback (zero spam).
	if h.UpdateLocalPresence(ClientPresence{
		ClientID: "web-1", DeviceID: "mac-1", Platform: "web", ActiveBotID: "alpha", Focused: true,
	}) {
		t.Fatal("expected pure heartbeat refresh to report changed=false")
	}

	anyFocused, devs := h.ActivePresenceForBot("alpha")
	if !anyFocused {
		t.Fatal("expected alpha focused")
	}
	if _, ok := devs["mac-1"]; !ok {
		t.Fatalf("expected mac-1 in focusedDeviceIDs, got %+v", devs)
	}

	// Apply remote presence from host-b.
	h.ApplyRemotePresence("host-b", []ClientPresence{
		{ClientID: "ios-1", DeviceID: "iphone-1", Platform: "ios", ActiveBotID: "alpha", Focused: true},
	})
	anyFocused, devs = h.ActivePresenceForBot("alpha")
	if !anyFocused || len(devs) != 2 {
		t.Fatalf("expected 2 focused devices (local + remote), got anyFocused=%v devs=%+v", anyFocused, devs)
	}

	// Remove local presence immediately (SSE disconnect).
	if !h.RemoveLocalPresence("web-1") {
		t.Fatal("expected RemoveLocalPresence to return true")
	}
	anyFocused, devs = h.ActivePresenceForBot("alpha")
	if !anyFocused || len(devs) != 1 {
		t.Fatalf("expected remote device still focused after local removal, got anyFocused=%v devs=%+v", anyFocused, devs)
	}
	if _, ok := devs["iphone-1"]; !ok {
		t.Fatalf("expected iphone-1 remaining, got %+v", devs)
	}

	// Advance clock past TTL -> remote presence expires cleanly.
	clockMu.Lock()
	nowTime = nowTime.Add(46 * time.Second)
	clockMu.Unlock()
	anyFocused, devs = h.ActivePresenceForBot("alpha")
	if anyFocused || len(devs) != 0 {
		t.Fatalf("expected presence expired after TTL, got anyFocused=%v devs=%+v", anyFocused, devs)
	}
}
