package state

import (
	"bot-hub/internal/cachewindow"
	"path/filepath"
	"testing"
	"time"
)

func TestImportSyncDeltaHydratesCacheWindowProfilesFromRemoteTelemetry(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "lowfreq.db"))
	tbMust(t, err)
	defer st.Close()

	now := time.Now().UTC()
	agyTarget := cachewindow.NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	// Low-frequency node locally saw two implicit cache misses around 1366s across two sessions
	// plus a short warm hit at 120s, collapsing its local learned TTL below 1400s.
	for _, obs := range []CacheWindowObservation{
		{
			ProfileKey: agyTarget.Key(), BotID: "forge", SessionID: "ses_local_1",
			Harness: agyTarget.Harness, Provider: agyTarget.Provider, Model: agyTarget.Model,
			Source: cachewindow.SourcePassive, SourceKey: FormatTurnCacheObsSourceKey("ses_local_1", 2),
			IdleSec: 120, Hit: true, ContextTokens: 50000, CacheReadTokens: 46000,
			CreatedAt: formatFixedUTC(now.Add(-40 * time.Minute)),
		},
		{
			ProfileKey: agyTarget.Key(), BotID: "forge", SessionID: "ses_local_1",
			Harness: agyTarget.Harness, Provider: agyTarget.Provider, Model: agyTarget.Model,
			Source: cachewindow.SourcePassive, SourceKey: FormatTurnCacheObsSourceKey("ses_local_1", 3),
			IdleSec: 1366, Hit: false, ContextTokens: 52000, CacheWriteTokens: 52000,
			CreatedAt: formatFixedUTC(now.Add(-35 * time.Minute)),
		},
		{
			ProfileKey: agyTarget.Key(), BotID: "forge", SessionID: "ses_local_2",
			Harness: agyTarget.Harness, Provider: agyTarget.Provider, Model: agyTarget.Model,
			Source: cachewindow.SourcePassive, SourceKey: FormatTurnCacheObsSourceKey("ses_local_2", 2),
			IdleSec: 1366, Hit: false, ContextTokens: 55000, CacheWriteTokens: 55000,
			CreatedAt: formatFixedUTC(now.Add(-30 * time.Minute)),
		},
	} {
		_, err := st.AppendCacheWindowObservation(obs)
		tbMust(t, err)
	}
	updatedLocal, err := st.RecomputeAndUpsertCacheWindowProfile(agyTarget, false, false, now)
	tbMust(t, err)
	tbFailIf(t, !updatedLocal, "expected local profile recompute to update")
	localProf, ok, err := st.GetCacheWindowProfile(agyTarget.Key())
	tbFailIf(t, err != nil || !ok, "local profile missing: ok=%v err=%v", ok, err)
	tbFailIf(t, localProf.EstimatedTTLSec > 1400, "expected collapsed local TTL <= 1400 before sync, got %+v", localProf)

	// Main node syncs remote passive turn_telemetry observations including high-idle hits (3362s)
	// plus observations for other cache-telemetry harnesses (claude, codex, opencode, pi, dsh).
	delta := SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{
			{
				SessionID: "ses_pred_1", Turn: 2, BotID: "forge",
				Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 61000, ContextTokens: 70000, CacheReadTokens: 58000,
				CacheHitRate: 0.95, PassiveHit: 1, IdleSec: 1800, RotateDecision: "skip:cache_hot_lower_bound",
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-20 * time.Minute)),
			},
			{
				SessionID: "ses_pred_2", Turn: 2, BotID: "forge",
				Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 0, ContextTokens: 64000, CacheReadTokens: 61000,
				CacheHitRate: 0.95, PassiveHit: 1, IdleSec: 2900,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-15 * time.Minute)),
			},
			{
				SessionID: "ses_pred_3", Turn: 4, BotID: "forge",
				Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 68000, ContextTokens: 72000, CacheReadTokens: 65000,
				CacheHitRate: 0.955, PassiveHit: 1, IdleSec: 3362,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-10 * time.Minute)),
			},
			{
				SessionID: "ses_pred_4", Turn: 5, BotID: "forge",
				Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 68000, ContextTokens: 68000, CacheWriteTokens: 68000,
				CacheHitRate: 0.0, PassiveHit: 0, IdleSec: 8256,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-5 * time.Minute)),
			},
			{
				SessionID: "ses_claude_1", Turn: 2, BotID: "coder",
				Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
				FirstStepContextTokens: 32000, ContextTokens: 35000, CacheReadTokens: 30000,
				CacheHitRate: 0.9375, PassiveHit: 1, IdleSec: 240,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-4 * time.Minute)),
			},
			{
				SessionID: "ses_opencode_1", Turn: 2, BotID: "coder",
				Harness: "opencode", Provider: "openai", Model: "openai/gpt-5.4",
				FirstStepContextTokens: 28000, ContextTokens: 30000, CacheReadTokens: 26000,
				CacheHitRate: 0.928, PassiveHit: 1, IdleSec: 1200,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-3 * time.Minute)),
			},
			{
				SessionID: "ses_codex_1", Turn: 2, BotID: "coder",
				Harness: "codex", Provider: "", Model: "gpt-5.4",
				FirstStepContextTokens: 30000, ContextTokens: 30000, CacheReadTokens: 28000,
				CacheHitRate: 0.933, PassiveHit: 1, IdleSec: 2400,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-2 * time.Minute)),
			},
			{
				SessionID: "ses_pi_1", Turn: 2, BotID: "coder",
				Harness: "pi", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 25000, ContextTokens: 25000, CacheReadTokens: 23000,
				CacheHitRate: 0.92, PassiveHit: 1, IdleSec: 1800,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-90 * time.Second)),
			},
			{
				SessionID: "ses_dsh_1", Turn: 2, BotID: "coder",
				Harness: "dsh", Provider: "", Model: "deepseek-chat",
				FirstStepContextTokens: 24000, ContextTokens: 24000, CacheReadTokens: 22000,
				CacheHitRate: 0.916, PassiveHit: 1, IdleSec: 1500,
				OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(now.Add(-60 * time.Second)),
			},
		},
	}

	res, err := st.ImportSyncDelta(delta)
	tbMust(t, err)
	tbFailIf(t, res.TurnTelemetrySynced != len(delta.TurnTelemetry), "expected %d turn telemetry rows synced, got %d", len(delta.TurnTelemetry), res.TurnTelemetrySynced)
	tbFailIf(t, res.CacheWindowProfilesUpdated != 6, "expected 6 cache window profiles updated, got %d", res.CacheWindowProfilesUpdated)

	// Verify agy profile recovered to match primary node's lower bound & TTL.
	healed, ok, err := st.GetCacheWindowProfile(agyTarget.Key())
	tbFailIf(t, err != nil || !ok, "healed profile missing: ok=%v err=%v", ok, err)
	tbFailIf(t, healed.LowerBoundSec < 3362, "expected healed LowerBoundSec >= 3362, got %+v", healed)
	tbFailIf(t, healed.EstimatedTTLSec < 3600, "expected healed EstimatedTTLSec >= 3600, got %+v", healed)

	// Verify DecideRotation at idle=2771s no longer triggers a premature rotation.
	dec := cachewindow.DecideRotation(cachewindow.RotationInput{
		Target: agyTarget,
		Profile: cachewindow.Profile{
			Key:             healed.ProfileKey,
			Harness:         healed.Harness,
			Provider:        healed.Provider,
			Model:           healed.Model,
			Status:          healed.Status,
			LowerBoundSec:   healed.LowerBoundSec,
			UpperBoundSec:   healed.UpperBoundSec,
			EstimatedTTLSec: healed.EstimatedTTLSec,
			Confidence:      healed.Confidence,
			SampleCount:     healed.SampleCount,
		},
		IdleSec:              2771,
		CurrentContextTokens: 60000,
		EstSeedTokens:        5000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	})
	tbFailIf(t, dec.ShouldRotate, "expected idle=2771s not to rotate after cross-node hydration, got %+v", dec)

	// Verify FirstStepContextTokens preference and fallback to ContextTokens.
	obsList, err := st.ListCacheWindowObservations(agyTarget.Key(), 20)
	tbMust(t, err)
	byKey := make(map[string]CacheWindowObservation, len(obsList))
	for _, o := range obsList {
		byKey[o.SourceKey] = o
	}
	if got := byKey["turn:ses_pred_1:2"].ContextTokens; got != 61000 {
		t.Fatalf("expected FirstStepContextTokens=61000 preferred over ContextTokens=70000, got %d", got)
	}
	if got := byKey["turn:ses_pred_2:2"].ContextTokens; got != 64000 {
		t.Fatalf("expected ContextTokens fallback=64000 when FirstStepContextTokens=0, got %d", got)
	}

	// Verify all other cache-telemetry harnesses materialized normalized profiles.
	for _, tc := range []struct {
		target    cachewindow.Target
		wantLower int
	}{
		{cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""), 240},
		{cachewindow.NormalizeTarget("opencode", "openai", "gpt-5.4", ""), 1200},
		{cachewindow.NormalizeTarget("codex", "openai", "gpt-5.4", ""), 2400},
		{cachewindow.NormalizeTarget("pi", "google", "gemini-4-neon-medium", ""), 1800},
		{cachewindow.NormalizeTarget("dsh", "deepseek", "deepseek-chat", ""), 1500},
	} {
		p, found, pErr := st.GetCacheWindowProfile(tc.target.Key())
		tbFailIf(t, pErr != nil || !found, "missing hydrated profile %s: found=%v err=%v", tc.target.Key(), found, pErr)
		tbFailIf(t, p.LowerBoundSec < tc.wantLower, "profile %s LowerBoundSec=%d, want >= %d", tc.target.Key(), p.LowerBoundSec, tc.wantLower)
	}
}

func TestImportSyncDeltaCacheWindowObservationIdempotencyAndProbedPreservation(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "idem.db"))
	tbMust(t, err)
	defer st.Close()

	now := time.Now().UTC()
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	probedAt := now.Add(-2 * time.Hour).UTC().Format(time.RFC3339)

	// Seed an existing probed profile so we verify ImportSyncDelta preserves StatusProbed/LastProbedAt.
	tbMust(t, st.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model,
		Status: cachewindow.StatusProbed, LowerBoundSec: 280, UpperBoundSec: 320, EstimatedTTLSec: 300,
		Confidence: 0.9, SampleCount: 1, LastProbedAt: probedAt, UpdatedAt: probedAt,
	}))

	// Local node records observation for (ses_dup, 2) with SourceKey.
	skDup := FormatTurnCacheObsSourceKey("ses_dup", 2)
	o1, err := st.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: target.Key(), BotID: "coder", SessionID: "ses_dup",
		Harness: target.Harness, Provider: target.Provider, Model: target.Model,
		Source: cachewindow.SourcePassive, SourceKey: skDup,
		IdleSec: 200, Hit: true, ContextTokens: 30000, CacheReadTokens: 28000,
		CreatedAt: formatFixedUTC(now.Add(-10 * time.Minute)),
	})
	tbMust(t, err)
	tbFailIf(t, o1.ID == 0, "expected first insert to assign row ID")

	// Duplicate AppendCacheWindowObservation with same SourceKey must be ignored and not inflate count.
	oDup, err := st.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: target.Key(), BotID: "coder", SessionID: "ses_dup",
		Harness: target.Harness, Provider: target.Provider, Model: target.Model,
		Source: cachewindow.SourcePassive, SourceKey: skDup,
		IdleSec: 200, Hit: true, ContextTokens: 30000, CacheReadTokens: 28000,
		CreatedAt: formatFixedUTC(now.Add(-10 * time.Minute)),
	})
	tbMust(t, err)
	tbFailIf(t, oDup.ID != 0, "expected duplicate source_key insert to be ignored (ID=0), got %d", oDup.ID)
	st.cacheWindowObsMu.Lock()
	cachedCount := st.cacheWindowObsCounts[target.Key()]
	st.cacheWindowObsMu.Unlock()
	tbFailIf(t, cachedCount != 1, "expected cacheWindowObsCounts == 1 after ignored duplicate, got %d", cachedCount)

	// ImportSyncDelta delivers the already-locally-recorded turn (ses_dup, 2) plus a new remote turn (ses_rem, 2).
	delta := SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{
			{
				SessionID: "ses_dup", Turn: 2, BotID: "coder",
				Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
				FirstStepContextTokens: 30000, CacheReadTokens: 28000, CacheHitRate: 0.93,
				PassiveHit: 1, IdleSec: 200, OriginHost: "host-remote",
				CreatedAt: formatFixedUTC(now.Add(-10 * time.Minute)),
			},
			{
				SessionID: "ses_rem", Turn: 2, BotID: "coder",
				Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
				FirstStepContextTokens: 32000, CacheReadTokens: 30000, CacheHitRate: 0.94,
				PassiveHit: 1, IdleSec: 260, OriginHost: "host-remote",
				CreatedAt: formatFixedUTC(now.Add(-5 * time.Minute)),
			},
		},
	}
	res1, err := st.ImportSyncDelta(delta)
	tbMust(t, err)
	tbFailIf(t, res1.TurnTelemetrySynced != 2, "expected 2 turn telemetry rows synced, got %d", res1.TurnTelemetrySynced)
	tbFailIf(t, res1.CacheWindowProfilesUpdated != 1, "expected 1 cache window profile updated, got %d", res1.CacheWindowProfilesUpdated)

	obs, err := st.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbFailIf(t, len(obs) != 2, "expected exactly 2 deduplicated observations, got %d: %+v", len(obs), obs)

	prof, ok, err := st.GetCacheWindowProfile(target.Key())
	tbFailIf(t, err != nil || !ok, "profile missing: ok=%v err=%v", ok, err)
	tbFailIf(t, prof.Status != cachewindow.StatusProbed, "expected StatusProbed preserved, got %+v", prof)
	tbFailIf(t, prof.LastProbedAt != probedAt, "expected LastProbedAt=%q preserved, got %q", probedAt, prof.LastProbedAt)
	tbFailIf(t, prof.SampleCount != 2 || prof.LowerBoundSec < 260, "expected sampleCount=2 and lowerBound>=260, got %+v", prof)

	// Replaying the exact same SyncDelta is a complete no-op.
	res2, err := st.ImportSyncDelta(delta)
	tbMust(t, err)
	tbFailIf(t, res2.TurnTelemetrySynced != 0 || res2.CacheWindowProfilesUpdated != 0,
		"expected replay to be no-op, got %+v", res2)
	obs2, err := st.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbFailIf(t, len(obs2) != 2, "expected 2 observations after replay, got %d", len(obs2))

	// Even if a new ImportSyncDelta carries only a turn whose source_key already exists
	// (e.g. turn_telemetry updated duration_ms), it must not duplicate observation or count profile update.
	deltaUpdateSameTurn := SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{
			{
				SessionID: "ses_dup", Turn: 2, BotID: "coder",
				Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
				FirstStepContextTokens: 30000, CacheReadTokens: 28000, CacheHitRate: 0.93,
				PassiveHit: 1, IdleSec: 200, DurationMs: 9999, OriginHost: "host-remote",
				CreatedAt: formatFixedUTC(now.Add(-10 * time.Minute)),
			},
		},
	}
	res3, err := st.ImportSyncDelta(deltaUpdateSameTurn)
	tbMust(t, err)
	tbFailIf(t, res3.TurnTelemetrySynced != 1, "expected turn_telemetry duration update synced, got %d", res3.TurnTelemetrySynced)
	tbFailIf(t, res3.CacheWindowProfilesUpdated != 0, "expected 0 cache profile updates for already-existing source_key, got %d", res3.CacheWindowProfilesUpdated)
	obs3, err := st.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbFailIf(t, len(obs3) != 2, "expected still 2 observations, got %d", len(obs3))
}

func TestBackfillCacheObsFromTurnTelemetryMigrationAndDeleteSafety(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "migrate_cache_obs.db")
	stInit, err := NewStore(dbPath)
	tbMust(t, err)

	now := time.Now().UTC()
	target := cachewindow.NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	tLocal := now.Add(-30 * time.Minute)
	tRemote1 := now.Add(-20 * time.Minute)
	tRemote2 := now.Add(-10 * time.Minute)

	// 1. Seed a legacy local observation WITHOUT source_key, timestamped 3 seconds after turn_telemetry
	//    (within the 10-second matching window).
	_, err = stInit.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: target.Key(), BotID: "forge", SessionID: "ses_local",
		Harness: target.Harness, Provider: target.Provider, Model: target.Model,
		Source: cachewindow.SourcePassive, SourceKey: "",
		IdleSec: 180, Hit: true, ContextTokens: 50000, CacheReadTokens: 48000,
		CreatedAt: tLocal.Add(3 * time.Second).Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	// 2. Seed turn_telemetry rows:
	//    - matching local turn (ses_local, 2) -> must tag existing observation in-place, NOT duplicate
	//    - remote turns (ses_rem_1, 2) and (ses_rem_2, 3) -> must be inserted with source_key
	//    - non-passive turn (passive_hit=-1) -> must be ignored
	//    - negative-turn legacy orphan (turn=-7) -> must be ignored
	for _, row := range []TurnTelemetryRow{
		{
			SessionID: "ses_local", Turn: 2, BotID: "forge",
			Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			FirstStepContextTokens: 50000, CacheReadTokens: 48000, CacheHitRate: 0.96,
			PassiveHit: 1, IdleSec: 180, OriginHost: "host-local", CreatedAt: formatFixedUTC(tLocal),
		},
		{
			SessionID: "ses_rem_1", Turn: 2, BotID: "forge",
			Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			FirstStepContextTokens: 62000, CacheReadTokens: 59000, CacheHitRate: 0.95,
			PassiveHit: 1, IdleSec: 3362, OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(tRemote1),
		},
		{
			SessionID: "ses_rem_2", Turn: 3, BotID: "forge",
			Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			FirstStepContextTokens: 64000, CacheReadTokens: 61000, CacheHitRate: 0.95,
			PassiveHit: 1, IdleSec: 2800, OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(tRemote2),
		},
		{
			SessionID: "ses_cold", Turn: 1, BotID: "forge",
			Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			FirstStepContextTokens: 20000, CacheWriteTokens: 20000, CacheHitRate: 0.0,
			PassiveHit: -1, IdleSec: -1, OriginHost: "predator-a0c1", CreatedAt: formatFixedUTC(tRemote2),
		},
		{
			SessionID: "ses_orphan", Turn: -7, BotID: "forge",
			Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			ContextTokens: 30000, CacheHitRate: -1, PassiveHit: 1, IdleSec: 4000,
			OriginHost: "host-local", CreatedAt: formatFixedUTC(tRemote2),
		},
	} {
		tbMust(t, stInit.UpsertTurnTelemetry(row))
	}

	// Simulate pre-upgrade DB: clear migration marker and schema fingerprint.
	_, err = stInit.DB().Exec(`DELETE FROM meta WHERE key IN (?, ?)`, metaKeyMigrationBackfillCacheObsFromTelemetry, metaKeySchemaFingerprint)
	tbMust(t, err)
	tbMust(t, stInit.Close())

	// 3. Reopen DB: one-time migration runs automatically.
	stUpgraded, err := NewStore(dbPath)
	tbMust(t, err)
	tbFailIf(t, stUpgraded.GetMeta(metaKeyMigrationBackfillCacheObsFromTelemetry) != "1",
		"expected migration marker = '1', got %q", stUpgraded.GetMeta(metaKeyMigrationBackfillCacheObsFromTelemetry))

	obs, err := stUpgraded.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbFailIf(t, len(obs) != 3, "expected exactly 3 observations (1 tagged local + 2 remote), got %d: %+v", len(obs), obs)

	seenKeys := make(map[string]bool, len(obs))
	for _, o := range obs {
		seenKeys[o.SourceKey] = true
	}
	for _, wantKey := range []string{"turn:ses_local:2", "turn:ses_rem_1:2", "turn:ses_rem_2:3"} {
		tbFailIf(t, !seenKeys[wantKey], "expected source_key %q after backfill, got %+v", wantKey, seenKeys)
	}

	prof, ok, err := stUpgraded.GetCacheWindowProfile(target.Key())
	tbFailIf(t, err != nil || !ok, "expected hydrated profile after migration, ok=%v err=%v", ok, err)
	tbFailIf(t, prof.LowerBoundSec < 3362 || prof.EstimatedTTLSec < 3600,
		"expected migrated profile lowerBound>=3362 and estimatedTTL>=3600, got %+v", prof)

	// 4. Delete the profile and reopen DB: one-time migration must NOT resurrect deleted profile/observations.
	tbMust(t, stUpgraded.DeleteCacheWindowProfile(target.Key()))
	tbMust(t, stUpgraded.Close())

	stReopened, err := NewStore(dbPath)
	tbMust(t, err)
	defer stReopened.Close()

	if _, found, err := stReopened.GetCacheWindowProfile(target.Key()); err != nil || found {
		t.Fatalf("deleted profile resurrected after restart: found=%v err=%v", found, err)
	}
	obsAfterDelete, err := stReopened.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbFailIf(t, len(obsAfterDelete) != 0, "deleted observations resurrected after restart: len=%d", len(obsAfterDelete))
}

func TestImportSyncDeltaNoPassiveTelemetryZeroCacheProfileUpdates(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "nopassive.db"))
	tbMust(t, err)
	defer st.Close()

	now := time.Now().UTC()
	res, err := st.ImportSyncDelta(SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{
			{
				SessionID: "ses_cold_1", Turn: 1, BotID: "forge",
				Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
				FirstStepContextTokens: 20000, CacheHitRate: 0.0,
				PassiveHit: -1, IdleSec: -1, OriginHost: "predator-a0c1",
				CreatedAt: formatFixedUTC(now.Add(-2 * time.Minute)),
			},
			{
				SessionID: "ses_empty_harness", Turn: 2, BotID: "forge",
				Harness: "", Provider: "", Model: "",
				ContextTokens: 25000, CacheHitRate: 0.9,
				PassiveHit: 1, IdleSec: 120, OriginHost: "predator-a0c1",
				CreatedAt: formatFixedUTC(now.Add(-1 * time.Minute)),
			},
		},
	})
	tbMust(t, err)
	tbFailIf(t, res.TurnTelemetrySynced != 2, "expected 2 turn telemetry rows synced, got %d", res.TurnTelemetrySynced)
	tbFailIf(t, res.CacheWindowProfilesUpdated != 0, "expected 0 cache window profiles updated, got %d", res.CacheWindowProfilesUpdated)

	profiles, err := st.ListCacheWindowProfiles()
	tbMust(t, err)
	tbFailIf(t, len(profiles) != 0, "expected 0 cache window profiles, got %+v", profiles)
}
