package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestListMessagesUsesIndexNoTempBTree(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for i := 0; i < 200; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := st.AppendMessage(ChatMessage{
			BotID:     "alpha",
			SessionID: "sess_1",
			Turn:      i/2 + 1,
			Role:      role,
			From:      "web",
			Text:      fmt.Sprintf("message body %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	checkPlan := func(name, query string, args ...any) string {
		t.Helper()
		rows, err := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatalf("%s explain: %v", name, err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, detail)
		}
		plan := strings.Join(lines, " | ")
		if strings.Contains(strings.ToUpper(plan), "USE TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("%s unexpectedly used TEMP B-TREE FOR ORDER BY: %s", name, plan)
		}
		return plan
	}

	planList := checkPlan("ListMessages", `
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE bot_id = ? AND role != 'internal'
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, "alpha", 200)
	if !strings.Contains(planList, "idx_messages_bot_created") {
		t.Fatalf("ListMessages plan did not use idx_messages_bot_created: %s", planList)
	}

	planRecall := checkPlan("RecallSession", `
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE session_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, "sess_1", 20)
	if !strings.Contains(planRecall, "idx_messages_session_created") {
		t.Fatalf("RecallSession plan did not use idx_messages_session_created: %s", planRecall)
	}
}

func TestStartupMigrationsOneTimeMetaMarkers(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(ChatMessage{
		BotID:     "alpha",
		SessionID: "s1",
		Turn:      1,
		Role:      "user",
		Text:      "hi",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:         "rr_1",
		BotID:      "alpha",
		RoutineID:  "r1",
		StartedAt:  "2026-12-14T00:00:00Z",
		FinishedAt: "2026-12-14T00:00:01Z",
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	st2, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	for _, key := range []string{
		metaKeyMigrationMessagesNormTS,
		metaKeyMigrationRoutinesNormTS,
		metaKeyMigrationBackfillReadAt,
		metaKeyMigrationRepairNonModelCacheHitRate,
	} {
		if got := st2.GetMeta(key); got != "1" {
			t.Fatalf("expected meta marker %s=1, got %q", key, got)
		}
	}
}

func TestRepairNonModelZeroCacheHitRateMigration(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-12-14T00:00:00.000000000Z"
	// Simulate pre-fix synced rows: non-model row with corrupted 0.0, and a real assistant miss with 0.0 + tokens.
	if _, err := st.DB().Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, cache_read_tokens, cache_write_tokens, context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_user_corrupt', 's1', 'alpha', 2, 'user', 'hello', 0, 0, 0, 0, 0, ?),
			('m_asst_real_zero', 's1', 'alpha', 2, 'assistant', 'cold miss', 5000, 0, 5000, 5000, 0, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	// Clear the migration marker so reopen runs the repair migration.
	if _, err := st.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationRepairNonModelCacheHitRate); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	st2, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	var userRate, asstRate float64
	if err := st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_user_corrupt'`).Scan(&userRate); err != nil {
		t.Fatal(err)
	}
	if err := st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_asst_real_zero'`).Scan(&asstRate); err != nil {
		t.Fatal(err)
	}
	if userRate != -1 {
		t.Fatalf("expected corrupted user cache_hit_rate repaired to -1, got %v", userRate)
	}
	if asstRate != 0 {
		t.Fatalf("expected real assistant 0.0 cache_hit_rate preserved, got %v", asstRate)
	}
}

func TestRepairUnmeasuredZeroCacheHitRateMigration(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-12-14T00:00:00.000000000Z"
	// Simulate pre-fix legacy-peer synced rows:
	// - assistant with input_tokens > 0 but zero context/cache telemetry and defaulted 0.0
	// - agent_reply with zero tokens and defaulted 0.0
	// - real assistant 0.0% cache miss with context_tokens > 0
	if _, err := st.DB().Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_legacy_asst_zero', 's1', 'alpha', 2, 'assistant', 'legacy sync', 29436, 0, 0, 0, 0, 0, ?),
			('m_legacy_reply_zero', 's1', 'alpha', 2, 'agent_reply', 'legacy reply', 0, 0, 0, 0, 0, 0, ?),
			('m_real_asst_zero', 's1', 'alpha', 3, 'assistant', 'real cold miss', 41942, 0, 0, 41942, 41942, 0, ?)
	`, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationRepairUnmeasuredCacheHitRate); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	st2, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	var legacyAsst, legacyReply, realAsst float64
	if err := st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_legacy_asst_zero'`).Scan(&legacyAsst); err != nil {
		t.Fatal(err)
	}
	if err := st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_legacy_reply_zero'`).Scan(&legacyReply); err != nil {
		t.Fatal(err)
	}
	if err := st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_real_asst_zero'`).Scan(&realAsst); err != nil {
		t.Fatal(err)
	}
	if legacyAsst != -1 {
		t.Fatalf("expected legacy synced assistant 0.0 without context/cache telemetry repaired to -1, got %v", legacyAsst)
	}
	if legacyReply != -1 {
		t.Fatalf("expected legacy synced agent_reply 0.0 without telemetry repaired to -1, got %v", legacyReply)
	}
	if realAsst != 0 {
		t.Fatalf("expected real assistant 0.0 miss with context_tokens>0 preserved, got %v", realAsst)
	}
}

func TestBatchTaskPlacementAndDeliveries(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.AppendBotTaskEvent("t1", "alpha", "placement", map[string]any{"mode": "local_same_peer", "reason": "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendBotTaskEvent("t1", "alpha", "placement", map[string]any{"mode": "remote_same_peer", "reason": "second"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendBotTaskEvent("t2", "alpha", "status", map[string]any{"status": "running"}); err != nil {
		t.Fatal(err)
	}

	got, err := st.GetLatestBotTaskEventsByType([]string{"t1", "t2", "t3"}, "placement")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 placement event, got %d", len(got))
	}
	pm, _ := got["t1"].Payload.(map[string]any)
	if pm["reason"] != "second" {
		t.Fatalf("expected latest placement event reason=second, got %+v", pm)
	}

	for i := 0; i < 3; i++ {
		if _, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetTask,
			TargetID:    "t1",
			Source:      "web",
			PayloadJSON: fmt.Sprintf(`{"text":"m%d"}`, i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{
		TargetKind:  DeliveryTargetTask,
		TargetID:    "t2",
		Source:      "web",
		Status:      DeliveryStatusAcked,
		PayloadJSON: `{"text":"done"}`,
	}); err != nil {
		t.Fatal(err)
	}

	delivMap, err := st.ListPendingDeliveriesBatch(DeliveryTargetTask, []string{"t1", "t2", "t3"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(delivMap["t1"]) != 2 {
		t.Fatalf("expected perTargetLimit=2 for t1, got %d", len(delivMap["t1"]))
	}
	if len(delivMap["t2"]) != 0 || len(delivMap["t3"]) != 0 {
		t.Fatalf("expected 0 pending for t2/t3, got %+v", delivMap)
	}
}

func TestHasAnyConversationFastQuery(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if st.HasAnyConversation() {
		t.Fatal("empty store should have no conversation")
	}
	if _, err := st.EnsureActiveSession("alpha", "mock", "m1"); err != nil {
		t.Fatal(err)
	}
	if st.HasAnyConversation() {
		t.Fatal("zero-turn active session should not count as conversation")
	}
	if _, err := st.AppendMessage(ChatMessage{BotID: "alpha", Role: "internal", Text: "wake"}); err != nil {
		t.Fatal(err)
	}
	if st.HasAnyConversation() {
		t.Fatal("internal-only message should not count as conversation")
	}
	if _, err := st.AppendMessage(ChatMessage{BotID: "alpha", Role: "user", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if !st.HasAnyConversation() {
		t.Fatal("expected HasAnyConversation=true after user message")
	}
}

func BenchmarkListMessagesIndexed(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	for i := 0; i < 5000; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := st.AppendMessage(ChatMessage{
			BotID:     "bench_bot",
			SessionID: "sess_bench",
			Turn:      i/2 + 1,
			Role:      role,
			From:      "web",
			Text:      fmt.Sprintf("benchmark chat message payload #%d with realistic length content", i),
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		msgs, err := st.ListMessages("bench_bot", 200)
		if err != nil || len(msgs) != 200 {
			b.Fatalf("ListMessages failed: len=%d err=%v", len(msgs), err)
		}
	}
}
