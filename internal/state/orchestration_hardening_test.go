package state

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOrchestrationHardeningLegacyDBMigrations(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	dsn, err := sqliteDSN(dbPath)
	if err != nil {
		t.Fatalf("sqliteDSN: %v", err)
	}
	rawDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	// Create minimal legacy tables missing the new hardening columns/tables.
	legacyDDL := `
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
		CREATE TABLE messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			msg_uid TEXT NOT NULL UNIQUE,
			session_id TEXT NOT NULL DEFAULT '',
			bot_id TEXT NOT NULL,
			turn INTEGER NOT NULL DEFAULT 0,
			role TEXT NOT NULL,
			sender TEXT NOT NULL DEFAULT '',
			recipient TEXT NOT NULL DEFAULT '',
			text TEXT NOT NULL,
			tools_json TEXT NOT NULL DEFAULT '[]',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		);
		CREATE TABLE harness_bindings (
			owner_kind TEXT NOT NULL,
			owner_id TEXT NOT NULL,
			harness TEXT NOT NULL,
			runtime_session_id TEXT NOT NULL DEFAULT '',
			last_synced_seq INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			last_cache_touch_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (owner_kind, owner_id, harness)
		);
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
		VALUES ('ses_legacy_1', 'dev', 'rt_1', 'claude', 'claude-sonnet-4-6', 'active', 'Legacy', 2, 0.1, '2026-12-10T10:00:00.000000000Z', '2026-12-10T10:05:00.000000000Z', '');
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, created_at)
		VALUES ('msg_legacy_1', 'ses_legacy_1', 'dev', 1, 'assistant', 'hello legacy', '2026-12-10T10:01:00.000000000Z');
		INSERT INTO harness_bindings(owner_kind, owner_id, harness, runtime_session_id, last_synced_seq, last_model, updated_at)
		VALUES ('session', 'ses_legacy_1', 'claude', 'rt_1', 1, 'claude-sonnet-4-6', '2026-12-10T10:05:00.000000000Z');
	`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("exec legacy DDL: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore on legacy DB: %v", err)
	}
	defer st.Close()

	// Verify existing rows survive migration with default values for new columns.
	sess, ok := st.GetSessionByID("ses_legacy_1")
	if !ok {
		t.Fatal("expected legacy session to be readable after migration")
	}
	if sess.OwnerHost != "" {
		t.Fatalf("expected empty default owner_host, got %q", sess.OwnerHost)
	}

	msg, ok, err := st.GetMessageByUID("msg_legacy_1")
	if err != nil || !ok {
		t.Fatalf("expected legacy message readable: ok=%v err=%v", ok, err)
	}
	if msg.ColdReason != ColdReasonNone {
		t.Fatalf("expected empty default cold_reason, got %q", msg.ColdReason)
	}

	binding, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, "ses_legacy_1", "claude")
	if err != nil || !ok {
		t.Fatalf("expected legacy harness_binding readable: ok=%v err=%v", ok, err)
	}
	if binding.HostID != "" || binding.LastColdReason != ColdReasonNone || binding.CompactFailures != 0 {
		t.Fatalf("unexpected default binding fields: %+v", binding)
	}

	// Verify new tables and index exist.
	var idxName string
	if err := st.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_turn_outbox_session'`).Scan(&idxName); err != nil {
		t.Fatalf("expected idx_turn_outbox_session index to exist: %v", err)
	}
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{BotID: "dev", Token: "tok_abc"}); err != nil {
		t.Fatalf("UpsertBotScopedToken after migration: %v", err)
	}
}

func TestBotScopedTokensCRUD(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, ok, err := st.GetBotScopedToken("missing"); err != nil || ok {
		t.Fatalf("expected missing token not found, got ok=%v err=%v", ok, err)
	}
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{BotID: "", Token: "tok"}); err == nil {
		t.Fatal("expected error for empty bot_id")
	}
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{BotID: "alpha", Token: ""}); err == nil {
		t.Fatal("expected error for empty token")
	}

	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{
		BotID:     "beta",
		Token:     "secret-beta-1",
		CreatedAt: "2026-12-15T01:00:00Z",
	}); err != nil {
		t.Fatalf("upsert beta: %v", err)
	}
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{
		BotID:     "alpha",
		Token:     "secret-alpha-1",
		TokenHash: "custom-hash-alpha",
	}); err != nil {
		t.Fatalf("upsert alpha: %v", err)
	}

	beta, ok, err := st.GetBotScopedToken("beta")
	if err != nil || !ok {
		t.Fatalf("get beta: ok=%v err=%v", ok, err)
	}
	if beta.Token != "secret-beta-1" || len(beta.TokenHash) != 64 {
		t.Fatalf("unexpected beta record: %+v", beta)
	}
	origCreated := beta.CreatedAt

	// Update preserves created_at.
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{
		BotID: "beta",
		Token: "secret-beta-2",
	}); err != nil {
		t.Fatalf("update beta: %v", err)
	}
	beta2, ok, err := st.GetBotScopedToken("beta")
	if err != nil || !ok {
		t.Fatalf("get beta2: ok=%v err=%v", ok, err)
	}
	if beta2.Token != "secret-beta-2" || beta2.TokenHash == beta.TokenHash || beta2.CreatedAt != origCreated {
		t.Fatalf("expected updated token/hash and preserved created_at=%q, got %+v", origCreated, beta2)
	}

	list, err := st.ListBotScopedTokens()
	if err != nil {
		t.Fatalf("ListBotScopedTokens: %v", err)
	}
	if len(list) != 2 || list[0].BotID != "alpha" || list[1].BotID != "beta" {
		t.Fatalf("unexpected token list: %+v", list)
	}

	if err := st.DeleteBotScopedToken("alpha"); err != nil {
		t.Fatalf("DeleteBotScopedToken: %v", err)
	}
	if _, ok, err := st.GetBotScopedToken("alpha"); err != nil || ok {
		t.Fatalf("expected alpha deleted, got ok=%v err=%v", ok, err)
	}
}

func TestHarnessBindingsWatermarksCompactAndColdReason(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("dev", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}

	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:              HarnessBindingOwnerSession,
		OwnerID:                sess.ID,
		Harness:                "claude",
		RuntimeSessionID:       "rt_claude_1",
		LastSyncedSeq:          42,
		LastProvider:           "anthropic",
		LastModel:              "claude-sonnet-4-6",
		LastContextTokens:      64000,
		InjectedProjectTarget:  "proj-alpha",
		InjectedProjectDigest:  "sha256:aaa",
		InjectedProjectsDigest: "sha256:bbb",
		LastColdReason:         ColdReasonNewSession,
	}); err != nil {
		t.Fatalf("UpsertHarnessBinding: %v", err)
	}

	b, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "claude")
	if err != nil || !ok {
		t.Fatalf("GetHarnessBinding: ok=%v err=%v", ok, err)
	}
	if b.HostID == "" || b.HostID != st.HostID() {
		t.Fatalf("expected HostID=%q, got %q", st.HostID(), b.HostID)
	}
	if b.InjectedProjectTarget != "proj-alpha" || b.InjectedProjectDigest != "sha256:aaa" || b.InjectedProjectsDigest != "sha256:bbb" || b.LastColdReason != ColdReasonNewSession {
		t.Fatalf("unexpected watermark fields: %+v", b)
	}

	// Compact outcome: low gain success, then failure, then normal success.
	if err := st.RecordHarnessCompactOutcome(HarnessBindingOwnerSession, sess.ID, "claude", 5, "2026-12-15T10:00:00Z", 48000, false, true); err != nil {
		t.Fatalf("compact low-gain: %v", err)
	}
	b, _, _ = st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "claude")
	if b.LastCompactTurn != 5 || b.LastCompactAfterTokens != 48000 || b.CompactLowGain != 1 || b.CompactFailures != 0 {
		t.Fatalf("unexpected compact low-gain state: %+v", b)
	}

	if err := st.RecordHarnessCompactOutcome(HarnessBindingOwnerSession, sess.ID, "claude", 6, "2026-12-15T10:05:00Z", 0, true, false); err != nil {
		t.Fatalf("compact failure: %v", err)
	}
	b, _, _ = st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "claude")
	if b.CompactFailures != 1 || b.LastCompactTurn != 6 || b.LastCompactAfterTokens != 48000 {
		t.Fatalf("unexpected compact failure state: %+v", b)
	}

	if err := st.RecordHarnessCompactOutcome(HarnessBindingOwnerSession, sess.ID, "claude", 8, "2026-12-15T10:10:00Z", 22000, false, false); err != nil {
		t.Fatalf("compact success: %v", err)
	}
	b, _, _ = st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "claude")
	if b.CompactFailures != 0 || b.CompactLowGain != 0 || b.LastCompactTurn != 8 || b.LastCompactAfterTokens != 22000 {
		t.Fatalf("unexpected compact reset state: %+v", b)
	}

	// ClearSessionHarnessRuntimeWithReason resets runtime, watermarks, compact fields, and records reason + host.
	if err := st.ClearSessionHarnessRuntimeWithReason(sess.ID, "claude", ColdReasonContextOverflowReset); err != nil {
		t.Fatalf("ClearSessionHarnessRuntimeWithReason: %v", err)
	}
	b, ok, err = st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "claude")
	if err != nil || !ok {
		t.Fatalf("GetHarnessBinding after clear: ok=%v err=%v", ok, err)
	}
	if b.RuntimeSessionID != "" || b.LastSyncedSeq != 0 || b.InjectedProjectTarget != "" || b.InjectedProjectDigest != "" || b.InjectedProjectsDigest != "" || b.LastCompactTurn != 0 || b.LastCompactAt != "" || b.LastCompactAfterTokens != 0 || b.CompactFailures != 0 || b.CompactLowGain != 0 {
		t.Fatalf("expected runtime/watermark/compact fields reset, got %+v", b)
	}
	if b.LastColdReason != ColdReasonContextOverflowReset || b.HostID != st.HostID() {
		t.Fatalf("expected last_cold_reason=%q and host_id=%q, got %+v", ColdReasonContextOverflowReset, st.HostID(), b)
	}

	// ConsumePendingColdReason consumes once.
	gotReason, err := st.ConsumePendingColdReason("dev", sess.ID)
	if err != nil || gotReason != ColdReasonNone {
		t.Fatalf("expected empty pending cold reason, got %q err=%v", gotReason, err)
	}
	if err := st.SetPendingColdReason("dev", sess.ID, ColdReasonPoolEnvDigestChanged); err != nil {
		t.Fatal(err)
	}
	gotReason, err = st.ConsumePendingColdReason("dev", sess.ID)
	if err != nil || gotReason != ColdReasonPoolEnvDigestChanged {
		t.Fatalf("expected %q, got %q err=%v", ColdReasonPoolEnvDigestChanged, gotReason, err)
	}
	gotReason, err = st.ConsumePendingColdReason("dev", sess.ID)
	if err != nil || gotReason != ColdReasonNone {
		t.Fatalf("expected second consume to return none, got %q err=%v", gotReason, err)
	}
}

func TestCommitTurnOutcomeAtomicityAndRollback(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("coder", "codex", "gpt-5.4")
	if err != nil {
		t.Fatal(err)
	}
	userMsg, err := st.AppendMessage(ChatMessage{
		ID:        "msg_u1",
		BotID:     "coder",
		SessionID: sess.ID,
		Turn:      1,
		Role:      "user",
		Text:      "implement hardening",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertContextRotation(ContextRotationRecord{
		ID:                "rot_pending_1",
		BotID:             "coder",
		OldSessionID:      "ses_prev",
		NewSessionID:      sess.ID,
		Harness:           "codex",
		Reason:            "cache_expired",
		PrevContextTokens: 120000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:         "rr_1",
		BotID:      "coder",
		RoutineID:  "nightly",
		Status:     "ok",
		Delivery:   "receipt",
		StartedAt:  "2026-12-15T09:00:00.000000000Z",
		FinishedAt: "2026-12-15T09:01:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:         "rr_2",
		BotID:      "coder",
		RoutineID:  "nightly2",
		Status:     "ok",
		Delivery:   "receipt",
		StartedAt:  "2026-12-15T09:02:00.000000000Z",
		FinishedAt: "2026-12-15T09:03:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertInFlightRun(InFlightRun{
		RunID:     "run_1",
		OwnerKind: InFlightOwnerBot,
		OwnerID:   "coder",
		BotID:     "coder",
		SessionID: sess.ID,
		Status:    InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}

	_, verBefore := st.BotMessageVersion("coder")

	// Rollback test: invalid binding (empty Harness) should roll back ALL steps.
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		TurnUpdate: &TurnRecordUpdate{
			RuntimeSessionID: "rt_bad",
			ContextTokens:    30000,
			IncrementTurn:    true,
		},
		UpdateTurnMetaID: userMsg.ID,
		UpdateTurnMeta: &MessageTurnMeta{
			DurationMs: 500,
			ColdReason: ColdReasonNewSession,
		},
		AppendMessages: []ChatMessage{{
			ID:        "msg_rollback_a1",
			BotID:     "coder",
			SessionID: sess.ID,
			Turn:      1,
			Role:      "assistant",
			Text:      "should roll back",
		}},
		InjectedReceiptIDs: []string{"rr_1"},
		Binding: &HarnessBinding{
			OwnerKind: HarnessBindingOwnerSession,
			OwnerID:   sess.ID,
			Harness:   "", // invalid -> forces rollback
		},
		DeleteInFlightRunID: "run_1",
		EmitOutboxKind:      "turn_completed",
	})
	if err == nil {
		t.Fatal("expected CommitTurnOutcome to fail on invalid binding")
	}

	// Verify rollback left everything untouched.
	afterRB, _ := st.GetSessionByID(sess.ID)
	if afterRB.TurnCount != 0 || afterRB.RuntimeSessionID != "" {
		t.Fatalf("expected session rolled back, got %+v", afterRB)
	}
	if _, exists, _ := st.GetMessageByUID("msg_rollback_a1"); exists {
		t.Fatal("expected appended message rolled back")
	}
	if _, verAfterRB := st.BotMessageVersion("coder"); verAfterRB != verBefore {
		t.Fatalf("expected message version unchanged on rollback (%d vs %d)", verAfterRB, verBefore)
	}
	var outboxCnt int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM turn_outbox`).Scan(&outboxCnt); err != nil || outboxCnt != 0 {
		t.Fatalf("expected 0 outbox rows after rollback, got %d err=%v", outboxCnt, err)
	}
	var inflightCnt int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM inflight_runs WHERE run_id = 'run_1'`).Scan(&inflightCnt); err != nil || inflightCnt != 1 {
		t.Fatalf("expected inflight run preserved after rollback, got %d err=%v", inflightCnt, err)
	}

	// Happy path commit covering (a)-(h).
	hitRate := 0.85
	res, err := st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		TurnUpdate: &TurnRecordUpdate{
			RuntimeSessionID: "rt_codex_1",
			Harness:          "codex",
			Provider:         "openai",
			Model:            "gpt-5.4",
			CostUSD:          0.042,
			InputTokens:      1000,
			CacheReadTokens:  20000,
			ContextTokens:    24000,
			IncrementTurn:    true,
		},
		UpdateTurnMetaID: userMsg.ID,
		UpdateTurnMeta: &MessageTurnMeta{
			DurationMs:   1234,
			CacheHitRate: &hitRate,
			ColdReason:   ColdReasonAutoRotated,
		},
		AppendMessages: []ChatMessage{{
			ID:         "msg_a1",
			BotID:      "coder",
			SessionID:  sess.ID,
			Turn:       1,
			Role:       "assistant",
			Text:       "hardening complete",
			ColdReason: ColdReasonAutoRotated,
		}},
		CompleteRotationNewSessionID: sess.ID,
		CompleteRotationActualTokens: 24000,
		InsertRotation: &ContextRotationRecord{
			ID:                "rot_next_1",
			BotID:             "coder",
			OldSessionID:      sess.ID,
			NewSessionID:      "ses_next",
			Harness:           "codex",
			Reason:            "manual",
			PrevContextTokens: 24000,
		},
		InjectedReceiptIDs: []string{"rr_1"},
		Binding: &HarnessBinding{
			OwnerKind:             HarnessBindingOwnerSession,
			OwnerID:               sess.ID,
			Harness:               "codex",
			RuntimeSessionID:      "rt_codex_1",
			LastModel:             "gpt-5.4",
			InjectedProjectTarget: "proj-1",
			LastColdReason:        ColdReasonAutoRotated,
		},
		AdvanceBindingSeq:   true,
		DeferHandoffSync:    false,
		ArchiveAfterTurn:    true,
		ArchiveStatus:       "reset",
		ArchiveHandoffNote:  "reset after turn",
		DeleteInFlightRunID: "run_1",
		EmitOutboxKind:      "turn_completed",
		EmitOutboxPayload:   `{"turn":1}`,
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome happy path: %v", err)
	}
	if res.Session == nil || res.Session.TurnCount != 1 || res.Session.OwnerHost != st.HostID() {
		t.Fatalf("unexpected result session: %+v", res.Session)
	}
	if res.UpdatedMessage == nil || res.UpdatedMessage.ColdReason != ColdReasonAutoRotated {
		t.Fatalf("unexpected updated message: %+v", res.UpdatedMessage)
	}
	if len(res.AppendedMessages) != 1 || res.AppendedMessages[0].ColdReason != ColdReasonAutoRotated {
		t.Fatalf("unexpected appended messages: %+v", res.AppendedMessages)
	}
	if res.CompletedRotation == nil || res.CompletedRotation.SavedTokens != 96000 {
		t.Fatalf("unexpected completed rotation: %+v", res.CompletedRotation)
	}
	if res.InsertedRotation == nil || res.InsertedRotation.ID != "rot_next_1" {
		t.Fatalf("unexpected inserted rotation: %+v", res.InsertedRotation)
	}
	if res.ArchivedSession == nil || res.ArchivedSession.Status != "reset" {
		t.Fatalf("unexpected archived session: %+v", res.ArchivedSession)
	}
	if res.OutboxSeq <= 0 {
		t.Fatalf("expected positive outbox seq, got %d", res.OutboxSeq)
	}

	// Verify binding LastSyncedSeq advanced to latest message seq.
	latestSeq, err := st.LatestSessionMessageSeq(sess.ID)
	if err != nil || latestSeq == 0 {
		t.Fatalf("LatestSessionMessageSeq: %d err=%v", latestSeq, err)
	}
	b, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, sess.ID, "codex")
	if err != nil || !ok || b.LastSyncedSeq != latestSeq {
		t.Fatalf("expected binding LastSyncedSeq=%d, got ok=%v err=%v b=%+v", latestSeq, ok, err, b)
	}

	// Verify inflight run deleted, rr_1 injected, rr_2 dismissed, outbox written, version bumped.
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM inflight_runs WHERE run_id = 'run_1'`).Scan(&inflightCnt); err != nil || inflightCnt != 0 {
		t.Fatalf("expected inflight run deleted, got %d err=%v", inflightCnt, err)
	}
	var rr1Inj, rr2Inj string
	_ = st.DB().QueryRow(`SELECT injected_at FROM routine_runs WHERE id = 'rr_1'`).Scan(&rr1Inj)
	_ = st.DB().QueryRow(`SELECT injected_at FROM routine_runs WHERE id = 'rr_2'`).Scan(&rr2Inj)
	if rr1Inj == "" || rr1Inj == "dismissed" || rr2Inj != "dismissed" {
		t.Fatalf("unexpected receipt states: rr1=%q rr2=%q", rr1Inj, rr2Inj)
	}
	if _, verAfter := st.BotMessageVersion("coder"); verAfter <= verBefore {
		t.Fatalf("expected message version bumped after commit: before=%d after=%d", verBefore, verAfter)
	}
}

func TestCommitTurnOutcomeCompactedPreservesPendingReceipts(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, status := range []string{"compacted", "cache_rotated"} {
		botID := "bot_" + status
		sess, err := st.EnsureActiveSession(botID, "claude", "claude-sonnet-4-6")
		if err != nil {
			t.Fatalf("EnsureActiveSession(%s): %v", status, err)
		}
		if _, err := st.RecordRoutineRun(RoutineRun{
			ID: "rr_" + status, BotID: botID, RoutineID: "r1", RoutineName: "Daily",
			Status: "ok", Delivery: "receipt", Output: "ok", FinishedAt: "2026-12-31T01:00:00Z",
		}); err != nil {
			t.Fatalf("RecordRoutineRun(%s): %v", status, err)
		}
		if _, err := st.CreateBotTask(BotTask{
			ID: "tsk_" + status, BotID: botID, Prompt: "bg job", Delivery: "receipt",
			Status: TaskStatusCompleted, Output: "done", FinishedAt: "2026-12-31T01:01:00Z",
		}); err != nil {
			t.Fatalf("CreateBotTask(%s): %v", status, err)
		}

		res, err := st.CommitTurnOutcome(TurnOutcomeCommit{
			BotID:              botID,
			SessionID:          sess.ID,
			ArchiveAfterTurn:   true,
			ArchiveStatus:      status,
			ArchiveHandoffNote: "handoff",
		})
		if err != nil {
			t.Fatalf("CommitTurnOutcome(%s): %v", status, err)
		}
		if res.ArchivedSession == nil || res.ArchivedSession.Status != status {
			t.Fatalf("expected archived status=%q, got %+v", status, res.ArchivedSession)
		}

		var rrInj, taskInj string
		_ = st.DB().QueryRow(`SELECT injected_at FROM routine_runs WHERE id = ?`, "rr_"+status).Scan(&rrInj)
		_ = st.DB().QueryRow(`SELECT injected_at FROM bot_tasks WHERE id = ?`, "tsk_"+status).Scan(&taskInj)
		if rrInj != "" || taskInj != "" {
			t.Fatalf("status=%q must preserve pending receipts, got routine=%q task=%q", status, rrInj, taskInj)
		}
	}

	// Explicit "cleared" archive still dismisses pending receipts.
	clearedSess, err := st.EnsureActiveSession("bot_cleared", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID: "rr_cleared", BotID: "bot_cleared", RoutineID: "r1", RoutineName: "Daily",
		Status: "ok", Delivery: "receipt", Output: "ok", FinishedAt: "2026-12-31T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:            "bot_cleared",
		SessionID:        clearedSess.ID,
		ArchiveAfterTurn: true,
		ArchiveStatus:    "cleared",
	}); err != nil {
		t.Fatal(err)
	}
	var clearedInj string
	_ = st.DB().QueryRow(`SELECT injected_at FROM routine_runs WHERE id = 'rr_cleared'`).Scan(&clearedInj)
	if clearedInj != "dismissed" {
		t.Fatalf("expected cleared status to dismiss pending receipt, got %q", clearedInj)
	}
}

func TestHostAuthoritativeImportAndReconcile(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. OwnerHost stamped on local session creation and turn writes.
	localSess, err := st.EnsureActiveSession("pebble", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if localSess.OwnerHost == "" || localSess.OwnerHost != st.HostID() {
		t.Fatalf("expected OwnerHost=%q on EnsureActiveSession, got %q", st.HostID(), localSess.OwnerHost)
	}
	localSess, err = st.RecordTurnDetail(localSess.ID, TurnRecordUpdate{
		RuntimeSessionID: "rt_local_warm",
		Harness:          "claude",
		Model:            "claude-sonnet-4-6",
		TouchAt:          "2026-12-15T10:00:00.000000000Z",
		IncrementTurn:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          localSess.ID,
		Harness:          "claude",
		RuntimeSessionID: "rt_local_warm",
		LastModel:        "claude-sonnet-4-6",
	}); err != nil {
		t.Fatal(err)
	}

	// Verify ExportSessionsSince includes OwnerHost.
	exported, _, err := st.ExportSessionsSince("", 10)
	if err != nil || len(exported) != 1 || exported[0].OwnerHost != st.HostID() {
		t.Fatalf("expected exported OwnerHost=%q, got %+v err=%v", st.HostID(), exported, err)
	}

	// 2. Remote "superseded" must NOT blindly archive a warm local active session.
	if _, err := st.ImportSessions([]SyncSessionRow{{
		ID:           localSess.ID,
		BotID:        "pebble",
		Status:       "superseded",
		CreatedAt:    localSess.CreatedAt,
		LastActiveAt: "2026-12-15T10:00:00.000000000Z",
		EndedAt:      "2026-12-15T10:05:00.000000000Z",
		TurnCount:    1,
		OwnerHost:    "remote-host",
	}}); err != nil {
		t.Fatal(err)
	}
	cur, ok := st.Get("pebble")
	if !ok || cur.ID != localSess.ID || cur.Status != "active" {
		t.Fatalf("expected warm local session to reject blind remote superseded, got ok=%v cur=%+v", ok, cur)
	}

	// 3. Warm tie-breaker: equal turn_count > 0 and equal last_active_at prefers localWarm over cold remote.
	if _, err := st.ImportSessions([]SyncSessionRow{{
		ID:           "zzz_remote_same_ts",
		BotID:        "pebble",
		Status:       "active",
		CreatedAt:    "2026-12-15T09:59:00.000000000Z",
		LastActiveAt: "2026-12-15T10:00:00.000000000Z",
		TurnCount:    1,
		OwnerHost:    "remote-host",
	}}); err != nil {
		t.Fatal(err)
	}
	cur, ok = st.Get("pebble")
	if !ok || cur.ID != localSess.ID {
		t.Fatalf("expected warm local session %q to beat cold remote on tie, got %+v", localSess.ID, cur)
	}

	// 4. In-flight protection: running inflight_runs protects local session from BOTH
	// explicit remote reset AND a strictly newer remote active session.
	if err := st.UpsertInFlightRun(InFlightRun{
		RunID:     "run_active_1",
		OwnerKind: InFlightOwnerBot,
		OwnerID:   "pebble",
		BotID:     "pebble",
		SessionID: localSess.ID,
		Status:    InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportSessions([]SyncSessionRow{
		{
			ID:           localSess.ID,
			BotID:        "pebble",
			Status:       "reset",
			CreatedAt:    localSess.CreatedAt,
			LastActiveAt: "2026-12-15T10:00:00.000000000Z",
			EndedAt:      "2026-12-15T10:20:00.000000000Z",
			TurnCount:    1,
			OwnerHost:    "remote-host",
		},
		{
			ID:           "ses_remote_newer_while_inflight",
			BotID:        "pebble",
			Status:       "active",
			CreatedAt:    "2026-12-15T10:20:00.000000000Z",
			LastActiveAt: "2026-12-15T10:25:00.000000000Z",
			TurnCount:    5,
			OwnerHost:    "remote-host",
		},
	}); err != nil {
		t.Fatal(err)
	}
	cur, ok = st.Get("pebble")
	if !ok || cur.ID != localSess.ID {
		t.Fatalf("expected in-flight local session %q to remain active winner, got %+v", localSess.ID, cur)
	}

	// 5. Once in-flight completes, a strictly newer remote active session supersedes the
	// warm local loser, preserves the loser's harness_bindings, and sets cross_host_superseded.
	if err := st.DeleteInFlightRun("run_active_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportSessions([]SyncSessionRow{{
		ID:           "ses_remote_winner",
		BotID:        "pebble",
		Status:       "active",
		CreatedAt:    "2026-12-15T10:30:00.000000000Z",
		LastActiveAt: "2026-12-15T10:35:00.000000000Z",
		TurnCount:    2,
		OwnerHost:    "remote-host",
	}}); err != nil {
		t.Fatal(err)
	}
	cur, ok = st.Get("pebble")
	if !ok || cur.ID != "ses_remote_winner" {
		t.Fatalf("expected strictly newer remote session to win, got %+v", cur)
	}
	loserRec, ok := st.GetSessionByID(localSess.ID)
	if !ok || loserRec.Status != "superseded" {
		t.Fatalf("expected local warm loser superseded, got ok=%v rec=%+v", ok, loserRec)
	}
	loserBinding, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, localSess.ID, "claude")
	if err != nil || !ok || loserBinding.RuntimeSessionID != "rt_local_warm" {
		t.Fatalf("expected loser harness_bindings kept intact, got ok=%v err=%v b=%+v", ok, err, loserBinding)
	}
	reason, err := st.ConsumePendingColdReason("pebble", "ses_remote_winner")
	if err != nil || reason != ColdReasonCrossHostSuperseded {
		t.Fatalf("expected pending cold reason %q, got %q err=%v", ColdReasonCrossHostSuperseded, reason, err)
	}

	// 6. Explicit remote archival ("reset") IS honored on a warm local session when NOT in-flight.
	localSess2, err := st.EnsureActiveSession("ops", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordTurnDetail(localSess2.ID, TurnRecordUpdate{
		RuntimeSessionID: "rt_ops_warm",
		TouchAt:          "2026-12-15T11:00:00.000000000Z",
		IncrementTurn:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportSessions([]SyncSessionRow{{
		ID:           localSess2.ID,
		BotID:        "ops",
		Status:       "reset",
		CreatedAt:    localSess2.CreatedAt,
		LastActiveAt: "2026-12-15T11:00:00.000000000Z",
		EndedAt:      "2026-12-15T11:05:00.000000000Z",
		TurnCount:    1,
		OwnerHost:    "remote-host",
	}}); err != nil {
		t.Fatal(err)
	}
	opsAfter, _ := st.GetSessionByID(localSess2.ID)
	if opsAfter.Status != "reset" {
		t.Fatalf("expected explicit remote reset honored when not in-flight, got %+v", opsAfter)
	}
}

func TestMessageColdReasonPersistenceAndSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src, err := NewStore(filepath.Join(dir, "src", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := NewStore(filepath.Join(dir, "dst", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	appended, err := src.AppendMessage(ChatMessage{
		ID:         "msg_cold_1",
		BotID:      "dev",
		SessionID:  "ses_1",
		Turn:       1,
		Role:       "assistant",
		Text:       "started cold",
		ColdReason: ColdReasonProviderTTLExpired,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := src.GetMessageByUID(appended.ID)
	if err != nil || !ok || got.ColdReason != ColdReasonProviderTTLExpired {
		t.Fatalf("expected cold_reason persisted, got ok=%v err=%v msg=%+v", ok, err, got)
	}

	// Updating turn meta with empty ColdReason must preserve existing ColdReason.
	updated, ok, err := src.UpdateMessageTurnMeta(appended.ID, MessageTurnMeta{DurationMs: 250})
	if err != nil || !ok || updated.ColdReason != ColdReasonProviderTTLExpired {
		t.Fatalf("expected empty meta ColdReason to preserve existing, got %+v", updated)
	}

	// Updating turn meta with non-empty ColdReason overwrites it.
	updated, ok, err = src.UpdateMessageTurnMeta(appended.ID, MessageTurnMeta{DurationMs: 300, ColdReason: ColdReasonResumeFailedFallback})
	if err != nil || !ok || updated.ColdReason != ColdReasonResumeFailedFallback {
		t.Fatalf("expected updated ColdReason=%q, got %+v", ColdReasonResumeFailedFallback, updated)
	}

	// Sync to destination store preserves ColdReason.
	exported, _, err := src.ExportMessagesSince(0, 100)
	if err != nil || len(exported) != 1 || exported[0].ColdReason != ColdReasonResumeFailedFallback {
		t.Fatalf("unexpected exported messages: %+v err=%v", exported, err)
	}
	if _, err := dst.ImportMessagesDetailed(exported); err != nil {
		t.Fatal(err)
	}
	gotDst, ok, err := dst.GetMessageByUID(appended.ID)
	if err != nil || !ok || gotDst.ColdReason != ColdReasonResumeFailedFallback {
		t.Fatalf("expected synced ColdReason=%q, got ok=%v err=%v msg=%+v", ColdReasonResumeFailedFallback, ok, err, gotDst)
	}
}
