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
	if expired := h.ResolveWarmCacheRoute("pebble"); expired.TargetHostID != "" {
		t.Fatalf("expected no route after cache TTL expired, got %+v", expired)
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
