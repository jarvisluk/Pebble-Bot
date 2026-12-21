package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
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
