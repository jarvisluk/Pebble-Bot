package state

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenSQLiteMigratesLegacySessionsAndMessagesCacheColumns(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	_, err = legacyDB.Exec(`
CREATE TABLE sessions (
  id                 TEXT PRIMARY KEY,
  bot_id             TEXT NOT NULL,
  runtime_session_id TEXT NOT NULL DEFAULT '',
  harness            TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  status             TEXT NOT NULL DEFAULT 'active',
  title              TEXT NOT NULL DEFAULT '',
  last_error         TEXT NOT NULL DEFAULT '',
  handoff_note       TEXT NOT NULL DEFAULT '',
  turn_count         INTEGER NOT NULL DEFAULT 0,
  total_cost_usd     REAL NOT NULL DEFAULT 0,
  last_input_tokens  INTEGER NOT NULL DEFAULT 0,
  created_at         TEXT NOT NULL,
  last_active_at     TEXT NOT NULL,
  ended_at           TEXT NOT NULL DEFAULT ''
);
CREATE TABLE messages (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  msg_uid       TEXT NOT NULL UNIQUE,
  session_id    TEXT NOT NULL DEFAULT '',
  bot_id        TEXT NOT NULL,
  turn          INTEGER NOT NULL DEFAULT 0,
  role          TEXT NOT NULL,
  sender        TEXT NOT NULL DEFAULT '',
  recipient     TEXT NOT NULL DEFAULT '',
  text          TEXT NOT NULL,
  media_json    TEXT NOT NULL DEFAULT '[]',
  stage_json    TEXT NOT NULL DEFAULT '',
  tools_json    TEXT NOT NULL DEFAULT '[]',
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  cost_usd      REAL NOT NULL DEFAULT 0,
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL
);`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()
	store := tbVal(NewStore(dbPath))(t, "NewStore migration failed: %v")
	checkCols := func(table string, want []string) {
		t.Helper()
		rows := tbVal(store.DB().Query(`PRAGMA table_info(` + table + `)`))(t)
		defer rows.Close()
		cols := map[string]bool{}
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctyp string
			var dflt sql.NullString
			tbMust(t, rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk))
			cols[name] = true
		}
		for _, col := range want {
			tbFailIf(t, !cols[col], "expected migrated column %s.%s", table, col)
		}
	}
	checkCols("sessions", []string{"last_cache_read_tokens", "last_cache_write_tokens", "last_context_tokens", "last_cache_touch_at", "provider"})
	checkCols("messages", []string{"cache_read_tokens", "cache_write_tokens", "card_json"})
	for _, tbl := range []string{"cache_window_profiles", "cache_window_observations"} {
		var name string
		tbMustf(t, store.DB().QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, tbl).Scan(&name), "expected table %s to exist: %v", tbl)
	}
	_ = store.Close()
	store2 := tbVal(NewStore(dbPath))(t, "idempotent reopen failed: %v")
	defer store2.Close()
}
func TestSessionCacheTouchAndMessageCacheMetadata(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	sess, err := store.EnsureActiveSession("dev", "pi", "openrouter/anthropic/claude-sonnet-4-5")
	tbMust(t, err)
	tbFailIf(t, sess.LastCacheTouchAt != "", "new session must have empty LastCacheTouchAt, got %q", sess.LastCacheTouchAt)
	_, err = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: sess.ID, Turn: 1, Role: "user", From: "user", Text: "First prompt"})
	tbMust(t, err)
	afterQueue, ok := store.Get("dev")
	tbFailIf(t, !ok || afterQueue.LastCacheTouchAt != "", "AppendMessage must never set LastCacheTouchAt, got %+v", afterQueue)
	afterPartial, err := store.RecordTurnDetail(sess.ID, TurnRecordUpdate{RuntimeSessionID: "rt-1", Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5", IncrementTurn: false})
	tbMust(t, err)
	tbFailIf(t, afterPartial.LastCacheTouchAt != "" || afterPartial.Provider != "openrouter", "unexpected partial RecordTurnDetail: %+v", afterPartial)
	afterTurn1, err := store.RecordTurnDetail(sess.ID, TurnRecordUpdate{RuntimeSessionID: "rt-1", Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5", CostUSD: 0.02, InputTokens: 500, CacheReadTokens: 12000, CacheWriteTokens: 2000, ContextTokens: 14500, IncrementTurn: true})
	tbMust(t, err)
	tbFailIf(t, afterTurn1.LastCacheTouchAt == "" || afterTurn1.LastCacheReadTokens != 12000 || afterTurn1.LastCacheWriteTokens != 2000 || afterTurn1.LastContextTokens != 14500 || afterTurn1.Provider != "openrouter", "unexpected turn 1 session record: %+v", afterTurn1)
	afterTurn2, err := store.RecordTurnDetail(sess.ID, TurnRecordUpdate{InputTokens: 15000, CacheReadTokens: 0, CacheWriteTokens: 15000, ContextTokens: 30000, IncrementTurn: true})
	tbMust(t, err)
	tbFailIf(t, afterTurn2.LastCacheReadTokens != 0 || afterTurn2.LastCacheWriteTokens != 15000 || afterTurn2.LastContextTokens != 30000, "expected cache miss turn to reset LastCacheReadTokens to 0, got %+v", afterTurn2)
	summaries, err := store.ListSessions(SessionListOptions{BotID: "dev", IncludeActive: true})
	tbFailIf(t, err != nil || len(summaries) != 1, "ListSessions: len=%d err=%v", len(summaries), err)
	tbFailIf(t, summaries[0].Provider != "openrouter" || summaries[0].LastContextTokens != 30000 || summaries[0].LastCacheTouchAt == "", "unexpected SessionSummary cache fields: %+v", summaries[0])
	m1, err := store.AppendMessage(ChatMessage{BotID: "dev", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "bot:dev", Text: "Reply 1", InputTokens: 500, OutputTokens: 40, CacheReadTokens: 12000, CacheWriteTokens: 2000})
	tbMust(t, err)
	u1, ok, err := store.UpdateMessageMeta(m1.ID, []string{"read_file"}, 120, 0.02, 500, 45)
	tbFailIf(t, err != nil || !ok, "UpdateMessageMeta 6-arg: ok=%v err=%v", ok, err)
	tbFailIf(t, u1.CacheReadTokens != 12000 || u1.CacheWriteTokens != 2000 || u1.OutputTokens != 45, "6-arg UpdateMessageMeta unexpectedly modified cache fields: %+v", u1)
	u2, ok, err := store.UpdateMessageMeta(m1.ID, []string{"read_file"}, 130, 0.03, 600, 50, 9000, 1500)
	tbFailIf(t, err != nil || !ok, "UpdateMessageMeta 8-arg: ok=%v err=%v", ok, err)
	tbFailIf(t, u2.CacheReadTokens != 9000 || u2.CacheWriteTokens != 1500, "8-arg UpdateMessageMeta did not update cache fields: %+v", u2)
}
func TestRecentContextMessages(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	s1, err := store.EnsureActiveSession("alpha", "claude", "sonnet")
	tbMust(t, err)
	seed := []ChatMessage{{BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "user", From: "user", Text: "msg-1"}, {BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "internal", From: "bot:alpha", Text: "internal trace"}, {BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "assistant", From: "bot:alpha", Text: "msg-2", Tools: []string{"grep"}}, {BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "system", From: "system", Text: "Session rotated"}, {BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "stage", From: "stage", Text: "file.go"}, {BotID: "alpha", SessionID: s1.ID, Turn: 1, Role: "assistant", From: "bot:alpha", Text: "   "}, {BotID: "other", SessionID: "ses_other", Turn: 1, Role: "user", From: "user", Text: "other-bot"}}
	for _, m := range seed {
		tbMust(t, tbDrop1(store.AppendMessage(m)))
	}
	_, _, err = store.ArchiveActive("alpha", "reset", "", "")
	tbMust(t, err)
	s2, err := store.EnsureActiveSession("alpha", "claude", "sonnet")
	tbMust(t, err)
	more := []ChatMessage{{BotID: "alpha", SessionID: s2.ID, Turn: 1, Role: "bot_in", From: "bot:beta", Text: "msg-3"}, {BotID: "alpha", SessionID: s2.ID, Turn: 1, Role: "bot_out", From: "bot:alpha", To: "bot:beta", Text: "msg-4"}}
	for _, m := range more {
		tbMust(t, tbDrop1(store.AppendMessage(m)))
	}
	empty, err := store.RecentContextMessages("alpha", 0)
	tbFailIf(t, err != nil || len(empty) != 0, "limit=0: len=%d err=%v", len(empty), err)
	recent := tbVal(store.RecentContextMessages("alpha", 3))(t)
	tbFailIf(t, len(recent) != 3, "expected 3 messages, got %d: %+v", len(recent), recent)
	wantTexts := []string{"msg-2", "msg-3", "msg-4"}
	for i, want := range wantTexts {
		tbFailIf(t, recent[i].Text != want, "recent[%d].Text = %q, want %q", i, recent[i].Text, want)
	}
	tbFailIf(t, recent[0].SessionID != s1.ID || len(recent[0].Tools) != 1 || recent[0].Tools[0] != "grep", "expected tools and session preserved on recent[0]: %+v", recent[0])
	tbFailIf(t, recent[1].From != "bot:beta" || recent[2].To != "bot:beta" || recent[2].SessionID != s2.ID, "expected sender/recipient/session preserved across sessions: %+v", recent)
}
func TestSearchHistoryFTSLikeAndFilters(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	s1, err := store.EnsureActiveSession("dev", "pi", "openrouter/claude")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.RecordTurnDetail(s1.ID, TurnRecordUpdate{RuntimeSessionID: "rt-old", IncrementTurn: true})))
	_, _, err = store.ArchiveActive("dev", "reset", "", "")
	tbMust(t, err)
	s2, err := store.EnsureActiveSession("dev", "pi", "openrouter/claude")
	tbMust(t, err)
	msgs := []ChatMessage{{BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "user", From: "user", Text: "Decided to deploy kubernetes cluster with nginx ingress controller on port 8443", CreatedAt: "2026-10-01T10:00:00Z"}, {BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "internal", From: "bot:dev", Text: "internal scratchpad mentioning kubernetes secret token", CreatedAt: "2026-10-01T10:00:05Z"}, {BotID: "dev", SessionID: s1.ID, Turn: 2, Role: "assistant", From: "bot:dev", Text: "Updated k8 config and verified kubernetes rollout succeeded cleanly", Tools: []string{"shell"}, CreatedAt: "2026-10-02T12:00:00Z"}, {BotID: "dev", SessionID: s2.ID, Turn: 1, Role: "assistant", From: "bot:dev", Text: "Current kubernetes status is green across all worker nodes", CreatedAt: "2026-10-05T15:00:00Z"}, {BotID: "private-bot", SessionID: "ses_priv", Turn: 1, Role: "user", From: "user", Text: "Private kubernetes credentials should stay excluded", CreatedAt: "2026-10-06T09:00:00Z"}}
	for _, m := range msgs {
		tbMust(t, tbDrop1(store.AppendMessage(m)))
	}
	res := tbVal(store.SearchHistory(HistorySearchOptions{Query: "kubernetes", BotID: "dev", Limit: 2}))(t, "SearchHistory FTS failed: %v")
	tbFailIf(t, res.Total != 3 || res.Returned != 2 || !res.HasMore, "unexpected pagination totals: %+v", res)
	tbFailIf(t, res.Hits[0].SessionID != s2.ID || res.Hits[1].SessionID != s1.ID || len(res.Hits[1].Tools) != 1, "unexpected hit ordering or metadata: %+v", res.Hits)
	wild := tbVal(store.SearchHistory(HistorySearchOptions{Query: "kubernetes", BotID: "*", ExcludedBotIDs: []string{"private-bot"}}))(t, "SearchHistory wildcard failed: %v")
	tbFailIf(t, wild.Total != 3, "expected private-bot excluded, got total=%d", wild.Total)
	byRuntime := tbVal(store.SearchHistory(HistorySearchOptions{Query: "kubernetes", BotID: "dev", SessionID: "rt-old"}))(t, "SearchHistory by runtime session failed: %v")
	tbFailIf(t, byRuntime.Total != 2, "expected 2 hits in s1 via runtime ID, got %d", byRuntime.Total)
	windowed := tbVal(store.SearchHistory(HistorySearchOptions{Query: "kubernetes", BotID: "dev", After: "2026-10-02T00:00:00Z", Before: "2026-10-05T00:00:00Z"}))(t, "SearchHistory windowed failed: %v")
	tbFailIf(t, windowed.Total != 1 || windowed.Hits[0].Turn != 2, "unexpected windowed hits: %+v", windowed)
	shortRes := tbVal(store.SearchHistory(HistorySearchOptions{Query: "k8", BotID: "dev"}))(t, "SearchHistory short LIKE fallback failed: %v")
	tbFailIf(t, shortRes.Total != 1 || !strings.Contains(shortRes.Hits[0].Excerpt, "k8"), "unexpected short query result: %+v", shortRes)
}
func TestCacheWindowProfileAndObservationCRUDAndPruning(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	keyA, keyB := "pi::openrouter::anthropic/claude-sonnet-4-5", "pi::anthropic::claude-sonnet-4-5"
	tbMustf(t, store.UpsertCacheWindowProfile(CacheWindowProfile{ProfileKey: keyA, Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5", Status: "probed", LowerBoundSec: 285, UpperBoundSec: 315, EstimatedTTLSec: 300, Confidence: 0.92, SampleCount: 7, LastProbedAt: "2026-11-28T20:00:00Z", LastObservedAt: "2026-11-28T20:05:00Z", UpdatedAt: "2026-11-28T20:05:00Z"}), "UpsertCacheWindowProfile A: %v")
	tbMustf(t, store.UpsertCacheWindowProfile(CacheWindowProfile{ProfileKey: keyB, Harness: "pi", Provider: "anthropic", Model: "claude-sonnet-4-5", Status: "learning", LowerBoundSec: 240, EstimatedTTLSec: 300, Confidence: 0.5, SampleCount: 2, UpdatedAt: "2026-11-28T20:10:00Z"}), "UpsertCacheWindowProfile B: %v")
	gotA, ok, err := store.GetCacheWindowProfile(keyA)
	tbFailIf(t, err != nil || !ok, "GetCacheWindowProfile A: ok=%v err=%v", ok, err)
	tbFailIf(t, gotA.EstimatedTTLSec != 300 || gotA.LowerBoundSec != 285 || gotA.UpperBoundSec != 315 || gotA.Status != "probed", "unexpected profile A: %+v", gotA)
	list, err := store.ListCacheWindowProfiles()
	tbFailIf(t, err != nil || len(list) != 2, "ListCacheWindowProfiles: len=%d err=%v", len(list), err)
	tbFailIf(t, list[0].ProfileKey != keyB, "expected profiles ordered by updated_at DESC, got %+v", list)
	totalInsert, obsBaseTime := MaxCacheWindowObservationsPerProfile+15, time.Date(2026, 11, 28, 20, 0, 0, 0, time.UTC)
	for i := 1; i <= totalInsert; i++ {
		_, err := store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: keyA, Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5", Source: "passive", IdleSec: i, Hit: i%2 == 0, ContextTokens: 10000 + i, CacheReadTokens: 8000, CacheWriteTokens: 500, CreatedAt: obsBaseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339)})
		tbFailIf(t, err != nil, "AppendCacheWindowObservation %d: %v", i, err)
	}
	for i := 1; i <= 2; i++ {
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: keyB, Harness: "pi", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "probe", IdleSec: 120 * i, Hit: true})))
	}
	obsA, err := store.ListCacheWindowObservations(keyA, 0)
	tbMust(t, err)
	tbFailIf(t, len(obsA) != MaxCacheWindowObservationsPerProfile, "expected %d pruned observations for keyA, got %d", MaxCacheWindowObservationsPerProfile, len(obsA))
	if obsA[0].IdleSec != totalInsert || obsA[len(obsA)-1].IdleSec != 16 {
		t.Fatalf("expected newest %d observations (%d..16), got first=%d last=%d", MaxCacheWindowObservationsPerProfile, totalInsert, obsA[0].IdleSec, obsA[len(obsA)-1].IdleSec)
	}
	obsB, err := store.ListCacheWindowObservations(keyB, 10)
	tbFailIf(t, err != nil || len(obsB) != 2, "expected 2 observations for keyB, got len=%d err=%v", len(obsB), err)
	tbMustf(t, store.DeleteCacheWindowProfile(keyA), "DeleteCacheWindowProfile A: %v")
	if _, ok, err := store.GetCacheWindowProfile(keyA); err != nil || ok {
		t.Fatalf("expected profile A deleted, got ok=%v err=%v", ok, err)
	}
	obsAAfter, err := store.ListCacheWindowObservations(keyA, 10)
	tbFailIf(t, err != nil || len(obsAAfter) != 0, "expected observations for keyA deleted too, got len=%d err=%v", len(obsAAfter), err)
}
