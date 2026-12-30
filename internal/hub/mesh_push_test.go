package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMeshPushAlertDedupAndClientOnlyGuard(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	tbFailIf(t, !hubA.shouldDispatchPush(context.Background()), "primary peer should be allowed to dispatch pushes")
	tbFailIf(t, !hubA.claimMeshPushAlert(context.Background(), "alert-key-1", 30*time.Second), "first claim for alert-key-1 should succeed")
	tbFailIf(t, hubA.claimMeshPushAlert(context.Background(), "alert-key-1", 30*time.Second), "duplicate claim within window for alert-key-1 should be suppressed")
	tbFailIf(t, !hubA.claimMeshPushAlert(context.Background(), "alert-key-2", 30*time.Second), "distinct alert-key-2 should succeed")
	clientHub, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "phone-client", PriorityTier: config.PeerPriorityClientOnly}
	})
	tbFailIf(t, clientHub.shouldDispatchPush(context.Background()), "client_only peer must not dispatch pushes")
}
func TestMeshPushDeviceReplicationRoundTrip(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a"}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-b"}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	tbMustf(t, hubA.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-16", Platform: "ios", BundleID: "com.pebble.app", PushToken: "tok-apns-1", LiveActivityStartToken: "tok-la-start", Enabled: true}), "UpsertPushDevice: %v")
	tbMustf(t, hubA.SetPushActivityToken("iphone-16", "bots", "tok-la-bots"), "SetPushActivityToken: %v")
	evA, evB := hubA.EventLog(), hubB.EventLog()
	tbFailIf(t, evA == nil || evB == nil, "expected event logs on both mesh hubs")
	events, err := evA.QueryStream(context.Background(), meshPushDevicesStreamID, eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || len(events) < 2, "expected >= 2 push device events on hubA, got %d err=%v", len(events), err)
	for _, ev := range events {
		tbMustf(t, tbDrop1(evB.Append(context.Background(), ev)), "Append on hubB: %v")
	}
	hubB.SyncMeshPushDevices(context.Background())
	devicesB := tbVal(hubB.Store().ListPushDevices())(t, "ListPushDevices on hubB: %v")
	tbFailIf(t, len(devicesB) != 1 || devicesB[0].DeviceID != "iphone-16" || devicesB[0].PushToken != "tok-apns-1" || devicesB[0].ActivityTokens["bots"] != "tok-la-bots", "unexpected replicated push devices on hubB: %+v", devicesB)
}

func TestMeshPushAlertDedupConcurrent(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	const workers = 16
	var winners atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if hubA.claimMeshPushAlert(context.Background(), "quota-race-key", 7*24*time.Hour) {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := winners.Load(); got != 1 {
		t.Fatalf("expected exactly 1 winner under concurrent claimMeshPushAlert, got %d", got)
	}
}

func TestMeshPushAlertReleaseAllowsRetryAndPeerFailover(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-b", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	ctx := context.Background()
	const key = "bot_message:msg_failover_1"
	tbFailIf(t, !hubA.claimMeshPushAlert(ctx, key, 10*time.Minute), "initial claim on hubA must succeed")
	tbFailIf(t, hubA.claimMeshPushAlert(ctx, key, 10*time.Minute), "duplicate claim while active must be suppressed")

	// Simulate total delivery failure on hubA -> release claim.
	hubA.releaseMeshPushAlert(ctx, key)

	// Replicate dedup stream from hubA to hubB; hubB must now be allowed to claim & failover.
	eventsA, err := hubA.EventLog().QueryStream(ctx, meshPushDedupStreamPrefix+key, eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || len(eventsA) < 2, "expected sent + released events on hubA, got %d err=%v", len(eventsA), err)
	for _, ev := range eventsA {
		tbMustf(t, tbDrop1(hubB.EventLog().Append(ctx, ev)), "replicate to hubB: %v")
	}

	tbFailIf(t, !hubB.claimMeshPushAlert(ctx, key, 10*time.Minute), "hubB failover claim after hubA release must succeed")

	// Replicate hubB's successful claim back to hubA; hubA must now suppress duplicate.
	eventsB, err := hubB.EventLog().QueryStream(ctx, meshPushDedupStreamPrefix+key, eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || len(eventsB) < 3, "expected 3 events on hubB, got %d err=%v", len(eventsB), err)
	for _, ev := range eventsB {
		tbMustf(t, tbDrop1(hubA.EventLog().Append(ctx, ev)), "replicate back to hubA: %v")
	}
	tbFailIf(t, hubA.claimMeshPushAlert(ctx, key, 10*time.Minute), "hubA must suppress duplicate after hubB claim succeeded")
}

func TestMeshPushAlertReleaseConcurrentSafety(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	ctx := context.Background()
	const rounds = 6
	for r := 0; r < rounds; r++ {
		key := "race-release-key"
		var winners atomic.Int32
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if hubA.claimMeshPushAlert(ctx, key, time.Hour) {
					winners.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if got := winners.Load(); got != 1 {
			t.Fatalf("round %d: expected exactly 1 winner, got %d", r, got)
		}
		hubA.releaseMeshPushAlert(ctx, key)
	}
}

type hubTestPushSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
	ch   chan push.SendRequest
}

func (s *hubTestPushSender) Mode() string { return "direct" }
func (s *hubTestPushSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	if s.ch != nil {
		select {
		case s.ch <- req:
		default:
		}
	}
	return nil
}

func TestHubSendOutboundMessageAndSyncedMessagePush(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Mesh = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}, &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	sender := &hubTestPushSender{ch: make(chan push.SendRequest, 8)}
	oldPush := hubA.push
	mgr := push.NewManagerWithSender(hubA.Store(), sender)
	mgr.SetDispatchGuard(hubA.shouldDispatchPush)
	mgr.SetAlertDedup(hubA.claimMeshPushAlert)
	mgr.SetAlertDedupRelease(hubA.releaseMeshPushAlert)
	mgr.SetDiagLogger(hubA.LogDiag)
	hubA.push = mgr
	if oldPush != nil {
		oldPush.Close()
	}

	tbMust(t, hubA.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-hub-test",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef9999",
		Enabled:   true,
	}))

	// 1. SendOutboundMessage triggers immediate push alert even with 0s run duration (no active turn).
	_, err := hubA.SendOutboundMessage("ops", "Daily X digest via send_message", nil)
	tbMust(t, err)
	select {
	case req := <-sender.ch:
		pl, _ := req.Payload.(push.APNSPayload)
		tbFailIf(t, pl.Kind != "bot_message" || pl.BotID != "ops", "unexpected outbound push payload: %+v", pl)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SendOutboundMessage push alert")
	}

	// 2. NotifySyncedMessagePush ignores local origin echoes and stale historical messages.
	nowUTC := time.Now().UTC()
	hubA.NotifySyncedMessagePush(state.ChatMessage{
		ID:         "msg_echo_local",
		BotID:      "ops",
		Role:       "assistant",
		From:       "bot:ops",
		Text:       "Local echo must not re-push",
		OriginHost: hubA.HostID(),
		DurationMs: 20000,
		CreatedAt:  nowUTC.Format(time.RFC3339Nano),
	})
	hubA.NotifySyncedMessagePush(state.ChatMessage{
		ID:         "msg_stale_remote",
		BotID:      "ops",
		Role:       "assistant",
		From:       "bot:ops",
		Text:       "Stale remote message must not push",
		OriginHost: "mac-mini-remote",
		DurationMs: 20000,
		CreatedAt:  nowUTC.Add(-10 * time.Minute).Format(time.RFC3339Nano),
	})

	// 3. Fresh remote assistant message with send_message tool triggers cross-node push after grace delay.
	hubA.NotifySyncedMessagePush(state.ChatMessage{
		ID:         "msg_fresh_remote",
		BotID:      "ops",
		Role:       "assistant",
		From:       "bot:ops",
		Text:       "Fresh remote digest from mac-mini",
		OriginHost: "mac-mini-remote",
		Tools:      []string{"MCP Tool send_message"},
		CreatedAt:  nowUTC.Format(time.RFC3339Nano),
	})
	select {
	case req := <-sender.ch:
		pl, _ := req.Payload.(push.APNSPayload)
		tbFailIf(t, pl.APS.Alert == nil || pl.APS.Alert.Body != "Fresh remote digest from mac-mini", "expected fresh remote digest push, got %+v", pl)
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for synced remote assistant push alert")
	}
}

type scriptedTokenErrPushSender struct {
	mu          sync.Mutex
	failTokens  map[string]error
	reqs        []push.SendRequest
	onSend      chan push.SendRequest
}

func (s *scriptedTokenErrPushSender) Mode() string { return "direct" }
func (s *scriptedTokenErrPushSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	err := s.failTokens[req.Token]
	s.mu.Unlock()
	if s.onSend != nil {
		select {
		case s.onSend <- req:
		default:
		}
	}
	return err
}

func replicatePushEvents(t *testing.T, from, to *Hub) []eventlog.Event {
	t.Helper()
	events, err := from.EventLog().QueryStream(context.Background(), meshPushDevicesStreamID, eventlog.HLC{}, 0)
	tbMust(t, err)
	for _, ev := range events {
		tbMustf(t, tbDrop1(to.EventLog().Append(context.Background(), ev)), "replicate push event: %v")
	}
	return events
}

func TestMeshPushBadDeviceTokenCrossNodeClearAndCASProtection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a", PriorityTier: config.PeerPriorityPrimary}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b", PriorityTier: config.PeerPriorityStandard}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	senderA := &scriptedTokenErrPushSender{
		failTokens: map[string]error{
			"push-dead-1": push.ErrInvalidToken,
			"act-dead-1":  push.ErrInvalidToken,
		},
		onSend: make(chan push.SendRequest, 16),
	}
	if hubA.push != nil {
		hubA.push.Close()
	}
	mgrA := push.NewManagerWithSender(hubA.Store(), senderA)
	mgrA.SetDispatchGuard(hubA.shouldDispatchPush)
	mgrA.SetAlertDedup(hubA.claimMeshPushAlert)
	mgrA.SetAlertDedupRelease(hubA.releaseMeshPushAlert)
	mgrA.SetBeforeDispatch(hubA.SyncMeshPushDevices)
	mgrA.SetOnTokenCleared(hubA.publishMeshPushTokenClear)
	hubA.push = mgrA

	// 1. Register push device + activity token on hubA and replicate to hubB.
	tbMust(t, hubA.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-cas",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "com.pebble.app",
		PushToken:              "push-dead-1",
		LiveActivityStartToken: "start-ok-1",
		Enabled:                true,
	}))
	tbMust(t, hubA.SetPushActivityToken("iphone-cas", "bots", "act-dead-1"))
	replicatePushEvents(t, hubA, hubB)
	hubB.SyncMeshPushDevices(ctx)

	devB, ok, err := hubB.Store().GetPushDevice("iphone-cas")
	tbMust(t, err)
	tbFailIf(t, !ok || devB.PushToken != "push-dead-1" || devB.ActivityTokens["bots"] != "act-dead-1", "unexpected initial hubB device: %+v", devB)

	// 2. Trigger BadDeviceToken on hubA for push alert -> clears locally AND publishes push.token.cleared.
	_, err = hubA.SendOutboundMessage("ops", "Alert hitting BadDeviceToken", nil)
	tbMust(t, err)
	select {
	case req := <-senderA.onSend:
		tbFailIf(t, req.Token != "push-dead-1", "expected send to push-dead-1, got %q", req.Token)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for alert send on hubA")
	}
	waitForHubCondition(t, 3*time.Second, func() bool {
		d, found, gErr := hubA.Store().GetPushDevice("iphone-cas")
		return gErr == nil && found && d.PushToken == ""
	}, "hubA push token cleared after ErrInvalidToken")

	// Also simulate Live Activity BadDeviceToken clear publishing via hubA.publishMeshPushTokenClear
	// (the exact callback triggered by Manager.clearInvalidToken on Live Activity ErrInvalidToken).
	clearedAct, err := hubA.Store().ClearInvalidPushTokenCAS("iphone-cas", "activity", "bots", "act-dead-1")
	tbMust(t, err)
	tbFailIf(t, !clearedAct, "expected local activity token CAS clear to succeed")
	hubA.publishMeshPushTokenClear("iphone-cas", "activity", "bots", "act-dead-1")

	// Replicate hubA -> hubB and verify both dead tokens are cleared on hubB.
	evsA := replicatePushEvents(t, hubA, hubB)
	clearCount := 0
	for _, ev := range evsA {
		if ev.Kind == meshPushTokenClearedKind {
			clearCount++
		}
	}
	tbFailIf(t, clearCount != 2, "expected 2 push.token.cleared events (push + activity), got %d", clearCount)
	hubB.SyncMeshPushDevices(ctx)

	devB, ok, err = hubB.Store().GetPushDevice("iphone-cas")
	tbMust(t, err)
	tbFailIf(t, !ok || devB.PushToken != "" || devB.ActivityTokens["bots"] != "" || devB.LiveActivityStartToken != "start-ok-1",
		"expected hubB to clear dead push & activity tokens while preserving start token, got %+v", devB)

	// 3. Cold replay (simulated restart with zero cursor) MUST NOT resurrect cleared tokens on either hub.
	replicatePushEvents(t, hubB, hubA)
	hubA.meshPushSyncMu.Lock()
	hubA.meshPushSyncCursor = eventlog.HLC{}
	hubA.meshPushSyncMu.Unlock()
	hubB.meshPushSyncMu.Lock()
	hubB.meshPushSyncCursor = eventlog.HLC{}
	hubB.meshPushSyncMu.Unlock()
	hubA.SyncMeshPushDevices(ctx)
	hubB.SyncMeshPushDevices(ctx)

	for name, h := range map[string]*Hub{"hubA": hubA, "hubB": hubB} {
		d, found, gErr := h.Store().GetPushDevice("iphone-cas")
		tbMust(t, gErr)
		tbFailIf(t, !found || d.PushToken != "" || d.ActivityTokens["bots"] != "",
			"%s resurrected cleared tokens after cold replay: %+v", name, d)
	}

	// 4. CAS protection: if device rotates to a new token on hubB BEFORE hubA's stale clear arrives,
	// hubB MUST NOT delete the new token; both peers must converge on the new token.
	tbMust(t, hubA.SetPushActivityToken("iphone-cas", "bots", "act-v1"))
	replicatePushEvents(t, hubA, hubB)
	hubB.SyncMeshPushDevices(ctx)

	// Device rotates to act-v2 on hubB before hubA's stale BadDeviceToken for act-v1 arrives.
	tbMust(t, hubB.SetPushActivityToken("iphone-cas", "bots", "act-v2"))

	// Concurrently clear stale act-v1 on hubA and sync across both peers.
	clearedV1, err := hubA.Store().ClearInvalidPushTokenCAS("iphone-cas", "activity", "bots", "act-v1")
	tbMust(t, err)
	tbFailIf(t, !clearedV1, "expected act-v1 clear on hubA")
	hubA.publishMeshPushTokenClear("iphone-cas", "activity", "bots", "act-v1")

	replicatePushEvents(t, hubA, hubB)
	hubB.SyncMeshPushDevices(ctx)
	devB, _, err = hubB.Store().GetPushDevice("iphone-cas")
	tbMust(t, err)
	tbFailIf(t, devB.ActivityTokens["bots"] != "act-v2", "stale clear for act-v1 MUST NOT delete rotated act-v2 on hubB, got %+v", devB.ActivityTokens)

	// Replicate hubB -> hubA: hubA converges to act-v2.
	replicatePushEvents(t, hubB, hubA)
	hubA.SyncMeshPushDevices(ctx)
	devA, _, err := hubA.Store().GetPushDevice("iphone-cas")
	tbMust(t, err)
	tbFailIf(t, devA.ActivityTokens["bots"] != "act-v2", "expected hubA to converge to act-v2, got %+v", devA.ActivityTokens)
}

func TestMeshPushIdempotentUpsertAndActivityTokenDedupConcurrent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-dedup", PriorityTier: config.PeerPriorityPrimary}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	dev := state.PushDevice{
		DeviceID:               "iphone-dedup",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "com.pebble.app",
		PushToken:              "tok-push-same",
		LiveActivityStartToken: "tok-start-same",
		Enabled:                true,
	}

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := hubA.UpsertPushDevice(dev); err != nil {
				t.Errorf("concurrent UpsertPushDevice failed: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	// Also re-upsert with empty tokens (which preserve existing tokens) -> still no change.
	tbMust(t, hubA.UpsertPushDevice(state.PushDevice{
		DeviceID: "iphone-dedup",
		Platform: "ios",
		Env:      "production",
		BundleID: "com.pebble.app",
		Enabled:  true,
	}))

	countByKind := func() map[string]int {
		evs, err := hubA.EventLog().QueryStream(ctx, meshPushDevicesStreamID, eventlog.HLC{}, 0)
		tbMust(t, err)
		counts := make(map[string]int)
		for _, ev := range evs {
			counts[ev.Kind]++
		}
		return counts
	}

	counts := countByKind()
	tbFailIf(t, counts[meshPushDeviceUpsertedKind] != 1, "expected exactly 1 push.device.upserted event after %d identical concurrent upserts, got %d", workers, counts[meshPushDeviceUpsertedKind])

	// Rotating PushToken MUST emit a new event.
	devRotated := dev
	devRotated.PushToken = "tok-push-v2"
	tbMust(t, hubA.UpsertPushDevice(devRotated))
	counts = countByKind()
	tbFailIf(t, counts[meshPushDeviceUpsertedKind] != 2, "expected 2 push.device.upserted events after token rotation, got %d", counts[meshPushDeviceUpsertedKind])

	// Concurrent identical SetPushActivityToken calls MUST emit exactly 1 event.
	startAct := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startAct
			if err := hubA.SetPushActivityToken("iphone-dedup", "bots", "act-same-1"); err != nil {
				t.Errorf("concurrent SetPushActivityToken failed: %v", err)
			}
		}()
	}
	close(startAct)
	wg.Wait()

	counts = countByKind()
	tbFailIf(t, counts[meshPushActivityTokenKind] != 1, "expected exactly 1 push.activity_token.updated event after %d identical concurrent calls, got %d", workers, counts[meshPushActivityTokenKind])

	// Rotating activity token MUST emit a second event.
	tbMust(t, hubA.SetPushActivityToken("iphone-dedup", "bots", "act-v2"))
	counts = countByKind()
	tbFailIf(t, counts[meshPushActivityTokenKind] != 2, "expected 2 push.activity_token.updated events after rotation, got %d", counts[meshPushActivityTokenKind])
}
