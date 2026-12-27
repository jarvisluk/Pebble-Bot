package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTurnTelemetryLegacyDBMigrationAndIdempotentBackfill(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// 1. Build a legacy DB by initializing via NewStore, then dropping turn_telemetry
	//    and the backfill meta marker so opening it simulates an upgrade from an old schema.
	stInit, err := NewStore(dbPath)
	tbMust(t, err)
	now := time.Now().UTC()
	recentT1 := formatFixedUTC(now.Add(-2 * time.Hour))
	recentT2 := formatFixedUTC(now.Add(-1 * time.Hour))
	oldTS := formatFixedUTC(now.AddDate(0, 0, -45)) // older than 30-day backfill window

	sRecent, err := stInit.EnsureActiveSession("legacy-bot", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	// Turn 1 user prompt (CJK) + assistant turn 1 + duplicate agent_reply for turn 1.
	tbMust(t, tbDrop1(stInit.AppendMessage(ChatMessage{
		BotID: "legacy-bot", SessionID: sRecent.ID, Turn: 1, Role: "user", From: "user",
		Text: strings.Repeat("你好", 50), CreatedAt: recentT1,
	})))
	r0, r90 := 0.0, 0.90
	tbMust(t, tbDrop1(stInit.AppendMessage(ChatMessage{
		BotID: "legacy-bot", SessionID: sRecent.ID, Turn: 1, Role: "assistant", From: "bot:legacy-bot",
		Text: "t1 reply", InputTokens: 2000, CacheWriteTokens: 18000, ContextTokens: 20000, FirstStepContextTokens: 20000,
		CacheHitRate: &r0, ColdReason: ColdReasonNewSession, OriginHost: "host-old", CreatedAt: recentT1,
	})))
	tbMust(t, tbDrop1(stInit.AppendMessage(ChatMessage{
		BotID: "legacy-bot", SessionID: sRecent.ID, Turn: 1, Role: "agent_reply", From: "bot:legacy-bot",
		Text: "t1 dup without telemetry", CreatedAt: recentT1,
	})))
	// Turn 2 warm hit + matching passive observation.
	tbMust(t, tbDrop1(stInit.AppendMessage(ChatMessage{
		BotID: "legacy-bot", SessionID: sRecent.ID, Turn: 2, Role: "assistant", From: "bot:legacy-bot",
		Text: "t2 warm", InputTokens: 1000, CacheReadTokens: 19000, ContextTokens: 20000, FirstStepContextTokens: 20000,
		CacheHitRate: &r90, OriginHost: "host-old", CreatedAt: recentT2,
	})))
	tbMust(t, tbDrop1(stInit.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: "claude::anthropic::claude-sonnet-4-6", BotID: "legacy-bot", SessionID: sRecent.ID,
		Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		Source: "passive", IdleSec: 120, Hit: true, ContextTokens: 20000, RotateDecision: "skip:cache_likely_warm",
		CreatedAt: recentT2,
	})))
	// 45-day-old turn should NOT be included in 30-day backfill.
	tbMust(t, tbDrop1(stInit.AppendMessage(ChatMessage{
		BotID: "legacy-bot", SessionID: sRecent.ID, Turn: 99, Role: "assistant", From: "bot:legacy-bot",
		Text: "very old turn", InputTokens: 1000, ContextTokens: 20000, CacheHitRate: &r90, CreatedAt: oldTS,
	})))

	// Drop turn_telemetry and clear migration marker to simulate pre-upgrade DB.
	_, err = stInit.DB().Exec(`DROP TABLE IF EXISTS turn_telemetry`)
	tbMust(t, err)
	_, err = stInit.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationBackfillTurnTelemetry)
	tbMust(t, err)
	tbMust(t, stInit.Close())

	// 2. Reopen DB: auto-creates turn_telemetry + indexes and runs 30-day backfill once.
	stUpgraded, err := NewStore(dbPath)
	tbMust(t, err)
	defer stUpgraded.Close()

	if got := stUpgraded.GetMeta(metaKeyMigrationBackfillTurnTelemetry); got != "1" {
		t.Fatalf("expected backfill meta marker = '1', got %q", got)
	}

	// Verify all 3 indexes exist.
	for _, idxName := range []string{"idx_turn_telemetry_created", "idx_turn_telemetry_bot_created", "idx_turn_telemetry_cold_base"} {
		var found string
		err := stUpgraded.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idxName).Scan(&found)
		if err != nil || found != idxName {
			t.Fatalf("expected index %q after migration, err=%v", idxName, err)
		}
	}

	// Verify only recent turns (1 and 2) were backfilled; 45-day-old turn 99 skipped.
	var totalRows int
	tbMust(t, stUpgraded.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry`).Scan(&totalRows))
	if totalRows != 2 {
		t.Fatalf("expected 2 backfilled turn_telemetry rows, got %d", totalRows)
	}

	var t1VarEst, t2Passive, t2Idle int
	var t2RotDec string
	tbMust(t, stUpgraded.DB().QueryRow(`SELECT prompt_var_est_tokens FROM turn_telemetry WHERE session_id = ? AND turn = 1`, sRecent.ID).Scan(&t1VarEst))
	if t1VarEst != 80 { // 100 CJK runes * 0.8 = 80
		t.Fatalf("expected turn 1 prompt_var_est_tokens = 80, got %d", t1VarEst)
	}
	tbMust(t, stUpgraded.DB().QueryRow(`SELECT passive_hit, idle_sec, rotate_decision FROM turn_telemetry WHERE session_id = ? AND turn = 2`, sRecent.ID).Scan(&t2Passive, &t2Idle, &t2RotDec))
	if t2Passive != 1 || t2Idle != 120 || t2RotDec != "skip:cache_likely_warm" {
		t.Fatalf("unexpected backfilled turn 2 passive fields: hit=%d idle=%d dec=%q", t2Passive, t2Idle, t2RotDec)
	}

	// 3. Overwrite turn 2 with a newer authoritative row, clear meta marker, and re-run
	//    backfillTurnTelemetryFromLegacy: INSERT OR IGNORE must NOT overwrite newer row.
	tbMust(t, stUpgraded.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sRecent.ID, Turn: 2, BotID: "legacy-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		InputTokens: 9999, ContextTokens: 25000, CacheHitRate: 0.99, PassiveHit: 1, IdleSec: 77, RotateDecision: "none",
		OriginHost: "host-new", CreatedAt: recentT2,
	}))
	_, err = stUpgraded.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationBackfillTurnTelemetry)
	tbMust(t, err)
	tbMust(t, backfillTurnTelemetryFromLegacy(stUpgraded.DB()))

	var gotIn, gotIdle int
	var gotHost string
	tbMust(t, stUpgraded.DB().QueryRow(`SELECT input_tokens, idle_sec, origin_host FROM turn_telemetry WHERE session_id = ? AND turn = 2`, sRecent.ID).Scan(&gotIn, &gotIdle, &gotHost))
	if gotIn != 9999 || gotIdle != 77 || gotHost != "host-new" {
		t.Fatalf("backfill overwrote newer turn_telemetry row: input=%d idle=%d host=%q", gotIn, gotIdle, gotHost)
	}
}

func TestTurnTelemetryMixedVersionSyncAndOriginAntiEcho(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	// 1. New -> Old JSON compatibility (omitempty when empty; old receiver ignores extra fields).
	emptyRaw, err := json.Marshal(SyncDelta{NextMsgCursor: 1})
	tbMust(t, err)
	if strings.Contains(string(emptyRaw), "turnTelemetry") || strings.Contains(string(emptyRaw), "nextTelemetryCursor") {
		t.Fatalf("expected empty telemetry fields omitted via omitempty, got %s", string(emptyRaw))
	}
	fullDelta := SyncDelta{
		NextMsgCursor: 5,
		TurnTelemetry: []TurnTelemetryRow{{
			SessionID: "ses_1", Turn: 2, BotID: "b1", Harness: "claude", Model: "claude-sonnet-4-6",
			CacheHitRate: 0.85, PassiveHit: 1, IdleSec: 60, OriginHost: "host-a", CreatedAt: formatFixedUTC(now),
		}},
		NextTelemetryCursor: FormatTurnTelemetryCursor(formatFixedUTC(now), "ses_1", 2),
	}
	fullRaw, err := json.Marshal(fullDelta)
	tbMust(t, err)
	var oldPeerDelta struct {
		Messages      []SyncMessageRow `json:"messages,omitempty"`
		NextMsgCursor int64            `json:"nextMsgCursor"`
	}
	tbMust(t, json.Unmarshal(fullRaw, &oldPeerDelta))
	if oldPeerDelta.NextMsgCursor != 5 {
		t.Fatalf("old peer failed to decode SyncDelta with turnTelemetry: %+v", oldPeerDelta)
	}

	// 2. Old -> New: legacy peer sends Sessions + Messages only -> projected via INSERT OR IGNORE,
	//    then upgraded by authoritative TurnTelemetry, and never degraded by replay of old message.
	dst, err := NewStore(filepath.Join(t.TempDir(), "dst.db"))
	tbMust(t, err)
	defer dst.Close()

	ts1 := formatFixedUTC(now.Add(-5 * time.Minute))
	legacyDelta := SyncDelta{
		Sessions: []SyncSessionRow{{
			ID: "ses_mix_1", BotID: "mix-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
			Status: "active", CreatedAt: ts1, LastActiveAt: ts1,
		}},
		Messages: []SyncMessageRow{{
			RowID: 1, MsgUID: "msg_mix_t2", SessionID: "ses_mix_1", BotID: "mix-bot", Turn: 2,
			Role: "assistant", Sender: "bot:mix-bot", Text: "from old node",
			InputTokens: 2000, OutputTokens: 300, CacheReadTokens: 18000, ContextTokens: 20000,
			CacheHitRate: 0.90, OriginHost: "host-old", CreatedAt: ts1,
		}},
	}
	imp1, err := dst.ImportSyncDelta(legacyDelta)
	tbMust(t, err)
	tbFailIf(t, imp1.Messages.Affected != 1, "expected 1 imported message, got %+v", imp1)

	statsProjected := tbVal(dst.GetContextStats("mix-bot", 7, 10))(t)
	tbFailIf(t, statsProjected.CacheEvalCount != 1 || len(statsProjected.HarnessEvaluations) != 1 || statsProjected.HarnessEvaluations[0].AvgCacheHitRate != 0.90,
		"expected projected legacy message to feed GetContextStats, got %+v", statsProjected)

	// Upgrade with authoritative TurnTelemetry carrying passive_hit=1, idle_sec=95, rotate_decision.
	authDelta := SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{{
			SessionID: "ses_mix_1", Turn: 2, BotID: "mix-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
			InputTokens: 2000, OutputTokens: 300, CacheReadTokens: 18000, ContextTokens: 20000,
			CacheHitRate: 0.90, PassiveHit: 1, IdleSec: 95, EffectiveTTLSec: 300, RotateDecision: "skip:cache_likely_warm",
			OriginHost: "host-new", CreatedAt: ts1,
		}},
	}
	imp2, err := dst.ImportSyncDelta(authDelta)
	tbMust(t, err)
	tbFailIf(t, imp2.TurnTelemetrySynced != 1, "expected authoritative telemetry to upgrade projected row, got %+v", imp2)

	// Replay legacy message with slightly different msg_uid on same (session_id, turn) -> must NOT overwrite authoritative row.
	legacyReplay := SyncDelta{
		Messages: []SyncMessageRow{{
			RowID: 2, MsgUID: "msg_mix_t2_dup", SessionID: "ses_mix_1", BotID: "mix-bot", Turn: 2,
			Role: "agent_reply", Sender: "bot:mix-bot", Text: "dup",
			ContextTokens: 1000, CacheHitRate: 0.10, OriginHost: "host-old", CreatedAt: ts1,
		}},
	}
	_, err = dst.ImportSyncDelta(legacyReplay)
	tbMust(t, err)

	var passiveHit, idleSec int
	var hitRate float64
	tbMust(t, dst.DB().QueryRow(`SELECT passive_hit, idle_sec, cache_hit_rate FROM turn_telemetry WHERE session_id = 'ses_mix_1' AND turn = 2`).Scan(&passiveHit, &idleSec, &hitRate))
	if passiveHit != 1 || idleSec != 95 || hitRate != 0.90 {
		t.Fatalf("legacy message replay degraded authoritative turn_telemetry: passive=%d idle=%d rate=%v", passiveHit, idleSec, hitRate)
	}

	// Idempotent replay of exact same authDelta reports 0 changes.
	imp3, err := dst.ImportSyncDelta(authDelta)
	tbMust(t, err)
	tbFailIf(t, imp3.TurnTelemetrySynced != 0, "expected idempotent TurnTelemetry import=0, got %+v", imp3)

	// 3. New -> New: composite cursor (created_at|session_id|turn) pagination + origin_host anti-echo.
	src, err := NewStore(filepath.Join(t.TempDir(), "src.db"))
	tbMust(t, err)
	defer src.Close()

	sameTS := formatFixedUTC(now.Add(-10 * time.Minute))
	laterTS := formatFixedUTC(now.Add(-9 * time.Minute))
	seed := []TurnTelemetryRow{
		{SessionID: "ses_a", Turn: 1, BotID: "b", Harness: "claude", CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, OriginHost: "host-b", CreatedAt: sameTS},
		{SessionID: "ses_a", Turn: 2, BotID: "b", Harness: "claude", CacheHitRate: 0.8, PassiveHit: 1, IdleSec: 30, OriginHost: "host-a", CreatedAt: sameTS}, // excluded for host-a
		{SessionID: "ses_b", Turn: 1, BotID: "b", Harness: "claude", CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, OriginHost: "host-b", CreatedAt: sameTS},
		{SessionID: "ses_b", Turn: 2, BotID: "b", Harness: "claude", CacheHitRate: 0.9, PassiveHit: 1, IdleSec: 45, OriginHost: "host-b", CreatedAt: laterTS},
		{SessionID: "ses_c", Turn: 1, BotID: "b", Harness: "claude", CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, OriginHost: "host-a", CreatedAt: formatFixedUTC(now.Add(-8 * time.Minute))}, // trailing host-a row
	}
	for _, r := range seed {
		tbMust(t, src.UpsertTurnTelemetry(r))
	}

	// Page 1 (limit=2, exclude host-a): should return (ses_a, 1) and (ses_b, 1), skipping (ses_a, 2) from host-a.
	p1, cur1, err := src.ExportTurnTelemetrySinceExcludingOrigin("", 2, "host-a")
	tbMust(t, err)
	if len(p1) != 2 || p1[0].SessionID != "ses_a" || p1[0].Turn != 1 || p1[1].SessionID != "ses_b" || p1[1].Turn != 1 {
		t.Fatalf("unexpected page 1: %+v", p1)
	}
	// Page 2 (limit=2, exclude host-a): should return (ses_b, 2), skip trailing (ses_c, 1) from host-a, AND advance cursor past ses_c!
	p2, cur2, err := src.ExportTurnTelemetrySinceExcludingOrigin(cur1, 2, "host-a")
	tbMust(t, err)
	if len(p2) != 1 || p2[0].SessionID != "ses_b" || p2[0].Turn != 2 {
		t.Fatalf("unexpected page 2: %+v", p2)
	}
	if CompareTurnTelemetryCursor(cur2, FormatTurnTelemetryCursor(formatFixedUTC(now.Add(-8*time.Minute)), "ses_c", 1)) != 0 {
		t.Fatalf("expected cursor to advance past trailing excluded host-a row, got %q", cur2)
	}
	// Page 3: steady-state empty.
	p3, cur3, err := src.ExportTurnTelemetrySinceExcludingOrigin(cur2, 2, "host-a")
	tbMust(t, err)
	if len(p3) != 0 || cur3 != cur2 {
		t.Fatalf("expected empty page 3 with unchanged cursor, got len=%d cur=%q", len(p3), cur3)
	}
}

func TestTurnTelemetryConsistencyMultiMessageModelSwitchAndOver1000Turns(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "consistency.db"))
	tbMust(t, err)
	defer st.Close()

	base := time.Now().UTC().Add(-24 * time.Hour)

	// 1. Multi-message same turn + mid-session model switch inside ONE session.
	sess, err := st.EnsureActiveSession("switch-bot", "claude", "claude-sonnet-5.5")
	tbMust(t, err)
	// Turn 1 ran on claude-haiku-5.5 (even though sessions.model is now claude-sonnet-5.5!).
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID: "switch-bot", SessionID: sess.ID,
		AppendMessages: []ChatMessage{
			{BotID: "switch-bot", SessionID: sess.ID, Turn: 1, Role: "internal", From: "bot:switch-bot", Text: "trace"},
			{BotID: "switch-bot", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "bot:switch-bot", Text: "reply"},
		},
		TurnTelemetry: &TurnTelemetryRow{
			SessionID: sess.ID, Turn: 1, BotID: "switch-bot", Harness: "claude", Provider: "anthropic", Model: "claude-haiku-5.5",
			InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000, FirstStepContextTokens: 70_000,
			CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: formatFixedUTC(base),
		},
	})
	tbMust(t, err)

	// Turn 2 switched to claude-sonnet-5.5 in the SAME session with 3 messages (internal + assistant + routine).
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID: "switch-bot", SessionID: sess.ID,
		AppendMessages: []ChatMessage{
			{BotID: "switch-bot", SessionID: sess.ID, Turn: 2, Role: "internal", From: "bot:switch-bot", Text: "trace 2"},
			{BotID: "switch-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:switch-bot", Text: "reply 2"},
			{BotID: "switch-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "routine:daily", Text: "noise"},
		},
		TurnTelemetry: &TurnTelemetryRow{
			SessionID: sess.ID, Turn: 2, BotID: "switch-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
			InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000, FirstStepContextTokens: 50_000,
			CacheHitRate: 0.0, PassiveHit: -1, IdleSec: 30, ColdReason: ColdReasonModelSwitched, CreatedAt: formatFixedUTC(base.Add(30 * time.Second)),
		},
	})
	tbMust(t, err)

	swStats := tbVal(st.GetContextStats("switch-bot", 7, 10))(t)
	wantT1 := ComputeTurnCostBreakdown("claude-haiku-5.5", TurnCostInput{InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000})
	wantT2 := ComputeTurnCostBreakdown("claude-sonnet-5.5", TurnCostInput{InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000})
	wantTotal := roundUSD(wantT1.TotalUSD + wantT2.TotalUSD)
	if math.Abs(swStats.TotalUSD-wantTotal) > 1e-6 {
		t.Fatalf("mid-session model switch cost = %.6f, want %.6f (haiku %.6f + sonnet %.6f)", swStats.TotalUSD, wantTotal, wantT1.TotalUSD, wantT2.TotalUSD)
	}
	if swStats.CacheMissAttribution == nil || swStats.CacheMissAttribution.ModelSwitch != 1 {
		t.Fatalf("expected 1 model_switch miss attribution, got %+v", swStats.CacheMissAttribution)
	}
	if len(swStats.HarnessEvaluations) != 1 || swStats.HarnessEvaluations[0].FirstTurnCount != 1 {
		t.Fatalf("expected exactly 1 deduplicated first turn despite multi-message turn, got %+v", swStats.HarnessEvaluations)
	}

	// 2. >1000 turns (1200 warm turns: 900 hits + 300 misses = exact 0.75) without 1000-row truncation drift.
	tx, err := st.DB().Begin()
	tbMust(t, err)
	stmt, err := tx.Prepare(upsertTurnTelemetrySQL)
	tbMust(t, err)
	const totalWarm = 1200
	for i := 0; i < totalWarm; i++ {
		hit := i%4 != 0 // 900 hits, 300 misses -> 0.75 exact
		rate := 0.0
		pHit := 0
		if hit {
			rate = 1.0
			pHit = 1
		}
		row, _ := normalizeTurnTelemetryRow(TurnTelemetryRow{
			SessionID: "ses_bulk", Turn: i + 2, BotID: "bulk-bot", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			ContextTokens: 30000, FirstStepContextTokens: 30000, CacheHitRate: rate, PassiveHit: pHit, IdleSec: 60,
			CreatedAt: formatFixedUTC(base.Add(time.Duration(i+1) * time.Second)),
		})
		_, err := stmt.Exec(turnTelemetryExecArgs(row)...)
		tbMust(t, err)
	}
	tbMust(t, stmt.Close())
	tbMust(t, tx.Commit())

	bulkStats := tbVal(st.GetContextStats("bulk-bot", 7, 10))(t)
	if bulkStats.CacheEvalCount != totalWarm || bulkStats.CacheHitCount != 900 || bulkStats.TotalCacheHitRate != 0.75 {
		t.Fatalf("expected exact 1200 evals / 900 hits / 0.75 rate without 1000-row truncation, got %+v", bulkStats)
	}
	if len(bulkStats.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness eval for bulk-bot, got %+v", bulkStats.HarnessEvaluations)
	}
	ev := bulkStats.HarnessEvaluations[0]
	if ev.WarmTurnCount != totalWarm || ev.PassiveEvalCount != totalWarm || ev.AvgCacheHitRate != 0.75 || ev.PassiveHitRate != 0.75 {
		t.Fatalf("expected consistent 1200 warm/passive evals @ 0.75, got %+v", ev)
	}
}

func TestEmpiricalColdStartBaseTokensUsesIndexAndZeroMessagesQueries(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "cold_idx.db"))
	tbMust(t, err)
	defer st.Close()

	base := time.Now().UTC().Add(-1 * time.Hour)
	for i, spec := range []struct {
		firstStep int
		varEst    int
		noisy     bool
	}{
		{firstStep: 20500, varEst: 500, noisy: false},  // base 20000
		{firstStep: 18500, varEst: 500, noisy: false},  // base 18000
		{firstStep: 19500, varEst: 500, noisy: false},  // base 19000 -> median of 3 clean = 19000
		{firstStep: 65000, varEst: 3000, noisy: true},  // noisy spike ignored
	} {
		tbMust(t, st.UpsertTurnTelemetry(TurnTelemetryRow{
			SessionID: fmt.Sprintf("ses_idx_%d", i), Turn: 1, BotID: "idx-bot", Harness: "agy",
			FirstStepContextTokens: spec.firstStep, ContextTokens: spec.firstStep,
			CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1,
			PromptVarEstTokens: spec.varEst, PromptNoisy: spec.noisy,
			CreatedAt: formatFixedUTC(base.Add(time.Duration(i) * time.Minute)),
		}))
	}

	// 1. Verify EXPLAIN QUERY PLAN uses partial index idx_turn_telemetry_cold_base.
	planCases := []struct {
		name  string
		where string
		args  []any
	}{
		{"bot_and_harness", "harness = ? AND bot_id = ?", []any{"agy", "idx-bot"}},
		{"harness_only", "harness = ?", []any{"agy"}},
	}
	for _, tc := range planCases {
		rows, err := st.reader().Query(`
			EXPLAIN QUERY PLAN
			SELECT first_step_context_tokens, prompt_var_est_tokens, prompt_noisy
			FROM turn_telemetry
			WHERE turn = 1
			  AND first_step_context_tokens > 0
			  AND cold_reason NOT IN ('auto_compact', 'auto_compacted', 'pebble_compact', 'manual_compact', 'provider_ttl_expired', 'implicit_cache_miss')
			  AND `+tc.where+`
			ORDER BY created_at DESC
			LIMIT 6
		`, tc.args...)
		tbMust(t, err)
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			tbMust(t, rows.Scan(&id, &parent, &notused, &detail))
			details = append(details, detail)
		}
		_ = rows.Close()
		joined := strings.Join(details, " | ")
		if !strings.Contains(joined, "idx_turn_telemetry_cold_base") {
			t.Fatalf("%s: expected idx_turn_telemetry_cold_base in query plan, got: %s", tc.name, joined)
		}
	}

	// 2. Prove zero queries against messages by dropping messages table completely.
	for _, ddl := range []string{
		`DROP TRIGGER IF EXISTS messages_norm_ts_ai`,
		`DROP TRIGGER IF EXISTS messages_ai`,
		`DROP TRIGGER IF EXISTS messages_ad`,
		`DROP TRIGGER IF EXISTS messages_au`,
		`DROP TABLE IF EXISTS messages_fts`,
		`DROP TABLE IF EXISTS messages`,
	} {
		if _, err := st.DB().Exec(ddl); err != nil {
			t.Fatalf("exec %s: %v", ddl, err)
		}
	}
	if got := st.EmpiricalColdStartBaseTokens("idx-bot", "agy"); got != 19000 {
		t.Fatalf("EmpiricalColdStartBaseTokens without messages table = %d, want 19000", got)
	}
	if got := st.EmpiricalColdStartBaseTokens("other-bot", "agy"); got != 19000 {
		t.Fatalf("EmpiricalColdStartBaseTokens harness fallback without messages table = %d, want 19000", got)
	}
}

func TestTurnTelemetryMaintenance90DayPruning(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "maint_tel.db"))
	tbMust(t, err)
	defer st.Close()

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	tbMust(t, st.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "ses_old", Turn: 1, BotID: "b1", Harness: "claude",
		CacheHitRate: -1, PassiveHit: -1, IdleSec: -1,
		CreatedAt: formatFixedUTC(now.Add(-95 * 24 * time.Hour)),
	}))
	tbMust(t, st.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "ses_recent", Turn: 1, BotID: "b1", Harness: "claude",
		CacheHitRate: -1, PassiveHit: -1, IdleSec: -1,
		CreatedAt: formatFixedUTC(now.Add(-10 * 24 * time.Hour)),
	}))

	rep, err := st.RunStorageMaintenance(context.Background(), StorageMaintenanceOptions{
		SkipWALCheckpoint: true,
		SkipOptimize:      true,
		Now:               now,
	})
	tbMust(t, err)
	if rep.TurnTelemetryPruned != 1 {
		t.Fatalf("expected TurnTelemetryPruned=1, got %d", rep.TurnTelemetryPruned)
	}
	var remaining int
	var keptSess string
	tbMust(t, st.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry`).Scan(&remaining))
	if err := st.DB().QueryRow(`SELECT session_id FROM turn_telemetry LIMIT 1`).Scan(&keptSess); err != nil && err != sql.ErrNoRows {
		t.Fatalf("query remaining: %v", err)
	}
	if remaining != 1 || keptSess != "ses_recent" {
		t.Fatalf("expected only ses_recent remaining, got count=%d sess=%q", remaining, keptSess)
	}
}

func TestTurnTelemetrySyncMidSessionModelSwitchAndLegacyUpgradeCorrection(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	ts1 := formatFixedUTC(now.Add(-10 * time.Minute))
	ts2 := formatFixedUTC(now.Add(-9 * time.Minute))

	// 1. New -> New same-batch SyncDelta with mid-session model switch:
	//    sessions.model is already sonnet (Turn 2), while Turn 1 ran on haiku with TTL=300.
	//    importTurnTelemetryTx must run before importMessagesDetailedTx so Turn 1 retains
	//    haiku/300 and TurnTelemetrySynced counts both rows accurately.
	dstNew, err := NewStore(filepath.Join(t.TempDir(), "dst_new_switch.db"))
	tbMust(t, err)
	defer dstNew.Close()

	sameBatch := SyncDelta{
		Sessions: []SyncSessionRow{{
			ID: "ses_sw_sync", BotID: "sw-sync-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
			LastCacheTTLSec: 3600, Status: "active", CreatedAt: ts1, LastActiveAt: ts2,
		}},
		Messages: []SyncMessageRow{
			{
				RowID: 1, MsgUID: "msg_sw_1", SessionID: "ses_sw_sync", BotID: "sw-sync-bot", Turn: 1,
				Role: "assistant", Sender: "bot:sw-sync-bot", Text: "t1",
				InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000, FirstStepContextTokens: 70_000,
				CacheHitRate: 0.0, ColdReason: ColdReasonNewSession, OriginHost: "host-a", CreatedAt: ts1,
			},
			{
				RowID: 2, MsgUID: "msg_sw_2", SessionID: "ses_sw_sync", BotID: "sw-sync-bot", Turn: 2,
				Role: "assistant", Sender: "bot:sw-sync-bot", Text: "t2",
				InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000, FirstStepContextTokens: 50_000,
				CacheHitRate: 0.0, ColdReason: ColdReasonModelSwitched, OriginHost: "host-a", CreatedAt: ts2,
			},
		},
		TurnTelemetry: []TurnTelemetryRow{
			{
				SessionID: "ses_sw_sync", Turn: 1, BotID: "sw-sync-bot", Harness: "claude", Provider: "anthropic", Model: "claude-haiku-5.5",
				InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000, FirstStepContextTokens: 70_000,
				CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, EffectiveTTLSec: 300,
				ColdReason: ColdReasonNewSession, OriginHost: "host-a", CreatedAt: ts1,
			},
			{
				SessionID: "ses_sw_sync", Turn: 2, BotID: "sw-sync-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
				InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000, FirstStepContextTokens: 50_000,
				CacheHitRate: 0.0, PassiveHit: 0, IdleSec: 60, EffectiveTTLSec: 3600, RotateDecision: "none",
				ColdReason: ColdReasonModelSwitched, OriginHost: "host-a", CreatedAt: ts2,
			},
		},
	}
	res1, err := dstNew.ImportSyncDelta(sameBatch)
	tbMust(t, err)
	if res1.TurnTelemetrySynced != 2 {
		t.Fatalf("expected TurnTelemetrySynced=2 for same-batch sync, got %+v", res1)
	}

	var t1Model string
	var t1TTL int
	tbMust(t, dstNew.DB().QueryRow(`SELECT model, effective_ttl_sec FROM turn_telemetry WHERE session_id = 'ses_sw_sync' AND turn = 1`).Scan(&t1Model, &t1TTL))
	if t1Model != "claude-haiku-5.5" || t1TTL != 300 {
		t.Fatalf("Turn 1 was polluted by sessions.model/ttl: model=%q ttl=%d", t1Model, t1TTL)
	}

	swStats := tbVal(dstNew.GetContextStats("sw-sync-bot", 7, 10))(t)
	wantT1 := ComputeTurnCostBreakdown("claude-haiku-5.5", TurnCostInput{InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000})
	wantT2 := ComputeTurnCostBreakdown("claude-sonnet-5.5", TurnCostInput{InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000})
	wantTotal := roundUSD(wantT1.TotalUSD + wantT2.TotalUSD)
	if math.Abs(swStats.TotalUSD-wantTotal) > 1e-6 {
		t.Fatalf("synced mid-session model switch cost = %.6f, want %.6f", swStats.TotalUSD, wantTotal)
	}

	// Idempotent replay reports 0 synced rows.
	resReplay, err := dstNew.ImportSyncDelta(sameBatch)
	tbMust(t, err)
	if resReplay.TurnTelemetrySynced != 0 {
		t.Fatalf("expected idempotent replay TurnTelemetrySynced=0, got %+v", resReplay)
	}

	// 2. Old -> New two-phase upgrade correction:
	//    Phase 1: old peer sends Sessions (latest sonnet/3600) + Messages only -> projected with stale fields.
	//    Phase 2: peer upgrades and sends authoritative TurnTelemetry -> overwrites stale projected fields.
	dstUpgrade, err := NewStore(filepath.Join(t.TempDir(), "dst_upgrade.db"))
	tbMust(t, err)
	defer dstUpgrade.Close()

	phase1 := SyncDelta{
		Sessions: []SyncSessionRow{{
			ID: "ses_upg", BotID: "upg-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
			LastCacheTTLSec: 3600, Status: "active", CreatedAt: ts1, LastActiveAt: ts2,
		}},
		Messages: []SyncMessageRow{{
			RowID: 1, MsgUID: "msg_upg_1", SessionID: "ses_upg", BotID: "upg-bot", Turn: 1,
			Role: "assistant", Sender: "bot:upg-bot", Text: "t1",
			InputTokens: 1000, OutputTokens: 200, CacheReadTokens: 5000, ContextTokens: 20000,
			CacheHitRate: 0.25, ColdReason: ColdReasonNewSession, OriginHost: "host-old", CreatedAt: ts1,
		}},
	}
	_, err = dstUpgrade.ImportSyncDelta(phase1)
	tbMust(t, err)

	var staleModel string
	var staleTTL int
	tbMust(t, dstUpgrade.DB().QueryRow(`SELECT model, effective_ttl_sec FROM turn_telemetry WHERE session_id = 'ses_upg' AND turn = 1`).Scan(&staleModel, &staleTTL))
	if staleModel != "claude-sonnet-5.5" || staleTTL != 3600 {
		t.Fatalf("expected phase 1 projection to use session fallback sonnet/3600, got %q/%d", staleModel, staleTTL)
	}

	phase2 := SyncDelta{
		TurnTelemetry: []TurnTelemetryRow{{
			SessionID: "ses_upg", Turn: 1, BotID: "upg-bot", Harness: "agy", Provider: "google", Model: "claude-haiku-5.5",
			InputTokens: 1000, OutputTokens: 200, CacheReadTokens: 5000, ContextTokens: 20000,
			CacheHitRate: 0.85, PassiveHit: 1, IdleSec: 42, EffectiveTTLSec: 300, RotateDecision: "skip:cache_likely_warm",
			ColdReason: ColdReasonModelSwitched, OriginHost: "host-old", CreatedAt: ts1,
		}},
	}
	resPhase2, err := dstUpgrade.ImportSyncDelta(phase2)
	tbMust(t, err)
	if resPhase2.TurnTelemetrySynced != 1 {
		t.Fatalf("expected phase 2 authoritative telemetry to correct projected row (synced=1), got %+v", resPhase2)
	}

	var gotHarness, gotProvider, gotModel, gotCold, gotRot string
	var gotTTL, gotPassive, gotIdle int
	var gotRate float64
	tbMust(t, dstUpgrade.DB().QueryRow(`
		SELECT harness, provider, model, effective_ttl_sec, cold_reason, cache_hit_rate, passive_hit, idle_sec, rotate_decision
		FROM turn_telemetry WHERE session_id = 'ses_upg' AND turn = 1
	`).Scan(&gotHarness, &gotProvider, &gotModel, &gotTTL, &gotCold, &gotRate, &gotPassive, &gotIdle, &gotRot))
	if gotHarness != "agy" || gotProvider != "google" || gotModel != "claude-haiku-5.5" ||
		gotTTL != 300 || gotCold != string(ColdReasonModelSwitched) || gotRate != 0.85 ||
		gotPassive != 1 || gotIdle != 42 || gotRot != "skip:cache_likely_warm" {
		t.Fatalf("phase 2 authoritative correction mismatch: harness=%q provider=%q model=%q ttl=%d cold=%q rate=%v passive=%d idle=%d rot=%q",
			gotHarness, gotProvider, gotModel, gotTTL, gotCold, gotRate, gotPassive, gotIdle, gotRot)
	}

	// Idempotent replay of phase 2 must report 0 changes.
	resPhase2Replay, err := dstUpgrade.ImportSyncDelta(phase2)
	tbMust(t, err)
	if resPhase2Replay.TurnTelemetrySynced != 0 {
		t.Fatalf("expected idempotent phase 2 replay TurnTelemetrySynced=0, got %+v", resPhase2Replay)
	}
}

func TestTurnTelemetryFreshDBMarksBackfillAndExportSkipsOrphanRows(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "fresh.db")

	// 1. Brand-new empty DB must immediately persist migration_backfill_turn_telemetry_v1='1'
	//    on both the normal openSQLiteForStore path (:memory:) and the disk/template path.
	memSt, err := NewStore(":memory:")
	tbMust(t, err)
	if got := memSt.GetMeta(metaKeyMigrationBackfillTurnTelemetry); got != "1" {
		_ = memSt.Close()
		t.Fatalf("fresh :memory: DB must persist %s='1', got %q", metaKeyMigrationBackfillTurnTelemetry, got)
	}
	tbMust(t, memSt.Close())

	st, err := NewStore(dbPath)
	tbMust(t, err)
	if got := st.GetMeta(metaKeyMigrationBackfillTurnTelemetry); got != "1" {
		t.Fatalf("fresh empty DB must persist %s='1', got %q", metaKeyMigrationBackfillTurnTelemetry, got)
	}

	now := time.Now().UTC()
	tsTurn2 := formatFixedUTC(now.Add(-5 * time.Minute))
	tsObsLate := formatFixedUTC(now.Add(-1 * time.Minute)) // >120s after turn 2

	sess, err := st.EnsureActiveSession("fresh-bot", "claude", "claude-sonnet-5.5")
	tbMust(t, err)
	r90 := 0.90
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID: "fresh-bot", SessionID: sess.ID,
		AppendMessages: []ChatMessage{{
			BotID: "fresh-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:fresh-bot",
			Text: "ok", ContextTokens: 20000, CacheHitRate: &r90, CreatedAt: tsTurn2,
		}},
		TurnTelemetry: &TurnTelemetryRow{
			SessionID: sess.ID, Turn: 2, BotID: "fresh-bot", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
			ContextTokens: 20000, CacheHitRate: 0.90, PassiveHit: 1, IdleSec: 60, OriginHost: "host-a", CreatedAt: tsTurn2,
		},
	})
	tbMust(t, err)
	// Also append an unmatched passive observation >120s later; on restart this must NOT be backfilled as turn < 0.
	tbMust(t, tbDrop1(st.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: "claude::anthropic::claude-sonnet-5.5", BotID: "fresh-bot", SessionID: sess.ID,
		Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
		Source: "passive", IdleSec: 180, Hit: false, ContextTokens: 20000, CreatedAt: tsObsLate,
	})))
	tbMust(t, st.Close())

	// 2. Reopen DB: backfill must NOT run, no turn < 0 orphan rows created, no double counting.
	stReopen, err := NewStore(dbPath)
	tbMust(t, err)
	defer stReopen.Close()

	var negCount int
	tbMust(t, stReopen.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry WHERE turn <= 0`).Scan(&negCount))
	if negCount != 0 {
		t.Fatalf("reopening fresh DB unexpectedly created %d orphan turn<=0 rows", negCount)
	}
	stats := tbVal(stReopen.GetContextStats("fresh-bot", 7, 10))(t)
	if stats.CacheEvalCount != 1 || stats.CacheHitCount != 1 {
		t.Fatalf("expected single passive eval without orphan double counting, got %+v", stats)
	}

	// 3. Synthetic local orphan rows (turn < 0) created by legacy upgrade must NEVER be exported
	//    by ExportTurnTelemetrySinceExcludingOrigin (nor advance maxCursor) and ImportTurnTelemetry rejects them.
	orphanTS := formatFixedUTC(now) // newer than turn 2 to verify maxCursor ignores turn <= 0 too
	tbMust(t, stReopen.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "legacy_obs_1", Turn: -1, BotID: "fresh-bot", Harness: "claude",
		CacheHitRate: -1, PassiveHit: 0, IdleSec: 300, CreatedAt: orphanTS,
	}))

	exported, nextCur, err := stReopen.ExportTurnTelemetrySinceExcludingOrigin("", 100, "")
	tbMust(t, err)
	if len(exported) != 1 || exported[0].SessionID != sess.ID || exported[0].Turn != 2 {
		t.Fatalf("expected only positive-turn row exported (no turn<=0 orphans), got %+v", exported)
	}
	wantCur := FormatTurnTelemetryCursor(tsTurn2, sess.ID, 2)
	if CompareTurnTelemetryCursor(nextCur, wantCur) != 0 {
		t.Fatalf("expected maxCursor to ignore turn<=0 orphan row: got %q, want %q", nextCur, wantCur)
	}

	// Defensive import check: turn <= 0 rows are ignored by ImportTurnTelemetry.
	dst, err := NewStore(filepath.Join(t.TempDir(), "dst_no_orphan.db"))
	tbMust(t, err)
	defer dst.Close()
	nImp, err := dst.ImportTurnTelemetry([]TurnTelemetryRow{{
		SessionID: "legacy_obs_1", Turn: -1, BotID: "fresh-bot", Harness: "claude",
		CacheHitRate: -1, PassiveHit: 0, IdleSec: 300, CreatedAt: orphanTS,
	}})
	tbMust(t, err)
	if nImp != 0 {
		t.Fatalf("expected ImportTurnTelemetry to skip turn<=0 row, got %d", nImp)
	}
}
