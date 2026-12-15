package state

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestHarnessBindingsCRUDAndOwnerKinds(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	tbFailNowIf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerID: "s1", Harness: "codex"}) == nil, "expected error for missing owner_kind")
	tbFailNowIf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, Harness: "codex"}) == nil, "expected error for missing owner_id")
	tbFailNowIf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: "s1"}) == nil, "expected error for missing harness")
	tbMustf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: "owner-1", Harness: "codex", RuntimeSessionID: "rt_codex_1", LastSyncedSeq: 12, LastModel: "gpt-5.4", LastCacheTouchAt: "2026-12-01T10:00:00Z"}), "UpsertHarnessBinding session/codex: %v")
	tbMustf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: "owner-1", Harness: "claude", RuntimeSessionID: "rt_claude_1", LastSyncedSeq: 18, LastModel: "sonnet", LastCacheTouchAt: "2026-12-01T10:05:00Z"}), "UpsertHarnessBinding session/claude: %v")
	tbMustf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerTask, OwnerID: "owner-1", Harness: "codex", RuntimeSessionID: "rt_task_codex", LastSyncedSeq: 4, LastModel: "o3"}), "UpsertHarnessBinding task/codex: %v")
	got, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, "owner-1", "codex")
	tbFailIf(t, err != nil || !ok, "GetHarnessBinding session/codex: ok=%v err=%v", ok, err)
	tbFailIf(t, got.RuntimeSessionID != "rt_codex_1" || got.LastSyncedSeq != 12 || got.LastModel != "gpt-5.4" || got.UpdatedAt == "", "unexpected session/codex binding: %+v", got)
	gotTask, ok, err := store.GetHarnessBinding(HarnessBindingOwnerTask, "owner-1", "codex")
	tbFailIf(t, err != nil || !ok || gotTask.RuntimeSessionID != "rt_task_codex" || gotTask.LastSyncedSeq != 4, "unexpected task/codex binding: ok=%v err=%v b=%+v", ok, err, gotTask)
	list, err := store.ListHarnessBindings(HarnessBindingOwnerSession, "owner-1")
	tbFailIf(t, err != nil || len(list) != 2 || list[0].Harness != "claude" || list[1].Harness != "codex", "unexpected ListHarnessBindings result: err=%v list=%+v", err, list)
	tbMustf(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: "owner-1", Harness: "codex", RuntimeSessionID: "", LastSyncedSeq: 0, LastModel: "gpt-5.4-mini"}), "UpsertHarnessBinding update: %v")
	gotUpdated, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, "owner-1", "codex")
	tbFailIf(t, err != nil || !ok || gotUpdated.RuntimeSessionID != "" || gotUpdated.LastSyncedSeq != 0 || gotUpdated.LastModel != "gpt-5.4-mini", "expected updated codex binding, got ok=%v err=%v b=%+v", ok, err, gotUpdated)
	tbMustf(t, store.DeleteHarnessBinding(HarnessBindingOwnerSession, "owner-1", "codex"), "DeleteHarnessBinding: %v")
	if _, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, "owner-1", "codex"); err != nil || ok {
		t.Fatalf("expected codex binding deleted, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, "owner-1", "claude"); err != nil || !ok {
		t.Fatalf("expected claude binding still present, got ok=%v err=%v", ok, err)
	}
	tbMustf(t, store.DeleteHarnessBindingsByOwner(HarnessBindingOwnerSession, "owner-1"), "DeleteHarnessBindingsByOwner: %v")
	if rem, err := store.ListHarnessBindings(HarnessBindingOwnerSession, "owner-1"); err != nil || len(rem) != 0 {
		t.Fatalf("expected 0 session bindings after DeleteByOwner, got err=%v rem=%+v", err, rem)
	}
	if gotTaskAfter, ok, err := store.GetHarnessBinding(HarnessBindingOwnerTask, "owner-1", "codex"); err != nil || !ok || gotTaskAfter.RuntimeSessionID != "rt_task_codex" {
		t.Fatalf("expected task binding untouched, got ok=%v err=%v b=%+v", ok, err, gotTaskAfter)
	}
}
func TestOpenSQLiteMigratesExistingDBWithHarnessBindings(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	legacy, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	_, err = legacy.Exec(`
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY,
			bot_id TEXT NOT NULL,
			runtime_session_id TEXT NOT NULL DEFAULT '',
			harness TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active',
			title TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			handoff_note TEXT NOT NULL DEFAULT '',
			turn_count INTEGER NOT NULL DEFAULT 0,
			total_cost_usd REAL NOT NULL DEFAULT 0,
			last_input_tokens INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			last_active_at TEXT NOT NULL,
			ended_at TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, turn_count, created_at, last_active_at)
		VALUES ('ses_legacy_1', 'dev', 'rt_legacy_codex', 'codex', 'o3', 'active', 2, '2026-11-01T00:00:00Z', '2026-11-01T00:05:00Z');
	`)
	if err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	_ = legacy.Close()
	store, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "NewStore on legacy DB failed: %v", err)
	var tableName string
	if err := store.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='harness_bindings'`).Scan(&tableName); err != nil {
		_ = store.Close()
		t.Fatalf("expected harness_bindings table migrated onto existing DB: %v", err)
	}
	switched, existed, err := store.SwitchActiveSessionHarness("dev", "codex", "claude", "sonnet")
	if err != nil || !existed {
		_ = store.Close()
		t.Fatalf("SwitchActiveSessionHarness on legacy session: existed=%v err=%v", existed, err)
	}
	if switched.ID != "ses_legacy_1" || switched.Harness != "claude" || switched.RuntimeSessionID != "" || switched.TurnCount != 2 {
		_ = store.Close()
		t.Fatalf("unexpected switched legacy session: %+v", switched)
	}
	_ = store.Close()
	reopened, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "reopen NewStore failed: %v", err)
	defer reopened.Close()
	b, ok, err := reopened.GetHarnessBinding(HarnessBindingOwnerSession, "ses_legacy_1", "codex")
	tbFailIf(t, err != nil || !ok || b.RuntimeSessionID != "rt_legacy_codex" || b.LastModel != "o3", "expected preserved legacy codex binding after reopen, got ok=%v err=%v b=%+v", ok, err, b)
}
func TestSwitchActiveSessionHarnessAndZeroTurnBounce(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer store.Close()
	s1, err := store.EnsureActiveSession("dev", "codex", "gpt-5.4")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "user", From: "web", Text: "turn 1"})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "agent_reply", From: "bot:dev", Text: "reply 1"})))
	tbMust(t, tbDrop1(store.RecordTurnDetail(s1.ID, TurnRecordUpdate{RuntimeSessionID: "rt_codex_1", Harness: "codex", Model: "gpt-5.4", IncrementTurn: true})))
	seqAfter1, err := store.LatestSessionMessageSeq(s1.ID)
	tbFailIf(t, err != nil || seqAfter1 <= 0, "LatestSessionMessageSeq: seq=%d err=%v", seqAfter1, err)
	sw1, ok, err := store.SwitchActiveSessionHarness("dev", "codex", "claude", "sonnet")
	tbFailIf(t, err != nil || !ok, "SwitchActiveSessionHarness codex->claude: ok=%v err=%v", ok, err)
	tbLazyF(t, sw1.ID != s1.ID || sw1.Harness != "claude" || sw1.Model != "sonnet" || sw1.RuntimeSessionID != "" || store.ArchivedCount("dev") != 0, "unexpected sw1: %+v archived=%d", func() []any { return []any{sw1, store.ArchivedCount("dev")} })
	if found, ok := store.GetSessionByID("rt_codex_1"); !ok || found.ID != s1.ID {
		t.Fatalf("expected GetSessionByID(rt_codex_1) to resolve to %s, got ok=%v rec=%+v", s1.ID, ok, found)
	}
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 2, Role: "user", From: "web", Text: "turn 2"})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 2, Role: "agent_reply", From: "bot:dev", Text: "reply 2"})))
	tbMust(t, tbDrop1(store.RecordTurnDetail(s1.ID, TurnRecordUpdate{RuntimeSessionID: "rt_claude_1", Harness: "claude", Model: "sonnet", IncrementTurn: true})))
	seqAfter2, _ := store.LatestSessionMessageSeq(s1.ID)
	tbMust(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: s1.ID, Harness: "claude", RuntimeSessionID: "rt_claude_1", LastSyncedSeq: seqAfter2, LastModel: "sonnet"}))
	sw2, ok, err := store.SwitchActiveSessionHarness("dev", "claude", "codex", "gpt-5.4")
	tbFailIf(t, err != nil || !ok || sw2.ID != s1.ID || sw2.RuntimeSessionID != "rt_codex_1", "expected codex runtime restored on switch back, got ok=%v err=%v sw2=%+v", ok, err, sw2)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 3, Role: "user", From: "web", Text: "turn 3"})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 3, Role: "agent_reply", From: "bot:dev", Text: "reply 3"})))
	seqAfter3, _ := store.LatestSessionMessageSeq(s1.ID)
	tbMust(t, store.UpsertHarnessBinding(HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: s1.ID, Harness: "codex", RuntimeSessionID: "rt_codex_1", LastSyncedSeq: seqAfter3, LastModel: "gpt-5.4"}))
	tbMust(t, tbDrop2(store.SwitchActiveSessionHarness("dev", "codex", "claude", "sonnet")))
	tbMust(t, tbDrop2(store.SwitchActiveSessionHarness("dev", "claude", "codex", "gpt-5.4")))
	claudeB, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, s1.ID, "claude")
	tbFailIf(t, err != nil || !ok || claudeB.LastSyncedSeq != seqAfter2, "zero-turn bounce must preserve claude LastSyncedSeq=%d, got ok=%v err=%v b=%+v", seqAfter2, ok, err, claudeB)
	ensured, err := store.EnsureActiveSession("dev", "claude", "sonnet")
	tbLazyF(t, err != nil || ensured.ID != s1.ID || ensured.RuntimeSessionID != "rt_claude_1" || store.ArchivedCount("dev") != 0, "expected EnsureActiveSession to switch in place, got err=%v rec=%+v archived=%d", func() []any { return []any{err, ensured, store.ArchivedCount("dev")} })
	tbMustf(t, store.ClearSessionHarnessRuntime(s1.ID, "claude"), "ClearSessionHarnessRuntime: %v")
	activeAfterClear, ok := store.Get("dev")
	tbFailIf(t, !ok || activeAfterClear.RuntimeSessionID != "", "expected active session runtime cleared, got ok=%v rec=%+v", ok, activeAfterClear)
	claudeCleared, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, s1.ID, "claude")
	tbFailIf(t, err != nil || !ok || claudeCleared.RuntimeSessionID != "" || claudeCleared.LastSyncedSeq != 0, "expected claude binding cleared, got ok=%v err=%v b=%+v", ok, err, claudeCleared)
	codexStill, ok, err := store.GetHarnessBinding(HarnessBindingOwnerSession, s1.ID, "codex")
	tbFailIf(t, err != nil || !ok || codexStill.RuntimeSessionID != "rt_codex_1" || codexStill.LastSyncedSeq != seqAfter3, "expected codex binding untouched, got ok=%v err=%v b=%+v", ok, err, codexStill)
}
func TestSessionContextMessagesAfterSeqAndRecentScoped(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "hub.db")))(t)
	defer store.Close()
	s1 := tbVal(store.EnsureActiveSession("dev", "codex", "gpt-5.4"))(t)
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "user", From: "web", Text: "old pre-reset message"})
	_, _, _ = store.ArchiveActive("dev", "reset", "", "")
	s2 := tbVal(store.EnsureActiveSession("dev", "codex", "gpt-5.4"))(t)
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 1, Role: "user", From: "web", Text: "s2 turn 1 user"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 1, Role: "agent_reply", From: "bot:dev", Text: "s2 turn 1 reply"})
	seq1, _ := store.LatestSessionMessageSeq(s2.ID)
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 0, Role: "system", From: "system", Text: "Switched harness"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 2, Role: "user", From: "routine:daily", Text: "routine prompt"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 2, Role: "user", From: "web", Text: "s2 turn 2 user"})
	curUser, _ := store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 3, Role: "user", From: "web", Text: "s2 turn 3 current"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 4, Role: "user", From: "web", Text: "s2 turn 4 future queued"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Turn: 2, Role: "agent_reply", From: "bot:dev", Text: "s2 turn 2 reply"})
	delta := tbVal(store.SessionContextMessagesAfterSeq(s2.ID, seq1, curUser.ID))(t, "SessionContextMessagesAfterSeq: %v")
	tbFailIf(t, len(delta) != 2 || delta[0].Text != "s2 turn 2 user" || delta[1].Text != "s2 turn 2 reply", "expected only turn 2 user+reply in delta, got %+v", delta)
	recent := tbVal(store.RecentSessionContextMessagesBefore(s2.ID, 10, curUser.ID))(t, "RecentSessionContextMessagesBefore: %v")
	tbFailIf(t, len(recent) != 4, "expected 4 conversational messages in s2 before turn 3, got %d: %+v", len(recent), recent)
	for _, m := range recent {
		tbFailIf(t, m.Text == "old pre-reset message" || m.Text == "s2 turn 3 current" || m.Text == "s2 turn 4 future queued", "unexpected leaked message in session-scoped recent seed: %+v", m)
	}
}
