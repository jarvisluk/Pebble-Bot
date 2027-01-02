package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestHistoryIndexInPlaceUpdateNoRebuild(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	sess1, err := st.EnsureActiveSession("bot1", "claude", "sonnet")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	msg1, err := st.AppendMessage(ChatMessage{
		SessionID: sess1.ID,
		BotID:     "bot1",
		Turn:      1,
		Role:      "assistant",
		Text:      "deployment pipeline verification token alpha",
		Tools:     []string{"shell"},
	})
	if err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	// Warm the in-memory history index.
	res, err := st.SearchHistory(HistorySearchOptions{Query: "verification", BotID: "bot1"})
	if err != nil {
		t.Fatalf("SearchHistory initial: %v", err)
	}
	if res.Total != 1 || len(res.Hits) != 1 || !slices.Equal(res.Hits[0].Tools, []string{"shell"}) {
		t.Fatalf("unexpected initial search result: %+v", res)
	}

	st.histIdxMu.RLock()
	idxPtr := st.histIdx
	genBefore := st.histIdxGen
	st.histIdxMu.RUnlock()
	if idxPtr == nil {
		t.Fatalf("expected history index to be loaded")
	}

	// 1. UpdateMessageMeta must update tools in-place without invalidating index.
	if _, ok, err := st.UpdateMessageMeta(msg1.ID, []string{"shell", "git"}, 120, 0.01, 100, 50); err != nil || !ok {
		t.Fatalf("UpdateMessageMeta: ok=%v err=%v", ok, err)
	}
	st.histIdxMu.RLock()
	if st.histIdx != idxPtr || st.histIdxGen != genBefore {
		st.histIdxMu.RUnlock()
		t.Fatalf("UpdateMessageMeta invalidated history index")
	}
	st.histIdxMu.RUnlock()

	res, err = st.SearchHistory(HistorySearchOptions{Query: "verification", BotID: "bot1"})
	if err != nil {
		t.Fatalf("SearchHistory after UpdateMessageMeta: %v", err)
	}
	if len(res.Hits) != 1 || !slices.Equal(res.Hits[0].Tools, []string{"shell", "git"}) {
		t.Fatalf("expected updated tools [shell git], got %+v", res.Hits)
	}

	// 2. UpdateMessageTurnMeta must update tools in-place without invalidating index.
	if _, ok, err := st.UpdateMessageTurnMeta(msg1.ID, MessageTurnMeta{
		Tools:      []string{"read_file", "edit_file"},
		DurationMs: 250,
	}); err != nil || !ok {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	}
	st.histIdxMu.RLock()
	if st.histIdx != idxPtr || st.histIdxGen != genBefore {
		st.histIdxMu.RUnlock()
		t.Fatalf("UpdateMessageTurnMeta invalidated history index")
	}
	st.histIdxMu.RUnlock()

	res, err = st.SearchHistory(HistorySearchOptions{Query: "verification", BotID: "bot1"})
	if err != nil {
		t.Fatalf("SearchHistory after UpdateMessageTurnMeta: %v", err)
	}
	if len(res.Hits) != 1 || !slices.Equal(res.Hits[0].Tools, []string{"read_file", "edit_file"}) {
		t.Fatalf("expected updated tools [read_file edit_file], got %+v", res.Hits)
	}

	// 3. CommitTurnOutcome with UpdateTurnMetaID + AppendMessages must update in-place and append.
	commitRes, err := st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:            "bot1",
		SessionID:        sess1.ID,
		UpdateTurnMetaID: msg1.ID,
		UpdateTurnMeta: &MessageTurnMeta{
			Tools:      []string{"commit_tool"},
			DurationMs: 300,
		},
		AppendMessages: []ChatMessage{{
			SessionID: sess1.ID,
			BotID:     "bot1",
			Turn:      2,
			Role:      "assistant",
			Text:      "second turn verification token beta",
			Tools:     []string{"search"},
		}},
		EmitOutboxKind: "turn_done",
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}
	if commitRes.UpdatedMessage == nil || len(commitRes.AppendedMessages) != 1 {
		t.Fatalf("unexpected commit result: %+v", commitRes)
	}
	st.histIdxMu.RLock()
	if st.histIdx != idxPtr || st.histIdxGen != genBefore {
		st.histIdxMu.RUnlock()
		t.Fatalf("CommitTurnOutcome invalidated history index")
	}
	st.histIdxMu.RUnlock()

	res, err = st.SearchHistory(HistorySearchOptions{Query: "verification", BotID: "bot1"})
	if err != nil {
		t.Fatalf("SearchHistory after CommitTurnOutcome: %v", err)
	}
	if res.Total != 2 || len(res.Hits) != 2 {
		t.Fatalf("expected 2 hits after CommitTurnOutcome, got %+v", res)
	}
	if !slices.Equal(res.Hits[0].Tools, []string{"search"}) || !slices.Equal(res.Hits[1].Tools, []string{"commit_tool"}) {
		t.Fatalf("unexpected tools after CommitTurnOutcome: hit0=%v hit1=%v", res.Hits[0].Tools, res.Hits[1].Tools)
	}

	// 4. ReassignMessageSession must update sessionID and turn in-place without invalidating index.
	if _, _, err := st.ArchiveSessionByID(sess1.ID, "archived", "", ""); err != nil {
		t.Fatalf("ArchiveSessionByID: %v", err)
	}
	sess2, err := st.EnsureActiveSession("bot1", "claude", "sonnet")
	if err != nil {
		t.Fatalf("EnsureActiveSession sess2: %v", err)
	}
	if err := st.ReassignMessageSession(msg1.ID, sess2.ID, 7); err != nil {
		t.Fatalf("ReassignMessageSession: %v", err)
	}
	st.histIdxMu.RLock()
	if st.histIdx != idxPtr || st.histIdxGen != genBefore {
		st.histIdxMu.RUnlock()
		t.Fatalf("ReassignMessageSession invalidated history index")
	}
	st.histIdxMu.RUnlock()

	res, err = st.SearchHistory(HistorySearchOptions{Query: "alpha", BotID: "bot1", SessionID: sess2.ID})
	if err != nil {
		t.Fatalf("SearchHistory after ReassignMessageSession: %v", err)
	}
	if res.Total != 1 || len(res.Hits) != 1 || res.Hits[0].SessionID != sess2.ID || res.Hits[0].Turn != 7 {
		t.Fatalf("unexpected hit after ReassignMessageSession: %+v", res.Hits)
	}
}

func TestHistoryIndexConcurrentUpdatesAndSearch(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	sess, err := st.EnsureActiveSession("bot1", "claude", "sonnet")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	var msgIDs []string
	for i := range 20 {
		m, err := st.AppendMessage(ChatMessage{
			SessionID: sess.ID,
			BotID:     "bot1",
			Turn:      i + 1,
			Role:      "assistant",
			Text:      fmt.Sprintf("concurrent search payload number %d", i),
		})
		if err != nil {
			t.Fatalf("AppendMessage %d: %v", i, err)
		}
		msgIDs = append(msgIDs, m.ID)
	}
	if _, err := st.SearchHistory(HistorySearchOptions{Query: "payload", BotID: "bot1"}); err != nil {
		t.Fatalf("warm SearchHistory: %v", err)
	}

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 25 {
				id := msgIDs[(worker*7+i)%len(msgIDs)]
				_, _, _ = st.UpdateMessageTurnMeta(id, MessageTurnMeta{
					Tools:      []string{fmt.Sprintf("tool_%d_%d", worker, i)},
					DurationMs: int64(i),
				})
				if _, err := st.SearchHistory(HistorySearchOptions{Query: "payload", BotID: "bot1", Limit: 10}); err != nil {
					t.Errorf("SearchHistory failed: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestStorageMaintenancePruningAndPreservation(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	// New file-backed DB must initialize with incremental auto_vacuum (mode 2).
	var avMode int
	if err := st.DB().QueryRow(`PRAGMA auto_vacuum`).Scan(&avMode); err != nil {
		t.Fatalf("PRAGMA auto_vacuum: %v", err)
	}
	if avMode != 2 {
		t.Fatalf("expected auto_vacuum=2 (INCREMENTAL) on new DB, got %d", avMode)
	}

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	oldTS := formatFixedUTC(now.Add(-40 * 24 * time.Hour))
	recentTS := func(minsAgo int) string {
		return formatFixedUTC(now.Add(-time.Duration(minsAgo) * time.Minute))
	}

	// 1. Seed turn_outbox: 3 old rows (>7d) + 8 recent rows; cap = 5.
	for i := range 3 {
		if _, err := st.DB().Exec(`INSERT INTO turn_outbox(kind, bot_id, session_id, payload, created_at) VALUES ('old', 'bot1', 's1', '{}', ?)`, oldTS); err != nil {
			t.Fatalf("insert old outbox %d: %v", i, err)
		}
	}
	for i := range 8 {
		if _, err := st.DB().Exec(`INSERT INTO turn_outbox(kind, bot_id, session_id, payload, created_at) VALUES ('recent', 'bot1', 's1', '{}', ?)`, recentTS(10-i)); err != nil {
			t.Fatalf("insert recent outbox %d: %v", i, err)
		}
	}

	// 2. Seed routine_runs:
	// - old_injected: >30d, injected -> must be pruned
	// - old_uninjected: >30d, delivery='receipt', injected_at='' -> MUST BE PRESERVED
	// - 6 recent injected runs for (bot1, r1) with MaxRoutineRunsPerRoutine=3 -> 3 pruned, 3 kept
	insertRun := func(id, delivery, status, startedAt, injectedAt string) {
		t.Helper()
		_, err := st.DB().Exec(`
			INSERT INTO routine_runs(id, bot_id, routine_id, status, delivery, output, started_at, finished_at, injected_at)
			VALUES (?, 'bot1', 'r1', ?, ?, 'out', ?, ?, ?)
		`, id, status, delivery, startedAt, startedAt, injectedAt)
		if err != nil {
			t.Fatalf("insert routine_run %s: %v", id, err)
		}
	}
	insertRun("rr_old_injected", "receipt", "ok", oldTS, oldTS)
	insertRun("rr_old_uninjected", "receipt", "ok", oldTS, "")
	for i := range 6 {
		ts := recentTS(60 - i)
		insertRun(fmt.Sprintf("rr_recent_%d", i), "receipt", "ok", ts, ts)
	}

	// 3. Seed bot_tasks & bot_task_events:
	insertTask := func(id, status string) {
		t.Helper()
		_, err := st.DB().Exec(`INSERT INTO bot_tasks(id, bot_id, status, created_at) VALUES (?, 'bot1', ?, ?)`, id, status, oldTS)
		if err != nil {
			t.Fatalf("insert task %s: %v", id, err)
		}
	}
	insertTask("t_done", TaskStatusCompleted)
	insertTask("t_running", TaskStatusRunning)
	insertTask("t_failed", TaskStatusFailed)

	insertEvt := func(taskID, createdAt string) {
		t.Helper()
		_, err := st.DB().Exec(`INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at) VALUES (?, 'bot1', 'chunk', '{}', ?)`, taskID, createdAt)
		if err != nil {
			t.Fatalf("insert task event %s: %v", taskID, err)
		}
	}
	insertEvt("t_done", oldTS)    // old + terminal -> pruned
	insertEvt("t_orphan", oldTS)  // old + orphan -> pruned
	insertEvt("t_running", oldTS) // old + active -> MUST BE PRESERVED
	// 5 recent events for t_failed + 1 recent for t_running; with MaxTaskEventRows=4, oldest t_failed events are pruned while t_running is kept.
	for i := range 5 {
		insertEvt("t_failed", recentTS(30-i))
	}
	insertEvt("t_running", recentTS(1))

	rep, err := st.RunStorageMaintenance(context.Background(), StorageMaintenanceOptions{
		MaxTurnOutboxRows:         5,
		TurnOutboxMaxAge:          7 * 24 * time.Hour,
		MaxRoutineRunsPerRoutine:  3,
		RoutineRunsMaxAge:         30 * 24 * time.Hour,
		MaxTaskEventRows:          4,
		TaskEventsMaxAge:          30 * 24 * time.Hour,
		WALTruncateThresholdBytes: 1, // force TRUNCATE on non-empty WAL
		IncrementalVacuumPages:    50,
		Now:                       now,
	})
	if err != nil {
		t.Fatalf("RunStorageMaintenance: %v", err)
	}

	if rep.TurnOutboxPruned != 6 {
		t.Fatalf("expected TurnOutboxPruned=6, got %d", rep.TurnOutboxPruned)
	}
	var outboxRemain int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM turn_outbox`).Scan(&outboxRemain)
	if outboxRemain != 5 {
		t.Fatalf("expected 5 turn_outbox rows remaining, got %d", outboxRemain)
	}

	// Verify uninjected receipt survived and old/excess injected runs were pruned.
	var uninjectedCount, totalRuns int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM routine_runs WHERE id = 'rr_old_uninjected'`).Scan(&uninjectedCount)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM routine_runs`).Scan(&totalRuns)
	if uninjectedCount != 1 {
		t.Fatalf("uninjected receipt was deleted! count=%d", uninjectedCount)
	}
	if totalRuns != 4 { // 3 recent + 1 old uninjected receipt
		t.Fatalf("expected 4 routine_runs remaining (3 recent + 1 uninjected receipt), got %d (pruned=%d)", totalRuns, rep.RoutineRunsPruned)
	}
	if rep.RoutineRunsPruned != 4 { // 1 old_injected + 3 excess recent
		t.Fatalf("expected RoutineRunsPruned=4, got %d", rep.RoutineRunsPruned)
	}

	// Verify active task events survived while old terminal/orphan and excess failed events were pruned.
	var runningEvts, doneEvts, orphanEvts, failedEvts int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM bot_task_events WHERE task_id = 't_running'`).Scan(&runningEvts)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM bot_task_events WHERE task_id = 't_done'`).Scan(&doneEvts)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM bot_task_events WHERE task_id = 't_orphan'`).Scan(&orphanEvts)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM bot_task_events WHERE task_id = 't_failed'`).Scan(&failedEvts)
	if runningEvts != 2 {
		t.Fatalf("expected both active task events preserved, got %d", runningEvts)
	}
	if doneEvts != 0 || orphanEvts != 0 {
		t.Fatalf("expected old terminal/orphan task events pruned, got done=%d orphan=%d", doneEvts, orphanEvts)
	}
	if failedEvts != 3 { // 7 remaining after age prune -> seq <= 4th-from-end deletes 2 oldest failed events (leaving 3 failed + 2 running)
		t.Fatalf("expected 3 failed task events remaining, got %d (pruned=%d)", failedEvts, rep.TaskEventsPruned)
	}

	if rep.WALCheckpointMode != "TRUNCATE" {
		t.Fatalf("expected WALCheckpointMode=TRUNCATE, got %q", rep.WALCheckpointMode)
	}
	if !rep.IncrementalVacuumed {
		t.Fatalf("expected IncrementalVacuumed=true")
	}
	if !rep.Optimized {
		t.Fatalf("expected Optimized=true")
	}
}

func TestStorageMaintenanceStartLoopIdempotentAndSafe(t *testing.T) {
	t.Parallel()
	// 1. Safe on :memory: store.
	memStore, err := NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore(:memory:): %v", err)
	}
	defer func() { _ = memStore.Close() }()

	memCtx, memCancel := context.WithCancel(context.Background())
	memStore.StartMaintenanceLoop(memCtx, 15*time.Millisecond)
	memStore.StartMaintenanceLoop(memCtx, 15*time.Millisecond) // idempotent second call
	memCancel()

	// 2. File-backed store: periodic loop prunes expired turn_outbox rows.
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	expiredTS := formatFixedUTC(time.Now().UTC().Add(-14 * 24 * time.Hour))
	if _, err := st.DB().Exec(`INSERT INTO turn_outbox(kind, bot_id, session_id, payload, created_at) VALUES ('old', 'bot1', 's1', '{}', ?)`, expiredTS); err != nil {
		t.Fatalf("insert expired outbox: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.StartMaintenanceLoop(ctx, 20*time.Millisecond)
	st.StartMaintenanceLoop(ctx, 20*time.Millisecond) // idempotent second call

	deadline := time.Now().Add(3 * time.Second)
	for {
		var cnt int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM turn_outbox`).Scan(&cnt); err == nil && cnt == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for background maintenance loop to prune expired turn_outbox")
		}
		time.Sleep(15 * time.Millisecond) // archcheck:allow — bounded polling interval
	}
}

func TestStorageMaintenancePrunesConflictsRotationsDeliveries(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	old35d := formatFixedUTC(now.Add(-35 * 24 * time.Hour))
	old100d := formatFixedUTC(now.Add(-100 * 24 * time.Hour))
	recent := func(minsAgo int) string {
		return formatFixedUTC(now.Add(-time.Duration(minsAgo) * time.Minute))
	}

	// 1. Seed sync_conflicts.
	insertConflict := func(id, status, createdAt, resolvedAt string) {
		t.Helper()
		if _, err := st.DB().Exec(`
			INSERT INTO sync_conflicts(conflict_id, path, status, created_at, resolved_at)
			VALUES (?, 'p', ?, ?, ?)
		`, id, status, createdAt, resolvedAt); err != nil {
			t.Fatalf("insert sync_conflict %s: %v", id, err)
		}
	}
	insertConflict("c_old_resolved", "resolved", old35d, old35d)
	insertConflict("c_old_superseded", "superseded", old35d, "")
	insertConflict("c_old_unresolved", "unresolved", old35d, "")
	insertConflict("c_recent_resolved", "resolved", old35d, recent(10))

	// 2. Seed context_rotations: 1 old (>90d) + 5 recent; cap = 3.
	insertRotation := func(id, createdAt string) {
		t.Helper()
		if _, err := st.DB().Exec(`
			INSERT INTO context_rotations(id, bot_id, created_at)
			VALUES (?, 'bot1', ?)
		`, id, createdAt); err != nil {
			t.Fatalf("insert context_rotation %s: %v", id, err)
		}
	}
	insertRotation("rot_old", old100d)
	for i := range 5 {
		insertRotation(fmt.Sprintf("rot_recent_%d", i), recent(50-i))
	}

	// 3. Seed agent_deliveries.
	insertDelivery := func(status, createdAt, updatedAt string) {
		t.Helper()
		if _, err := st.DB().Exec(`
			INSERT INTO agent_deliveries(target_kind, target_id, status, created_at, updated_at)
			VALUES ('bot', 'bot1', ?, ?, ?)
		`, status, createdAt, updatedAt); err != nil {
			t.Fatalf("insert agent_delivery %s: %v", status, err)
		}
	}
	insertDelivery(DeliveryStatusAcked, old35d, old35d)
	insertDelivery(DeliveryStatusDead, old35d, "")
	insertDelivery(DeliveryStatusPending, old35d, old35d)
	insertDelivery(DeliveryStatusInFlight, old35d, old35d)
	insertDelivery(DeliveryStatusAcked, old35d, recent(5))

	rep, err := st.RunStorageMaintenance(context.Background(), StorageMaintenanceOptions{
		SyncConflictsMaxAge:    30 * 24 * time.Hour,
		ContextRotationsMaxAge: 90 * 24 * time.Hour,
		MaxContextRotationRows: 3,
		AgentDeliveriesMaxAge:  30 * 24 * time.Hour,
		SkipWALCheckpoint:      true,
		SkipOptimize:           true,
		Now:                    now,
	})
	if err != nil {
		t.Fatalf("RunStorageMaintenance: %v", err)
	}

	if rep.SyncConflictsPruned != 2 {
		t.Fatalf("SyncConflictsPruned = %d, want 2", rep.SyncConflictsPruned)
	}
	var conflictRemain int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM sync_conflicts`).Scan(&conflictRemain)
	if conflictRemain != 2 {
		t.Fatalf("sync_conflicts remaining = %d, want 2 (unresolved + recent resolved)", conflictRemain)
	}

	if rep.ContextRotationsPruned != 3 { // 1 old + 2 excess recent
		t.Fatalf("ContextRotationsPruned = %d, want 3", rep.ContextRotationsPruned)
	}
	var rotRemain int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM context_rotations`).Scan(&rotRemain)
	if rotRemain != 3 {
		t.Fatalf("context_rotations remaining = %d, want 3", rotRemain)
	}

	if rep.AgentDeliveriesPruned != 2 { // old acked + old dead
		t.Fatalf("AgentDeliveriesPruned = %d, want 2", rep.AgentDeliveriesPruned)
	}
	var delivRemain int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM agent_deliveries`).Scan(&delivRemain)
	if delivRemain != 3 {
		t.Fatalf("agent_deliveries remaining = %d, want 3 (pending + in_flight + recent acked)", delivRemain)
	}
}

func TestRunStorageMaintenanceArchivesMissingSyncConflictCopies(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := NewStore(filepath.Join(root, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	intactRel := "workspaces/ops/intact.conflict-peer.md"
	intactAbs := filepath.Join(root, filepath.FromSlash(intactRel))
	if err := os.MkdirAll(filepath.Dir(intactAbs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(intactAbs, []byte("still here"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfIntact, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/ops/intact.md",
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "w1",
		ConflictSHA:  "c1",
		ConflictPath: intactRel,
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict intact: %v", err)
	}
	cfMissing, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/ops/gone.md",
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "w2",
		ConflictSHA:  "c2",
		ConflictPath: "workspaces/ops/gone.conflict-peer.md",
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict missing: %v", err)
	}

	if before, err := st.ListSyncConflicts(false); err != nil || len(before) != 2 {
		t.Fatalf("ListSyncConflicts before = %d err=%v, want 2", len(before), err)
	}

	rep, err := st.RunStorageMaintenance(context.Background(), StorageMaintenanceOptions{
		ProjectRoot:       root,
		SkipWALCheckpoint: true,
		SkipOptimize:      true,
	})
	if err != nil {
		t.Fatalf("RunStorageMaintenance: %v", err)
	}
	if rep.SyncConflictsMissingArchived != 1 {
		t.Fatalf("SyncConflictsMissingArchived = %d, want 1", rep.SyncConflictsMissingArchived)
	}

	after, err := st.ListSyncConflicts(false)
	if err != nil || len(after) != 1 || after[0].ConflictID != cfIntact.ConflictID {
		t.Fatalf("ListSyncConflicts after = %+v (err=%v), want only %s", after, err, cfIntact.ConflictID)
	}
	archived, ok, err := st.GetSyncConflict(cfMissing.ConflictID)
	if err != nil || !ok {
		t.Fatalf("GetSyncConflict missing: ok=%v err=%v", ok, err)
	}
	if archived.Status != "resolved" || archived.Resolution != "missing_copy" || archived.ResolvedAt == "" {
		t.Fatalf("archived conflict = %+v, want resolved/missing_copy with resolved_at", archived)
	}
}
