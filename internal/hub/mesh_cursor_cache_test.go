package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestMeshEventLogCursorCachesAdvanceAndInvalidate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer store.Close()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := eventlog.Open(filepath.Join(dir, "ev.db"), priv)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	defer evLog.Close()

	cfg := &config.HubConfig{
		Node: &config.NodeConfig{ID: "host-a"},
		Bots: []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "claude"}},
	}
	h := New(cfg, store, nil, nil)
	h.durableMu.Lock()
	h.durableEventLog = evLog
	h.durableMu.Unlock()
	defer h.Close()

	ctx := context.Background()
	t1 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC).Format(state.FixedWidthUTCFormat)
	t2 := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC).Format(state.FixedWidthUTCFormat)

	appendAffinity := func(host, ts string) {
		raw, _ := json.Marshal(state.BotHostAffinity{
			BotID:     "pebble",
			HostID:    host,
			LastRunAt: ts,
			Source:    state.BotHostAffinitySourceManual,
			UpdatedAt: ts,
		})
		if _, err := evLog.AppendLocal(ctx, botHostAffinityStreamPrefix+"pebble", botHostAffinityEventKind, raw); err != nil {
			t.Fatalf("AppendLocal affinity: %v", err)
		}
	}

	appendAffinity("host-b", t1)
	snap, ok := h.BotExecutionHostSnapshot("pebble")
	if !ok || snap.HostID != "host-b" {
		t.Fatalf("expected host-b, got ok=%v host=%q", ok, snap.HostID)
	}
	// Steady-state cached read
	snap, ok = h.BotExecutionHostSnapshot("pebble")
	if !ok || snap.HostID != "host-b" {
		t.Fatalf("expected cached host-b, got ok=%v host=%q", ok, snap.HostID)
	}
	// Incremental append advances cursor
	appendAffinity("host-c", t2)
	snap, ok = h.BotExecutionHostSnapshot("pebble")
	if !ok || snap.HostID != "host-c" {
		t.Fatalf("expected updated host-c, got ok=%v host=%q", ok, snap.HostID)
	}
	// ResolveBotHostView matches ResolveExecutionRoute + BotExecutionHostSnapshot + MeshDeviceScheduleSnapshot
	viewAff, viewSticky, viewRoute, viewSched := h.ResolveBotHostView("pebble", ExecutionRouteOptions{})
	if !viewSticky || viewAff.HostID != "host-c" {
		t.Fatalf("ResolveBotHostView affinity mismatch: sticky=%v host=%q", viewSticky, viewAff.HostID)
	}
	if wantRoute := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{}); viewRoute.TargetHostID != wantRoute.TargetHostID || viewRoute.Reason != wantRoute.Reason {
		t.Fatalf("ResolveBotHostView route mismatch: got %+v want %+v", viewRoute, wantRoute)
	}
	_ = viewSched

	// Schedule cursor cache advances and clones slices defensively.
	rawSched1, _ := json.Marshal(MeshDeviceSchedule{DeviceOrder: []string{"host-a", "host-b"}, UpdatedAt: t1})
	if _, err := evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, rawSched1); err != nil {
		t.Fatalf("AppendLocal sched1: %v", err)
	}
	s1 := h.MeshDeviceScheduleSnapshot()
	if len(s1.DeviceOrder) != 2 || s1.DeviceOrder[1] != "host-b" {
		t.Fatalf("unexpected sched1: %+v", s1)
	}
	s1.DeviceOrder[1] = "mutated"
	s1Again := h.MeshDeviceScheduleSnapshot()
	if len(s1Again.DeviceOrder) != 2 || s1Again.DeviceOrder[1] != "host-b" {
		t.Fatalf("cached schedule slice was mutated: %+v", s1Again)
	}
	rawSched2, _ := json.Marshal(MeshDeviceSchedule{DeviceOrder: []string{"host-c", "host-a"}, UpdatedAt: t2})
	if _, err := evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, rawSched2); err != nil {
		t.Fatalf("AppendLocal sched2: %v", err)
	}
	s2 := h.MeshDeviceScheduleSnapshot()
	if len(s2.DeviceOrder) != 2 || s2.DeviceOrder[0] != "host-c" {
		t.Fatalf("unexpected sched2: %+v", s2)
	}

	// Explicit invalidation resets cache safely and bumps monotonic generations.
	affGen0 := h.botHostAffinityGen
	schedGen0 := h.meshSchedCacheGen
	embedGen0 := h.meshEmbedCacheGen
	h.invalidateBotHostAffinityCache("pebble")
	h.invalidateMeshScheduleCache()
	h.invalidateMeshEmbedPolicyCache()
	h.invalidateMeshBotTrashCache()
	if h.botHostAffinityGen <= affGen0 || h.meshSchedCacheGen <= schedGen0 || h.meshEmbedCacheGen <= embedGen0 {
		t.Fatalf("expected invalidation to bump cache generations")
	}
	if snap2, ok2 := h.BotExecutionHostSnapshot("pebble"); !ok2 || snap2.HostID != "host-c" {
		t.Fatalf("post-invalidate affinity mismatch: ok=%v host=%q", ok2, snap2.HostID)
	}
}

func TestSyncMeshBotTrash_DoesNotAdvanceCursorPastActiveLane(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer store.Close()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := eventlog.Open(filepath.Join(dir, "ev.db"), priv)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	defer evLog.Close()

	cfg := &config.HubConfig{
		Node: &config.NodeConfig{ID: "host-a"},
		Bots: []config.BotConfig{{ID: "active-bot", Name: "Active", Harness: "claude"}},
	}
	h := New(cfg, store, nil, nil)
	h.durableMu.Lock()
	h.durableEventLog = evLog
	h.durableMu.Unlock()
	defer h.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	botJSON, _ := json.Marshal(config.BotConfig{ID: "active-bot", Name: "Active", Harness: "claude"})
	payload, _ := json.Marshal(meshBotTrashEvent{
		ID:        "active-bot",
		Action:    "trashed",
		BotJSON:   string(botJSON),
		DeletedAt: now.Format(time.RFC3339Nano),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339Nano),
		UpdatedAt: now.Format(time.RFC3339Nano),
	})
	if _, err := evLog.AppendLocal(ctx, meshBotTrashStreamID, meshBotTrashTrashedKind, payload); err != nil {
		t.Fatalf("AppendLocal trash: %v", err)
	}

	// While active-bot lane exists, SyncMeshBotTrash skips it and MUST NOT advance cursor.
	h.SyncMeshBotTrash(ctx)
	if _, ok, err := store.GetTrashedBot("active-bot"); err != nil || ok {
		t.Fatalf("expected active-bot not trashed while lane is active (ok=%v err=%v)", ok, err)
	}
	h.meshBotTrashSyncMu.Lock()
	cur := h.meshBotTrashSyncCursor
	h.meshBotTrashSyncMu.Unlock()
	if !cur.IsZero() {
		t.Fatalf("expected cursor to remain zero after active-lane skip, got %+v", cur)
	}

	// Once the lane exits, the next sync retries cleanly and persists the trashed record.
	h.lanesMu.Lock()
	savedLane := h.lanes["active-bot"]
	delete(h.lanes, "active-bot")
	h.lanesMu.Unlock()
	defer func() {
		h.lanesMu.Lock()
		h.lanes["active-bot"] = savedLane
		h.lanesMu.Unlock()
	}()
	h.SyncMeshBotTrash(ctx)
	if _, ok, err := store.GetTrashedBot("active-bot"); err != nil || !ok {
		t.Fatalf("expected active-bot to be trashed after lane exit (ok=%v err=%v)", ok, err)
	}
	h.meshBotTrashSyncMu.Lock()
	cur = h.meshBotTrashSyncCursor
	h.meshBotTrashSyncMu.Unlock()
	if cur.IsZero() {
		t.Fatalf("expected cursor to advance after active-bot trash applied")
	}
}
