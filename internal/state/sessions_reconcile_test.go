package state

import (
	"path/filepath"
	"testing"
)

func TestReconcileActiveSessionsPrefersWarmTurnsOverEmptyShell(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "a", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "b", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostB.Close()

	warmSess := SyncSessionRow{
		ID:           "ses_warm_main",
		BotID:        "pebble",
		Title:        "Active warm conversation",
		Status:       "active",
		CreatedAt:    "2026-12-14T13:08:44.563096149Z",
		LastActiveAt: "2026-12-14T13:27:59.864179585Z",
		TurnCount:    3,
		Harness:      "agy",
		Model:        "gemini-4-neon-medium",
	}
	emptyShell := SyncSessionRow{
		ID:           "ses_empty_shell",
		BotID:        "pebble",
		Title:        "Failed empty turn",
		Status:       "active",
		CreatedAt:    "2026-12-14T13:30:49.809679000Z",
		LastActiveAt: "2026-12-14T13:30:49.809919000Z",
		TurnCount:    0,
		Harness:      "agy",
		Model:        "gemini-4-neon-medium",
	}

	if _, err := hostA.ImportSessions([]SyncSessionRow{warmSess}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.ImportSessions([]SyncSessionRow{emptyShell}); err != nil {
		t.Fatal(err)
	}

	if _, err := hostB.ImportSessions([]SyncSessionRow{emptyShell}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostB.ImportSessions([]SyncSessionRow{warmSess}); err != nil {
		t.Fatal(err)
	}

	gotA, okA := hostA.Get("pebble")
	gotB, okB := hostB.Get("pebble")
	if !okA || !okB {
		t.Fatalf("expected active session on both hosts: okA=%v okB=%v", okA, okB)
	}
	if gotA.ID != warmSess.ID || gotB.ID != warmSess.ID {
		t.Fatalf("expected both hosts to keep warm session %q over newer 0-turn shell, got A=%q B=%q", warmSess.ID, gotA.ID, gotB.ID)
	}

	shellA, ok := hostA.GetSessionByID(emptyShell.ID)
	if !ok || shellA.Status != "superseded" {
		t.Fatalf("expected empty shell superseded on hostA, got ok=%v rec=%+v", ok, shellA)
	}
	if shellA.EndedAt <= emptyShell.LastActiveAt {
		t.Fatalf("expected superseded ended_at (%q) > loser last_active_at (%q) so sync propagates archival", shellA.EndedAt, emptyShell.LastActiveAt)
	}
	shellB, ok := hostB.GetSessionByID(emptyShell.ID)
	if !ok || shellB.Status != "superseded" {
		t.Fatalf("expected empty shell superseded on hostB, got ok=%v rec=%+v", ok, shellB)
	}

	exported, _, err := hostA.ExportSessionsSince(FormatSessionSyncCursor(emptyShell.LastActiveAt, emptyShell.ID), 100)
	if err != nil {
		t.Fatal(err)
	}
	foundShell := false
	for _, r := range exported {
		if r.ID == emptyShell.ID && r.Status == "superseded" {
			foundShell = true
		}
	}
	if !foundShell {
		t.Fatalf("expected ExportSessionsSince after old shell watermark to re-export superseded shell, got %+v", exported)
	}
}

func TestReconcileActiveSessionsBidirectionalConvergenceNoOscillation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "a", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "b", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostB.Close()

	olderWarm := SyncSessionRow{
		ID:           "ses_1797255049809_2f0126",
		BotID:        "pebble",
		Title:        "Older warm session",
		Status:       "active",
		CreatedAt:    "2026-12-14T13:30:49.809679000Z",
		LastActiveAt: "2026-12-15T08:16:46.000000000Z",
		TurnCount:    1,
	}
	fresherWarm := SyncSessionRow{
		ID:           "ses_1797253724563_e80fbf",
		BotID:        "pebble",
		Title:        "Fresher warm session",
		Status:       "active",
		CreatedAt:    "2026-12-14T13:08:44.563096149Z",
		LastActiveAt: "2026-12-15T08:19:52.000000000Z",
		TurnCount:    7,
	}

	if _, err := hostA.ImportSessions([]SyncSessionRow{fresherWarm}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostB.ImportSessions([]SyncSessionRow{olderWarm}); err != nil {
		t.Fatal(err)
	}

	for round := 0; round < 3; round++ {
		expA, _, err := hostA.ExportSessionsSince("", 100)
		if err != nil {
			t.Fatal(err)
		}
		expB, _, err := hostB.ExportSessionsSince("", 100)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := hostB.ImportSessions(expA); err != nil {
			t.Fatal(err)
		}
		if _, err := hostA.ImportSessions(expB); err != nil {
			t.Fatal(err)
		}
	}

	gotA, okA := hostA.Get("pebble")
	gotB, okB := hostB.Get("pebble")
	if !okA || !okB {
		t.Fatalf("expected active session on both hosts after bidirectional sync: okA=%v okB=%v", okA, okB)
	}
	if gotA.ID != fresherWarm.ID || gotB.ID != fresherWarm.ID {
		t.Fatalf("expected both hosts to converge on fresher active session %q, got A=%q B=%q", fresherWarm.ID, gotA.ID, gotB.ID)
	}

	var activeA, activeB int
	if err := hostA.DB().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id='pebble' AND status='active'`).Scan(&activeA); err != nil {
		t.Fatal(err)
	}
	if err := hostB.DB().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id='pebble' AND status='active'`).Scan(&activeB); err != nil {
		t.Fatal(err)
	}
	if activeA != 1 || activeB != 1 {
		t.Fatalf("expected exactly 1 active session per host, got A=%d B=%d", activeA, activeB)
	}
}

func TestOpenSQLiteHealsDuplicateActiveSessionsAndLegacyTimestamps(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationSessionsNormTS); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
		VALUES
			('ses_fresher', 'pebble', '', 'agy', 'gemini-4-neon-medium', 'active', 'Fresher', 6, 0, '2026-12-14T13:08:44.563096149Z', '2026-12-15T08:18:09Z', ''),
			('ses_stale_higher_rowid', 'pebble', '', 'agy', 'gemini-4-neon-medium', 'active', 'Stale', 1, 0, '2026-12-14T13:30:49Z', '2026-12-15T08:16:46Z', '')
	`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	active, ok := reopened.Get("pebble")
	if !ok {
		t.Fatal("expected active session after reopen")
	}
	if active.ID != "ses_fresher" {
		t.Fatalf("expected startup reconciliation to pick fresher session ses_fresher despite lower rowid, got %q", active.ID)
	}
	if len(active.LastActiveAt) != len(FixedWidthUTCFormat) {
		t.Fatalf("expected normalized 30-char last_active_at, got %q", active.LastActiveAt)
	}

	stale, ok := reopened.GetSessionByID("ses_stale_higher_rowid")
	if !ok || stale.Status != "superseded" {
		t.Fatalf("expected stale duplicate active session to be superseded, got ok=%v rec=%+v", ok, stale)
	}

	var activeCount int
	if err := reopened.DB().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id='pebble' AND status='active'`).Scan(&activeCount); err != nil {
		t.Fatal(err)
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active session after startup healing, got %d", activeCount)
	}
}

func TestArchiveActiveDoesNotResurrectZombieActiveSession(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.DB().Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
		VALUES
			('ses_zombie', 'pebble', '', 'agy', 'gemini-4-neon-medium', 'active', 'Zombie', 0, 0, '2026-12-14T13:30:49.000000000Z', '2026-12-14T13:30:49.000000000Z', ''),
			('ses_main', 'pebble', '', 'agy', 'gemini-4-neon-medium', 'active', 'Main', 5, 0, '2026-12-14T13:08:44.000000000Z', '2026-12-15T08:18:09.000000000Z', '')
	`); err != nil {
		t.Fatal(err)
	}

	prev, existed, err := st.ArchiveActive("pebble", "reset", "", "")
	if err != nil || !existed {
		t.Fatalf("ArchiveActive failed: existed=%v err=%v", existed, err)
	}
	if prev.ID != "ses_main" {
		t.Fatalf("expected ArchiveActive to return primary warm session ses_main, got %q", prev.ID)
	}
	if leftover, ok := st.Get("pebble"); ok {
		t.Fatalf("ArchiveActive must leave 0 active sessions, but zombie session resurrected: %+v", leftover)
	}
}

func TestImportSessionsPreservesArchiveWhenRemoteResetAndNewActiveArriveTogether(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	oldWarm := SyncSessionRow{
		ID:           "ses_old_warm",
		BotID:        "pebble",
		Status:       "active",
		CreatedAt:    "2026-12-15T08:00:00.000000000Z",
		LastActiveAt: "2026-12-15T08:10:00.000000000Z",
		TurnCount:    4,
	}
	if _, err := st.ImportSessions([]SyncSessionRow{oldWarm}); err != nil {
		t.Fatal(err)
	}

	batch := []SyncSessionRow{
		{
			ID:           "ses_old_warm",
			BotID:        "pebble",
			Status:       "reset",
			CreatedAt:    "2026-12-15T08:00:00.000000000Z",
			LastActiveAt: "2026-12-15T08:10:00.000000000Z",
			EndedAt:      "2026-12-15T08:15:00.000000000Z",
			TurnCount:    4,
		},
		{
			ID:           "ses_new_after_reset",
			BotID:        "pebble",
			Status:       "active",
			CreatedAt:    "2026-12-15T08:15:00.000000000Z",
			LastActiveAt: "2026-12-15T08:15:00.000000000Z",
			TurnCount:    0,
		},
	}
	if _, err := st.ImportSessions(batch); err != nil {
		t.Fatal(err)
	}

	got, ok := st.Get("pebble")
	if !ok || got.ID != "ses_new_after_reset" {
		t.Fatalf("expected new session after explicit reset to remain active, got ok=%v rec=%+v", ok, got)
	}
}

func TestReconcileActiveSessionsThreeHostCrossHostSuperseded(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "host_c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetMeta("sync_host_id", "host-c"); err != nil {
		t.Fatal(err)
	}

	// Host A ran ses_host_a; Host B ran ses_host_b (newer). Host C imports messages + sessions.
	if _, err := st.ImportSessions([]SyncSessionRow{
		{ID: "ses_host_a", BotID: "pebble", Status: "active", CreatedAt: "2026-12-18T08:00:00.000000000Z", LastActiveAt: "2026-12-18T08:10:00.000000000Z", TurnCount: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(ChatMessage{
		BotID: "pebble", SessionID: "ses_host_a", Turn: 1, Role: "assistant", From: "bot:pebble",
		Text: "ran on A", InputTokens: 5000, OriginHost: "host-a", CreatedAt: "2026-12-18T08:10:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(ChatMessage{
		BotID: "pebble", SessionID: "ses_host_b", Turn: 1, Role: "assistant", From: "bot:pebble",
		Text: "ran on B", InputTokens: 6000, OriginHost: "host-b", CreatedAt: "2026-12-18T08:20:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportSessions([]SyncSessionRow{
		{ID: "ses_host_b", BotID: "pebble", Status: "active", CreatedAt: "2026-12-18T08:15:00.000000000Z", LastActiveAt: "2026-12-18T08:20:00.000000000Z", TurnCount: 3},
	}); err != nil {
		t.Fatal(err)
	}

	reason, err := st.ConsumePendingColdReason("pebble", "ses_host_b")
	if err != nil {
		t.Fatal(err)
	}
	if reason != ColdReasonCrossHostSuperseded {
		t.Fatalf("expected ColdReasonCrossHostSuperseded on 3-host sync, got %q", reason)
	}

	// Same-host winner (executed on host-c) must NOT mark cross_host_superseded.
	if _, err := st.AppendMessage(ChatMessage{
		BotID: "pebble", SessionID: "ses_host_c", Turn: 1, Role: "assistant", From: "bot:pebble",
		Text: "ran on C", InputTokens: 7000, OriginHost: "host-c", CreatedAt: "2026-12-18T08:30:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportSessions([]SyncSessionRow{
		{ID: "ses_host_c", BotID: "pebble", Status: "active", CreatedAt: "2026-12-18T08:25:00.000000000Z", LastActiveAt: "2026-12-18T08:30:00.000000000Z", TurnCount: 4},
	}); err != nil {
		t.Fatal(err)
	}
	reasonLocal, err := st.ConsumePendingColdReason("pebble", "ses_host_c")
	if err != nil {
		t.Fatal(err)
	}
	if reasonLocal != ColdReasonNone {
		t.Fatalf("expected no cross_host_superseded when winner ran on local host-c, got %q", reasonLocal)
	}
}

func TestSyncSessionExportImportPreservesContextTelemetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "a", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "b", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostB.Close()

	touchAt := "2026-12-19T08:00:30.000000000Z"
	sess, err := hostA.EnsureActiveSession("amber", "agy", "gemini-helium-high")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.RecordTurnDetail(sess.ID, TurnRecordUpdate{
		RuntimeSessionID:    "rt-amber-1",
		Harness:             "agy",
		Provider:            "google",
		Model:               "gemini-helium-high",
		PromptTitle:         "Amber turn",
		InputTokens:         62444,
		CacheReadTokens:     279709,
		CacheWriteTokens:    1024,
		ContextTokens:       58153,
		ContextWindowTokens: 1000000,
		CacheTTLSec:         300,
		CostUSD:             0.62,
		TouchAt:             touchAt,
		IncrementTurn:       true,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate an older synced shell on hostB with the same last_active_at but zeroed telemetry.
	if _, err := hostB.ImportSessions([]SyncSessionRow{{
		ID:           sess.ID,
		BotID:        "amber",
		Status:       "active",
		Title:        "Amber turn",
		Harness:      "agy",
		Model:        "gemini-helium-high",
		TurnCount:    1,
		CostUSD:      0.62,
		OwnerHost:    "predator-a0c1",
		CreatedAt:    sess.CreatedAt,
		LastActiveAt: touchAt,
	}}); err != nil {
		t.Fatal(err)
	}

	exported, _, err := hostA.ExportSessionsSince("", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported) != 1 {
		t.Fatalf("expected 1 exported session, got %d", len(exported))
	}
	if exported[0].LastContextTokens != 58153 || exported[0].LastContextWindowTokens != 1000000 || exported[0].Provider != "google" || exported[0].LastCacheTTLSec != 300 {
		t.Fatalf("exported session missing telemetry: %+v", exported[0])
	}

	byID, err := hostA.ExportSessionsByIDs([]string{sess.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(byID) != 1 || byID[0].LastContextTokens != 58153 || byID[0].LastCacheTouchAt != touchAt {
		t.Fatalf("ExportSessionsByIDs missing telemetry: %+v", byID)
	}

	// Import into hostB must backfill the zeroed telemetry even when LastActiveAt matches.
	applied, err := hostB.ImportSessions(exported)
	if err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("expected 1 applied update for telemetry backfill, got %d", applied)
	}
	gotB, ok := hostB.Get("amber")
	if !ok {
		t.Fatal("expected amber active session on hostB")
	}
	if gotB.LastContextTokens != 58153 || gotB.LastContextWindowTokens != 1000000 || gotB.Provider != "google" || gotB.LastInputTokens != 62444 || gotB.LastCacheReadTokens != 279709 || gotB.LastCacheWriteTokens != 1024 || gotB.LastCacheTTLSec != 300 || gotB.LastCacheTouchAt != touchAt {
		t.Fatalf("hostB session telemetry mismatch: %+v", gotB)
	}

	// Backward compatibility: a newer row from an older peer with omitted telemetry must not wipe local context tokens.
	if _, err := hostB.ImportSessions([]SyncSessionRow{{
		ID:           sess.ID,
		BotID:        "amber",
		Status:       "active",
		Title:        "Amber turn",
		Harness:      "agy",
		Model:        "gemini-helium-high",
		TurnCount:    2,
		CostUSD:      0.70,
		OwnerHost:    "predator-a0c1",
		CreatedAt:    sess.CreatedAt,
		LastActiveAt: "2026-12-19T08:05:00.000000000Z",
	}}); err != nil {
		t.Fatal(err)
	}
	gotBAfterOldPeer, _ := hostB.Get("amber")
	if gotBAfterOldPeer.LastContextTokens != 58153 || gotBAfterOldPeer.LastCacheTouchAt != touchAt {
		t.Fatalf("older peer update wiped telemetry: %+v", gotBAfterOldPeer)
	}
}

func TestImportSessionsUpdatesTelemetryOnCrossHostOwnerTakeover(t *testing.T) {
	t.Parallel()
	hostA, err := NewStore(filepath.Join(t.TempDir(), "host_a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	if err := hostA.SetMeta("sync_host_id", "host-a"); err != nil {
		t.Fatal(err)
	}

	touchA := "2026-12-20T08:00:00.000000000Z"
	sess, err := hostA.EnsureActiveSession("pebble", "agy", "gemini-4-neon-medium")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.RecordTurnDetail(sess.ID, TurnRecordUpdate{
		RuntimeSessionID:    "rt-host-a-1",
		Harness:             "agy",
		Provider:            "google",
		Model:               "gemini-4-neon-medium",
		PromptTitle:         "Host A turn",
		InputTokens:         5000,
		CacheReadTokens:     20000,
		CacheWriteTokens:    4335,
		ContextTokens:       29335,
		ContextWindowTokens: 1000000,
		CacheTTLSec:         300,
		CostUSD:             0.25,
		TouchAt:             touchA,
		IncrementTurn:       true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.DB().Exec(`UPDATE sessions SET owner_host = 'host-a' WHERE id = ?`, sess.ID); err != nil {
		t.Fatal(err)
	}

	// Legacy peer with empty OwnerHost must NOT overwrite local telemetry, harness, model, or runtime_session_id.
	if _, err := hostA.ImportSessions([]SyncSessionRow{{
		ID:                      sess.ID,
		BotID:                   "pebble",
		Status:                  "active",
		Title:                   "Legacy peer title",
		Harness:                 "opencode",
		Provider:                "anthropic",
		Model:                   "claude-sonnet-4-6",
		TurnCount:               2,
		CostUSD:                 0.30,
		LastInputTokens:         9999,
		LastContextTokens:       88888,
		LastContextWindowTokens: 200000,
		LastCacheTouchAt:        "2026-12-20T08:02:00.000000000Z",
		LastCacheTTLSec:         600,
		CreatedAt:               sess.CreatedAt,
		LastActiveAt:            "2026-12-20T08:02:00.000000000Z",
	}}); err != nil {
		t.Fatal(err)
	}
	afterLegacy, ok := hostA.GetSessionByID(sess.ID)
	if !ok {
		t.Fatal("session missing after legacy import")
	}
	if afterLegacy.RuntimeSessionID != "rt-host-a-1" || afterLegacy.Harness != "agy" || afterLegacy.Model != "gemini-4-neon-medium" || afterLegacy.LastContextTokens != 29335 || afterLegacy.LastCacheTouchAt != touchA {
		t.Fatalf("legacy empty-OwnerHost import mutated warm local telemetry/binding: %+v", afterLegacy)
	}

	// Host B takes over ownership with newer turns: Host A must update session telemetry
	// while keeping its local runtime_session_id, harness, and model intact.
	touchB1 := "2026-12-20T08:10:00.000000000Z"
	if _, err := hostA.ImportSessions([]SyncSessionRow{{
		ID:                      sess.ID,
		BotID:                   "pebble",
		Status:                  "active",
		Title:                   "Host B turn",
		Harness:                 "opencode",
		Provider:                "anthropic",
		Model:                   "claude-sonnet-4-6",
		OwnerHost:               "host-b",
		TurnCount:               3,
		CostUSD:                 0.85,
		LastInputTokens:         12000,
		LastCacheReadTokens:     50000,
		LastCacheWriteTokens:    3199,
		LastContextTokens:       65199,
		LastContextWindowTokens: 200000,
		LastCacheTouchAt:        touchB1,
		LastCacheTTLSec:         600,
		CreatedAt:               sess.CreatedAt,
		LastActiveAt:            touchB1,
	}}); err != nil {
		t.Fatal(err)
	}
	afterTakeover, ok := hostA.GetSessionByID(sess.ID)
	if !ok {
		t.Fatal("session missing after cross-host takeover import")
	}
	if afterTakeover.RuntimeSessionID != "rt-host-a-1" || afterTakeover.Harness != "agy" || afterTakeover.Model != "gemini-4-neon-medium" {
		t.Fatalf("cross-host takeover overwrote local runtime/harness/model: %+v", afterTakeover)
	}
	if afterTakeover.OwnerHost != "host-b" ||
		afterTakeover.Provider != "anthropic" ||
		afterTakeover.LastInputTokens != 12000 ||
		afterTakeover.LastCacheReadTokens != 50000 ||
		afterTakeover.LastCacheWriteTokens != 3199 ||
		afterTakeover.LastContextTokens != 65199 ||
		afterTakeover.LastContextWindowTokens != 200000 ||
		afterTakeover.LastCacheTouchAt != touchB1 ||
		afterTakeover.LastCacheTTLSec != 600 {
		t.Fatalf("cross-host takeover failed to sync remote telemetry: %+v", afterTakeover)
	}

	// Subsequent turn on Host B (lOwnerHost == rOwnerHost == "host-b", still != localHost "host-a")
	// must continue refreshing telemetry on Host A.
	touchB2 := "2026-12-20T08:15:00.000000000Z"
	if _, err := hostA.ImportSessions([]SyncSessionRow{{
		ID:                      sess.ID,
		BotID:                   "pebble",
		Status:                  "active",
		Title:                   "Host B turn 2",
		Harness:                 "opencode",
		Provider:                "anthropic",
		Model:                   "claude-sonnet-4-6",
		OwnerHost:               "host-b",
		TurnCount:               4,
		CostUSD:                 1.10,
		LastInputTokens:         14000,
		LastCacheReadTokens:     55000,
		LastCacheWriteTokens:    2234,
		LastContextTokens:       71234,
		LastContextWindowTokens: 200000,
		LastCacheTouchAt:        touchB2,
		LastCacheTTLSec:         600,
		CreatedAt:               sess.CreatedAt,
		LastActiveAt:            touchB2,
	}}); err != nil {
		t.Fatal(err)
	}
	afterB2, _ := hostA.GetSessionByID(sess.ID)
	if afterB2.LastContextTokens != 71234 || afterB2.LastCacheTouchAt != touchB2 || afterB2.RuntimeSessionID != "rt-host-a-1" {
		t.Fatalf("subsequent remote-owner turn failed to refresh telemetry: %+v", afterB2)
	}
}
