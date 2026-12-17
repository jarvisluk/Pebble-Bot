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
	tbMust(t, err)
	defer st.Close()
	for i := 0; i < 200; i++ {
		role := "user"
		zzSet(i%2 == 1, &role, "assistant")
		tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "alpha", SessionID: "sess_1", Turn: i/2 + 1, Role: role, From: "web", Text: fmt.Sprintf("message body %d", i)})))
	}
	checkPlan := func(name, query string, args ...any) string {
		t.Helper()
		rows, err := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
		tbFailIf(t, err != nil, "%s explain: %v", name, err)
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			tbMust(t, rows.Scan(&id, &parent, &notused, &detail))
			lines = append(lines, detail)
		}
		plan := strings.Join(lines, " | ")
		tbFailIf(t, strings.Contains(strings.ToUpper(plan), "USE TEMP B-TREE FOR ORDER BY"), "%s unexpectedly used TEMP B-TREE FOR ORDER BY: %s", name, plan)
		return plan
	}
	planList := checkPlan(
		"ListMessages",
		`
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE bot_id = ? AND role != 'internal'
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`,
		"alpha", 200,
	)
	tbFailIf(t, !strings.Contains(planList, "idx_messages_bot_created"), "ListMessages plan did not use idx_messages_bot_created: %s", planList)
	planRecall := checkPlan(
		"RecallSession",
		`
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE session_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`,
		"sess_1", 20,
	)
	tbFailIf(t, !strings.Contains(planRecall, "idx_messages_session_created"), "RecallSession plan did not use idx_messages_session_created: %s", planRecall)
}
func TestStartupMigrationsOneTimeMetaMarkers(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st := tbVal(NewStore(dbPath))(t)
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "alpha", SessionID: "s1", Turn: 1, Role: "user", Text: "hi"})))
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{ID: "rr_1", BotID: "alpha", RoutineID: "r1", StartedAt: "2026-12-14T00:00:00Z", FinishedAt: "2026-12-14T00:00:01Z"})))
	_ = st.Close()
	st2 := tbVal(NewStore(dbPath))(t)
	defer st2.Close()
	for _, key := range []string{metaKeyMigrationMessagesNormTS, metaKeyMigrationRoutinesNormTS, metaKeyMigrationBackfillReadAt, metaKeyMigrationRepairNonModelCacheHitRate} {
		if got := st2.GetMeta(key); got != "1" {
			t.Fatalf("expected meta marker %s=1, got %q", key, got)
		}
	}
}
func TestRepairNonModelZeroCacheHitRateMigration(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	now := "2026-12-14T00:00:00.000000000Z"
	if _, err := st.DB().Exec(
		`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, cache_read_tokens, cache_write_tokens, context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_user_corrupt', 's1', 'alpha', 2, 'user', 'hello', 0, 0, 0, 0, 0, ?),
			('m_asst_real_zero', 's1', 'alpha', 2, 'assistant', 'cold miss', 5000, 0, 5000, 5000, 0, ?)
	`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	tbMust(t, tbDrop1(st.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationRepairNonModelCacheHitRate)))
	_ = st.Close()
	st2 := tbVal(NewStore(dbPath))(t)
	defer st2.Close()
	var userRate, asstRate float64
	tbMust(t, st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_user_corrupt'`).Scan(&userRate))
	tbMust(t, st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_asst_real_zero'`).Scan(&asstRate))
	tbFailIf(t, userRate != -1, "expected corrupted user cache_hit_rate repaired to -1, got %v", userRate)
	tbFailIf(t, asstRate != 0, "expected real assistant 0.0 cache_hit_rate preserved, got %v", asstRate)
}
func TestRepairUnmeasuredZeroCacheHitRateMigration(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	now := "2026-12-14T00:00:00.000000000Z"
	if _, err := st.DB().Exec(
		`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_legacy_asst_zero', 's1', 'alpha', 2, 'assistant', 'legacy sync', 29436, 0, 0, 0, 0, 0, ?),
			('m_legacy_reply_zero', 's1', 'alpha', 2, 'agent_reply', 'legacy reply', 0, 0, 0, 0, 0, 0, ?),
			('m_real_asst_zero', 's1', 'alpha', 3, 'assistant', 'real cold miss', 41942, 0, 0, 41942, 41942, 0, ?)
	`,
		now, now, now,
	); err != nil {
		t.Fatal(err)
	}
	tbMust(t, tbDrop1(st.DB().Exec(`DELETE FROM meta WHERE key = ?`, metaKeyMigrationRepairUnmeasuredCacheHitRate)))
	_ = st.Close()
	st2 := tbVal(NewStore(dbPath))(t)
	defer st2.Close()
	var legacyAsst, legacyReply, realAsst float64
	tbMust(t, st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_legacy_asst_zero'`).Scan(&legacyAsst))
	tbMust(t, st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_legacy_reply_zero'`).Scan(&legacyReply))
	tbMust(t, st2.DB().QueryRow(`SELECT cache_hit_rate FROM messages WHERE msg_uid = 'm_real_asst_zero'`).Scan(&realAsst))
	tbFailIf(t, legacyAsst != -1, "expected legacy synced assistant 0.0 without context/cache telemetry repaired to -1, got %v", legacyAsst)
	tbFailIf(t, legacyReply != -1, "expected legacy synced agent_reply 0.0 without telemetry repaired to -1, got %v", legacyReply)
	tbFailIf(t, realAsst != 0, "expected real assistant 0.0 miss with context_tokens>0 preserved, got %v", realAsst)
}
func TestBatchTaskPlacementAndDeliveries(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "hub.db")))(t)
	defer st.Close()
	tbMust(t, tbDrop1(st.AppendBotTaskEvent("t1", "alpha", "placement", map[string]any{"mode": "local_same_peer", "reason": "first"})))
	tbMust(t, tbDrop1(st.AppendBotTaskEvent("t1", "alpha", "placement", map[string]any{"mode": "remote_same_peer", "reason": "second"})))
	tbMust(t, tbDrop1(st.AppendBotTaskEvent("t2", "alpha", "status", map[string]any{"status": "running"})))
	got := tbVal(st.GetLatestBotTaskEventsByType([]string{"t1", "t2", "t3"}, "placement"))(t)
	tbFailIf(t, len(got) != 1, "expected 1 placement event, got %d", len(got))
	pm, _ := got["t1"].Payload.(map[string]any)
	tbFailIf(t, pm["reason"] != "second", "expected latest placement event reason=second, got %+v", pm)
	for i := 0; i < 3; i++ {
		tbMust(t, tbDrop1(st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t1", Source: "web", PayloadJSON: fmt.Sprintf(`{"text":"m%d"}`, i)})))
	}
	tbMust(t, tbDrop1(st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t2", Source: "web", Status: DeliveryStatusAcked, PayloadJSON: `{"text":"done"}`})))
	delivMap := tbVal(st.ListPendingDeliveriesBatch(DeliveryTargetTask, []string{"t1", "t2", "t3"}, 2))(t)
	if len(delivMap["t1"]) != 2 {
		t.Fatalf("expected perTargetLimit=2 for t1, got %d", len(delivMap["t1"]))
	}
	tbFailIf(t, len(delivMap["t2"]) != 0 || len(delivMap["t3"]) != 0, "expected 0 pending for t2/t3, got %+v", delivMap)
}
func TestHasAnyConversationFastQuery(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "hub.db")))(t)
	defer st.Close()
	tbFailNowIf(t, st.HasAnyConversation(), "empty store should have no conversation")
	tbMust(t, tbDrop1(st.EnsureActiveSession("alpha", "mock", "m1")))
	tbFailNowIf(t, st.HasAnyConversation(), "zero-turn active session should not count as conversation")
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "alpha", Role: "internal", Text: "wake"})))
	tbFailNowIf(t, st.HasAnyConversation(), "internal-only message should not count as conversation")
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "alpha", Role: "user", Text: "hello"})))
	tbFailNowIf(t, !st.HasAnyConversation(), "expected HasAnyConversation=true after user message")
}
func BenchmarkListMessagesIndexed(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	for i := 0; i < 5000; i++ {
		role := "user"
		zzSet(i%2 == 1, &role, "assistant")
		tbMust(b, tbDrop1(st.AppendMessage(ChatMessage{BotID: "bench_bot", SessionID: "sess_bench", Turn: i/2 + 1, Role: role, From: "web", Text: fmt.Sprintf("benchmark chat message payload #%d with realistic length content", i)})))
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		msgs, err := st.ListMessages("bench_bot", 200)
		tbFailIf(b, err != nil || len(msgs) != 200, "ListMessages failed: len=%d err=%v", len(msgs), err)
	}
}

func TestR6IndexesAndColdStartCaches(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "alpha", SessionID: "s1", Turn: 1, Role: "user", Text: "hello"})))
	tbMust(t, tbDrop1(st.CreateBotTask(BotTask{ID: "t1", BotID: "alpha", Kind: "worker", RippleID: "rip1", Alias: "m1", Status: "running"})))
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{ID: "rr1", BotID: "alpha", RoutineID: "r1", Status: "ok", SlotKey: "slot-1", StartedAt: "2026-12-18T00:00:00.000000000Z", FinishedAt: "2026-12-18T00:00:01.000000000Z"})))
	tbMust(t, tbDrop1(st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t1", Source: "web", Priority: 10, PayloadJSON: `{"text":"hi"}`})))
	_ = st.Close()

	st2, err := NewStore(dbPath)
	tbMust(t, err)
	defer st2.Close()

	explain := func(name, query string, args ...any) string {
		t.Helper()
		rows, qErr := st2.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
		tbFailIf(t, qErr != nil, "%s explain: %v", name, qErr)
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			tbMust(t, rows.Scan(&id, &parent, &notused, &detail))
			lines = append(lines, detail)
		}
		return strings.Join(lines, " | ")
	}

	planSlot := explain("HasCompletedRoutineSlotKey", `SELECT 1 FROM routine_runs WHERE slot_key = ? AND status IN ('ok', 'silent') LIMIT 1`, "slot-1")
	tbFailIf(t, !strings.Contains(planSlot, "idx_routine_runs_slot_key"), "expected idx_routine_runs_slot_key, got: %s", planSlot)

	planRipple := explain("ListRippleMembers", `SELECT `+botTaskSelectCols+` FROM bot_tasks WHERE ripple_id = ? ORDER BY created_at ASC`, "rip1")
	tbFailIf(t, !strings.Contains(planRipple, "idx_bot_tasks_ripple"), "expected idx_bot_tasks_ripple, got: %s", planRipple)
	tbFailIf(t, strings.Contains(strings.ToUpper(planRipple), "USE TEMP B-TREE FOR ORDER BY"), "ListRippleMembers used TEMP B-TREE: %s", planRipple)

	planDeliv := explain("ListPendingDeliveries", `SELECT `+agentDeliverySelectCols+` FROM agent_deliveries WHERE target_kind = ? AND target_id = ? AND status = 'pending' ORDER BY priority ASC, id ASC LIMIT ?`, DeliveryTargetTask, "t1", 10)
	tbFailIf(t, !strings.Contains(planDeliv, "idx_agent_deliveries_target_prio"), "expected idx_agent_deliveries_target_prio, got: %s", planDeliv)
	tbFailIf(t, strings.Contains(strings.ToUpper(planDeliv), "USE TEMP B-TREE FOR ORDER BY"), "ListPendingDeliveries used TEMP B-TREE: %s", planDeliv)

	// Cold-start cache should populate even when BotMessageVersion / taskVer start at 0,
	// and invalidate immediately on subsequent writes.
	msgs1, err := st2.ListMessages("alpha", 50)
	tbMust(t, err)
	tbFailIf(t, len(msgs1) != 1, "expected 1 cold-start message, got %d", len(msgs1))
	st2.msgCacheMu.RLock()
	_, msgCached := st2.msgListCache[msgListCacheKey{botID: "alpha", limit: 50}]
	st2.msgCacheMu.RUnlock()
	tbFailIf(t, !msgCached, "expected cold-start ListMessages to populate msgListCache")

	tbMust(t, tbDrop1(st2.AppendMessage(ChatMessage{BotID: "alpha", SessionID: "s1", Turn: 2, Role: "assistant", Text: "world"})))
	msgs2, err := st2.ListMessages("alpha", 50)
	tbMust(t, err)
	tbFailIf(t, len(msgs2) != 2, "expected cache invalidation after AppendMessage, got %d", len(msgs2))

	tasks1, err := st2.ListBotTasks("alpha", TaskListFilter{Limit: 50})
	tbMust(t, err)
	tbFailIf(t, len(tasks1) != 1, "expected 1 cold-start task, got %d", len(tasks1))
	st2.taskCacheMu.RLock()
	_, taskCached := st2.taskListCache[taskListCacheKey{botID: "alpha", limit: 50}]
	st2.taskCacheMu.RUnlock()
	tbFailIf(t, !taskCached, "expected cold-start ListBotTasks to populate taskListCache")

	tbMust(t, tbDrop1(st2.CreateBotTask(BotTask{ID: "t2", BotID: "alpha", Kind: "worker", Status: "queued"})))
	tasks2, err := st2.ListBotTasks("alpha", TaskListFilter{Limit: 50})
	tbMust(t, err)
	tbFailIf(t, len(tasks2) != 2, "expected cache invalidation after CreateBotTask, got %d", len(tasks2))
}
