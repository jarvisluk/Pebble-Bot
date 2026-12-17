package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedBenchmarkHistoryStore(b *testing.B, count int) (*Store, string) {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "bench_hub.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	sess, err := st.EnsureActiveSession("bot1", "claude", "sonnet")
	if err != nil {
		b.Fatalf("EnsureActiveSession: %v", err)
	}

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, tools_json, created_at)
		VALUES (?, ?, 'bot1', ?, 'assistant', 'bot1', 'user', ?, '["shell"]', ?)
	`)
	if err != nil {
		b.Fatalf("prepare insert: %v", err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var targetUID string
	for i := range count {
		uid := fmt.Sprintf("msg_bench_%05d", i)
		text := fmt.Sprintf("Turn %d completed task execution with telemetry metrics and diagnostics payload for shard %d.", i, i%97)
		if i == count-1 {
			targetUID = uid
			text = "Final verification deployment marker needle_perf_target completed successfully."
		}
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(uid, sess.ID, i+1, text, ts); err != nil {
			b.Fatalf("insert msg %d: %v", i, err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	return st, targetUID
}

func BenchmarkHistorySearchAfterTurnMetaUpdate(b *testing.B) {
	const msgCount = 5000

	b.Run("InPlaceUpdate_5000Msgs", func(b *testing.B) {
		st, targetUID := seedBenchmarkHistoryStore(b, msgCount)
		defer func() { _ = st.Close() }()

		// Warm the in-memory trigram index once.
		if res, err := st.SearchHistory(HistorySearchOptions{Query: "needle_perf_target", BotID: "bot1"}); err != nil || res.Total != 1 {
			b.Fatalf("warm SearchHistory failed: res=%+v err=%v", res, err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if _, ok, err := st.UpdateMessageTurnMeta(targetUID, MessageTurnMeta{
				Tools:      []string{"shell", "read_file"},
				DurationMs: int64(100 + i),
			}); err != nil || !ok {
				b.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
			}
			res, err := st.SearchHistory(HistorySearchOptions{Query: "needle_perf_target", BotID: "bot1"})
			if err != nil || res.Total != 1 {
				b.Fatalf("SearchHistory: res=%+v err=%v", res, err)
			}
		}
	})

	b.Run("FullReloadBaseline_5000Msgs", func(b *testing.B) {
		st, targetUID := seedBenchmarkHistoryStore(b, msgCount)
		defer func() { _ = st.Close() }()

		if res, err := st.SearchHistory(HistorySearchOptions{Query: "needle_perf_target", BotID: "bot1"}); err != nil || res.Total != 1 {
			b.Fatalf("warm SearchHistory failed: res=%+v err=%v", res, err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if _, ok, err := st.UpdateMessageTurnMeta(targetUID, MessageTurnMeta{
				Tools:      []string{"shell", "read_file"},
				DurationMs: int64(100 + i),
			}); err != nil || !ok {
				b.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
			}
			// Simulate legacy full-table invalidation after turn meta update.
			st.invalidateHistoryIndex()
			res, err := st.SearchHistory(HistorySearchOptions{Query: "needle_perf_target", BotID: "bot1"})
			if err != nil || res.Total != 1 {
				b.Fatalf("SearchHistory: res=%+v err=%v", res, err)
			}
		}
	})
}
