package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setupWarmRouteHub(t *testing.T, hostID, harnessKind, model string) (*Hub, *state.Store) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	raw := `{"primaryBotId":"pebble","bots":[{"id":"pebble","name":"Pebble","workspace":"./workspaces/pebble","harness":"` + harnessKind + `","model":"` + model + `"}]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = store.GetOrCreateHostID(hostID)
	msgStore, err := state.NewMessageStore(filepath.Join(dir, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h, store
}

func TestResolveWarmCacheRouteMatrix(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 15, 8, 15, 28, 0, time.UTC)
	h, store := setupWarmRouteHub(t, "predator-a0c1", "agy", "gemini-4-neon-medium")
	h.setNowFunc(func() time.Time { return baseNow })

	if got := h.ResolveWarmCacheRoute("pebble"); got.TargetHostID != "" {
		t.Fatalf("expected empty route with no active session, got %+v", got)
	}

	if _, err := store.ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_warm_1",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		Model:        "gemini-4-neon-medium",
		TurnCount:    5,
		CreatedAt:    "2026-12-14T13:08:44.000000000Z",
		LastActiveAt: "2026-12-15T08:14:48.000000000Z",
	}}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ImportMessages([]state.SyncMessageRow{{
		MsgUID:       "msg_routine_only",
		SessionID:    "ses_warm_1",
		BotID:        "pebble",
		Turn:         5,
		Role:         "assistant",
		Sender:       "routine:morning-check",
		Text:         "routine notice",
		OriginHost:   "luks-macbook-pro-local-4693",
		InputTokens:  5000,
		OutputTokens: 100,
		CreatedAt:    "2026-12-15T08:14:50.000000000Z",
	}}); err != nil {
		t.Fatal(err)
	}
	if got := h.ResolveWarmCacheRoute("pebble"); got.TargetHostID != "" {
		t.Fatalf("isolated routine notice must not trigger warm cache route, got %+v", got)
	}

	if _, err := store.ImportMessages([]state.SyncMessageRow{{
		MsgUID:          "msg_real_turn_5",
		SessionID:       "ses_warm_1",
		BotID:           "pebble",
		Turn:            5,
		Role:            "assistant",
		Sender:          "bot:pebble",
		Text:            "real answer",
		OriginHost:      "luks-macbook-pro-local-4693",
		InputTokens:     55000,
		OutputTokens:    1200,
		CacheReadTokens: 51000,
		ContextTokens:   55000,
		DurationMs:      26000,
		CreatedAt:       "2026-12-15T08:14:48.000000000Z",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := store.UpsertCacheWindowProfile(state.CacheWindowProfile{
		ProfileKey:      "agy::google::gemini-4-neon-medium",
		Harness:         "agy",
		Provider:        "google",
		Model:           "gemini-4-neon-medium",
		Status:          "learning",
		LowerBoundSec:   33,
		UpperBoundSec:   0,
		EstimatedTTLSec: 33,
		Confidence:      0.156,
		SampleCount:     2,
	}); err != nil {
		t.Fatal(err)
	}

	got := h.ResolveWarmCacheRoute("pebble")
	if got.TargetHostID != "luks-macbook-pro-local-4693" || got.Reason != "warm_cache" {
		t.Fatalf("expected warm_cache route to luks-macbook-pro-local-4693 after 40s, got %+v", got)
	}
	if got.IdleSec != 40 || got.WarmTTLSec < 300 {
		t.Fatalf("unexpected warm route timings: %+v", got)
	}

	h.setNowFunc(func() time.Time { return baseNow.Add(2 * time.Hour) })
	sticky := h.ResolveWarmCacheRoute("pebble")
	if sticky.TargetHostID != "luks-macbook-pro-local-4693" || sticky.Reason != "sticky_host" {
		t.Fatalf("expected sticky_host route within 3h window, got %+v", sticky)
	}

	h.setNowFunc(func() time.Time { return baseNow.Add(3*time.Hour + time.Minute) })
	if expired := h.ResolveWarmCacheRoute("pebble"); expired.TargetHostID != "" || expired.Reason != "sticky_expired_priority" {
		t.Fatalf("expected local priority fallback after 3h sticky TTL expired, got %+v", expired)
	}

	h.setNowFunc(func() time.Time { return baseNow })
	if err := store.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:        state.HarnessBindingOwnerSession,
		OwnerID:          "ses_warm_1",
		Harness:          "agy",
		RuntimeSessionID: "rt-local-fresh",
		LastCacheTouchAt: "2026-12-15T08:15:00.000000000Z",
		UpdatedAt:        "2026-12-15T08:15:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if localFresh := h.ResolveWarmCacheRoute("pebble"); localFresh.TargetHostID != "" {
		t.Fatalf("expected local execution when local cache touch is newer than remote, got %+v", localFresh)
	}

	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "luks-macbook-pro-local-4693",
		BotID:      "pebble",
		Busy:       true,
		UpdatedAt:  baseNow.UnixMilli(),
	})
	liveRoute := h.ResolveWarmCacheRoute("pebble")
	if liveRoute.TargetHostID != "luks-macbook-pro-local-4693" || liveRoute.Reason != "remote_live" {
		t.Fatalf("expected remote_live route when bot is active on peer, got %+v", liveRoute)
	}
}

func TestStickyBotHostRoutingAndPriorityFallback(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	h, store := setupWarmRouteHub(t, "junrongs-mac-mini-local-5c08", "agy", "gemini-4-hydrogen-medium")
	h.setNowFunc(func() time.Time { return baseNow })
	selfID := h.HostID()

	if _, err := h.SetMeshDeviceSchedule([]string{
		"predator-a0c1",
		"luks-macbook-pro-local-4693",
		selfID,
	}, nil); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}

	// No prior host -> allocates by mesh.deviceOrder priority (predator-a0c1 first, fallback macbook).
	initial := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if initial.TargetHostID != "predator-a0c1" || initial.Reason != "device_order_priority" {
		t.Fatalf("expected device_order_priority -> predator-a0c1, got %+v", initial)
	}
	if len(initial.FallbackHostIDs) != 1 || initial.FallbackHostIDs[0] != "luks-macbook-pro-local-4693" {
		t.Fatalf("expected fallback [luks-macbook-pro-local-4693], got %+v", initial.FallbackHostIDs)
	}

	// Record a turn on self (lowest-priority mac-mini). Within 3h, bot MUST stick locally.
	h.RecordBotExecutionHost("pebble", selfID, state.BotHostAffinitySourceTurn)
	h.setNowFunc(func() time.Time { return baseNow.Add(90 * time.Minute) })
	stayLocal := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if stayLocal.TargetHostID != "" || stayLocal.Reason != "sticky_local" {
		t.Fatalf("expected bot to stick locally within 3h despite lower deviceOrder rank, got %+v", stayLocal)
	}

	// Even after session rotates (no active session messages), persisted bot_host_affinity keeps stickiness.
	if _, ok := store.Get("pebble"); ok {
		t.Fatalf("expected no session required for bot_host_affinity persistence")
	}

	// Record a turn on macbook; within 3h, sticks to macbook even though predator is higher priority.
	h.setNowFunc(func() time.Time { return baseNow.Add(100 * time.Minute) })
	h.RecordBotExecutionHost("pebble", "luks-macbook-pro-local-4693", state.BotHostAffinitySourceTurn)
	h.setNowFunc(func() time.Time { return baseNow.Add(150 * time.Minute) })
	stickRemote := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if stickRemote.TargetHostID != "luks-macbook-pro-local-4693" || stickRemote.Reason != "sticky_host" {
		t.Fatalf("expected sticky_host -> luks-macbook-pro-local-4693, got %+v", stickRemote)
	}

	// Condition 1: previous host goes offline -> re-allocate by mesh.deviceOrder (predator-a0c1).
	offlineRoute := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{
		IsHostOffline: func(hostID string) bool {
			return hostID == "luks-macbook-pro-local-4693"
		},
	})
	if offlineRoute.TargetHostID != "predator-a0c1" || offlineRoute.Reason != "sticky_offline_priority" {
		t.Fatalf("expected sticky_offline_priority -> predator-a0c1, got %+v", offlineRoute)
	}

	// Condition 2: manual switch to self or specific host, and manual "auto" rebalance.
	manualLocal := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{TargetHostOverride: "local"})
	if manualLocal.TargetHostID != "" || manualLocal.Reason != "manual_local" {
		t.Fatalf("expected manual_local, got %+v", manualLocal)
	}
	rebalance := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{TargetHostOverride: "auto"})
	if rebalance.TargetHostID != "predator-a0c1" || rebalance.Reason != "manual_rebalance" {
		t.Fatalf("expected manual_rebalance -> predator-a0c1, got %+v", rebalance)
	}

	// Condition 3: idle >= 3 hours -> re-allocate by mesh.deviceOrder (predator-a0c1).
	h.setNowFunc(func() time.Time { return baseNow.Add(160 * time.Minute) })
	h.RecordBotExecutionHost("pebble", selfID, state.BotHostAffinitySourceTurn)
	h.setNowFunc(func() time.Time { return baseNow.Add(160*time.Minute + 3*time.Hour) })
	expired := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if expired.TargetHostID != "predator-a0c1" || expired.Reason != "sticky_expired_priority" {
		t.Fatalf("expected sticky_expired_priority -> predator-a0c1 after 3h idle, got %+v", expired)
	}
}

func TestStickyHostFromSessionOwnerAndRemoteBinding(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 19, 16, 31, 35, 0, time.UTC)
	h, store := setupWarmRouteHub(t, "luks-macbook-pro-local-4693", "agy", "gemini-helium-high")
	h.setNowFunc(func() time.Time { return baseNow })

	if _, err := store.ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_sticky_owner_1",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		Model:        "gemini-helium-high",
		OwnerHost:    "predator-a0c1",
		TurnCount:    1,
		CreatedAt:    baseNow.Add(-10 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: baseNow.Add(-5 * time.Minute).Format(state.FixedWidthUTCFormat),
	}}); err != nil {
		t.Fatal(err)
	}
	route := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if route.TargetHostID != "predator-a0c1" || route.StickyHostID != "predator-a0c1" {
		t.Fatalf("expected sticky route to session owner_host predator-a0c1, got %+v", route)
	}

	// Newer remote harness_binding.host_id overrides older session.OwnerHost inside sticky TTL.
	if err := store.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:        state.HarnessBindingOwnerSession,
		OwnerID:          "ses_sticky_owner_1",
		Harness:          "agy",
		HostID:           "junrongs-mac-mini-local-5c08",
		RuntimeSessionID: "rt-remote-new",
		LastCacheTouchAt: baseNow.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
		UpdatedAt:        baseNow.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	}); err != nil {
		t.Fatal(err)
	}

	bindingRoute := h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	if bindingRoute.TargetHostID != "junrongs-mac-mini-local-5c08" || bindingRoute.StickyHostID != "junrongs-mac-mini-local-5c08" {
		t.Fatalf("expected sticky route to newer remote harness_binding host junrongs-mac-mini-local-5c08, got %+v", bindingRoute)
	}
}
