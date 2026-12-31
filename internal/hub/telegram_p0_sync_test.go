package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"encoding/json"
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

func TestSyncMeshBotReadStateOutOfOrderHLC(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "claude"},
			{ID: "dev", Name: "Dev", Harness: "claude"},
		}
	})

	ctx := context.Background()
	evLog := hubA.EventLog()
	if evLog == nil {
		t.Fatal("expected eventlog on hubA")
	}
	base := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	for _, m := range []state.ChatMessage{
		{ID: "ops_m1", BotID: "ops", Role: "assistant", Text: "ops 1", CreatedAt: base.Format(state.FixedWidthUTCFormat)},
		{ID: "ops_m2", BotID: "ops", Role: "assistant", Text: "ops 2", CreatedAt: base.Add(time.Minute).Format(state.FixedWidthUTCFormat)},
		{ID: "dev_m1", BotID: "dev", Role: "assistant", Text: "dev 1", CreatedAt: base.Format(state.FixedWidthUTCFormat)},
	} {
		if _, err := hubA.Store().AppendMessage(m); err != nil {
			t.Fatalf("AppendMessage %s: %v", m.ID, err)
		}
	}

	_, privB, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey B: %v", err)
	}
	nowMs := time.Now().UTC().UnixMilli()
	hlcT10 := eventlog.HLC{PhysicalMs: nowMs - 1000, Logical: 0}
	hlcT9 := eventlog.HLC{PhysicalMs: nowMs - 2000, Logical: 0}
	hlcT8 := eventlog.HLC{PhysicalMs: nowMs - 3000, Logical: 0}

	// Step 1: Advance hubA's meshBotReadSyncCursor to T10 using an event for bot "dev".
	rawT10, _ := json.Marshal(meshBotReadStateEvent{
		OriginHost: "host-b",
		UpdatedAt:  base.Add(2 * time.Minute).Format(state.FixedWidthUTCFormat),
		State: state.BotReadState{
			BotID:         "dev",
			LastReadAt:    base.Format(state.FixedWidthUTCFormat),
			LastReadMsgID: "dev_m1",
			UpdatedAt:     base.Add(2 * time.Minute).Format(state.FixedWidthUTCFormat),
			OriginHost:    "host-b",
		},
	})
	evT10, err := eventlog.SignEvent(privB, meshBotReadStateStreamID, hlcT10, meshBotReadStateUpdatedKind, rawT10)
	if err != nil {
		t.Fatalf("SignEvent T10: %v", err)
	}
	if _, err := evLog.Append(ctx, evT10); err != nil {
		t.Fatalf("Append T10: %v", err)
	}
	hubA.SyncMeshBotReadState(ctx)

	hubA.meshBotReadSyncMu.Lock()
	curAfterT10 := hubA.meshBotReadSyncCursor
	hubA.meshBotReadSyncMu.Unlock()
	if curAfterT10.Compare(evT10.HLC) < 0 {
		t.Fatalf("expected cursor >= T10, got %+v vs %+v", curAfterT10, evT10.HLC)
	}

	subID, subCh := hubA.Subscribe()
	defer hubA.Unsubscribe(subID)

	// Step 2 (Direct ReceivedEvents path): Inject late out-of-order HLC=T9 (< T10) event for "ops".
	rawT9, _ := json.Marshal(meshBotReadStateEvent{
		OriginHost: "host-b",
		UpdatedAt:  base.Add(3 * time.Minute).Format(state.FixedWidthUTCFormat),
		State: state.BotReadState{
			BotID:         "ops",
			LastReadAt:    base.Format(state.FixedWidthUTCFormat),
			LastReadMsgID: "ops_m1",
			UpdatedAt:     base.Add(3 * time.Minute).Format(state.FixedWidthUTCFormat),
			OriginHost:    "host-b",
		},
	})
	evT9, err := eventlog.SignEvent(privB, meshBotReadStateStreamID, hlcT9, meshBotReadStateUpdatedKind, rawT9)
	if err != nil {
		t.Fatalf("SignEvent T9: %v", err)
	}
	if _, err := evLog.Append(ctx, evT9); err != nil {
		t.Fatalf("Append T9: %v", err)
	}
	hubA.SyncMeshBotReadStateFromStats(ctx, eventlog.ReconcileStats{
		Received:       1,
		MinReceivedHLC: evT9.HLC,
		ReceivedEvents: []eventlog.Event{evT9},
		Partial:        false,
	})

	sts, err := hubA.Status("ops")
	if err != nil || len(sts) != 1 || sts[0].LastReadMsgID != "ops_m1" || sts[0].UnreadCount != 1 {
		t.Fatalf("direct path failed to merge late T9 event: sts=%+v err=%v", sts, err)
	}
	waitSSE := func(wantMsgID string, wantUnread int) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case evt := <-subCh:
				if evt.Type == "bot_read" && evt.BotID == "ops" {
					if p, ok := evt.Payload.(BotReadPayload); ok && p.LastReadMsgID == wantMsgID && p.UnreadCount == wantUnread {
						return
					}
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for bot_read SSE lastReadMsgId=%s unread=%d", wantMsgID, wantUnread)
			}
		}
	}
	waitSSE("ops_m1", 1)

	// Step 3 (Fallback MinReceivedHLC rewind path when Partial=true): Inject even older HLC=T8 (< T9 < T10).
	rawT8, _ := json.Marshal(meshBotReadStateEvent{
		OriginHost: "host-b",
		UpdatedAt:  base.Add(4 * time.Minute).Format(state.FixedWidthUTCFormat),
		State: state.BotReadState{
			BotID:         "ops",
			LastReadAt:    base.Add(time.Minute).Format(state.FixedWidthUTCFormat),
			LastReadMsgID: "ops_m2",
			UpdatedAt:     base.Add(4 * time.Minute).Format(state.FixedWidthUTCFormat),
			OriginHost:    "host-b",
		},
	})
	evT8, err := eventlog.SignEvent(privB, meshBotReadStateStreamID, hlcT8, meshBotReadStateUpdatedKind, rawT8)
	if err != nil {
		t.Fatalf("SignEvent T8: %v", err)
	}
	if _, err := evLog.Append(ctx, evT8); err != nil {
		t.Fatalf("Append T8: %v", err)
	}
	hubA.SyncMeshBotReadStateFromStats(ctx, eventlog.ReconcileStats{
		Received:       1,
		MinReceivedHLC: evT8.HLC,
		Partial:        true,
	})

	sts, err = hubA.Status("ops")
	if err != nil || len(sts) != 1 || sts[0].LastReadMsgID != "ops_m2" || sts[0].UnreadCount != 0 {
		t.Fatalf("fallback rewind path failed to merge late T8 event: sts=%+v err=%v", sts, err)
	}
	waitSSE("ops_m2", 0)
}

func TestSyncMeshSiblingStreamsOutOfOrderHLC(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	ctx := context.Background()
	evLog := hubA.EventLog()
	_, privB, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey B: %v", err)
	}
	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	hlcT10 := eventlog.HLC{PhysicalMs: nowMs - 1000, Logical: 0}
	hlcT9 := eventlog.HLC{PhysicalMs: nowMs - 2000, Logical: 0}
	hlcT8 := eventlog.HLC{PhysicalMs: nowMs - 3000, Logical: 0}

	// 1. SyncMeshPushDevicesFromStats: T10 advances cursor, then late T9 (direct) & T8 (partial rewind) still apply.
	mkPushEv := func(hlc eventlog.HLC, devID, tok string) eventlog.Event {
		raw, _ := json.Marshal(meshPushDeviceEvent{
			OriginHost: "host-b",
			UpdatedAt:  now.Format(time.RFC3339Nano),
			DeviceID:   devID,
			Device:     &state.PushDevice{DeviceID: devID, Platform: "ios", PushToken: tok},
		})
		ev, err := eventlog.SignEvent(privB, meshPushDevicesStreamID, hlc, meshPushDeviceUpsertedKind, raw)
		if err != nil {
			t.Fatalf("SignEvent push %s: %v", devID, err)
		}
		if _, err := evLog.Append(ctx, ev); err != nil {
			t.Fatalf("Append push %s: %v", devID, err)
		}
		return ev
	}
	mkPushEv(hlcT10, "dev_t10", "tok10")
	hubA.SyncMeshPushDevices(ctx)
	evPushT9 := mkPushEv(hlcT9, "dev_t9", "tok9")
	hubA.SyncMeshPushDevicesFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evPushT9.HLC, ReceivedEvents: []eventlog.Event{evPushT9},
	})
	evPushT8 := mkPushEv(hlcT8, "dev_t8", "tok8")
	hubA.SyncMeshPushDevicesFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evPushT8.HLC, Partial: true,
	})
	devs, err := hubA.Store().ListPushDevices()
	if err != nil {
		t.Fatalf("ListPushDevices: %v", err)
	}
	foundDevs := map[string]bool{}
	for _, d := range devs {
		foundDevs[d.DeviceID] = true
	}
	for _, want := range []string{"dev_t10", "dev_t9", "dev_t8"} {
		if !foundDevs[want] {
			t.Fatalf("expected push device %s synced despite out-of-order HLC, got %+v", want, devs)
		}
	}

	// 2. SyncMeshQuotaAlertStateFromStats: T10 advances cursor, then late T9 (direct) & T8 (partial rewind) still apply.
	mkQuotaEv := func(hlc eventlog.HLC, acct, bucket, level string) eventlog.Event {
		raw, _ := json.Marshal(meshQuotaAlertStateEvent{
			OriginHost: "host-b",
			UpdatedAt:  now.Format(state.FixedWidthUTCFormat),
			State: state.QuotaAlertState{
				AccountKey: acct, BucketID: bucket, LastLevel: level, UpdatedAt: now.Format(state.FixedWidthUTCFormat),
			},
		})
		ev, err := eventlog.SignEvent(privB, meshQuotaAlertStateStreamID, hlc, meshQuotaAlertStateUpsertedKind, raw)
		if err != nil {
			t.Fatalf("SignEvent quota %s: %v", acct, err)
		}
		if _, err := evLog.Append(ctx, ev); err != nil {
			t.Fatalf("Append quota %s: %v", acct, err)
		}
		return ev
	}
	mkQuotaEv(hlcT10, "acct10", "b1", "warn")
	hubA.SyncMeshQuotaAlertState(ctx)
	evQuotaT9 := mkQuotaEv(hlcT9, "acct9", "b1", "critical")
	hubA.SyncMeshQuotaAlertStateFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evQuotaT9.HLC, ReceivedEvents: []eventlog.Event{evQuotaT9},
	})
	evQuotaT8 := mkQuotaEv(hlcT8, "acct8", "b1", "warn")
	hubA.SyncMeshQuotaAlertStateFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evQuotaT8.HLC, Partial: true,
	})
	for _, want := range []string{"acct10", "acct9", "acct8"} {
		st, err := hubA.Store().GetQuotaAlertState(want, "b1")
		if err != nil || st == nil {
			t.Fatalf("expected quota alert state %s synced despite out-of-order HLC, got st=%+v err=%v", want, st, err)
		}
	}

	// 3. SyncMeshBotTrashFromStats: T10 advances cursor, then late T9 (direct) & T8 (partial rewind) still apply.
	mkTrashEv := func(hlc eventlog.HLC, botID string) eventlog.Event {
		botJSON, _ := json.Marshal(config.BotConfig{ID: botID, Name: botID, Harness: "claude"})
		raw, _ := json.Marshal(meshBotTrashEvent{
			ID: botID, Action: "trashed", BotJSON: string(botJSON),
			DeletedAt: now.Format(time.RFC3339Nano),
			ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339Nano),
			UpdatedAt: now.Format(time.RFC3339Nano),
		})
		ev, err := eventlog.SignEvent(privB, meshBotTrashStreamID, hlc, meshBotTrashTrashedKind, raw)
		if err != nil {
			t.Fatalf("SignEvent trash %s: %v", botID, err)
		}
		if _, err := evLog.Append(ctx, ev); err != nil {
			t.Fatalf("Append trash %s: %v", botID, err)
		}
		return ev
	}
	mkTrashEv(hlcT10, "trash_t10")
	hubA.SyncMeshBotTrash(ctx)
	evTrashT9 := mkTrashEv(hlcT9, "trash_t9")
	hubA.SyncMeshBotTrashFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evTrashT9.HLC, ReceivedEvents: []eventlog.Event{evTrashT9},
	})
	evTrashT8 := mkTrashEv(hlcT8, "trash_t8")
	hubA.SyncMeshBotTrashFromStats(ctx, eventlog.ReconcileStats{
		Received: 1, MinReceivedHLC: evTrashT8.HLC, Partial: true,
	})
	for _, want := range []string{"trash_t10", "trash_t9", "trash_t8"} {
		if _, ok, err := hubA.Store().GetTrashedBot(want); err != nil || !ok {
			t.Fatalf("expected trashed bot %s synced despite out-of-order HLC (ok=%v err=%v)", want, ok, err)
		}
	}
}

func TestHumanSendMessageAutoAdvancesBotReadState(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
	})

	const botID = "ops"
	base := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	if _, err := h.Store().AppendMessage(state.ChatMessage{
		ID: "asst_1", BotID: botID, Role: "assistant", Text: "unread reply",
		CreatedAt: base.Format(state.FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("AppendMessage asst_1: %v", err)
	}
	if _, err := h.MarkBotRead(botID, "", "", true); err != nil {
		t.Fatalf("MarkBotRead manualUnread: %v", err)
	}

	// Automated/non-human messages must NOT auto-advance read cursor or clear manualUnread.
	for i, tc := range []struct {
		role string
		from string
	}{
		{role: "user", from: "routine:daily"},
		{role: "user", from: "task:tsk_1"},
		{role: "user", from: "system:wakeup"},
		{role: "user", from: "webhook"},
		{role: "bot_in", from: "bot:peer"},
	} {
		h.appendMessage(state.ChatMessage{
			BotID:     botID,
			Role:      tc.role,
			From:      tc.from,
			Text:      "automated",
			CreatedAt: base.Add(time.Duration(i+1) * time.Second).Format(state.FixedWidthUTCFormat),
		})
	}
	sum, err := h.Store().GetBotUnreadSummary(botID)
	if err != nil {
		t.Fatalf("GetBotUnreadSummary after auto msgs: %v", err)
	}
	if sum.UnreadCount == 0 || !sum.ManualUnread {
		t.Fatalf("expected automated messages not to clear unread/manualUnread, got %+v", sum)
	}

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Human message (e.g. Web / Apple / Android / CLI) advances read cursor & clears manualUnread.
	humanSaved := h.appendMessage(state.ChatMessage{
		BotID:     botID,
		Role:      "user",
		From:      "cli",
		Text:      "human reply",
		CreatedAt: base.Add(2 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	sum, err = h.Store().GetBotUnreadSummary(botID)
	if err != nil {
		t.Fatalf("GetBotUnreadSummary after human msg: %v", err)
	}
	if sum.UnreadCount != 0 || sum.ManualUnread || sum.LastReadMsgID != humanSaved.ID {
		t.Fatalf("expected human message to advance read cursor to %s and clear unread, got %+v", humanSaved.ID, sum)
	}

	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	gotSSE := false
	for !gotSSE {
		select {
		case evt := <-subCh:
			if evt.Type == "bot_read" && evt.BotID == botID {
				if p, ok := evt.Payload.(BotReadPayload); ok && p.UnreadCount == 0 && !p.ManualUnread && p.LastReadMsgID == humanSaved.ID {
					gotSSE = true
				}
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for bot_read SSE after human message send")
		}
	}
}
