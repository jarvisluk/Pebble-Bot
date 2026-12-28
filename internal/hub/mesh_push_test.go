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
