package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestR18ClassifyMeshEventSyncStreams(t *testing.T) {
	// Ordinary chat/task sync should not trigger control-plane scans.
	s, e, p, tr := classifyMeshEventSyncStreams(eventlog.ReconcileStats{
		Received: 2,
		ReceivedEvents: []eventlog.Event{
			{StreamID: "chat:bot-a", Kind: state.EventKindMsgAppended},
			{StreamID: "tasks:global", Kind: state.EventKindTaskEvent},
		},
	})
	if s || e || p || tr {
		t.Fatalf("expected (false,false,false,false) for chat/task events, got (%v,%v,%v,%v)", s, e, p, tr)
	}

	// Targeted control-plane streams should trigger only their matching handler.
	s, e, p, tr = classifyMeshEventSyncStreams(eventlog.ReconcileStats{
		Received: 1,
		ReceivedEvents: []eventlog.Event{
			{StreamID: meshPushDevicesStreamID, Kind: meshPushDeviceUpsertedKind},
		},
	})
	if s || e || !p || tr {
		t.Fatalf("expected (false,false,true,false) for push device event, got (%v,%v,%v,%v)", s, e, p, tr)
	}

	s, e, p, tr = classifyMeshEventSyncStreams(eventlog.ReconcileStats{
		Received: 1,
		ReceivedEvents: []eventlog.Event{
			{StreamID: meshBotTrashStreamID, Kind: meshBotTrashTrashedKind},
		},
	})
	if s || e || p || !tr {
		t.Fatalf("expected (false,false,false,true) for bot trash event, got (%v,%v,%v,%v)", s, e, p, tr)
	}

	// Fallback when Received > 0 but ReceivedEvents is empty.
	s, e, p, tr = classifyMeshEventSyncStreams(eventlog.ReconcileStats{Received: 3})
	if !s || !e || !p || !tr {
		t.Fatalf("expected (true,true,true,true) fallback when ReceivedEvents empty, got (%v,%v,%v,%v)", s, e, p, tr)
	}
}

func TestR18SyncMeshPushDevicesIncrementalCursor(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	if err := hubA.UpsertPushDevice(state.PushDevice{DeviceID: "dev-1", Platform: "ios", BundleID: "com.pebble.app", PushToken: "tok-1", Enabled: true}); err != nil {
		t.Fatalf("UpsertPushDevice 1: %v", err)
	}
	evs1, err := hubA.EventLog().QueryStream(context.Background(), meshPushDevicesStreamID, eventlog.HLC{}, 0)
	if err != nil || len(evs1) == 0 {
		t.Fatalf("QueryStream 1: len=%d err=%v", len(evs1), err)
	}
	for _, ev := range evs1 {
		if _, err := hubB.EventLog().Append(context.Background(), ev); err != nil {
			t.Fatalf("Append 1: %v", err)
		}
	}
	hubB.SyncMeshPushDevices(context.Background())
	// Second call with no new events should be a no-op and preserve cursor.
	hubB.SyncMeshPushDevices(context.Background())

	// Append a newer device update and verify incremental cursor picks it up.
	if err := hubA.UpsertPushDevice(state.PushDevice{DeviceID: "dev-2", Platform: "ios", BundleID: "com.pebble.app", PushToken: "tok-2", Enabled: true}); err != nil {
		t.Fatalf("UpsertPushDevice 2: %v", err)
	}
	evs2, err := hubA.EventLog().QueryStream(context.Background(), meshPushDevicesStreamID, evs1[len(evs1)-1].HLC, 0)
	if err != nil || len(evs2) == 0 {
		t.Fatalf("QueryStream 2: len=%d err=%v", len(evs2), err)
	}
	for _, ev := range evs2 {
		if _, err := hubB.EventLog().Append(context.Background(), ev); err != nil {
			t.Fatalf("Append 2: %v", err)
		}
	}
	hubB.SyncMeshPushDevices(context.Background())
	devs, err := hubB.Store().ListPushDevices()
	if err != nil || len(devs) != 2 {
		t.Fatalf("expected 2 replicated push devices, got %d err=%v", len(devs), err)
	}
}

func baselineSyncMeshPushDevicesFullScan(h *Hub, ctx context.Context) {
	evLog := h.EventLog()
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(qCtx, meshPushDevicesStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	for _, ev := range events {
		var rec meshPushDeviceEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
			continue
		}
		if ev.Kind == meshPushDeviceUpsertedKind && rec.Device != nil && strings.TrimSpace(rec.Device.DeviceID) != "" {
			_ = h.store.UpsertPushDevice(*rec.Device)
		}
	}
}

func BenchmarkR18SyncMeshPushDevicesSteadyState(b *testing.B) {
	dir := b.TempDir()
	storeB, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	defer storeB.Close()
	_, privA, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatalf("GenerateKey A: %v", err)
	}
	_, privB, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatalf("GenerateKey B: %v", err)
	}
	evA, err := eventlog.Open(filepath.Join(dir, "ev_a.db"), privA)
	if err != nil {
		b.Fatalf("eventlog.Open A: %v", err)
	}
	defer evA.Close()
	evB, err := eventlog.Open(filepath.Join(dir, "ev_b.db"), privB)
	if err != nil {
		b.Fatalf("eventlog.Open B: %v", err)
	}
	defer evB.Close()

	cfgB := &config.HubConfig{Node: &config.NodeConfig{ID: "host-b"}}
	hubB := New(cfgB, storeB, nil, nil)
	hubB.durableMu.Lock()
	hubB.durableEventLog = evB
	hubB.durableMu.Unlock()
	defer hubB.Close()

	ctx := context.Background()
	for i := 0; i < 25; i++ {
		dev := state.PushDevice{
			DeviceID:  fmt.Sprintf("iphone-%02d", i),
			Platform:  "ios",
			BundleID:  "com.pebble.app",
			PushToken: fmt.Sprintf("tok-%02d", i),
			Enabled:   true,
		}
		raw, _ := json.Marshal(meshPushDeviceEvent{
			OriginHost: "host-a",
			UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
			DeviceID:   dev.DeviceID,
			Device:     &dev,
		})
		ev, err := evA.AppendLocal(ctx, meshPushDevicesStreamID, meshPushDeviceUpsertedKind, raw)
		if err != nil {
			b.Fatalf("AppendLocal: %v", err)
		}
		if _, err := evB.Append(ctx, ev); err != nil {
			b.Fatalf("Append B: %v", err)
		}
	}
	hubB.SyncMeshPushDevices(ctx)

	b.Run("Baseline_FullStreamReplay", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			baselineSyncMeshPushDevicesFullScan(hubB, ctx)
		}
	})
	b.Run("Optimized_IncrementalCursor", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hubB.SyncMeshPushDevices(ctx)
		}
	})
}
