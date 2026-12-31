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
	"testing"
	"time"
)

func setupCursorBenchHub(b *testing.B) (*Hub, func()) {
	b.Helper()
	dir := b.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := eventlog.Open(filepath.Join(dir, "ev.db"), priv)
	if err != nil {
		_ = store.Close()
		b.Fatalf("eventlog.Open: %v", err)
	}
	cfg := &config.HubConfig{
		Node: &config.NodeConfig{ID: "host-a"},
		Bots: []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "claude"}},
	}
	h := New(cfg, store, nil, nil)
	h.durableMu.Lock()
	h.durableEventLog = evLog
	h.durableMu.Unlock()
	cleanup := func() {
		h.Close()
		_ = evLog.Close()
		_ = store.Close()
	}
	return h, cleanup
}

func BenchmarkWarmRoute_BotExecutionHostSnapshot_100Events(b *testing.B) {
	h, cleanup := setupCursorBenchHub(b)
	defer cleanup()
	evLog := h.EventLog()
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 100; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).Format(state.FixedWidthUTCFormat)
		rec := state.BotHostAffinity{
			BotID:     "pebble",
			HostID:    fmt.Sprintf("host-%d", i%3),
			LastRunAt: ts,
			Source:    state.BotHostAffinitySourceTurn,
			UpdatedAt: ts,
		}
		raw, _ := json.Marshal(rec)
		if _, err := evLog.AppendLocal(ctx, botHostAffinityStreamPrefix+"pebble", botHostAffinityEventKind, raw); err != nil {
			b.Fatalf("AppendLocal: %v", err)
		}
	}
	// Warm once so steady-state cursor vs full-scan is measured cleanly.
	_, _ = h.BotExecutionHostSnapshot("pebble")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = h.BotExecutionHostSnapshot("pebble")
	}
}

func BenchmarkMeshScheduleSnapshot_100Events(b *testing.B) {
	h, cleanup := setupCursorBenchHub(b)
	defer cleanup()
	evLog := h.EventLog()
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 100; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		s := MeshDeviceSchedule{
			DeviceOrder: []string{"host-a", "host-b", fmt.Sprintf("host-%d", i%4)},
			UpdatedAt:   ts,
		}
		raw, _ := json.Marshal(s)
		if _, err := evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, raw); err != nil {
			b.Fatalf("AppendLocal: %v", err)
		}
	}
	_ = h.MeshDeviceScheduleSnapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.MeshDeviceScheduleSnapshot()
	}
}

func BenchmarkReconcileMeshEmbeddingPolicy_100Events(b *testing.B) {
	h, cleanup := setupCursorBenchHub(b)
	defer cleanup()
	evLog := h.EventLog()
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 100; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		p := MeshEmbeddingPolicy{
			Enabled:    i%2 == 0,
			Provider:   "local",
			LocalModel: "embeddinggemma-300m",
			UpdatedAt:  ts,
		}
		raw, _ := json.Marshal(p)
		if _, err := evLog.AppendLocal(ctx, meshMemoryEmbedStreamID, meshMemoryEmbedEventKind, raw); err != nil {
			b.Fatalf("AppendLocal: %v", err)
		}
	}
	_ = h.ReconcileMeshEmbeddingPolicy()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.ReconcileMeshEmbeddingPolicy()
	}
}

func BenchmarkSyncMeshBotTrash_100Events(b *testing.B) {
	h, cleanup := setupCursorBenchHub(b)
	defer cleanup()
	evLog := h.EventLog()
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 100; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		ev := meshBotTrashEvent{
			ID:        fmt.Sprintf("bot-%d", i),
			Action:    "purged",
			UpdatedAt: ts,
		}
		raw, _ := json.Marshal(ev)
		if _, err := evLog.AppendLocal(ctx, meshBotTrashStreamID, meshBotTrashClearedKind, raw); err != nil {
			b.Fatalf("AppendLocal: %v", err)
		}
	}
	h.SyncMeshBotTrash(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.SyncMeshBotTrash(ctx)
	}
}
