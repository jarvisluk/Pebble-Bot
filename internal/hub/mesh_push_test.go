package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"testing"
	"time"
)

func TestMeshPushAlertDedupAndClientOnlyGuard(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "host-a",
			PriorityTier: config.PeerPriorityPrimary,
		}
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})

	if !hubA.shouldDispatchPush(context.Background()) {
		t.Fatalf("primary peer should be allowed to dispatch pushes")
	}

	if !hubA.claimMeshPushAlert(context.Background(), "alert-key-1", 30*time.Second) {
		t.Fatalf("first claim for alert-key-1 should succeed")
	}
	if hubA.claimMeshPushAlert(context.Background(), "alert-key-1", 30*time.Second) {
		t.Fatalf("duplicate claim within window for alert-key-1 should be suppressed")
	}
	if !hubA.claimMeshPushAlert(context.Background(), "alert-key-2", 30*time.Second) {
		t.Fatalf("distinct alert-key-2 should succeed")
	}

	clientHub, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:           "phone-client",
			PriorityTier: config.PeerPriorityClientOnly,
		}
	})
	if clientHub.shouldDispatchPush(context.Background()) {
		t.Fatalf("client_only peer must not dispatch pushes")
	}
}

func TestMeshPushDeviceReplicationRoundTrip(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b"}
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})

	if err := hubA.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-16",
		Platform:               "ios",
		BundleID:               "com.pebble.app",
		PushToken:              "tok-apns-1",
		LiveActivityStartToken: "tok-la-start",
		Enabled:                true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}
	if err := hubA.SetPushActivityToken("iphone-16", "bots", "tok-la-bots"); err != nil {
		t.Fatalf("SetPushActivityToken: %v", err)
	}

	evA := hubA.EventLog()
	evB := hubB.EventLog()
	if evA == nil || evB == nil {
		t.Fatalf("expected event logs on both mesh hubs")
	}
	events, err := evA.QueryStream(context.Background(), meshPushDevicesStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) < 2 {
		t.Fatalf("expected >= 2 push device events on hubA, got %d err=%v", len(events), err)
	}
	for _, ev := range events {
		if _, err := evB.Append(context.Background(), ev); err != nil {
			t.Fatalf("Append on hubB: %v", err)
		}
	}

	hubB.SyncMeshPushDevices(context.Background())

	devicesB, err := hubB.Store().ListPushDevices()
	if err != nil {
		t.Fatalf("ListPushDevices on hubB: %v", err)
	}
	if len(devicesB) != 1 || devicesB[0].DeviceID != "iphone-16" || devicesB[0].PushToken != "tok-apns-1" || devicesB[0].ActivityTokens["bots"] != "tok-la-bots" {
		t.Fatalf("unexpected replicated push devices on hubB: %+v", devicesB)
	}
}
